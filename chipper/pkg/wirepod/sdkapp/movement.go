package sdkapp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
	"github.com/kercre123/wire-pod/chipper/pkg/logger"
)

const (
	sdkMinWheelMmps       = -200.0
	sdkMaxWheelMmps       = 200.0
	sdkDefaultWheelDurMs  = 500
	sdkMinWheelDurMs      = 50
	sdkMaxWheelDurMs      = 5000
	sdkMinDistMm          = -150.0
	sdkMaxDistMm          = 600.0
	sdkDefaultSpeedMmps   = 75.0
	sdkMinSpeedMmps       = 20.0
	sdkMaxSpeedMmps       = 160.0
	sdkMinTurnDeg         = -360.0
	sdkMaxTurnDeg         = 360.0
	sdkDefaultTurnDps     = 90.0
	sdkMinTurnDps         = 15.0
	sdkMaxTurnDps         = 180.0
	sdkHeadMinDeg         = -22.0
	sdkHeadMaxDeg         = 45.0
	sdkLiftMinMm          = 32.0
	sdkLiftMaxMm          = 92.0
	sdkToFMinSafeMm       = uint32(120)
	sdkToFStandoffMm      = 80.0
	sdkStateSampleTimeout = 1200 * time.Millisecond
	sdkCliffClearTurnDeg  = 45.0
	sdkCliffClearBackMm   = 30.0
	sdkWatchMaxSteps      = 2000
)

var sdkStatePollInterval = 30 * time.Millisecond

const (
	sdkStatusPickedUp      = uint32(vectorpb.RobotStatus_ROBOT_STATUS_IS_PICKED_UP)
	sdkStatusFalling       = uint32(vectorpb.RobotStatus_ROBOT_STATUS_IS_FALLING)
	sdkStatusOnCharger     = uint32(vectorpb.RobotStatus_ROBOT_STATUS_IS_ON_CHARGER)
	sdkStatusCliffDetected = uint32(vectorpb.RobotStatus_ROBOT_STATUS_CLIFF_DETECTED)
)

// SDKMotionClient abstracts robot gRPC calls for deterministic HTTP handler testing.
type SDKMotionClient interface {
	SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error)
	DriveWheels(ctx context.Context, req *vectorpb.DriveWheelsRequest) error
	DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error
	TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error
	SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error
	SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error
	StopAllMotors(ctx context.Context) error
}

// sdkStateStreamer is optionally implemented by SDKMotionClient backends with persistent streams.
type sdkStateStreamer interface {
	OpenRobotStateStream(ctx context.Context) (func() (*vectorpb.RobotState, error), error)
}

type liveSDKMotionClient struct {
	robotObj *Robot
}

