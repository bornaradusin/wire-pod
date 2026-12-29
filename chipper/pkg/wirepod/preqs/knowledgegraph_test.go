package processreqs

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
)

// from kercre123/wire-pod #566
type mockKGStream struct {
	pb.ChipperGrpc_StreamingKnowledgeGraphServer
	sent []*pb.KnowledgeGraphResponse
}

func (m *mockKGStream) Send(r *pb.KnowledgeGraphResponse) error {
	m.sent = append(m.sent, r)
	return nil
}

func TestStreamingKGClosesStreamOnSTTErrorOrEmptyTranscript(t *testing.T) {
	origSTT := sttHandler
	origStream := streamKGFunc
	t.Cleanup(func() {
		sttHandler = origSTT
		streamKGFunc = origStream
	})
	simCalled := 0
	var gotText string
	streamKGFunc = func(_ interface{}, _ string, txt string, _ bool) (string, error) {
		simCalled++
		gotText = txt
		return "", nil
	}
	for _, c := range []struct {
		name string
		stt  func(sr.SpeechRequest) (string, error)
	}{
		{"stt error", func(sr.SpeechRequest) (string, error) { return "", errors.New("audio truncated") }},
		{"empty transcript", func(sr.SpeechRequest) (string, error) { return "   ", nil }},
	} {
		sttHandler = c.stt
		s := &mockKGStream{}
		streamingKG(&vtt.KnowledgeGraphRequest{Device: "00000001", Session: "s", Stream: s}, sr.SpeechRequest{Device: "00000001"})
		if len(s.sent) != 1 || s.sent[0].CommandType != NoResult || s.sent[0].SpokenText != "" || simCalled != 0 {
			t.Fatalf("%s: expected one silent answer, sent=%+v sim=%d", c.name, s.sent, simCalled)
		}
	}
	sttHandler = func(sr.SpeechRequest) (string, error) { return "tell me more", nil }
	s := &mockKGStream{}
	streamingKG(&vtt.KnowledgeGraphRequest{Device: "00000001", Session: "s", Stream: s}, sr.SpeechRequest{Device: "00000001"})
	if len(s.sent) != 1 || simCalled != 1 || gotText != "tell me more" {
		t.Fatalf("normal request: sent=%+v sim=%d text=%q", s.sent, simCalled, gotText)
	}
}

func TestKnowledgeGraphRoutesReminderWithoutCallingAI(t *testing.T) {
	calendar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request map[string]string
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || request["utterance"] != "remind me to get milk in ten minutes" {
			t.Errorf("unexpected calendar request %v: %v", request, err)
		}
		_, _ = w.Write([]byte(`{"task":{"title":"get milk","due_at":"2026-12-29T12:00:00Z"},"notification_scheduled":true}`))
	}))
	defer calendar.Close()
	old := vars.Config().Tests
	t.Cleanup(func() { vars.UpdateConfig(func(c *vars.APIConfig) { c.Tests = old }) })
	vars.UpdateConfig(func(c *vars.APIConfig) {
		k := &c.Tests.Tasks
		k.Enable, k.URL, k.Token, k.Targets, k.Reminders = true, calendar.URL, "test-token", map[string]string{"00000001": "robot-a"}, true
	})
	previousSTT, previousFallback := sttHandler, streamKGFunc
	t.Cleanup(func() { sttHandler, streamKGFunc = previousSTT, previousFallback })
	sttHandler = func(sr.SpeechRequest) (string, error) { return "remind in ten minutes to get milk", nil }
	streamKGFunc = func(interface{}, string, string, bool) (string, error) {
		t.Fatal("local calendar command reached the AI fallback")
		return "", nil
	}
	stream := &mockKGStream{}
	streamingKGWithFallback(&vtt.KnowledgeGraphRequest{Device: "00000001", Session: "s", Stream: stream}, sr.SpeechRequest{}, false)
	if len(stream.sent) != 1 || !strings.Contains(stream.sent[0].SpokenText, "saved with a reminder") {
		t.Fatalf("expected one calendar reply, got %+v", stream.sent)
	}
}
