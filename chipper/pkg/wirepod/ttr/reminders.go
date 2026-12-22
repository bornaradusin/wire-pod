package wirepod_ttr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

// Spoken reminders, part 2: keeping them (jdocs/reminders.json, so they survive a restart) and
// saying them at the time. At the time the robot gets a short attention animation (wheels ignored,
// so he never drives) and then says "Hey <name>, it's time to ..." when he has seen someone he
// knows in the last two minutes, else "Reminder: ...". When nobody was seen he says it once more
// a minute later, unless someone has shown up by then. A robot that can't be reached is tried
// again every minute for 15 minutes, then the reminder is dropped (and logged).

const (
	reminderAnim       = "anim_greeting_hello_01"
	reminderAnimLen    = 3600 * time.Millisecond // length of that clip
	reminderRetryEvery = time.Minute
	reminderGiveUp     = 15 * time.Minute
	reminderFaceWindow = 2 * time.Minute
	reminderRepeat     = time.Minute
)

type Reminder struct {
	ID      int64     `json:"id"`
	ESN     string    `json:"esn"`
	Task    string    `json:"task"`
	Conn    string    `json:"conn"`
	At      time.Time `json:"at"`
	Created time.Time `json:"created"`
}

var (
	remMu        sync.Mutex
	remList      []Reminder
	remLoaded    bool
	remPath      string
	remNextTry   = map[int64]time.Time{}
	remBusy      = map[string]bool{}
	remStartOnce sync.Once
)

func reminderFile() string {
	if remPath == "" {
		remPath = filepath.Join(vars.JdocsDir, "reminders.json")
	}
	return remPath
}

// callers hold remMu
func remLoad() {
	if remLoaded {
		return
	}
	remLoaded = true
	b, err := os.ReadFile(reminderFile())
	if err != nil {
		return
	}
	if err := json.Unmarshal(b, &remList); err != nil {
		logger.Println("Reminders: can't read " + reminderFile() + ": " + err.Error())
	}
}

func remSave() {
	list := remList
	if list == nil {
		list = []Reminder{}
	}
	b, _ := json.MarshalIndent(list, "", "  ")
	if err := vars.WriteFileAtomic(reminderFile(), b, 0600); err != nil {
		logger.Println("Reminders: can't save: " + err.Error())
	}
}

func addReminder(r Reminder) {
	remMu.Lock()
	defer remMu.Unlock()
	remLoad()
	r.ID = time.Now().UnixNano()
	remList = append(remList, r)
	sort.Slice(remList, func(i, j int) bool { return remList[i].At.Before(remList[j].At) })
	remSave()
}

func remindersFor(esn string) []Reminder {
	remMu.Lock()
	defer remMu.Unlock()
	remLoad()
	var out []Reminder
	for _, r := range remList {
		if r.ESN == esn {
			out = append(out, r)
		}
	}
	return out
}

func cancelRemindersFor(esn string) []Reminder {
	remMu.Lock()
	defer remMu.Unlock()
	remLoad()
	var keep, gone []Reminder
	for _, r := range remList {
		if r.ESN == esn {
			gone = append(gone, r)
			delete(remNextTry, r.ID)
		} else {
			keep = append(keep, r)
		}
	}
	if len(gone) > 0 {
		remList = keep
		remSave()
	}
	return gone
}

func removeReminders(ids map[int64]bool) {
	remMu.Lock()
	defer remMu.Unlock()
	var keep []Reminder
	for _, r := range remList {
		if !ids[r.ID] {
			keep = append(keep, r)
		} else {
			delete(remNextTry, r.ID)
		}
	}
	remList = keep
	remSave()
}

// StartReminders loads the saved reminders and checks every few seconds for ones that are due.
func StartReminders() {
	remStartOnce.Do(func() {
		remMu.Lock()
		remLoad()
		esns := map[string]bool{}
		for _, r := range remList {
			esns[r.ESN] = true
		}
		n := len(remList)
		remMu.Unlock()
		if n > 0 {
			logger.Println(fmt.Sprintf("Reminders: %d waiting", n))
		}
		for esn := range esns {
			watchFaces(esn)
		}
		go func() {
			for {
				time.Sleep(5 * time.Second)
				remTick(time.Now())
			}
		}()
	})
}

func remTick(now time.Time) {
	remMu.Lock()
	due := map[string][]Reminder{}
	for _, r := range remList {
		if r.At.After(now) || remBusy[r.ESN] {
			continue
		}
		if t, ok := remNextTry[r.ID]; ok && t.After(now) {
			continue
		}
		due[r.ESN] = append(due[r.ESN], r)
	}
	for esn := range due {
		remBusy[esn] = true
	}
	remMu.Unlock()
	for esn, items := range due {
		go func(esn string, items []Reminder) {
			defer func() {
				remMu.Lock()
				remBusy[esn] = false
				remMu.Unlock()
			}()
			deliverReminders(esn, items)
		}(esn, items)
	}
}

