package wirepod_ttr

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
)

const calendarTaskMaxResponse = 65536

var calendarTaskClient = &http.Client{
	Timeout: 5 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

type calendarTaskConfig struct {
	Endpoint string            `json:"endpoint"`
	Token    string            `json:"token"`
	Targets  map[string]string `json:"targets"`
}

func loadCalendarTaskConfig() (calendarTaskConfig, bool) {
	endpoint := strings.TrimSpace(os.Getenv("VECTOR_TASK_API_URL"))
	token := strings.TrimSpace(os.Getenv("VECTOR_TASK_API_TOKEN"))
	if endpoint == "" || token == "" {
		return calendarTaskConfig{}, false
	}
	u, err := url.Parse(endpoint)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil || u.Fragment != "" {
		return calendarTaskConfig{}, false
	}
	var targets map[string]string
	if err := json.Unmarshal([]byte(os.Getenv("VECTOR_TASK_TARGETS")), &targets); err != nil || len(targets) == 0 {
		return calendarTaskConfig{}, false
	}
	return calendarTaskConfig{Endpoint: endpoint, Token: token, Targets: targets}, true
}

func normalizeCalendarTask(text string) (string, bool) {
	original := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), ".!?"))
	s := strings.ToLower(original)
	switch s {
	case "list my tasks", "list tasks", "what are my tasks", "list my open tasks":
		return "list my tasks", true
	case "add task", "add a task", "create task", "create a task":
		return "", true
	}
	for _, prefix := range []string{"add a task to ", "add a task ", "add task ", "create a task to ", "create a task ", "create task "} {
		if strings.HasPrefix(s, prefix) {
			title := strings.TrimSpace(original[len(prefix):])
			if title != "" {
				return "add task " + title, true
			}
			return "", true
		}
	}
	return "", false
}

var calendarReminderTimeFirst = regexp.MustCompile(`(?i)^remind(?: me)? in ([a-z0-9]+) (seconds?|minutes?|hours?) to (.+)$`)

func normalizeCalendarReminder(text string) (string, bool) {
	original := strings.TrimSpace(strings.TrimRight(strings.TrimSpace(text), ".!?"))
	lower := strings.ToLower(original)
	if match := calendarReminderTimeFirst.FindStringSubmatch(original); match != nil {
		return "remind me to " + strings.TrimSpace(match[3]) + " in " + strings.ToLower(match[1]+" "+match[2]), true
	}
	switch lower {
	case "list my reminders", "list reminders", "what are my reminders", "list my open reminders":
		return "list my reminders", true
	case "remind", "remind me":
		return "", true
	}
	for _, prefix := range []string{"remind me to ", "remind me about ", "remind to ", "remind about "} {
		if strings.HasPrefix(lower, prefix) {
			return "remind me to " + strings.TrimSpace(original[len(prefix):]), true
		}
	}
	return "", false
}

func queryCalendarTask(ctx context.Context, client *http.Client, endpoint, token, target, requestID, utterance string) (string, error) {
	body, err := json.Marshal(map[string]string{
		"request_id": requestID,
		"target":     target,
		"utterance":  utterance,
	})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(resp.Body, calendarTaskMaxResponse+1))
	if err != nil || len(payload) > calendarTaskMaxResponse {
		return "", errors.New("task response invalid")
	}
	var result struct {
		Action string `json:"action"`
		Tasks  []struct {
			Title  string `json:"title"`
			Target string `json:"target"`
		} `json:"tasks"`
		Task struct {
			Title string     `json:"title"`
			DueAt *time.Time `json:"due_at"`
		} `json:"task"`
		Scheduled bool `json:"notification_scheduled"`
	}
	if err := json.Unmarshal(payload, &result); err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusBadRequest {
		return "I couldn't understand that task or time. Try saying, add task water the plants in ten minutes.", nil
	}
	if resp.StatusCode == http.StatusConflict {
		return "I couldn't confirm the task request. Please check your task list before trying again.", nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return "", fmt.Errorf("task service returned HTTP %d", resp.StatusCode)
	}
	if result.Action == "list" {
		var titles []string
		for _, task := range result.Tasks {
			if task.Target != target {
				continue
			}
			if title := strings.TrimSpace(task.Title); title != "" {
				titles = append(titles, title)
				if len(titles) == 4 {
					break
				}
			}
		}
		if len(titles) == 0 {
			return "You have no open calendar tasks.", nil
		}
		return "Your open calendar tasks are: " + strings.Join(titles, ", ") + ".", nil
	}
	if strings.TrimSpace(result.Task.Title) == "" {
		return "", errors.New("task response missing title")
	}
	if result.Task.DueAt != nil && result.Scheduled {
		return "Calendar task saved with a reminder.", nil
	}
	if result.Task.DueAt != nil {
		return "Calendar task saved, but its reminder was not scheduled.", nil
	}
	return "Calendar task saved.", nil
}

