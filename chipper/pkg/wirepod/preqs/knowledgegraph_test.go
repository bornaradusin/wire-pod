package processreqs

import (
	"errors"
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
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
