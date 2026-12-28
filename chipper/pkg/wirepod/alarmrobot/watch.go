package alarmrobot

import (
	"context"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
)

type eventStream interface {
	Recv() (*vectorpb.EventResponse, error)
}

const (
	touchRise    = 50 // the sensor's raw value rises by much more than this when his back is touched
	touchSamples = 5  // about 0.15 s, so a single odd reading doesn't stop an alarm
)

// watchHim ends the ring when his back is touched or he hears his wake word. A lost event stream does not
// end it: the page and the next cycle still work.
func watchHim(ctx context.Context, events eventStream, end func(error)) {
	var base uint32
	have, above := false, 0
	for ctx.Err() == nil {
		resp, err := events.Recv()
		if err != nil {
			return
		}
		ev := resp.GetEvent()
		if ev.GetWakeWord() != nil {
			end(alarms.ErrWoken)
			return
		}
		state := ev.GetRobotState()
		if state == nil || state.GetTouchData() == nil {
			continue
		}
		raw := state.GetTouchData().GetRawTouchValue()
		if !have || raw < base {
			base, have = raw, true
		}
		if state.GetTouchData().GetIsBeingTouched() || raw > base+touchRise {
			above++
		} else {
			above = 0
		}
		if above >= touchSamples {
			end(alarms.ErrTouched)
			return
		}
	}
}
