package alarmrobot

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

type fakeBC struct {
	mu      sync.Mutex
	sent    []*vectorpb.BehaviorControlRequest
	grant   bool
	lost    <-chan struct{}
	recvErr error
	block   chan struct{}
}

func (f *fakeBC) Send(r *vectorpb.BehaviorControlRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, r)
	return nil
}

func (f *fakeBC) Recv() (*vectorpb.BehaviorControlResponse, error) {
	if f.recvErr != nil {
		return nil, f.recvErr
	}
	if f.grant {
		f.grant = false
		return &vectorpb.BehaviorControlResponse{ResponseType: &vectorpb.BehaviorControlResponse_ControlGrantedResponse{
			ControlGrantedResponse: &vectorpb.ControlGrantedResponse{}}}, nil
	}
	if f.lost != nil {
		<-f.lost
		f.lost = nil
		return &vectorpb.BehaviorControlResponse{ResponseType: &vectorpb.BehaviorControlResponse_ControlLostEvent{
			ControlLostEvent: &vectorpb.ControlLostResponse{}}}, nil
	}
	<-f.block // nothing more to say; park until the test ends
	return nil, errors.New("closed")
}

func (f *fakeBC) CloseSend() error { return nil }

func (f *fakeBC) kinds() (reqs, rels int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, m := range f.sent {
		if m.GetControlRequest() != nil {
			reqs++
		}
		if m.GetControlRelease() != nil {
			rels++
		}
	}
	return
}

func opener(f *fakeBC) bcOpener {
	return func(context.Context) (bcStream, error) { return f, nil }
}

func TestAcquireControlGrantedThenReleasedOnce(t *testing.T) {
	f := &fakeBC{grant: true, block: make(chan struct{})}
	defer close(f.block)
	release, err := acquireControl(context.Background(), opener(f), time.Second, nil)
	if err != nil {
		t.Fatal(err)
	}
	if reqs, rels := f.kinds(); reqs != 1 || rels != 0 {
		t.Fatalf("after grant: %d requests %d releases", reqs, rels)
	}
	if p := f.sent[0].GetControlRequest().GetPriority(); p != vectorpb.ControlRequest_OVERRIDE_BEHAVIORS {
		t.Fatalf("priority %v", p)
	}
	release()
	release()
	if _, rels := f.kinds(); rels != 1 {
		t.Fatalf("release must send exactly one ControlRelease, sent %d", rels)
	}
}

func TestAcquireControlTimesOutAndHoldsNothing(t *testing.T) {
	f := &fakeBC{block: make(chan struct{})}
	defer close(f.block)
	start := time.Now()
	release, err := acquireControl(context.Background(), opener(f), 50*time.Millisecond, nil)
	if err == nil || release != nil {
		t.Fatalf("expected a timeout, got release=%v err=%v", release != nil, err)
	}
	if time.Since(start) > time.Second {
		t.Fatal("did not time out promptly")
	}
}

func TestReactionInterruptsRingControl(t *testing.T) {
	lost := make(chan struct{})
	f := &fakeBC{grant: true, lost: lost, block: make(chan struct{})}
	defer close(f.block)
	ctx, cancel := context.WithCancelCause(context.Background())
	defer cancel(nil)
	release, err := acquireControl(ctx, opener(f), time.Second, cancel)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	close(lost)
	select {
	case <-ctx.Done():
		if context.Cause(ctx).Error() != "robot took back behaviour control" {
			t.Fatal(context.Cause(ctx))
		}
	case <-time.After(time.Second):
		t.Fatal("the interrupted ring was not stopped")
	}
}

func TestAcquireControlReportsStreamErrorAndContextCancel(t *testing.T) {
	f := &fakeBC{recvErr: errors.New("grpc: connection refused")}
	if _, err := acquireControl(context.Background(), opener(f), time.Second, nil); err == nil || err.Error() != "grpc: connection refused" {
		t.Fatalf("stream error not surfaced: %v", err)
	}
	g := &fakeBC{block: make(chan struct{})}
	defer close(g.block)
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(20 * time.Millisecond); cancel() }()
	if _, err := acquireControl(ctx, opener(g), 5*time.Second, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel not surfaced: %v", err)
	}
	failing := func(context.Context) (bcStream, error) { return nil, errors.New("dial failed") }
	if _, err := acquireControl(context.Background(), failing, time.Second, nil); err == nil {
		t.Fatal("open failure not surfaced")
	}
}
