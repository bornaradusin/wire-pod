package processreqs

import (
	"testing"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

type cryoIntentStream struct {
	pb.ChipperGrpc_StreamingIntentServer
	sent []*pb.IntentResponse
}

func (s *cryoIntentStream) Send(resp *pb.IntentResponse) error {
	s.sent = append(s.sent, resp)
	return nil
}

type cryoIntentGraphStream struct {
	pb.ChipperGrpc_StreamingIntentGraphServer
	sent []*pb.IntentGraphResponse
}

func (s *cryoIntentGraphStream) Send(resp *pb.IntentGraphResponse) error {
	s.sent = append(s.sent, resp)
	return nil
}

func TestCryosleepCompletesEachVoiceRequestSilently(t *testing.T) {
	const esn = "00ab0001"
	previous := isCryoMuted
	isCryoMuted = func(device string) bool { return device == esn }
	t.Cleanup(func() { isCryoMuted = previous })

	srv := &Server{}
	intent := &cryoIntentStream{}
	if _, err := srv.ProcessIntent(&vtt.IntentRequest{Device: esn, Stream: intent}); err != nil {
		t.Fatal(err)
	}
	if len(intent.sent) != 1 || !intent.sent[0].GetIsFinal() || intent.sent[0].GetIntentResult().GetAction() != "intent_system_noaudio" {
		t.Fatalf("unexpected intent replies: %v", intent.sent)
	}

	graph := &cryoIntentGraphStream{}
	if _, err := srv.ProcessIntentGraph(&vtt.IntentGraphRequest{Device: esn, Stream: graph}); err != nil {
		t.Fatal(err)
	}
	if len(graph.sent) != 1 || !graph.sent[0].GetIsFinal() || graph.sent[0].GetIntentResult().GetAction() != "intent_system_noaudio" {
		t.Fatalf("unexpected intent graph replies: %v", graph.sent)
	}

	kg := &mockKGStream{}
	if _, err := srv.ProcessKnowledgeGraph(&vtt.KnowledgeGraphRequest{Device: esn, Session: "cryo", Stream: kg}); err != nil {
		t.Fatal(err)
	}
	if len(kg.sent) != 1 || kg.sent[0].GetCommandType() != NoResult || kg.sent[0].GetSpokenText() != "" {
		t.Fatalf("unexpected knowledge graph replies: %v", kg.sent)
	}
}
