package wirepod_ttr

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vector"
	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	MaxLLMMotionActions      = 4
	LLMMoveForwardDefaultMm  = 160.0
	LLMMoveForwardMinMm      = 10.0
	LLMMoveForwardMaxMm      = 400.0
	LLMMoveBackwardDefaultMm = 100.0
	LLMMoveBackwardMinMm     = 10.0
	LLMMoveBackwardMaxMm     = 150.0
	LLMTurnDefaultDeg        = 45.0
	LLMTurnMinDeg            = 5.0
	LLMTurnMaxDeg            = 180.0
	LLMDriveSpeedMmps        = float32(75.0)
	LLMTurnSpeedRadPerSec    = float32(math.Pi / 2.0)
	LLMToFMinSafeMm          = uint32(120)
	LLMToFStandoffMm         = 80.0
	LLMHeadMinDeg            = -22.0
	LLMHeadMaxDeg            = 45.0
	LLMLiftMinMm             = 32.0
	LLMLiftMaxMm             = 92.0
	LLMStateSampleTimeout    = 1200 * time.Millisecond
)

const (
	robotStatusPickedUp      = uint32(vectorpb.RobotStatus_ROBOT_STATUS_IS_PICKED_UP)
	robotStatusFalling       = uint32(vectorpb.RobotStatus_ROBOT_STATUS_IS_FALLING)
	robotStatusOnCharger     = uint32(vectorpb.RobotStatus_ROBOT_STATUS_IS_ON_CHARGER)
	robotStatusCliffDetected = uint32(vectorpb.RobotStatus_ROBOT_STATUS_CLIFF_DETECTED)
)

// MotionBackend abstracts gRPC robot motion and state telemetry for unit testing.
type MotionBackend interface {
	SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error)
	DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error
	TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error
	SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error
	SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error
	StopAllMotors(ctx context.Context) error
	// WatchRobotState streams robot states until ctx ends; wheel motion is
	// watched on it and refused when it cannot be opened.
	WatchRobotState(ctx context.Context) (RobotStateRecv, error)
	// RobotKey identifies the robot for the forward lockout.
	RobotKey() string
}

type sdkMotionBackend struct {
	robot *vector.Vector
	ctx   context.Context
}

func motionParent(backend MotionBackend) context.Context {
	if live, ok := backend.(sdkMotionBackend); ok && live.ctx != nil {
		return live.ctx
	}
	return context.Background()
}

func (b sdkMotionBackend) SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error) {
	if b.robot == nil {
		return nil, fmt.Errorf("nil robot")
	}
	sctx, cancel := context.WithTimeout(ctx, LLMStateSampleTimeout)
	defer cancel()
	strm, err := b.robot.Conn.EventStream(
		sctx,
		&vectorpb.EventRequest{
			ListType: &vectorpb.EventRequest_WhiteList{
				WhiteList: &vectorpb.FilterList{List: []string{"robot_state"}},
			},
		},
	)
	if err != nil {
		return nil, err
	}
	for i := 0; i < 64; i++ {
		resp, err := strm.Recv()
		if err != nil {
			return nil, err
		}
		if resp != nil && resp.Event != nil {
			if st := resp.Event.GetRobotState(); st != nil {
				return st, nil
			}
		}
	}
	return nil, fmt.Errorf("robot_state_timeout")
}

func (b sdkMotionBackend) WatchRobotState(ctx context.Context) (RobotStateRecv, error) {
	if b.robot == nil {
		return nil, fmt.Errorf("nil robot")
	}
	strm, err := b.robot.Conn.EventStream(
		ctx,
		&vectorpb.EventRequest{
			ListType: &vectorpb.EventRequest_WhiteList{
				WhiteList: &vectorpb.FilterList{List: []string{"robot_state"}},
			},
		},
	)
	if err != nil {
		return nil, err
	}
	return func() (*vectorpb.RobotState, error) {
		for i := 0; i < 64; i++ {
			resp, err := strm.Recv()
			if err != nil {
				return nil, err
			}
			if resp != nil && resp.Event != nil {
				if st := resp.Event.GetRobotState(); st != nil {
					return st, nil
				}
			}
		}
		return nil, fmt.Errorf("robot_state_timeout")
	}, nil
}

