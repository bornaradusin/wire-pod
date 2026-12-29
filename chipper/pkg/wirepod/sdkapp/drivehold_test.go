package sdkapp

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
)

// driveBot sends his state 100 times a second until it is frozen.
type driveBot struct {
	SDKMotionClient
	mu     sync.Mutex
	status uint32
	frozen bool
	drives int
	stops  int
}

func (b *driveBot) set(f func()) { b.mu.Lock(); f(); b.mu.Unlock() }
func (b *driveBot) counts() (drives, stops int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.drives, b.stops
}
func (b *driveBot) DriveWheels(context.Context, *vectorpb.DriveWheelsRequest) error {
	b.set(func() { b.drives++ })
	return nil
}
func (b *driveBot) StopAllMotors(context.Context) error { b.set(func() { b.stops++ }); return nil }
func (b *driveBot) OpenRobotStateStream(ctx context.Context) (func() (*vectorpb.RobotState, error), error) {
	return func() (*vectorpb.RobotState, error) {
		for {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
			b.mu.Lock()
			status, frozen := b.status, b.frozen
			b.mu.Unlock()
			if !frozen {
				return &vectorpb.RobotState{Status: status}, nil
			}
		}
	}, nil
}

func stopsWithin(t *testing.T, b *driveBot, limit time.Duration) {
	t.Helper()
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		if _, stops := b.counts(); stops > 0 {
			return
		}
	}
	t.Fatal("he was not stopped")
}

func TestHeldDriveKeepsGoingAndStopsWhenThePageGoesAway(t *testing.T) {
	t.Parallel()
	b, d := &driveBot{}, &driveHold{}
	for range 4 {
		if err := d.drive(context.Background(), b, "d1", 140, 140); err != nil {
			t.Fatal(err)
		}
		time.Sleep(400 * time.Millisecond)
	}
	if drives, stops := b.counts(); drives != 4 || stops != 0 {
		t.Fatalf("held: %d drives, %d stops", drives, stops)
	}
	stopsWithin(t, b, 1500*time.Millisecond)
}

func TestDriveStopsAtAnEdgeAndOnlyBacksOff(t *testing.T) {
	t.Parallel()
	b, d := &driveBot{}, &driveHold{}
	if err := d.drive(context.Background(), b, "d2", 140, 140); err != nil {
		t.Fatal(err)
	}
	b.set(func() { b.status = sdkStatusCliffDetected })
	stopsWithin(t, b, 300*time.Millisecond)
	if err := d.drive(context.Background(), b, "d2", 140, 140); err == nil || !strings.Contains(err.Error(), "edge") {
		t.Fatalf("forward at an edge: %v", err)
	}
	if err := d.drive(context.Background(), b, "d2", -150, -150); err != nil {
		t.Fatalf("backing off: %v", err)
	}
	d.drive(context.Background(), b, "d2", 0, 0)
}

func TestDriveStopsWhenHisSensorsGoQuiet(t *testing.T) {
	t.Parallel()
	b, d := &driveBot{}, &driveHold{}
	if err := d.drive(context.Background(), b, "d3", 140, 140); err != nil {
		t.Fatal(err)
	}
	b.set(func() { b.frozen = true })
	stopsWithin(t, b, 1100*time.Millisecond)
	b.set(func() { b.frozen, b.status = false, sdkStatusPickedUp })
	if err := d.drive(context.Background(), b, "d3", 140, 140); err == nil {
		t.Fatal("drove while picked up")
	}
}

func TestDriveAndTimedMovesShareTheWheels(t *testing.T) {
	t.Parallel()
	b, d := &driveBot{}, &driveHold{}
	if err := d.drive(context.Background(), b, "d4", 140, 140); err != nil {
		t.Fatal(err)
	}
	other, err := botconn.BeginWheelCommand(context.Background(), "D4", false, b.StopAllMotors)
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // the page's drive has run out by now
	if _, stops := b.counts(); stops != 1 {
		t.Fatalf("the old drive stopped the new move: %d stops", stops)
	}
	if err := d.drive(context.Background(), b, "d4", 140, 140); err != nil || other.Context().Err() == nil {
		t.Fatalf("the person driving must get the wheels back: %v", err)
	}
	d.drive(context.Background(), b, "d4", 0, 0)
}

func TestDrivingHimAwayLiftsTheEdgeLock(t *testing.T) {
	t.Parallel()
	b, d := &driveBot{}, &driveHold{}
	hazard, _ := botconn.BeginWheelCommand(context.Background(), "d5", true, b.StopAllMotors)
	hazard.StopForHazard("cliff_detected")
	if botconn.WheelForwardLock("d5") == "" {
		t.Fatal("no lock after an edge")
	}
	if err := d.drive(context.Background(), b, "d5", 140, 140); err != nil {
		t.Fatal(err)
	}
	d.drive(context.Background(), b, "d5", 0, 0)
	if why := botconn.WheelForwardLock("d5"); why != "" {
		t.Fatalf("still locked after someone drove him away: %s", why)
	}
}
