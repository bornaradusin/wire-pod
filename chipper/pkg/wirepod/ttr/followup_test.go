package wirepod_ttr

import (
	"context"
	"errors"
	"testing"
	"time"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/sashabaranov/go-openai"
	"google.golang.org/grpc"
)

func TestFollowUpContextExpiresAndCapsConsecutiveRequests(t *testing.T) {
	const esn = "00ab0001"
	store := followUpStore{entries: make(map[string]followUpEntry)}
	now := time.Unix(500, 0)
	turn, _ := store.start(esn, false, now)
	if store.arm(turn, "hello", "Good morning.", now) {
		t.Fatal("a statement opened a follow-up")
	}
	if !store.arm(turn, "hello", "How are you?", now) {
		t.Fatal("a question did not open a follow-up")
	}
	other, previous := store.start("00ab0002", true, now)
	if other.depth != 0 || len(previous) != 0 {
		t.Fatal("follow-up state carried over to another robot")
	}
	turn, previous = store.start(esn, true, now)
	if turn.depth != 1 || len(previous) != 2 || previous[1].Content != "How are you?" {
		t.Fatalf("unexpected follow-up state: depth %d previous %v", turn.depth, previous)
	}
	req := openai.ChatCompletionRequest{Messages: []openai.ChatCompletionMessage{
		{Role: openai.ChatMessageRoleSystem, Content: "Be concise."},
		{Role: openai.ChatMessageRoleUser, Content: "Very well."},
	}}
	req = followUpAIReq(req, previous)
	if len(req.Messages) != 4 || req.Messages[2].Content != "How are you?" || req.Messages[3].Content != "Very well." {
		t.Fatalf("unexpected context ordering: %v", req.Messages)
	}
	if !store.arm(turn, "Very well.", "Would you like to chat?", now) {
		t.Fatal("second follow-up was lost")
	}
	turn, _ = store.start(esn, true, now)
	if turn.depth != 2 || store.arm(turn, "Yes.", "Which topic?", now) {
		t.Fatal("the automatic follow-up cap did not stop the exchange")
	}
	turn, _ = store.start(esn, false, now)
	if !store.arm(turn, "a new greeting", "How are you?", now) {
		t.Fatal("a new deliberate turn did not reset the cap")
	}
	turn, previous = store.start(esn, true, now.Add(followUpWindow))
	if turn.depth != 0 || len(previous) != 0 {
		t.Fatal("expired follow-up retained context")
	}
}

type followUpIntentClient struct {
	vectorpb.ExternalInterfaceClient
	calls []string
}

func (c *followUpIntentClient) AppIntent(_ context.Context, req *vectorpb.AppIntentRequest, _ ...grpc.CallOption) (*vectorpb.AppIntentResponse, error) {
	c.calls = append(c.calls, req.GetIntent())
	return &vectorpb.AppIntentResponse{Status: &vectorpb.ResponseStatus{Code: vectorpb.ResponseStatus_OK}}, nil
}

func TestFollowUpTriggersNativeKnowledgeRequestAfterRelease(t *testing.T) {
	const esn = "00ab0001"
	t.Setenv("WIREPOD_FOLLOWUP_LISTEN", "1")
	turn, _ := startFollowUpTurn(esn, false)
	defer followUpReplies.forget(turn)
	client := &followUpIntentClient{}
	robot := &vector.Vector{Conn: client}
	hold := newKGHold()
	hold.end()
	requestFollowUp(hold, robot, turn, "hello", "Would you like to chat?")
	if len(client.calls) != 1 || client.calls[0] != "knowledge_question" {
		t.Fatalf("unexpected app intents %v", client.calls)
	}
}

func TestFollowUpRespectsRobotActivityGate(t *testing.T) {
	const serial = "00ab0001"
	t.Setenv("WIREPOD_FOLLOWUP_LISTEN", "1")
	SetRobotActivityGate(func(esn string) bool { return esn == serial })
	t.Cleanup(func() { SetRobotActivityGate(nil) })
	turn, _ := startFollowUpTurn(serial, false)
	defer followUpReplies.forget(turn)
	client := &followUpIntentClient{}
	robot := &vector.Vector{Conn: client}
	hold := newKGHold()
	hold.end()
	requestFollowUp(hold, robot, turn, "hello", "Would you like to chat?")
	if len(client.calls) != 0 {
		t.Fatalf("activity gate did not prevent follow-up: %v", client.calls)
	}
}

