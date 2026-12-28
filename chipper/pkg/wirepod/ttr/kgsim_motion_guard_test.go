package wirepod_ttr

// Tests for the LLM motion cliff guard.

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

// hazardBackend streams scripted robot states while a move runs. A drive
// lasts until its context ends or driveFor passes.
type hazardBackend struct {
	key       string
	clear     *vectorpb.RobotState
	script    []*vectorpb.RobotState // states sent during the move, every 10 ms
	streamErr error                  // returned by the stream after the script
	openErr   error
	driveFor  time.Duration
	mu        sync.Mutex
	drives    []float32
	turns     []float32
	stops     int
	cut       int // drives ended by cancellation
}

func newHazardBackend(t *testing.T, key string) *hazardBackend {
	return &hazardBackend{key: t.Name() + "/" + key, driveFor: 150 * time.Millisecond,
		clear: &vectorpb.RobotState{ProxData: &vectorpb.ProxData{DistanceMm: 900}}}
}

func (b *hazardBackend) SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error) {
	return b.clear, nil
}

func (b *hazardBackend) WatchRobotState(ctx context.Context) (RobotStateRecv, error) {
	if b.openErr != nil {
		return nil, b.openErr
	}
	i := 0
	return func() (*vectorpb.RobotState, error) {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
		if i < len(b.script) {
			i++
			return b.script[i-1], nil
		}
		if b.streamErr != nil {
			return nil, b.streamErr
		}
		return b.clear, nil
	}, nil
}

func (b *hazardBackend) RobotKey() string { return b.key }

func (b *hazardBackend) run(ctx context.Context) {
	select {
	case <-ctx.Done():
		b.mu.Lock()
		b.cut++
		b.mu.Unlock()
	case <-time.After(b.driveFor):
	}
}

func (b *hazardBackend) DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error {
	b.mu.Lock()
	b.drives = append(b.drives, req.DistMm)
	b.mu.Unlock()
	b.run(ctx)
	return ctx.Err()
}

func (b *hazardBackend) TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error {
	b.mu.Lock()
	b.turns = append(b.turns, req.AngleRad)
	b.mu.Unlock()
	b.run(ctx)
	return ctx.Err()
}

func (b *hazardBackend) SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error {
	return nil
}

func (b *hazardBackend) SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error {
	return nil
}

func (b *hazardBackend) StopAllMotors(ctx context.Context) error {
	b.mu.Lock()
	b.stops++
	b.mu.Unlock()
	return nil
}

func (b *hazardBackend) counts() (drives, turns, stops, cut int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.drives), len(b.turns), b.stops, b.cut
}

func status(bits uint32) *vectorpb.RobotState { return &vectorpb.RobotState{Status: bits} }

func act(a int, p string) RobotAction { return RobotAction{Action: a, Parameter: p} }

func TestCliffMidMoveStopsMotorsAndCutsTheDrive(t *testing.T) {
	b := newHazardBackend(t, "t-mid")
	b.driveFor = 2 * time.Second
	b.script = []*vectorpb.RobotState{status(0), status(0), status(robotStatusCliffDetected)}
	start := time.Now()
	err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "300"), b)
	if err == nil || !strings.Contains(err.Error(), "cliff_detected") {
		t.Fatalf("moveForward over a cliff returned %v, want a cliff_detected stop", err)
	}
	if took := time.Since(start); took > time.Second {
		t.Fatalf("drive ran %v after the cliff; it should be cut short", took)
	}
	if _, _, stops, cut := b.counts(); stops != 1 || cut != 1 {
		t.Fatalf("stops=%d cut=%d, want the motors stopped once and the drive cancelled", stops, cut)
	}
}

func TestFallAndPickupAlsoStop(t *testing.T) {
	for _, bits := range []uint32{robotStatusFalling, robotStatusPickedUp} {
		b := newHazardBackend(t, "t-fall")
		b.driveFor = 2 * time.Second
		b.script = []*vectorpb.RobotState{status(bits)}
		if err := ExecuteLLMMotionWithBackend(act(ActionMoveBackward, "100"), b); err == nil {
			t.Fatalf("status %d during a move was not reported", bits)
		}
		if _, _, stops, _ := b.counts(); stops != 1 {
			t.Fatalf("status %d: %d stops, want 1", bits, stops)
		}
	}
}

func TestForwardRefusedAfterCliffUntilTurnOrBackUp(t *testing.T) {
	b := newHazardBackend(t, "t-lock")
	b.script = []*vectorpb.RobotState{status(robotStatusCliffDetected)}
	_ = ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b)
	b.script = nil
	err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b)
	if err == nil || !strings.Contains(err.Error(), "cliff_lockout") {
		t.Fatalf("second moveForward after a cliff returned %v, want cliff_lockout", err)
	}
	if drives, _, _, _ := b.counts(); drives != 1 {
		t.Fatalf("%d drives, want only the first", drives)
	}
	if err := ExecuteLLMMotionWithBackend(act(ActionTurnDegrees, "30"), b); err != nil {
		t.Fatalf("small turn failed: %v", err)
	}
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b); err == nil {
		t.Fatal("a 30 degree turn lifted the lockout")
	}
	if err := ExecuteLLMMotionWithBackend(act(ActionTurnLeft, "90"), b); err != nil {
		t.Fatalf("90 degree turn failed: %v", err)
	}
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b); err != nil {
		t.Fatalf("forward after a 90 degree turn: %v", err)
	}
}