func deliverReminders(esn string, items []Reminder) {
	sawSomeone, err := speakReminders(esn, items, false)
	ids := map[int64]bool{}
	if err == nil {
		for _, r := range items {
			ids[r.ID] = true
			logger.LogUI("Reminder said on " + esn + ": " + reminderPhrase(r))
		}
		removeReminders(ids)
		if !sawSomeone {
			spokeAt := time.Now()
			time.AfterFunc(reminderRepeat, func() {
				if f, ok := lastFace.Load(esn); ok && f.(seenFace).at.After(spokeAt) {
					return // someone came to look
				}
				if _, err := speakReminders(esn, items, true); err != nil {
					logger.Println("Reminders: repeat on " + esn + " failed: " + err.Error())
				}
			})
		}
		return
	}
	now := time.Now()
	remMu.Lock()
	for _, r := range items {
		if now.Sub(r.At) >= reminderGiveUp {
			ids[r.ID] = true
			logger.LogUI("Reminder dropped, " + esn + " unreachable for 15 minutes: " + reminderPhrase(r) + " (" + err.Error() + ")")
		} else {
			remNextTry[r.ID] = now.Add(reminderRetryEvery)
		}
	}
	remMu.Unlock()
	if len(ids) > 0 {
		removeReminders(ids)
	} else {
		logger.Println("Reminders: " + esn + " not reachable, trying again in a minute: " + err.Error())
	}
}

func recentFaceName(esn string, within time.Duration) string {
	if v, ok := lastFace.Load(esn); ok {
		if f := v.(seenFace); time.Since(f.at) < within {
			return f.name
		}
	}
	return ""
}

