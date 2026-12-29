package alarmrobot

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/wirepod/alarms"
)

type eventStream interface {
	Recv() (*vectorpb.EventResponse, error)
}

const (
	// Measured: untouched it stays within 20 of its lowest value, also while he beeps; a light tap adds 45 or
	// more, a hand on his back 200. The robot itself only counts a touch from about 65, so it misses taps.
	touchRise    = 35
	touchSamples = 2 // about 0.12 s, so a single odd reading doesn't stop an alarm
	// how long the untouched value is kept, so a hand already on his back at the next beeps counts as a touch
	restKept = time.Minute
)

// touchRest remembers each robot's untouched sensor value between the beeps of one alarm.
type touchRest struct {
	mu  sync.Mutex
	val map[string]uint32
	at  map[string]time.Time
}

func (r *touchRest) get(esn string) uint32 {
	r.mu.Lock()
	defer r.mu.Unlock()
	if time.Since(r.at[esn]) > restKept {
		return 0
	}
	return r.val[esn]
}

func (r *touchRest) set(esn string, v uint32) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.val == nil {
		r.val, r.at = map[string]uint32{}, map[string]time.Time{}
	}
	r.val[esn], r.at[esn] = v, time.Now()
}

func openEvents(ctx context.Context, robot *vector.Vector) (eventStream, error) {
	return robot.Conn.EventStream(ctx, &vectorpb.EventRequest{ListType: &vectorpb.EventRequest_WhiteList{
		WhiteList: &vectorpb.FilterList{List: []string{"robot_state", "wake_word"}}}})
}

// Watch waits, between two rings, until his back is touched or he hears his wake word.
func (p *Provider) Watch(ctx context.Context, esn string) error {
	robot, err := botconn.Get(esn)
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	events, err := openEvents(ctx, robot)
	if err != nil {
		return nil
	}
	err = p.watchHim(ctx, esn, events)
	if errors.Is(err, alarms.ErrWoken) {
		p.letGo(esn) // he is listening already; free of the hold he shows it and carries out the command
	}
	return err
}

// watchHim returns ErrTouched or ErrWoken when his back is touched or he hears his wake word, and nil when
// the event stream ends: the page and the next cycle still work then.
func (p *Provider) watchHim(ctx context.Context, esn string, events eventStream) error {
	base := p.rest.get(esn)
	above := 0
	defer func() {
		if base > 0 {
			p.rest.set(esn, base)
		}
	}()
	for ctx.Err() == nil {
		resp, err := events.Recv()
		if err != nil {
			return nil
		}
		ev := resp.GetEvent()
		if ev.GetWakeWord() != nil {
			return alarms.ErrWoken
		}
		touch := ev.GetRobotState().GetTouchData()
		raw := touch.GetRawTouchValue()
		if raw == 0 { // no reading
			continue
		}
		if base == 0 || raw < base {
			base = raw
		}
		if touch.GetIsBeingTouched() || raw > base+touchRise {
			above++
		} else {
			above = 0
		}
		if above >= touchSamples {
			return alarms.ErrTouched
		}
	}
	return nil
}