func TestBackingUpLiftsLockout(t *testing.T) {
	b := newHazardBackend(t, "t-back")
	b.script = []*vectorpb.RobotState{status(robotStatusCliffDetected)}
	_ = ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b)
	b.script = nil
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveBackward, "50"), b); err != nil {
		t.Fatalf("backing up failed: %v", err)
	}
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b); err != nil {
		t.Fatalf("forward after backing up: %v", err)
	}
}

func TestLockoutIsPerRobot(t *testing.T) {
	a := newHazardBackend(t, "t-robot-a")
	a.script = []*vectorpb.RobotState{status(robotStatusCliffDetected)}
	_ = ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), a)
	other := newHazardBackend(t, "t-robot-b")
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), other); err != nil {
		t.Fatalf("robot b locked out by robot a's cliff: %v", err)
	}
}

func TestNoWatchNoWheelMotion(t *testing.T) {
	b := newHazardBackend(t, "t-nowatch")
	b.openErr = errors.New("event stream refused")
	for _, a := range []RobotAction{act(ActionMoveForward, "100"), act(ActionMoveBackward, "50"), act(ActionTurnLeft, "90")} {
		if err := ExecuteLLMMotionWithBackend(a, b); err == nil {
			t.Fatalf("action %d ran without a robot_state watch", a.Action)
		}
	}
	if drives, turns, _, _ := b.counts(); drives+turns != 0 {
		t.Fatalf("%d drives and %d turns ran unwatched", drives, turns)
	}
}

func TestLostWatchStopsTheMove(t *testing.T) {
	b := newHazardBackend(t, "t-lost")
	b.driveFor = 2 * time.Second
	b.script = []*vectorpb.RobotState{status(0)}
	b.streamErr = errors.New("stream reset")
	err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "300"), b)
	if err == nil || !strings.Contains(err.Error(), "robot_state_lost") {
		t.Fatalf("losing the watch mid-move returned %v, want robot_state_lost", err)
	}
	if _, _, stops, cut := b.counts(); stops != 1 || cut != 1 {
		t.Fatalf("stops=%d cut=%d after losing the watch", stops, cut)
	}
}

func TestBackingOffACliffIsAllowedAndWatched(t *testing.T) {
	cliff := status(robotStatusCliffDetected)
	b := newHazardBackend(t, "t-escape")
	b.clear = &vectorpb.RobotState{Status: robotStatusCliffDetected}
	b.script = []*vectorpb.RobotState{cliff, cliff}
	for i := 0; i < 40; i++ { // clear for longer than the 150 ms drive
		b.script = append(b.script, status(0))
	}
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveBackward, "60"), b); err != nil {
		t.Fatalf("backing off a cliff was refused: %v", err)
	}
	if _, _, stops, _ := b.counts(); stops != 0 {
		t.Fatalf("the starting cliff stopped the back-up (%d stops)", stops)
	}
	for _, a := range []RobotAction{act(ActionMoveForward, "100"), act(ActionTurnLeft, "90")} {
		if err := ExecuteLLMMotionWithBackend(a, b); err == nil {
			t.Fatalf("action %d allowed while the robot reports a cliff", a.Action)
		}
	}
}

func TestNewCliffWhileBackingOffStops(t *testing.T) {
	cliff := status(robotStatusCliffDetected)
	b := newHazardBackend(t, "t-escape2")
	b.driveFor = 2 * time.Second
	b.clear = &vectorpb.RobotState{Status: robotStatusCliffDetected}
	b.script = []*vectorpb.RobotState{cliff, status(0), cliff}
	err := ExecuteLLMMotionWithBackend(act(ActionMoveBackward, "100"), b)
	if err == nil || !strings.Contains(err.Error(), "cliff_detected") {
		t.Fatalf("a second cliff while backing off returned %v", err)
	}
	if _, _, stops, cut := b.counts(); stops != 1 || cut != 1 {
		t.Fatalf("stops=%d cut=%d", stops, cut)
	}
}

func TestQuietMoveIsNotStopped(t *testing.T) {
	b := newHazardBackend(t, "t-quiet")
	if err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "200"), b); err != nil {
		t.Fatalf("hazard-free move failed: %v", err)
	}
	if drives, _, stops, cut := b.counts(); drives != 1 || stops != 0 || cut != 0 {
		t.Fatalf("drives=%d stops=%d cut=%d, want one untouched drive", drives, stops, cut)
	}
}

type stalledLLMStateStream struct{ *hazardBackend }

func (s stalledLLMStateStream) WatchRobotState(ctx context.Context) (RobotStateRecv, error) {
	return func() (*vectorpb.RobotState, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil
}

func TestStalledTelemetryCancelsAIWheelMotion(t *testing.T) {
	backend := newHazardBackend(t, "stalled")
	backend.driveFor = 3 * time.Second
	err := ExecuteLLMMotionWithBackend(act(ActionMoveForward, "100"), stalledLLMStateStream{backend})
	if err == nil || !strings.Contains(err.Error(), "robot_state_lost") {
		t.Fatalf("stalled telemetry returned %v", err)
	}
	if _, _, stops, cut := backend.counts(); stops != 1 || cut != 1 {
		t.Fatalf("stops=%d cancelled moves=%d", stops, cut)
	}
}
