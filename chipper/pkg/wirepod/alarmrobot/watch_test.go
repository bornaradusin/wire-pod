package alarmrobot

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
)

type fakeEvents struct{ evs []*vectorpb.Event }

func (f *fakeEvents) Recv() (*vectorpb.EventResponse, error) {
	if len(f.evs) == 0 {
		return nil, io.EOF
	}
	ev := f.evs[0]
	f.evs = f.evs[1:]
	return &vectorpb.EventResponse{Event: ev}, nil
}

func touch(raw uint32, touched bool) *vectorpb.Event {
	return &vectorpb.Event{EventType: &vectorpb.Event_RobotState{RobotState: &vectorpb.RobotState{
		TouchData: &vectorpb.TouchData{RawTouchValue: raw, IsBeingTouched: touched}}}}
}

func TestTouchAndWakeWordEndTheRing(t *testing.T) {
	wake := &vectorpb.Event{EventType: &vectorpb.Event_WakeWord{WakeWord: &vectorpb.WakeWord{}}}
	long := []*vectorpb.Event{touch(600, false)}
	for range touchSamples {
		long = append(long, touch(700, false))
	}
	for name, c := range map[string]struct {
		evs  []*vectorpb.Event
		want error
	}{
		"touched":     {long, alarms.ErrTouched},
		"one blip":    {[]*vectorpb.Event{touch(600, false), touch(900, false), touch(600, false)}, nil},
		"wake word":   {[]*vectorpb.Event{touch(600, false), wake}, alarms.ErrWoken},
		"stream gone": {nil, nil},
	} {
		var got error
		watchHim(context.Background(), &fakeEvents{c.evs}, func(err error) { got = err })
		if !errors.Is(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}
