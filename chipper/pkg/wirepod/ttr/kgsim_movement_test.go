package wirepod_ttr

import (
	"context"
	"math"
	"testing"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
)

type fakeMotionBackend struct {
	state     *vectorpb.RobotState
	stateErr  error
	drives    []float32
	turns     []float32
	heads     []float32
	lifts     []float32
	stopCalls int
}

func (f *fakeMotionBackend) SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error) {
	if f.stateErr != nil {
		return nil, f.stateErr
	}
	return f.state, nil
}

func (f *fakeMotionBackend) DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error {
	f.drives = append(f.drives, req.DistMm)
	return nil
}

func (f *fakeMotionBackend) TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error {
	f.turns = append(f.turns, req.AngleRad)
	return nil
}

func (f *fakeMotionBackend) SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error {
	f.heads = append(f.heads, req.AngleRad)
	return nil
}

func (f *fakeMotionBackend) SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error {
	f.lifts = append(f.lifts, req.HeightMm)
	return nil
}

func (f *fakeMotionBackend) StopAllMotors(ctx context.Context) error {
	f.stopCalls++
	return nil
}

// WatchRobotState reports nothing and ends with the watch: a quiet robot.
func (f *fakeMotionBackend) WatchRobotState(ctx context.Context) (RobotStateRecv, error) {
	return func() (*vectorpb.RobotState, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil
}

func (f *fakeMotionBackend) RobotKey() string { return "fake-quiet" }

func TestGetActionsFromStringMissingDelimiterNoPanic(t *testing.T) {
	acts := GetActionsFromString("Stopping now {{stopMotion}}")
	if len(acts) != 2 {
		t.Fatalf("expected 2 actions, got %d (%+v)", len(acts), acts)
	}
	if acts[0].Action != ActionSayText || acts[1].Action != ActionStopMotion || acts[1].Parameter != "" {
		t.Fatalf("unexpected parsed actions: %+v", acts)
	}
}

func TestActionEnumDistinctnessAndPrompts(t *testing.T) {
	if ActionPlaySound == ActionNewRequest {
		t.Fatalf("ActionPlaySound collides with ActionNewRequest (%d)", ActionPlaySound)
	}
	seen := map[int]string{}
	for _, cmd := range ValidLLMCommands {
		if prev, exists := seen[cmd.Action]; exists {
			t.Fatalf("duplicate Action code %d between %q and %q", cmd.Action, prev, cmd.Command)
		}
		seen[cmd.Action] = cmd.Command
	}
	for _, reqCmd := range []string{"moveForward", "moveBackward", "turnLeft", "turnRight", "turnDegrees", "setHead", "setLift", "stopMotion"} {
		found := false
		for _, cmd := range ValidLLMCommands {
			if cmd.Command == reqCmd {
				found = true
				break
			}
		}
		if !found {
			t.Fatalf("missing LLM command %q in ValidLLMCommands", reqCmd)
		}
	}
}

func TestMovementParsersPresetsAndClamps(t *testing.T) {
	if v, ok := ParseForwardMm("long"); !ok || v != 280 {
		t.Fatalf("ParseForwardMm(long) = %v, %v", v, ok)
	}
	if v, ok := ParseForwardMm("999"); !ok || v != LLMMoveForwardMaxMm {
		t.Fatalf("ParseForwardMm(999) = %v, %v", v, ok)
	}
	if _, ok := ParseForwardMm("NaN"); ok {
		t.Fatalf("ParseForwardMm(NaN) should fail")
	}
	if v, ok := ParseBackwardMm("999"); !ok || v != LLMMoveBackwardMaxMm {
		t.Fatalf("ParseBackwardMm(999) = %v, %v", v, ok)
	}
	if v, ok := ParseTurnLeftRightDeg("around"); !ok || v != 180 {
		t.Fatalf("ParseTurnLeftRightDeg(around) = %v, %v", v, ok)
	}
	if v, ok := ParseTurnSignedDeg("-999"); !ok || v != -180 {
		t.Fatalf("ParseTurnSignedDeg(-999) = %v, %v", v, ok)
	}
	if v, ok := ParseHeadDeg("100"); !ok || v != LLMHeadMaxDeg {
		t.Fatalf("ParseHeadDeg(100) = %v, %v", v, ok)
	}
	if v, ok := ParseLiftPct("200"); !ok || v != 100 {
		t.Fatalf("ParseLiftPct(200) = %v, %v", v, ok)
	}
}

func TestExecuteLLMMotionFailClosedAndStandoff(t *testing.T) {
	// 1. Nil ProxData -> refuse forward
	b := &fakeMotionBackend{state: &vectorpb.RobotState{Status: 0, ProxData: nil}}
	if err := ExecuteLLMMotionWithBackend(RobotAction{Action: ActionMoveForward, Parameter: "150"}, b); err == nil {
		t.Fatalf("expected error on nil ProxData")
	}
	if len(b.drives) != 0 {
		t.Fatalf("should not drive on nil ProxData")
	}

	// 2. Lift in FOV -> refuse forward (fail closed)
	b.state = &vectorpb.RobotState{
		Status:   0,
		ProxData: &vectorpb.ProxData{DistanceMm: 500, FoundObject: true, IsLiftInFov: true},
	}
	if err := ExecuteLLMMotionWithBackend(RobotAction{Action: ActionMoveForward, Parameter: "150"}, b); err == nil {
		t.Fatalf("expected error on IsLiftInFov")
	}

	// 3. On charger -> refuse wheels, allow setHead
	b.state = &vectorpb.RobotState{
		Status:   robotStatusOnCharger,
		ProxData: &vectorpb.ProxData{DistanceMm: 500, FoundObject: false},
	}
	if err := ExecuteLLMMotionWithBackend(RobotAction{Action: ActionMoveBackward, Parameter: "50"}, b); err == nil {
		t.Fatalf("expected error on charger wheel motion")
	}
	if err := ExecuteLLMMotionWithBackend(RobotAction{Action: ActionSetHead, Parameter: "up"}, b); err != nil {
		t.Fatalf("expected setHead allowed on charger, got %v", err)
	}
	if len(b.heads) != 1 || math.Abs(float64(b.heads[0])-35.0*math.Pi/180.0) > 1e-4 {
		t.Fatalf("unexpected head angle: %v", b.heads)
	}

	// 4. Obstacle at 180 mm -> trims 280 mm down to 100 mm (80 mm stand-off)
	b.state = &vectorpb.RobotState{
		Status:   0,
		ProxData: &vectorpb.ProxData{DistanceMm: 180, FoundObject: true},
	}
	if err := ExecuteLLMMotionWithBackend(RobotAction{Action: ActionMoveForward, Parameter: "long"}, b); err != nil {
		t.Fatalf("expected trimmed forward success, got %v", err)
	}
	if len(b.drives) != 1 || math.Abs(float64(b.drives[0])-100.0) > 1e-3 {
		t.Fatalf("expected trimmed 100mm drive, got %v", b.drives)
	}

	// 5. stopMotion invokes StopAllMotors unconditionally
	if err := ExecuteLLMMotionWithBackend(RobotAction{Action: ActionStopMotion, Parameter: "now"}, b); err != nil {
		t.Fatalf("stopMotion failed: %v", err)
	}
	if b.stopCalls != 1 {
		t.Fatalf("expected 1 StopAllMotors call, got %d", b.stopCalls)
	}
}

func TestLLMMotionRequiresRequestAndUsesOneBudgetAcrossSentences(t *testing.T) {
	if !requestedMotion.MatchString("Vector, could you turn left?") ||
		requestedMotion.MatchString("how do you move forward?") ||
		requestedMotion.MatchString("would you turn on the lights?") {
		t.Fatal("invalid explicit movement classification")
	}
	remaining := MaxLLMMotionActions
	before := []RobotAction{
		{Action: ActionMoveForward}, {Action: ActionTurnLeft}, {Action: ActionMoveBackward},
	}
	if got := boundLLMMotion(before, &remaining); len(got) != 3 || remaining != 1 {
		t.Fatalf("first batch returned %v, remaining %d", got, remaining)
	}
	after := []RobotAction{
		{Action: ActionTurnRight}, {Action: ActionMoveForward}, {Action: ActionStopMotion},
	}
	got := boundLLMMotion(after, &remaining)
	if len(got) != 2 || got[0].Action != ActionTurnRight || got[1].Action != ActionStopMotion || remaining != 0 {
		t.Fatalf("second batch returned %v, remaining %d", got, remaining)
	}
}
