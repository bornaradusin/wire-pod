package alarmrobot

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

type bcStream interface {
	Send(*vectorpb.BehaviorControlRequest) error
	Recv() (*vectorpb.BehaviorControlResponse, error)
	CloseSend() error
}

const (
	// controlMaxHold bounds how long a control stream can live if release is somehow never called. An alarm
	// rings for an hour at most, and he is held all that time.
	controlMaxHold = 65 * time.Minute
	// releaseFlush is how long release waits for the robot to end the stream after ControlRelease.
	releaseFlush = 500 * time.Millisecond
)

type bcOpener func(context.Context) (bcStream, error)

// acquireControl asks for full behaviour control, like the reminders do, so an alarm also rings when he is
// asleep, in Quiet mode or low on battery. The wheels never move during a ring. The stream is
// deliberately NOT tied to ctx: when a ring is dismissed ctx is cancelled, and a stream cancelled with
// it would reach the robot as a reset instead of an orderly ControlRelease. The returned release sends
// ControlRelease, closes the send side, waits briefly for the robot to end the stream, then cancels
// it. It is safe to call more than once. On any failure nothing is held.
func acquireControl(ctx context.Context, open bcOpener, timeout time.Duration, interrupted func(error)) (func(), error) {
	sctx, cancel := context.WithTimeout(context.Background(), controlMaxHold)
	stream, err := open(sctx)
	if err != nil {
		cancel()
		return nil, err
	}
	req := &vectorpb.BehaviorControlRequest{RequestType: &vectorpb.BehaviorControlRequest_ControlRequest{
		ControlRequest: &vectorpb.ControlRequest{Priority: vectorpb.ControlRequest_OVERRIDE_BEHAVIORS}}}
	if err = stream.Send(req); err != nil {
		cancel()
		return nil, err
	}
	granted := make(chan error, 1)
	ended := make(chan struct{})
	go pumpControl(stream, granted, ended, interrupted)
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case err = <-granted:
	case <-timer.C:
		err = errors.New("timed out waiting for control to be granted")
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	var once sync.Once
	return func() {
		once.Do(func() {
			_ = stream.Send(&vectorpb.BehaviorControlRequest{RequestType: &vectorpb.BehaviorControlRequest_ControlRelease{
				ControlRelease: &vectorpb.ControlRelease{}}})
			_ = stream.CloseSend()
			select {
			case <-ended:
			case <-time.After(releaseFlush):
			}
			cancel()
		})
	}, nil
}

// control is behaviour control that can stay held from one ring to the next.
type control struct {
	release func()
	mu      sync.Mutex
	lost    bool
	onLost  func(error)
}

func holdHim(ctx context.Context, open bcOpener, timeout time.Duration) (*control, error) {
	c := &control{}
	release, err := acquireControl(ctx, open, timeout, func(err error) {
		c.mu.Lock()
		defer c.mu.Unlock()
		c.lost = true
		if c.onLost != nil {
			c.onLost(err)
		}
	})
	c.release = release
	return c, err
}

// use says who hears about it when the robot takes control back; false when it already has.
func (c *control) use(onLost func(error)) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.onLost = onLost
	return !c.lost
}

// keep holds him until the next ring, so he does not fall asleep between two of them.
func (p *Provider) keep(esn string, c *control) {
	c.use(nil)
	p.mu.Lock()
	old := p.held[esn]
	if p.held == nil {
		p.held = map[string]*control{}
	}
	p.held[esn] = c
	p.mu.Unlock()
	if old != nil {
		old.release()
	}
}

func (p *Provider) takeHeld(esn string) *control {
	p.mu.Lock()
	defer p.mu.Unlock()
	c := p.held[esn]
	delete(p.held, esn)
	return c
}

// letGo ends the hold between two rings and reports whether there was one.
func (p *Provider) letGo(esn string) bool {
	c := p.takeHeld(esn)
	if c != nil {
		c.release()
	}
	return c != nil
}

// pumpControl reads grant messages until the stream ends. P10 RELAXATIONS: this pump has no iteration
// bound; it ends when Recv returns an error, which the robot's end of stream or the stream's own
// context (controlMaxHold) guarantees.
func pumpControl(stream bcStream, granted chan<- error, ended chan<- struct{}, interrupted func(error)) {
	defer close(ended)
	hasGrant := false
	for {
		resp, err := stream.Recv()
		if err != nil {
			if hasGrant && interrupted != nil {
				interrupted(err)
				return
			}
			select {
			case granted <- err:
			default:
			}
			return
		}
		if resp.GetControlGrantedResponse() != nil && !hasGrant {
			hasGrant = true
			select {
			case granted <- nil:
			default:
			}
		}
		if hasGrant && resp.GetControlLostEvent() != nil && interrupted != nil {
			interrupted(errors.New("robot took back behaviour control"))
		}
	}
}