func TestFollowUpUsesConfiguredWindowAndDepth(t *testing.T) {
	t.Setenv("WIREPOD_FOLLOWUP_WINDOW", "45s")
	t.Setenv("WIREPOD_FOLLOWUP_MAX_DEPTH", "4")
	store := followUpStore{entries: make(map[string]followUpEntry)}
	now := time.Unix(500, 0)
	turn, _ := store.start("00ab0001", false, now)
	for i := 0; i < 4; i++ {
		if !store.arm(turn, "Hello.", "How are you?", now) {
			t.Fatalf("follow-up %d was lost", i+1)
		}
		now = now.Add(44 * time.Second)
		turn, _ = store.start("00ab0001", true, now)
	}
	if turn.depth != 4 || store.arm(turn, "Fine.", "How about you?", now) {
		t.Fatal("configured follow-up depth was not enforced")
	}
}

type followUpSpeechClient struct {
	vectorpb.ExternalInterfaceClient
	explicit chan string
}

var errFailedNativeSpeech = errors.New("native speech failed")

func (c followUpSpeechClient) SayText(context.Context, *vectorpb.SayTextRequest, ...grpc.CallOption) (*vectorpb.SayTextResponse, error) {
	return nil, errFailedNativeSpeech
}

func (c followUpSpeechClient) AppIntent(_ context.Context, req *vectorpb.AppIntentRequest, _ ...grpc.CallOption) (*vectorpb.AppIntentResponse, error) {
	c.explicit <- req.GetIntent()
	return &vectorpb.AppIntentResponse{}, nil
}

func TestFailedNativeSpeechIsNotReportedAsSpoken(t *testing.T) {
	robot := &vector.Vector{Conn: followUpSpeechClient{}}
	robot.Cfg.SerialNo = "00ab00d1"
	stop := make(chan bool)
	defer close(stop)
	said := false
	performActions(nil, []RobotAction{{Action: ActionSayText, Parameter: "How are you?"}}, robot, stop, func(string) { said = true })
	if said {
		t.Fatal("native failure was recorded as a spoken question")
	}
}

func TestExplicitFollowUpStillRunsWithAutomaticFollowUpEnabled(t *testing.T) {
	t.Setenv("WIREPOD_FOLLOWUP_LISTEN", "1")
	explicit := make(chan string, 1)
	robot := &vector.Vector{Conn: followUpSpeechClient{explicit: explicit}}
	robot.Cfg.SerialNo = "00ab00d2"
	stop := make(chan bool)
	defer close(stop)
	if !performActions(nil, []RobotAction{{Action: ActionNewRequest}}, robot, stop, nil) {
		t.Fatal("explicit request did not end the prior answer")
	}
	select {
	case got := <-explicit:
		if got != "knowledge_question" {
			t.Fatalf("explicit request sent %q", got)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("explicit request did not reach the robot client")
	}
}

func TestPendingFollowUpYieldsNativeYesButKeepsGameAnswer(t *testing.T) {
	t.Setenv("WIREPOD_FOLLOWUP_LISTEN", "1")
	t.Setenv("WIREPOD_VOICE_PIPELINE_URL", "")
	t.Setenv("NEEDLE_URL", "")
	intents := loadTestIntents(t, "en-US")
	ordinary, ordinaryStream := intentReq(pb.RobotMode_VOICE_COMMAND)
	game, gameStream := intentReq(pb.RobotMode_GAME)
	turn, _ := startFollowUpTurn(ordinary.Device, false)
	defer followUpReplies.forget(turn)
	if !followUpReplies.arm(turn, "hello", "Would you like to talk?", time.Now()) {
		t.Fatal("failed to open a follow-up conversation")
	}
	if ProcessTextAll(ordinary, "yes", intents, true) || len(ordinaryStream.sent) != 0 {
		t.Fatal("a pending follow-up was consumed by the stock affirmative")
	}
	if !ProcessTextAll(game, "yes", intents, true) || len(gameStream.sent) != 1 {
		t.Fatal("native game-mode answer was lost")
	}
}