// speakReminders takes behaviour control, plays the attention animation (no wheels) and says the
// reminders. sawSomeone: he had seen someone he knows in the last two minutes.
func speakReminders(esn string, items []Reminder, repeat bool) (sawSomeone bool, err error) {
	watchFaces(esn)
	robot, err := botconn.Get(esn)
	if err != nil {
		return false, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	pctx, pcancel := context.WithTimeout(ctx, 8*time.Second)
	_, err = robot.Conn.BatteryState(pctx, &vectorpb.BatteryStateRequest{})
	pcancel()
	if err != nil {
		return false, err
	}
	ctrl, err := robot.Conn.BehaviorControl(ctx)
	if err != nil {
		return false, err
	}
	if err := ctrl.Send(&vectorpb.BehaviorControlRequest{
		RequestType: &vectorpb.BehaviorControlRequest_ControlRequest{
			ControlRequest: &vectorpb.ControlRequest{Priority: vectorpb.ControlRequest_OVERRIDE_BEHAVIORS},
		},
	}); err != nil {
		return false, err
	}
	granted := make(chan error, 1)
	go func() {
		for {
			resp, err := ctrl.Recv()
			if err != nil {
				granted <- err
				return
			}
			if resp.GetControlGrantedResponse() != nil {
				granted <- nil
				return
			}
		}
	}()
	select {
	case err := <-granted:
		if err != nil {
			return false, err
		}
	case <-time.After(20 * time.Second):
		return false, errors.New("behaviour control not granted")
	}
	defer func() {
		ctrl.Send(&vectorpb.BehaviorControlRequest{
			RequestType: &vectorpb.BehaviorControlRequest_ControlRelease{ControlRelease: &vectorpb.ControlRelease{}},
		})
		ctrl.CloseSend()
		time.Sleep(300 * time.Millisecond)
	}()
	animStart := time.Now()
	if resp, err := robot.Conn.PlayAnimation(ctx, &vectorpb.PlayAnimationRequest{
		Animation:       &vectorpb.Animation{Name: reminderAnim},
		Loops:           1,
		IgnoreBodyTrack: true,
	}); err != nil {
		logger.Println("Reminders: animation: " + err.Error())
	} else {
		logger.Println(fmt.Sprintf("Reminders: %s %s in %v", reminderAnim, resp.GetResult(), time.Since(animStart).Round(10*time.Millisecond)))
		// the robot answers PlayAnimation straight away and speaking would cut the clip short
		time.Sleep(time.Until(animStart.Add(reminderAnimLen)))
	}
	name := recentFaceName(esn, reminderFaceWindow)
	text := reminderSpeech(name, items, repeat)
	logger.Println("Reminders: " + esn + " says: " + text)
	if _, err := robot.Conn.SayText(ctx, &vectorpb.SayTextRequest{Text: text, UseVectorVoice: true, DurationScalar: 1}); err != nil {
		return name != "", err
	}
	return name != "", nil
}

// reminderPhrase: the reminder as one clause, "it's time to take the washing out"
func reminderPhrase(r Reminder) string {
	switch {
	case r.Task == "":
		return "this is your reminder"
	case r.Conn == "to":
		return "it's time to " + r.Task
	case r.Conn == "that":
		return "remember that " + r.Task
	default:
		return "this is your reminder about " + r.Task
	}
}

func joinAnd(parts []string) string {
	switch len(parts) {
	case 0:
		return ""
	case 1:
		return parts[0]
	case 2:
		return parts[0] + ", and " + parts[1]
	}
	return strings.Join(parts[:len(parts)-1], ", ") + ", and " + parts[len(parts)-1]
}

func reminderSpeech(name string, items []Reminder, repeat bool) string {
	var parts []string
	for _, r := range items {
		parts = append(parts, reminderPhrase(r))
	}
	prefix := "Reminder: "
	if repeat {
		prefix = "Reminder again: "
	} else if name != "" {
		prefix = "Hey " + name + ", "
	}
	return prefix + joinAnd(parts) + "!"
}

// when, as he says it: "at 14:35", "tomorrow at 9:00", "on Friday at 17:00", "in 30 seconds"
func reminderWhen(at, now time.Time, clock24 bool) string {
	if d := at.Sub(now); d < time.Minute {
		return fmt.Sprintf("in %d seconds", int(d.Round(time.Second).Seconds()))
	}
	clock := at.Format("15:04")
	if !clock24 {
		clock = at.Format("3:04 PM")
		if at.Minute() == 0 {
			clock = at.Format("3 PM")
		}
	}
	y1, m1, d1 := now.Date()
	today := time.Date(y1, m1, d1, 0, 0, 0, 0, now.Location())
	y2, m2, d2 := at.Date()
	days := int(time.Date(y2, m2, d2, 0, 0, 0, 0, now.Location()).Sub(today).Hours()/24 + 0.5)
	switch {
	case days <= 0:
		return "at " + clock
	case days == 1:
		return "tomorrow at " + clock
	case days < 7:
		return "on " + at.Format("Monday") + " at " + clock
	}
	return "on " + at.Format("January 2") + " at " + clock
}

func reminderWhat(r Reminder) string {
	switch {
	case r.Task == "":
		return ""
	case r.Conn == "to" || r.Conn == "that":
		return r.Conn + " " + r.Task + " "
	}
	return "about " + r.Task + " "
}

// handleReminderText answers a reminder request; ok is false when the text isn't one.
func handleReminderText(esn, text string, now time.Time, clock24 bool) (string, bool) {
	req, ok := parseReminder(text, now)
	if !ok {
		return "", false
	}
	switch req.Kind {
	case reminderList:
		rs := remindersFor(esn)
		if len(rs) == 0 {
			return "You don't have any reminders.", true
		}
		var parts []string
		for _, r := range rs {
			what := reminderWhat(r)
			if what == "" {
				what = "one "
			}
			parts = append(parts, what+reminderWhen(r.At, now, clock24))
		}
		if len(rs) == 1 {
			return "You have one reminder: " + parts[0] + ".", true
		}
		return fmt.Sprintf("You have %d reminders: %s.", len(rs), joinAnd(parts)), true
	case reminderCancel:
		gone := cancelRemindersFor(esn)
		switch len(gone) {
		case 0:
			return "You don't have any reminders to cancel.", true
		case 1:
			return "Okay, I cancelled your reminder " + strings.TrimSpace(reminderWhat(gone[0])+reminderWhen(gone[0].At, now, clock24)) + ".", true
		}
		return fmt.Sprintf("Okay, I cancelled all %d of your reminders.", len(gone)), true
	}
	if !req.HasTime {
		return "Sorry, I didn't catch when. Say it with a time, like: remind me to take the washing out in 20 minutes, or at 5 PM.", true
	}
	r := Reminder{ESN: esn, Task: req.Task, Conn: req.Conn, At: req.At, Created: now}
	addReminder(r)
	logger.LogUI("Reminder set on " + esn + " for " + req.At.Format("2006-01-02 15:04:05") + ": " + reminderPhrase(r))
	return "Okay, I'll remind you " + reminderWhat(r) + reminderWhen(req.At, now, clock24) + ".", true
}

func robotClock24(esn string) bool {
	if jdoc, ok := vars.GetJdoc("vic:"+esn, "vic.RobotSettings"); ok {
		var s struct {
			Clock24Hour *bool `json:"clock_24_hour"`
		}
		if json.Unmarshal([]byte(jdoc.JsonDoc), &s) == nil && s.Clock24Hour != nil {
			return *s.Clock24Hour
		}
	}
	return true
}

// reminderHandler catches reminder requests before the built-in commands (the stock timer) and the AI.
func reminderHandler(req interface{}, voiceText, esn string) bool {
	if esn == "" {
		return false
	}
	if lang := vars.Config().STT.Language; lang != "" && !strings.HasPrefix(strings.ToLower(lang), "en") {
		return false
	}
	reply, ok := handleReminderText(esn, voiceText, time.Now().In(robotLocation(esn)), robotClock24(esn))
	if !ok {
		return false
	}
	StartReminders()
	watchFaces(esn)
	logger.Println("Bot " + esn + " reminder request: " + reply)
	// answered the way the AI answers: end the voice request, then speak over SDK behaviour control
	IntentPass(req, "intent_greeting_hello", voiceText, map[string]string{}, false)
	time.Sleep(200 * time.Millisecond)
	if err := KGSim(esn, reply); err != nil {
		logger.Println("Reminders: reply failed: " + err.Error())
	}
	return true
}
