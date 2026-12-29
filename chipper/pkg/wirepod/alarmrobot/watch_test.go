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
	const esn = "00ab0001"
	wake := &vectorpb.Event{EventType: &vectorpb.Event_WakeWord{WakeWord: &vectorpb.WakeWord{}}}
	readings := func(raws ...uint32) (evs []*vectorpb.Event) {
		for _, raw := range raws {
			evs = append(evs, touch(raw, false))
		}
		return
	}
	for name, c := range map[string]struct {
		rest uint32 // known from the beeps before
		evs  []*vectorpb.Event
		want error
	}{
		// values recorded on a robot
		"beeping, not touched": {0, readings(4677, 4659, 4679, 4678, 4662, 4680, 4679, 4668), nil},
		"light tap":            {0, readings(4668, 4671, 4712, 4726, 4690), alarms.ErrTouched},
		"hand on his back":     {0, readings(4668, 4782, 4896), alarms.ErrTouched},
		"hand already there":   {4662, readings(4883, 4890), alarms.ErrTouched},
		"one blip":             {0, readings(4668, 4900, 4668), nil},
		"no reading first":     {0, readings(0, 4668, 4670, 4669), nil},
		"wake word":            {0, append(readings(4668), wake), alarms.ErrWoken},
		"stream gone":          {0, nil, nil},
	} {
		var p Provider
		if c.rest > 0 {
			p.rest.set(esn, c.rest)
		}
		if got := p.watchHim(context.Background(), esn, &fakeEvents{c.evs}); !errors.Is(got, c.want) {
			t.Errorf("%s: got %v, want %v", name, got, c.want)
		}
	}
}