func (c liveSDKMotionClient) OpenRobotStateStream(ctx context.Context) (func() (*vectorpb.RobotState, error), error) {
	if c.robotObj.Vector == nil {
		return nil, fmt.Errorf("nil vector client")
	}
	strm, err := c.robotObj.Vector.Conn.EventStream(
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
		for i := 0; i < 16; i++ {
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
		return nil, nil
	}, nil
}

func (c liveSDKMotionClient) SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error) {
	if c.robotObj.Vector == nil {
		return nil, fmt.Errorf("nil vector client")
	}
	sctx, cancel := context.WithTimeout(ctx, sdkStateSampleTimeout)
	defer cancel()
	strm, err := c.robotObj.Vector.Conn.EventStream(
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

func checkSDKMotionResponse(status *vectorpb.ResponseStatus, result *vectorpb.ActionResult, err error) error {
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

func (c liveSDKMotionClient) DriveWheels(ctx context.Context, req *vectorpb.DriveWheelsRequest) error {
	resp, err := c.robotObj.Vector.Conn.DriveWheels(ctx, req)
	return checkSDKMotionResponse(resp.GetStatus(), nil, err)
}

func (c liveSDKMotionClient) DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error {
	resp, err := c.robotObj.Vector.Conn.DriveStraight(ctx, req)
	return checkSDKMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (c liveSDKMotionClient) TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error {
	resp, err := c.robotObj.Vector.Conn.TurnInPlace(ctx, req)
	return checkSDKMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (c liveSDKMotionClient) SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error {
	resp, err := c.robotObj.Vector.Conn.SetHeadAngle(ctx, req)
	return checkSDKMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (c liveSDKMotionClient) SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error {
	resp, err := c.robotObj.Vector.Conn.SetLiftHeight(ctx, req)
	return checkSDKMotionResponse(resp.GetStatus(), resp.GetResult(), err)
}

func (c liveSDKMotionClient) StopAllMotors(ctx context.Context) error {
	resp, err := c.robotObj.Vector.Conn.StopAllMotors(ctx, &vectorpb.StopAllMotorsRequest{})
	return checkSDKMotionResponse(resp.GetStatus(), nil, err)
}

func sdkHazardOf(st *vectorpb.RobotState) string {
	if st == nil {
		return ""
	}
	switch {
	case st.Status&sdkStatusPickedUp != 0:
		return "picked_up"
	case st.Status&sdkStatusFalling != 0:
		return "falling"
	case st.Status&sdkStatusCliffDetected != 0:
		return "cliff_detected"
	}
	return ""
}

func clampSDKFloat(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func parseReqFloat(r *http.Request, key string) (float64, error) {
	raw := strings.TrimSpace(r.FormValue(key))
	if raw == "" {
		return 0, fmt.Errorf("missing %s", key)
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return v, nil
}

func parseOptFloat(r *http.Request, key string, def float64) (float64, error) {
	raw := strings.TrimSpace(r.FormValue(key))
	if raw == "" {
		return def, nil
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("invalid %s", key)
	}
	return v, nil
}

func writeSDKJSON(w http.ResponseWriter, payload interface{}) {
	b, _ := json.Marshal(payload)
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, string(b))
}

func checkSDKRobotState(st *vectorpb.RobotState, requireWheels bool, requireForwardToF bool, allowOccludedToF bool, distMm float64) (float64, string) {
	return checkSDKRobotStateWithCliff(st, requireWheels, requireForwardToF, allowOccludedToF, distMm, false)
}

func checkSDKRobotStateWithCliff(st *vectorpb.RobotState, requireWheels, requireForwardToF, allowOccludedToF bool, distMm float64, allowInitialCliff bool) (float64, string) {
	if st == nil {
		return 0, "robot_state_unavailable"
	}
	if h := sdkHazardOf(st); h != "" && !(allowInitialCliff && h == "cliff_detected") {
		return 0, h
	}
	if requireWheels && (st.Status&sdkStatusOnCharger != 0) {
		return 0, "on_charger"
	}
	if !requireForwardToF {
		return distMm, ""
	}
	if st.ProxData == nil {
		if allowOccludedToF {
			return distMm, ""
		}
		return 0, "prox_unavailable"
	}
	if st.ProxData.IsLiftInFov && !allowOccludedToF {
		return 0, "prox_occluded_lift_in_fov"
	}
	return trimSDKToFDist(st.ProxData, distMm)
}

func trimSDKToFDist(prox *vectorpb.ProxData, distMm float64) (float64, string) {
	if !prox.IsLiftInFov && prox.FoundObject {
		if prox.DistanceMm < sdkToFMinSafeMm {
			return 0, "prox_blocked"
		}
		avail := float64(prox.DistanceMm) - sdkToFStandoffMm
		if avail < 10.0 {
			return 0, "prox_standoff"
		}
		if avail < distMm {
			return avail, ""
		}
	}
	return distMm, ""
}

func watchSDKStateHazard(ctx context.Context, client SDKMotionClient, fromCliff bool) string {
	streamCtx, cancelReceive := context.WithCancel(ctx)
	defer cancelReceive()
	if streamer, ok := client.(sdkStateStreamer); ok {
		if recv, err := streamer.OpenRobotStateStream(streamCtx); err == nil && recv != nil {
			return watchSDKWithNext(ctx, cancelReceive, recv, fromCliff)
		}
	}
	pollNext := func() (*vectorpb.RobotState, error) {
		t := time.NewTimer(sdkStatePollInterval)
		defer t.Stop()
		select {
		case <-streamCtx.Done():
			return nil, streamCtx.Err()
		case <-t.C:
			return client.SampleRobotState(streamCtx)
		}
	}
	return watchSDKWithNext(ctx, cancelReceive, pollNext, fromCliff)
}

func watchSDKWithNext(ctx context.Context, cancelReceive context.CancelFunc, next func() (*vectorpb.RobotState, error), fromCliff bool) string {
	for range sdkWatchMaxSteps {
		if ctx.Err() != nil {
			return ""
		}
		st, err := botconn.ReadFreshRobotState(cancelReceive, next)
		if err != nil || st == nil {
			if ctx.Err() != nil {
				return ""
			}
			return "robot_state_unavailable"
		}
		h := sdkHazardOf(st)
		if fromCliff {
			if h == "cliff_detected" {
				continue
			}
			if h == "" {
				fromCliff = false
			}
		}
		if h != "" {
			return h
		}
	}
	return "robot_state_unavailable"
}

func monitorMoveWheels(wheel *botconn.WheelCommand, esn string, d time.Duration, fromCliff, clearAfter bool, client SDKMotionClient) {
	wctx, cancel := context.WithTimeout(wheel.Context(), d)
	defer cancel()
	hazard := watchSDKStateHazard(wctx, client, fromCliff)
	if wheel.Context().Err() != nil {
		return
	}
	if hazard != "" {
		if hazard == "robot_state_unavailable" {
			_ = wheel.Finish(true)
		} else {
			_ = wheel.StopForHazard(hazard)
		}
		logger.Println("move_wheels stopped for " + esn + ": " + hazard)
		return
	}
	if clearAfter {
		sample, stop := context.WithTimeout(context.Background(), sdkStateSampleTimeout)
		defer stop()
		// Stop at the duration boundary before considering another motion.
		if err := wheel.Finish(true); err != nil {
			return
		}
		if state, err := client.SampleRobotState(sample); err == nil && state != nil && sdkHazardOf(state) == "" {
			wheel.ClearForwardLock()
		}
		return
	}
	_ = wheel.Finish(true)
}

func runGuardedMotion(ctx context.Context, esn string, forward, fromCliff, clears bool, client SDKMotionClient, call func(context.Context) error) (string, error) {
	wheel, err := botconn.BeginWheelCommand(ctx, esn, forward, client.StopAllMotors)
	if err != nil {
		return "", err
	}
	wctx, cancelWatch := context.WithCancel(wheel.Context())
	defer cancelWatch()
	hazardCh := make(chan string, 1)
	go func() {
		h := watchSDKStateHazard(wctx, client, fromCliff)
		if h == "robot_state_unavailable" {
			_ = wheel.Finish(true)
		} else if h != "" {
			_ = wheel.StopForHazard(h)
		}
		hazardCh <- h
	}()
	err = call(wheel.Context())
	cancelWatch()
	if h := <-hazardCh; h != "" {
		return h, fmt.Errorf("%s", h)
	}
	_ = wheel.Finish(err != nil)
	if err == nil && clears {
		wheel.ClearForwardLock()
	}
	return "", err
}

func handleMoveWheels(w http.ResponseWriter, r *http.Request, robotObj *Robot) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	handleMoveWheelsWithClient(w, r, robotObj.ESN, ctx, liveSDKMotionClient{robotObj: robotObj})
}

func handleMoveWheelsWithClient(w http.ResponseWriter, r *http.Request, esn string, ctx context.Context, client SDKMotionClient) {
	lwStr := strings.TrimSpace(r.FormValue("lw"))
	if lwStr == "" {
		lwStr = strings.TrimSpace(r.FormValue("lspeed"))
	}
	rwStr := strings.TrimSpace(r.FormValue("rw"))
	if rwStr == "" {
		rwStr = strings.TrimSpace(r.FormValue("rspeed"))
	}
	if lwStr == "" {
		lwStr = "0"
	}
	if rwStr == "" {
		rwStr = "0"
	}
	lwRaw, err1 := strconv.ParseFloat(lwStr, 64)
	rwRaw, err2 := strconv.ParseFloat(rwStr, 64)
	if err1 != nil || err2 != nil || math.IsNaN(lwRaw) || math.IsNaN(rwRaw) || math.IsInf(lwRaw, 0) || math.IsInf(rwRaw, 0) {
		fmt.Fprint(w, "error: invalid wheel speeds")
		return
	}
	lw := clampSDKFloat(lwRaw, sdkMinWheelMmps, sdkMaxWheelMmps)
	rw := clampSDKFloat(rwRaw, sdkMinWheelMmps, sdkMaxWheelMmps)
	durFloat, err := parseOptFloat(r, "duration_ms", float64(sdkDefaultWheelDurMs))
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	durMs := int(clampSDKFloat(durFloat, float64(sdkMinWheelDurMs), float64(sdkMaxWheelDurMs)))
	if lw == 0 && rw == 0 {
		if err := botconn.StopWheelCommand(ctx, esn, client.StopAllMotors); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		writeSDKJSON(w, map[string]interface{}{"ok": true, "stopped": true, "lw": 0, "rw": 0})
		return
	}
	isForward := lw > 0 || rw > 0
	isPureReverse := lw <= 0 && rw <= 0 && (lw < 0 || rw < 0)
	if isForward {
		if why := botconn.WheelForwardLock(esn); why != "" {
			fmt.Fprint(w, "error: cliff_lockout ("+why+")")
			return
		}
	}
	st, err := client.SampleRobotState(ctx)
	if err != nil {
		fmt.Fprint(w, "error: robot_state unavailable: "+err.Error())
		return
	}
	if _, reason := checkSDKRobotStateWithCliff(st, true, false, false, 0, isPureReverse); reason != "" {
		fmt.Fprint(w, "error: "+reason)
		return
	}
	wheel, err := botconn.BeginWheelCommand(context.Background(), esn, isForward, client.StopAllMotors)
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	dispatch, cancelDispatch := context.WithCancel(ctx)
	defer cancelDispatch()
	stopDispatch := context.AfterFunc(wheel.Context(), cancelDispatch)
	defer stopDispatch()
	revDistMm := -0.5 * (lw + rw) * float64(durMs) / 1000.0
	clearAfter := isPureReverse && revDistMm >= sdkCliffClearBackMm
	fromCliff := isPureReverse && (st.Status&sdkStatusCliffDetected != 0)
	go monitorMoveWheels(wheel, esn, time.Duration(durMs)*time.Millisecond, fromCliff, clearAfter, client)
	if err := client.DriveWheels(dispatch, &vectorpb.DriveWheelsRequest{
		LeftWheelMmps:   float32(lw),
		RightWheelMmps:  float32(rw),
		LeftWheelMmps2:  float32(lw),
		RightWheelMmps2: float32(rw),
	}); err != nil {
		_ = wheel.Finish(true)
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{"ok": true, "lw": lw, "rw": rw, "duration_ms": durMs})
}

func handleDriveStraight(w http.ResponseWriter, r *http.Request, robotObj *Robot) {
	handleDriveStraightWithClient(w, r, r.Context(), liveSDKMotionClient{robotObj: robotObj})
}

func handleDriveStraightWithClient(w http.ResponseWriter, r *http.Request, ctx context.Context, client SDKMotionClient) {
	distRaw, err := parseReqFloat(r, "dist_mm")
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	spdRaw, err := parseOptFloat(r, "speed_mmps", sdkDefaultSpeedMmps)
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	reqDist, speed := clampSDKFloat(distRaw, sdkMinDistMm, sdkMaxDistMm), clampSDKFloat(spdRaw, sdkMinSpeedMmps, sdkMaxSpeedMmps)
	esn := r.FormValue("serial")
	allowOccluded := r.FormValue("allow_occluded_tof") == "true" || r.FormValue("allow_occluded_tof") == "1"
	if reqDist > 0 {
		if why := botconn.WheelForwardLock(esn); why != "" {
			fmt.Fprint(w, "error: cliff_lockout ("+why+")")
			return
		}
	}
	st, err := client.SampleRobotState(ctx)
	if err != nil {
		fmt.Fprint(w, "error: robot_state unavailable: "+err.Error())
		return
	}
	safeDist, reason := checkSDKRobotStateWithCliff(st, true, reqDist > 0, allowOccluded, reqDist, reqDist < 0)
	if reason != "" {
		fmt.Fprint(w, "error: "+reason)
		return
	}
	fromCliff := reqDist < 0 && (st.Status&sdkStatusCliffDetected != 0)
	dctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	_, err = runGuardedMotion(dctx, esn, reqDist > 0, fromCliff, safeDist <= -sdkCliffClearBackMm, client, func(mctx context.Context) error {
		return botconn.WithSDKActionTag(func(tag int32) error {
			return client.DriveStraight(mctx, &vectorpb.DriveStraightRequest{
				SpeedMmps: float32(speed), DistMm: float32(safeDist), ShouldPlayAnimation: false, IdTag: tag,
			})
		})
	})
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{
		"ok": true, "dist_mm": safeDist, "speed_mmps": speed,
		"trimmed": math.Abs(safeDist-reqDist) > 1e-3,
		"clamped": math.Abs(reqDist-distRaw) > 1e-3 || math.Abs(speed-spdRaw) > 1e-3,
	})
}

func handleTurnInPlace(w http.ResponseWriter, r *http.Request, robotObj *Robot) {
	handleTurnInPlaceWithClient(w, r, r.Context(), liveSDKMotionClient{robotObj: robotObj})
}

func handleTurnInPlaceWithClient(w http.ResponseWriter, r *http.Request, ctx context.Context, client SDKMotionClient) {
	angRaw, err := parseReqFloat(r, "angle_deg")
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	spdRaw, err := parseOptFloat(r, "speed_dps", sdkDefaultTurnDps)
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	ang, spd := clampSDKFloat(angRaw, sdkMinTurnDeg, sdkMaxTurnDeg), clampSDKFloat(spdRaw, sdkMinTurnDps, sdkMaxTurnDps)
	esn := r.FormValue("serial")
	st, err := client.SampleRobotState(ctx)
	if err != nil {
		fmt.Fprint(w, "error: robot_state unavailable: "+err.Error())
		return
	}
	if _, reason := checkSDKRobotState(st, true, false, false, 0); reason != "" {
		fmt.Fprint(w, "error: "+reason)
		return
	}
	tctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err = runGuardedMotion(tctx, esn, false, false, math.Abs(ang) >= sdkCliffClearTurnDeg, client, func(mctx context.Context) error {
		return botconn.WithSDKActionTag(func(tag int32) error {
			return client.TurnInPlace(mctx, &vectorpb.TurnInPlaceRequest{
				AngleRad: float32(ang * math.Pi / 180.0), SpeedRadPerSec: float32(spd * math.Pi / 180.0),
				AccelRadPerSec2: 10.0, TolRad: 0.035, IdTag: tag,
			})
		})
	})
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{
		"ok": true, "angle_deg": ang, "speed_dps": spd,
		"clamped": math.Abs(ang-angRaw) > 1e-3 || math.Abs(spd-spdRaw) > 1e-3,
	})
}

func handleSetHeadAngle(w http.ResponseWriter, r *http.Request, robotObj *Robot) {
	handleSetHeadAngleWithClient(w, r, r.Context(), liveSDKMotionClient{robotObj: robotObj})
}

func handleSetHeadAngleWithClient(w http.ResponseWriter, r *http.Request, ctx context.Context, client SDKMotionClient) {
	angRaw, err := parseReqFloat(r, "angle_deg")
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	ang := clampSDKFloat(angRaw, sdkHeadMinDeg, sdkHeadMaxDeg)
	st, err := client.SampleRobotState(ctx)
	if err != nil {
		fmt.Fprint(w, "error: robot_state unavailable: "+err.Error())
		return
	}
	if _, reason := checkSDKRobotState(st, false, false, false, 0); reason != "" {
		fmt.Fprint(w, "error: "+reason)
		return
	}
	hctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := botconn.WithSDKActionTag(func(tag int32) error {
		return client.SetHeadAngle(hctx, &vectorpb.SetHeadAngleRequest{
			AngleRad:          float32(ang * math.Pi / 180.0),
			MaxSpeedRadPerSec: 10.0,
			AccelRadPerSec2:   10.0,
			DurationSec:       0.5,
			IdTag:             tag,
		})
	}); err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{"ok": true, "angle_deg": ang, "clamped": math.Abs(ang-angRaw) > 1e-3})
}

func handleSetLiftHeight(w http.ResponseWriter, r *http.Request, robotObj *Robot) {
	handleSetLiftHeightWithClient(w, r, r.Context(), liveSDKMotionClient{robotObj: robotObj})
}

func handleSetLiftHeightWithClient(w http.ResponseWriter, r *http.Request, ctx context.Context, client SDKMotionClient) {
	pctRaw, err := parseReqFloat(r, "height_pct")
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	pct := clampSDKFloat(pctRaw, 0.0, 100.0)
	mm := sdkLiftMinMm + (sdkLiftMaxMm-sdkLiftMinMm)*(pct/100.0)
	st, err := client.SampleRobotState(ctx)
	if err != nil {
		fmt.Fprint(w, "error: robot_state unavailable: "+err.Error())
		return
	}
	if _, reason := checkSDKRobotState(st, false, false, false, 0); reason != "" {
		fmt.Fprint(w, "error: "+reason)
		return
	}
	lctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := botconn.WithSDKActionTag(func(tag int32) error {
		return client.SetLiftHeight(lctx, &vectorpb.SetLiftHeightRequest{
			HeightMm:          float32(mm),
			MaxSpeedRadPerSec: 10.0,
			AccelRadPerSec2:   10.0,
			DurationSec:       0.5,
			IdTag:             tag,
		})
	}); err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{"ok": true, "height_pct": pct, "height_mm": mm, "clamped": math.Abs(pct-pctRaw) > 1e-3})
}

func handleStopMotors(w http.ResponseWriter, r *http.Request, robotObj *Robot) {
	handleStopMotorsWithClient(w, r, robotObj.ESN, r.Context(), liveSDKMotionClient{robotObj: robotObj})
}

func handleStopMotorsWithClient(w http.ResponseWriter, r *http.Request, esn string, ctx context.Context, client SDKMotionClient) {
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := botconn.StopWheelCommand(sctx, esn, client.StopAllMotors); err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{"ok": true, "stopped": true})
}
