package sdkapp

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"sync"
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

var (
	wheelGenMu      sync.Mutex
	sdkWheelLocks   sync.Map
	wheelGenMap     = map[string]uint64{}
	sdkCliffLockMu  sync.Mutex
	sdkCliffLockMap = map[string]string{}
)

func sdkLockKey(esn string) string {
	k := strings.TrimSpace(strings.ToLower(esn))
	if k == "" {
		return "default"
	}
	return k
}

func lockSDKForward(esn, reason string) {
	sdkCliffLockMu.Lock()
	defer sdkCliffLockMu.Unlock()
	sdkCliffLockMap[sdkLockKey(esn)] = reason
}

func sdkForwardLock(esn string) string {
	sdkCliffLockMu.Lock()
	defer sdkCliffLockMu.Unlock()
	return sdkCliffLockMap[sdkLockKey(esn)]
}

func clearSDKForwardLock(esn string) {
	sdkCliffLockMu.Lock()
	defer sdkCliffLockMu.Unlock()
	delete(sdkCliffLockMap, sdkLockKey(esn))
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

func bumpWheelGen(esn string) uint64 {
	wheelGenMu.Lock()
	defer wheelGenMu.Unlock()
	wheelGenMap[sdkLockKey(esn)]++
	return wheelGenMap[sdkLockKey(esn)]
}

func lockSDKWheelCommand(esn string) func() {
	value, _ := sdkWheelLocks.LoadOrStore(sdkLockKey(esn), &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func currentWheelGen(esn string) uint64 {
	wheelGenMu.Lock()
	defer wheelGenMu.Unlock()
	return wheelGenMap[sdkLockKey(esn)]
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

func watchSDKStateHazard(ctx context.Context, client SDKMotionClient, fromCliff bool, stopGenFn func() bool) string {
	if streamer, ok := client.(sdkStateStreamer); ok {
		if recv, err := streamer.OpenRobotStateStream(ctx); err == nil && recv != nil {
			return watchSDKWithNext(ctx, recv, fromCliff, stopGenFn)
		}
	}
	pollNext := func() (*vectorpb.RobotState, error) {
		t := time.NewTimer(sdkStatePollInterval)
		defer t.Stop()
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-t.C:
			return client.SampleRobotState(ctx)
		}
	}
	return watchSDKWithNext(ctx, pollNext, fromCliff, stopGenFn)
}

// nextFresh is next with a limit, so a state stream that goes quiet counts as lost.
func nextFresh(ctx context.Context, next func() (*vectorpb.RobotState, error)) (*vectorpb.RobotState, error) {
	type result struct {
		st  *vectorpb.RobotState
		err error
	}
	got := make(chan result, 1)
	go func() {
		st, err := next()
		got <- result{st, err}
	}()
	timer := time.NewTimer(sdkStateSampleTimeout)
	defer timer.Stop()
	select {
	case r := <-got:
		return r.st, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-timer.C:
		return nil, fmt.Errorf("robot_state is late")
	}
}

func watchSDKWithNext(ctx context.Context, next func() (*vectorpb.RobotState, error), fromCliff bool, stopGenFn func() bool) string {
	for i := 0; i < sdkWatchMaxSteps; i++ {
		if ctx.Err() != nil || (stopGenFn != nil && stopGenFn()) {
			return ""
		}
		st, err := nextFresh(ctx, next)
		if err != nil || st == nil {
			if ctx.Err() != nil || (stopGenFn != nil && stopGenFn()) {
				return ""
			}
			return "robot_state_unavailable"
		}
		h := sdkHazardOf(st)
		if fromCliff {
			if h == "cliff_detected" {
				continue
			}
			if st != nil && h == "" {
				fromCliff = false
			}
		}
		if h != "" {
			return h
		}
	}
	return ""
}

func stopSDKMotorsSafe(client SDKMotionClient) {
	sctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	_ = client.StopAllMotors(sctx)
}

func monitorMoveWheels(expectedGen uint64, esn string, d time.Duration, fromCliff, clearAfter bool, client SDKMotionClient) {
	wctx, cancel := context.WithTimeout(context.Background(), d)
	defer cancel()
	staleFn := func() bool { return currentWheelGen(esn) != expectedGen }
	hazard := watchSDKStateHazard(wctx, client, fromCliff, staleFn)
	unlock := lockSDKWheelCommand(esn)
	defer unlock()
	if staleFn() {
		return
	}
	stopSDKMotorsSafe(client)
	if hazard != "" {
		if hazard != "robot_state_unavailable" {
			lockSDKForward(esn, hazard)
		}
		logger.Println("move_wheels stopped for " + esn + ": " + hazard)
		return
	}
	if clearAfter {
		sample, stop := context.WithTimeout(context.Background(), sdkStateSampleTimeout)
		defer stop()
		if state, err := client.SampleRobotState(sample); err == nil && state != nil && sdkHazardOf(state) == "" {
			clearSDKForwardLock(esn)
		}
	}
}

func runGuardedMotion(ctx context.Context, esn string, fromCliff bool, client SDKMotionClient, call func(context.Context) error) (string, error) {
	unlock := lockSDKWheelCommand(esn)
	gen := bumpWheelGen(esn) // timed wheel moves from before must not stop this one
	unlock()
	wctx, cancelWatch := context.WithCancel(context.Background())
	mctx, cancelMove := context.WithCancel(ctx)
	defer cancelWatch()
	defer cancelMove()
	hazardCh := make(chan string, 1)
	go func() {
		h := watchSDKStateHazard(wctx, client, fromCliff, nil)
		if h != "" {
			cancelMove()
			stopSDKMotorsSafe(client)
		}
		hazardCh <- h
	}()
	err := call(mctx)
	cancelWatch()
	if h := <-hazardCh; h != "" {
		if h != "robot_state_unavailable" {
			lockSDKForward(esn, h)
		}
		return h, fmt.Errorf("%s", h)
	}
	if err != nil && currentWheelGen(esn) == gen {
		stopSDKMotorsSafe(client)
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
	unlock := lockSDKWheelCommand(esn)
	defer unlock()
	if lw == 0 && rw == 0 {
		bumpWheelGen(esn)
		if err := client.StopAllMotors(ctx); err != nil {
			fmt.Fprint(w, "error: "+err.Error())
			return
		}
		writeSDKJSON(w, map[string]interface{}{"ok": true, "stopped": true, "lw": 0, "rw": 0})
		return
	}
	isForward := lw > 0 || rw > 0
	isPureReverse := lw <= 0 && rw <= 0 && (lw < 0 || rw < 0)
	if isForward {
		if why := sdkForwardLock(esn); why != "" {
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
	gen := bumpWheelGen(esn)
	if err := client.DriveWheels(ctx, &vectorpb.DriveWheelsRequest{
		LeftWheelMmps:   float32(lw),
		RightWheelMmps:  float32(rw),
		LeftWheelMmps2:  float32(lw),
		RightWheelMmps2: float32(rw),
	}); err != nil {
		stopSDKMotorsSafe(client)
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	revDistMm := -0.5 * (lw + rw) * float64(durMs) / 1000.0
	clearAfter := isPureReverse && revDistMm >= sdkCliffClearBackMm
	fromCliff := isPureReverse && (st.Status&sdkStatusCliffDetected != 0)
	go monitorMoveWheels(gen, esn, time.Duration(durMs)*time.Millisecond, fromCliff, clearAfter, client)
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
	if reqDist > 0 {
		if why := sdkForwardLock(esn); why != "" {
			fmt.Fprint(w, "error: cliff_lockout ("+why+")")
			return
		}
	}
	allowOccluded := r.FormValue("allow_occluded_tof") == "true" || r.FormValue("allow_occluded_tof") == "1"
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
	_, err = runGuardedMotion(dctx, esn, fromCliff, client, func(mctx context.Context) error {
		return client.DriveStraight(mctx, &vectorpb.DriveStraightRequest{
			SpeedMmps: float32(speed), DistMm: float32(safeDist), ShouldPlayAnimation: false, IdTag: botconn.NextActionTag(),
		})
	})
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	if safeDist <= -sdkCliffClearBackMm {
		clearSDKForwardLock(esn)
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
	_, err = runGuardedMotion(tctx, esn, false, client, func(mctx context.Context) error {
		return client.TurnInPlace(mctx, &vectorpb.TurnInPlaceRequest{
			AngleRad: float32(ang * math.Pi / 180.0), SpeedRadPerSec: float32(spd * math.Pi / 180.0),
			AccelRadPerSec2: 10.0, TolRad: 0.035, IdTag: botconn.NextActionTag(),
		})
	})
	if err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	if math.Abs(ang) >= sdkCliffClearTurnDeg {
		clearSDKForwardLock(esn)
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
	if err := client.SetHeadAngle(hctx, &vectorpb.SetHeadAngleRequest{
		AngleRad:          float32(ang * math.Pi / 180.0),
		MaxSpeedRadPerSec: 10.0,
		AccelRadPerSec2:   10.0,
		DurationSec:       0.5,
		IdTag:             botconn.NextActionTag(),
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
	if err := client.SetLiftHeight(lctx, &vectorpb.SetLiftHeightRequest{
		HeightMm:          float32(mm),
		MaxSpeedRadPerSec: 10.0,
		AccelRadPerSec2:   10.0,
		DurationSec:       0.5,
		IdTag:             botconn.NextActionTag(),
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
	unlock := lockSDKWheelCommand(esn)
	defer unlock()
	bumpWheelGen(esn)
	sctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	if err := client.StopAllMotors(sctx); err != nil {
		fmt.Fprint(w, "error: "+err.Error())
		return
	}
	writeSDKJSON(w, map[string]interface{}{"ok": true, "stopped": true})
}