func calendarTaskReply(req interface{}, serial, utterance, reply string) {
	if _, err := IntentPass(req, "intent_greeting_hello", utterance, map[string]string{}, false); err != nil {
		logger.Println("Calendar tasks: could not end voice request: " + err.Error())
	}
	time.Sleep(200 * time.Millisecond)
	if err := KGSim(serial, reply); err != nil {
		logger.Println("Calendar tasks: could not speak response: " + err.Error())
	}
}

// CalendarTasksConfigured reports whether a task service is configured.
func CalendarTasksConfigured() bool {
	_, enabled := loadCalendarTaskConfig()
	return enabled
}

// CalendarTaskReply returns a direct answer for a recognized calendar command.
// The caller can send that answer using the requesting robot's voice protocol.
func CalendarTaskReply(text, serial string) (string, bool) {
	utterance, matched := normalizeCalendarTask(text)
	routeReminders := os.Getenv("VECTOR_TASK_ROUTE_REMINDERS") == "1"
	isReminder := false
	if !matched && routeReminders {
		utterance, isReminder = normalizeCalendarReminder(text)
	}
	unsupported := false
	if !matched && !isReminder {
		if subject := calendarMutation.FindStringSubmatch(strings.ToLower(strings.TrimSpace(text))); subject != nil {
			isReminder = subject[1] == "reminder"
			unsupported = !isReminder || routeReminders
		}
	}
	if !matched && !isReminder && !unsupported || isReminder && !routeReminders {
		return "", false
	}

	cfg, enabled := loadCalendarTaskConfig()
	if !enabled {
		return "", false
	}
	target := cfg.Targets[serial]
	if target == "" {
		target = cfg.Targets[strings.TrimPrefix(strings.ToLower(strings.TrimSpace(serial)), "vic:")]
	}
	if target == "" && isReminder {
		return "", false
	}
	if target == "" {
		return "Calendar tasks aren't configured for this robot.", true
	}
	if unsupported {
		return "Use your calendar to change existing tasks and reminders.", true
	}
	if utterance == "" {
		if isReminder {
			return "What should I remind you about?", true
		}
		return "What task should I add?", true
	}
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return "I couldn't start that calendar request.", true
	}
	reply, err := queryCalendarTask(context.Background(), calendarTaskClient, cfg.Endpoint, cfg.Token, target, hex.EncodeToString(id[:]), utterance)
	if err != nil {
		if isReminder {
			return "I couldn't confirm the calendar reminder. Please check your reminders before trying again.", true
		}
		return "I couldn't confirm the calendar task. Please check your task list before trying again.", true
	}
	return reply, true
}

var calendarMutation = regexp.MustCompile(`^(?:mark|complete|finish|check off|done with) (?:my )?(task|reminder)(?:[ .!?]|$)`)

func calendarTaskHandler(req interface{}, text, serial string) bool {
	reply, matched := CalendarTaskReply(text, serial)
	if matched {
		calendarTaskReply(req, serial, text, reply)
	}
	return matched
}