func (b sdkMotionBackend) RobotKey() string {
	if b.robot == nil {
		return ""
	}
	return strings.ToLower(b.robot.Cfg.SerialNo)
}

func llmMotionResponse(status *vectorpb.ResponseStatus, result *vectorpb.ActionResult, err error) error {
	if err != nil {
		return err
	}
	switch code := status.GetCode(); code {
	case vectorpb.ResponseStatus_RESPONSE_RECEIVED, vectorpb.ResponseStatus_REQUEST_PROCESSING, vectorpb.ResponseStatus_OK:
	default:
		return fmt.Errorf("robot motion returned %s", code)
	}
	if result != nil && result.GetCode() != vectorpb.ActionResult_ACTION_RESULT_SUCCESS {
		return fmt.Errorf("robot motion returned %s", result.GetCode())
	}
	return nil
}

func (b sdkMotionBackend) DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error {
	req.IdTag = botconn.NextActionTag()
	resp, err := b.robot.Conn.DriveStraight(ctx, req)
	return llmMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (b sdkMotionBackend) TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error {
	req.IdTag = botconn.NextActionTag()
	resp, err := b.robot.Conn.TurnInPlace(ctx, req)
	return llmMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (b sdkMotionBackend) SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error {
	req.IdTag = botconn.NextActionTag()
	resp, err := b.robot.Conn.SetHeadAngle(ctx, req)
	return llmMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (b sdkMotionBackend) SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error {
	req.IdTag = botconn.NextActionTag()
	resp, err := b.robot.Conn.SetLiftHeight(ctx, req)
	return llmMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (b sdkMotionBackend) StopAllMotors(ctx context.Context) error {
	resp, err := b.robot.Conn.StopAllMotors(ctx, &vectorpb.StopAllMotorsRequest{})
	return llmMotionResponse(resp.GetStatus(), nil, err)
}

func init() {
	ValidLLMCommands = append(ValidLLMCommands, movementLLMCommands()...)
}

var requestedMotion = regexp.MustCompile(`(?i)^\s*(?:(?:hey\s+)?vector[, ]+)?(?:please\s+)?(?:(?:can|could|will|would)\s+you\s+)?(?:please\s+)?(?:move|drive|walk\s+(?:forward|back)|back\s+up|turn\s+(?:left|right|around|[0-9]+)|tilt|raise|lower|lift|go\s+(?:forward|back)|stop(?:\s+moving|\s+(?:your\s+)?motors)?)(?:\s|[.!?]|$)`)

func llmMotionEnabled() bool { return vars.Config().Tests.Motion }

func boundLLMMotion(actions []RobotAction, remaining *int) []RobotAction {
	allowed := actions[:0]
	for _, action := range actions {
		if IsLLMMotionAction(action.Action) && action.Action != ActionStopMotion {
			if *remaining == 0 {
				continue
			}
			*remaining = *remaining - 1
		}
		allowed = append(allowed, action)
	}
	return allowed
}

func movementLLMCommands() []LLMCommand {
	return []LLMCommand{
		{
			Command:         "moveForward",
			Description:     "Drives Vector forward safely in bounded distance. Prefer only when explicitly asked to move.",
			ParamChoices:    "short, medium, long, or integer millimeters 10..400",
			Action:          ActionMoveForward,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "moveBackward",
			Description:     "Drives Vector backward slightly in bounded distance.",
			ParamChoices:    "short, medium, or integer millimeters 10..150",
			Action:          ActionMoveBackward,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "turnLeft",
			Description:     "Turns Vector counterclockwise in place.",
			ParamChoices:    "small, medium, quarter, around, or degrees 5..180",
			Action:          ActionTurnLeft,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "turnRight",
			Description:     "Turns Vector clockwise in place.",
			ParamChoices:    "small, medium, quarter, around, or degrees 5..180",
			Action:          ActionTurnRight,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "turnDegrees",
			Description:     "Turns Vector in place by signed degrees (positive=left, negative=right).",
			ParamChoices:    "signed degrees -180..180",
			Action:          ActionTurnDegrees,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "setHead",
			Description:     "Tilts Vector head up, down, neutral, or by degrees.",
			ParamChoices:    "down, neutral, up, or degrees -22..45",
			Action:          ActionSetHead,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "setLift",
			Description:     "Moves Vector forklift height down, carry, up, or percent.",
			ParamChoices:    "down, carry, up, or percent 0..100",
			Action:          ActionSetLift,
			SupportedModels: []string{"all"},
		},
		{
			Command:         "stopMotion",
			Description:     "Immediately stops all motors.",
			ParamChoices:    "now",
			Action:          ActionStopMotion,
			SupportedModels: []string{"all"},
		},
	}
}

func IsLLMMotionAction(act int) bool {
	return act >= ActionMoveForward && act <= ActionStopMotion
}

func clampFloat64(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func parseFiniteNumber(s string) (float64, bool) {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(trimmed, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func ParseForwardMm(param string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(param)) {
	case "", "medium":
		return LLMMoveForwardDefaultMm, true
	case "short":
		return 80.0, true
	case "long":
		return 280.0, true
	}
	v, ok := parseFiniteNumber(param)
	if !ok || v <= 0 {
		return 0, false
	}
	return clampFloat64(v, LLMMoveForwardMinMm, LLMMoveForwardMaxMm), true
}

func ParseBackwardMm(param string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(param)) {
	case "", "medium":
		return LLMMoveBackwardDefaultMm, true
	case "short":
		return 50.0, true
	}
	v, ok := parseFiniteNumber(param)
	if !ok || v <= 0 {
		return 0, false
	}
	return clampFloat64(v, LLMMoveBackwardMinMm, LLMMoveBackwardMaxMm), true
}

func ParseTurnLeftRightDeg(param string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(param)) {
	case "", "medium":
		return LLMTurnDefaultDeg, true
	case "small":
		return 30.0, true
	case "quarter":
		return 90.0, true
	case "around":
		return 180.0, true
	}
	v, ok := parseFiniteNumber(param)
	if !ok || v <= 0 {
		return 0, false
	}
	return clampFloat64(v, LLMTurnMinDeg, LLMTurnMaxDeg), true
}

func ParseTurnSignedDeg(param string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(param)) {
	case "left":
		return 90.0, true
	case "right":
		return -90.0, true
	case "around":
		return 180.0, true
	case "":
		return 0, false
	}
	v, ok := parseFiniteNumber(param)
	if !ok || math.Abs(v) < 1.0 {
		return 0, false
	}
	return clampFloat64(v, -LLMTurnMaxDeg, LLMTurnMaxDeg), true
}

func ParseHeadDeg(param string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(param)) {
	case "", "neutral":
		return 10.0, true
	case "down":
		return -15.0, true
	case "up":
		return 35.0, true
	}
	v, ok := parseFiniteNumber(param)
	if !ok {
		return 0, false
	}
	return clampFloat64(v, LLMHeadMinDeg, LLMHeadMaxDeg), true
}

func ParseLiftPct(param string) (float64, bool) {
	switch strings.ToLower(strings.TrimSpace(param)) {
	case "", "carry":
		return 50.0, true
	case "down":
		return 0.0, true
	case "up":
		return 100.0, true
	}
	v, ok := parseFiniteNumber(param)
	if !ok {
		return 0, false
	}
	return clampFloat64(v, 0.0, 100.0), true
}

func ValidateMotionRobotState(st *vectorpb.RobotState, requireWheels bool, requireForwardToF bool, requestedMm float64) (float64, string, bool) {
	if st == nil {
		return 0, "robot_state_unavailable", false
	}
	if st.Status&robotStatusPickedUp != 0 {
		return 0, "picked_up", false
	}
	if st.Status&robotStatusFalling != 0 {
		return 0, "falling", false
	}
	if st.Status&robotStatusCliffDetected != 0 {
		return 0, "cliff_detected", false
	}
	if requireWheels && (st.Status&robotStatusOnCharger != 0) {
		return 0, "on_charger", false
	}
	if !requireForwardToF {
		return requestedMm, "", true
	}
	if st.ProxData == nil {
		return 0, "prox_unavailable", false
	}
	if st.ProxData.IsLiftInFov {
		return 0, "prox_occluded_lift_in_fov", false
	}
	if st.ProxData.FoundObject {
		if st.ProxData.DistanceMm < LLMToFMinSafeMm {
			return 0, "prox_blocked", false
		}
		avail := float64(st.ProxData.DistanceMm) - LLMToFStandoffMm
		if avail < LLMMoveForwardMinMm {
			return 0, "prox_standoff", false
		}
		if avail < requestedMm {
			return avail, "", true
		}
	}
	return requestedMm, "", true
}

// ExecuteLLMMotionAction executes a single bounded movement directive against robot.
func ExecuteLLMMotionAction(action RobotAction, robot *vector.Vector) error {
	if robot == nil {
		return fmt.Errorf("nil robot")
	}
	return ExecuteLLMMotionWithBackend(action, sdkMotionBackend{robot: robot})
}

// ExecuteLLMMotionWithBackend runs safety checks and bounded primitives against MotionBackend.
func ExecuteLLMMotionWithBackend(action RobotAction, backend MotionBackend) error {
	if backend == nil {
		return fmt.Errorf("nil backend")
	}
	if action.Action == ActionStopMotion {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		return botconn.StopWheelCommand(ctx, backend.RobotKey(), backend.StopAllMotors)
	}
	sctx, scancel := context.WithTimeout(motionParent(backend), LLMStateSampleTimeout)
	st, err := backend.SampleRobotState(sctx)
	scancel()
	if err != nil {
		logger.Println("Motion directive refused (robot_state unavailable): " + err.Error())
		return err
	}
	switch action.Action {
	case ActionMoveForward:
		return execForward(action.Parameter, st, backend)
	case ActionMoveBackward:
		return execBackward(action.Parameter, st, backend)
	case ActionTurnLeft:
		return execTurnLR(action.Parameter, 1.0, st, backend)
	case ActionTurnRight:
		return execTurnLR(action.Parameter, -1.0, st, backend)
	case ActionTurnDegrees:
		return execTurnSigned(action.Parameter, st, backend)
	case ActionSetHead:
		return execHead(action.Parameter, st, backend)
	case ActionSetLift:
		return execLift(action.Parameter, st, backend)
	default:
		return fmt.Errorf("unknown motion action %d", action.Action)
	}
}

func execForward(param string, st *vectorpb.RobotState, backend MotionBackend) error {
	distMm, ok := ParseForwardMm(param)
	if !ok {
		return fmt.Errorf("invalid moveForward param: %q", param)
	}
	safeMm, reason, safe := ValidateMotionRobotState(st, true, true, distMm)
	if !safe {
		logger.Println("moveForward refused: " + reason)
		return fmt.Errorf("moveForward refused: %s", reason)
	}
	return guardedWheelMove(backend, "moveForward", true, false, false, func(mctx context.Context) error {
		ctx, cancel := context.WithTimeout(mctx, 8*time.Second)
		defer cancel()
		return botconn.WithSDKActionTag(func(tag int32) error {
			return backend.DriveStraight(ctx, &vectorpb.DriveStraightRequest{
				IdTag:               tag,
				SpeedMmps:           LLMDriveSpeedMmps,
				DistMm:              float32(safeMm),
				ShouldPlayAnimation: false,
			})
		})
	})
}

func execBackward(param string, st *vectorpb.RobotState, backend MotionBackend) error {
	distMm, ok := ParseBackwardMm(param)
	if !ok {
		return fmt.Errorf("invalid moveBackward param: %q", param)
	}
	_, reason, safe := ValidateMotionRobotState(st, true, false, distMm)
	fromCliff := !safe && reason == "cliff_detected"
	if !safe && !fromCliff {
		logger.Println("moveBackward refused: " + reason)
		return fmt.Errorf("moveBackward refused: %s", reason)
	}
	return guardedWheelMove(backend, "moveBackward", false, true, fromCliff, func(mctx context.Context) error {
		ctx, cancel := context.WithTimeout(mctx, 6*time.Second)
		defer cancel()
		return botconn.WithSDKActionTag(func(tag int32) error {
			return backend.DriveStraight(ctx, &vectorpb.DriveStraightRequest{
				IdTag:               tag,
				SpeedMmps:           LLMDriveSpeedMmps,
				DistMm:              float32(-distMm),
				ShouldPlayAnimation: false,
			})
		})
	})
}

func execTurnLR(param string, sign float64, st *vectorpb.RobotState, backend MotionBackend) error {
	deg, ok := ParseTurnLeftRightDeg(param)
	if !ok {
		return fmt.Errorf("invalid turn param: %q", param)
	}
	_, reason, safe := ValidateMotionRobotState(st, true, false, 0)
	if !safe {
		logger.Println("turn refused: " + reason)
		return fmt.Errorf("turn refused: %s", reason)
	}
	return guardedWheelMove(backend, "turn", false, turnClearsLock(deg), false, func(mctx context.Context) error {
		ctx, cancel := context.WithTimeout(mctx, 6*time.Second)
		defer cancel()
		return botconn.WithSDKActionTag(func(tag int32) error {
			return backend.TurnInPlace(ctx, &vectorpb.TurnInPlaceRequest{
				IdTag:           tag,
				AngleRad:        float32(sign * deg * math.Pi / 180.0),
				SpeedRadPerSec:  LLMTurnSpeedRadPerSec,
				AccelRadPerSec2: 10.0,
				TolRad:          0.035,
			})
		})
	})
}

func execTurnSigned(param string, st *vectorpb.RobotState, backend MotionBackend) error {
	deg, ok := ParseTurnSignedDeg(param)
	if !ok {
		return fmt.Errorf("invalid turnDegrees param: %q", param)
	}
	_, reason, safe := ValidateMotionRobotState(st, true, false, 0)
	if !safe {
		logger.Println("turnDegrees refused: " + reason)
		return fmt.Errorf("turnDegrees refused: %s", reason)
	}
	return guardedWheelMove(backend, "turnDegrees", false, turnClearsLock(deg), false, func(mctx context.Context) error {
		ctx, cancel := context.WithTimeout(mctx, 6*time.Second)
		defer cancel()
		return botconn.WithSDKActionTag(func(tag int32) error {
			return backend.TurnInPlace(ctx, &vectorpb.TurnInPlaceRequest{
				IdTag:           tag,
				AngleRad:        float32(deg * math.Pi / 180.0),
				SpeedRadPerSec:  LLMTurnSpeedRadPerSec,
				AccelRadPerSec2: 10.0,
				TolRad:          0.035,
			})
		})
	})
}

func execHead(param string, st *vectorpb.RobotState, backend MotionBackend) error {
	deg, ok := ParseHeadDeg(param)
	if !ok {
		return fmt.Errorf("invalid setHead param: %q", param)
	}
	_, reason, safe := ValidateMotionRobotState(st, false, false, 0)
	if !safe {
		logger.Println("setHead refused: " + reason)
		return fmt.Errorf("setHead refused: %s", reason)
	}
	ctx, cancel := context.WithTimeout(motionParent(backend), 4*time.Second)
	defer cancel()
	return botconn.WithSDKActionTag(func(tag int32) error {
		return backend.SetHeadAngle(ctx, &vectorpb.SetHeadAngleRequest{
			IdTag:             tag,
			AngleRad:          float32(deg * math.Pi / 180.0),
			MaxSpeedRadPerSec: 10.0,
			AccelRadPerSec2:   10.0,
			DurationSec:       0.5,
		})
	})
}

func execLift(param string, st *vectorpb.RobotState, backend MotionBackend) error {
	pct, ok := ParseLiftPct(param)
	if !ok {
		return fmt.Errorf("invalid setLift param: %q", param)
	}
	_, reason, safe := ValidateMotionRobotState(st, false, false, 0)
	if !safe {
		logger.Println("setLift refused: " + reason)
		return fmt.Errorf("setLift refused: %s", reason)
	}
	mm := LLMLiftMinMm + (LLMLiftMaxMm-LLMLiftMinMm)*(pct/100.0)
	ctx, cancel := context.WithTimeout(motionParent(backend), 4*time.Second)
	defer cancel()
	return botconn.WithSDKActionTag(func(tag int32) error {
		return backend.SetLiftHeight(ctx, &vectorpb.SetLiftHeightRequest{
			IdTag:             tag,
			HeightMm:          float32(mm),
			MaxSpeedRadPerSec: 10.0,
			AccelRadPerSec2:   10.0,
			DurationSec:       0.5,
		})
	})
}
