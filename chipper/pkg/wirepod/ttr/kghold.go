package wirepod_ttr

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
)

// While he gives an AI answer, a safety reaction (an edge, being tipped over) can take control away for a moment.
// kgHold knows whether wire-pod has control right now, so a sentence that was cut off is said again afterwards.
// A nil *kgHold (no AI answer running) means: just do it once.
type kgHold struct {
	mu    sync.Mutex
	back  chan struct{} // closed while we have control, and at the end
	gone  chan struct{} // closed when control is lost, and at the end
	ended bool
	done  chan struct{}
}

const (
	kgHoldWait  = 15 * time.Second // the longest he waits for a reaction to finish
	kgHoldTries = 3                // how often one sentence is started
)

var errNoControl = errors.New("no behavior control")

var kgHolds sync.Map // robot serial -> *kgHold

func newKGHold() *kgHold {
	gone := make(chan struct{})
	close(gone)
	return &kgHold{back: make(chan struct{}), gone: gone, done: make(chan struct{})}
}

func kgHoldFor(robot *vector.Vector) *kgHold {
	if h, ok := kgHolds.Load(robot.Cfg.SerialNo); ok {
		return h.(*kgHold)
	}
	return nil
}

func isClosed(c chan struct{}) bool {
	select {
	case <-c:
		return true
	default:
		return false
	}
}

func (h *kgHold) granted() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ended && !isClosed(h.back) {
		h.gone = make(chan struct{})
		close(h.back)
	}
}

func (h *kgHold) lost() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.ended && isClosed(h.back) {
		h.back = make(chan struct{})
		close(h.gone)
	}
}

func (h *kgHold) ownsControl() bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return !h.ended && !isClosed(h.gone)
}

// end: the answer is over or was stopped, so nothing waits or is repeated any more
func (h *kgHold) end() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.ended {
		return
	}
	h.ended = true
	close(h.done)
	if !isClosed(h.back) {
		close(h.back)
	}
	if !isClosed(h.gone) {
		close(h.gone)
	}
}

// wait returns once we have control, with the channel that closes when it goes. false: over, or it took too long.
func (h *kgHold) wait(limit time.Duration) (chan struct{}, bool) {
	h.mu.Lock()
	back := h.back
	h.mu.Unlock()
	select {
	case <-back:
	case <-time.After(limit):
		return nil, false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gone, !h.ended
}

// do runs f while we have control, and again (up to tries times in total) if control was lost during it. The
// context f gets is cancelled at that moment, so f never waits for a robot that has stopped listening.
func (h *kgHold) do(tries int, f func(ctx context.Context) error) error {
	if h == nil {
		return f(context.Background())
	}
	err := errNoControl
	for i := 0; i < tries; i++ {
		gone, ok := h.wait(kgHoldWait)
		if !ok {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			<-gone
			cancel()
		}()
		if err = f(ctx); err != nil {
			// refused by the robot: the message that control is lost may still be on its way
			select {
			case <-gone:
			case <-time.After(300 * time.Millisecond):
			}
		}
		if !isClosed(gone) {
			return err
		}
	}
	return err
}
