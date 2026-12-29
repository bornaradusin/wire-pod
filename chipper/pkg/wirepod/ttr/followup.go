package wirepod_ttr

import (
	"context"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/sashabaranov/go-openai"
)

const (
	followUpWindow  = 30 * time.Second
	followUpMaxAge  = 2 * time.Minute
	followUpMaxBots = 128
	followUpLimit   = 2
)

type followUpTurn struct {
	serial   string
	sequence uint64
	depth    int
}

type followUpEntry struct {
	sequence uint64
	depth    int
	expires  time.Time
	messages []openai.ChatCompletionMessage
}

type followUpStore struct {
	mu      sync.Mutex
	next    uint64
	entries map[string]followUpEntry
}

var followUpReplies = followUpStore{entries: make(map[string]followUpEntry)}

func (s *followUpStore) start(serial string, isKG bool, now time.Time) (followUpTurn, []openai.ChatCompletionMessage) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, entry := range s.entries {
		if !now.Before(entry.expires) {
			delete(s.entries, key)
		}
	}
	entry, known := s.entries[serial]
	if !known && len(s.entries) >= followUpMaxBots {
		return followUpTurn{}, nil
	}

	var depth int
	var previous []openai.ChatCompletionMessage
	if isKG && len(entry.messages) > 0 {
		depth, previous = entry.depth, entry.messages
	}
	s.next++
	s.entries[serial] = followUpEntry{sequence: s.next, expires: now.Add(followUpMaxAge)}
	return followUpTurn{serial: serial, sequence: s.next, depth: depth}, previous
}

func (s *followUpStore) arm(turn followUpTurn, user, answer string, now time.Time) bool {
	if turn.serial == "" || turn.depth >= followUpDepthLimit() || !endsWithQuestion(answer) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[turn.serial]
	if !ok || entry.sequence != turn.sequence || !now.Before(entry.expires) {
		return false
	}
	s.entries[turn.serial] = followUpEntry{
		sequence: turn.sequence,
		depth:    turn.depth + 1,
		expires:  now.Add(followUpReplyWindow()),
		messages: []openai.ChatCompletionMessage{
			{Role: openai.ChatMessageRoleUser, Content: clipFollowUpText(user)},
			{Role: openai.ChatMessageRoleAssistant, Content: clipFollowUpText(answer)},
		},
	}
	return true
}

func (s *followUpStore) forget(turn followUpTurn) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries[turn.serial].sequence == turn.sequence {
		delete(s.entries, turn.serial)
	}
}

func clipFollowUpText(text string) string {
	const maxRunes = 1200
	runes := []rune(text)
	if len(runes) > maxRunes {
		return string(runes[len(runes)-maxRunes:])
	}
	return text
}

func endsWithQuestion(spoken string) bool {
	spoken = strings.TrimRight(strings.TrimSpace(spoken), "\"'”’)]} ")
	return strings.HasSuffix(spoken, "?") || strings.HasSuffix(spoken, "？")
}

func followUpDepthLimit() int {
	if depth, err := strconv.Atoi(os.Getenv("WIREPOD_FOLLOWUP_MAX_DEPTH")); err == nil && depth >= 1 && depth <= 8 {
		return depth
	}
	return followUpLimit
}

func followUpReplyWindow() time.Duration {
	if window, err := time.ParseDuration(os.Getenv("WIREPOD_FOLLOWUP_WINDOW")); err == nil && window >= time.Second && window <= followUpMaxAge {
		return window
	}
	return followUpWindow
}

func followUpListeningEnabled() bool {
	return os.Getenv("WIREPOD_FOLLOWUP_LISTEN") == "1"
}

func startFollowUpTurn(esn string, isKG bool) (followUpTurn, []openai.ChatCompletionMessage) {
	esn = strings.ToLower(strings.TrimSpace(esn))
	if !followUpListeningEnabled() || !vars.ValidESN(esn) {
		return followUpTurn{}, nil
	}
	return followUpReplies.start(esn, isKG, time.Now())
}

func pendingFollowUpMessages(esn string) []openai.ChatCompletionMessage {
	if !followUpListeningEnabled() {
		return nil
	}
	key := strings.ToLower(strings.TrimSpace(esn))
	followUpReplies.mu.Lock()
	defer followUpReplies.mu.Unlock()
	entry := followUpReplies.entries[key]
	if !time.Now().Before(entry.expires) {
		return nil
	}
	return slices.Clone(entry.messages)
}

func suppressStockFollowUpIntent(intent string, pending bool) bool {
	return pending && (intent == "intent_imperative_affirmative" || intent == "intent_imperative_negative")
}

func followUpAIReq(req openai.ChatCompletionRequest, previous []openai.ChatCompletionMessage) openai.ChatCompletionRequest {
	// Remembered chats already supply context when the user enabled that setting.
	if len(previous) == 0 || len(req.Messages) != 2 {
		return req
	}
	user := req.Messages[1]
	if vars.Config().Knowledge.CommandsEnable && visionQuestion.MatchString(strings.ToLower(user.Content)) {
		return req
	}
	req.Messages = append([]openai.ChatCompletionMessage{req.Messages[0]}, previous...)
	req.Messages = append(req.Messages, user)
	return req
}

func requestFollowUp(hold *kgHold, robot *vector.Vector, turn followUpTurn, user, answer string) {
	if turn.serial == "" || hold == nil || robotActivityBlocked(turn.serial) ||
		turn.depth >= followUpDepthLimit() || !endsWithQuestion(answer) {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	select {
	case <-hold.done:
	case <-ctx.Done():
		return
	}
	if ctx.Err() != nil || robotActivityBlocked(turn.serial) || !followUpReplies.arm(turn, user, answer, time.Now()) {
		return
	}
	resp, err := robot.Conn.AppIntent(ctx, &vectorpb.AppIntentRequest{Intent: "knowledge_question"})
	if err != nil || resp == nil || resp.GetStatus().GetCode() >= vectorpb.ResponseStatus_FORBIDDEN {
		followUpReplies.forget(turn)
		logger.Println("Follow-up listening could not start for " + turn.serial)
	}
}
