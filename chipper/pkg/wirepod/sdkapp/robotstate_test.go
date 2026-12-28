package sdkapp

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"google.golang.org/grpc"
)

type sdkStateSource struct {
	vectorpb.ExternalInterfaceClient
	request *vectorpb.EventRequest
	stream  *stateEventStream
}

func (s *sdkStateSource) EventStream(_ context.Context, req *vectorpb.EventRequest, _ ...grpc.CallOption) (vectorpb.ExternalInterface_EventStreamClient, error) {
	s.request = req
	return s.stream, nil
}

type stateEventStream struct {
	vectorpb.ExternalInterface_EventStreamClient
	events []*vectorpb.EventResponse
}

func (s *stateEventStream) Recv() (*vectorpb.EventResponse, error) {
	if len(s.events) == 0 {
		return nil, io.EOF
	}
	msg := s.events[0]
	s.events = s.events[1:]
	return msg, nil
}

func TestSampleRobotStateReadsOnlyStateEvents(t *testing.T) {
	state := &vectorpb.RobotState{
		Status: uint32(vectorpb.RobotStatus_ROBOT_STATUS_CALM_POWER_MODE | vectorpb.RobotStatus_ROBOT_STATUS_IS_ON_CHARGER),
	}
	source := &sdkStateSource{stream: &stateEventStream{events: []*vectorpb.EventResponse{
		{},
		{Event: &vectorpb.Event{EventType: &vectorpb.Event_RobotState{RobotState: state}}},
	}}}
	got, err := sampleRobotState(context.Background(), source, "test")
	if err != nil || got != state {
		t.Fatalf("state=%v err=%v", got, err)
	}
	if !reflect.DeepEqual(source.request.GetWhiteList().GetList(), []string{"robot_state"}) {
		t.Fatalf("filter=%v", source.request.GetWhiteList())
	}
	body := robotStatePayload("00ab0001", got)
	if body["asleep"] != true || body["on_charger"] != true || body["cliff_detected"] != false {
		t.Fatalf("unexpected state payload: %v", body)
	}
}

func TestRobotStateRejectsWritesBeforeConnecting(t *testing.T) {
	rec := httptest.NewRecorder()
	robotStateHandler(rec, httptest.NewRequest(http.MethodPost, "/api-sdk/robot_state", nil))
	if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != http.MethodGet {
		t.Fatalf("unexpected status %d", rec.Code)
	}
}
