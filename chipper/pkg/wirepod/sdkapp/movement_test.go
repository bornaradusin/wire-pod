package sdkapp

import (
	"context"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fforchino/vector-go-sdk/pkg/vectorpb"
	"github.com/kercre123/wire-pod/chipper/pkg/botconn"
)

type fakeSDKMotionClient struct {
	mu           sync.Mutex
	state        *vectorpb.RobotState
	stateErr     error
	wheelCalls   []*vectorpb.DriveWheelsRequest
	driveCalls   []*vectorpb.DriveStraightRequest
	turnCalls    []*vectorpb.TurnInPlaceRequest
	headCalls    []*vectorpb.SetHeadAngleRequest
	liftCalls    []*vectorpb.SetLiftHeightRequest
	stopAllCount int
}

func (f *fakeSDKMotionClient) SampleRobotState(ctx context.Context) (*vectorpb.RobotState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.stateErr != nil {
		return nil, f.stateErr
	}
	return f.state, nil
}

func (f *fakeSDKMotionClient) DriveWheels(ctx context.Context, req *vectorpb.DriveWheelsRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.wheelCalls = append(f.wheelCalls, req)
	return nil
}

func (f *fakeSDKMotionClient) DriveStraight(ctx context.Context, req *vectorpb.DriveStraightRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.driveCalls = append(f.driveCalls, req)
	return nil
}

func (f *fakeSDKMotionClient) TurnInPlace(ctx context.Context, req *vectorpb.TurnInPlaceRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.turnCalls = append(f.turnCalls, req)
	return nil
}

func (f *fakeSDKMotionClient) SetHeadAngle(ctx context.Context, req *vectorpb.SetHeadAngleRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.headCalls = append(f.headCalls, req)
	return nil
}

func (f *fakeSDKMotionClient) SetLiftHeight(ctx context.Context, req *vectorpb.SetLiftHeightRequest) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.liftCalls = append(f.liftCalls, req)
	return nil
}

func (f *fakeSDKMotionClient) StopAllMotors(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stopAllCount++
	return nil
}

func (f *fakeSDKMotionClient) stops() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopAllCount
}

func TestMoveWheelsAutoStopAndClamp(t *testing.T) {
	client := &fakeSDKMotionClient{
		state: &vectorpb.RobotState{Status: 0, ProxData: &vectorpb.ProxData{DistanceMm: 500}},
	}
	req := httptest.NewRequest(http.MethodGet, "/api-sdk/move_wheels?serial=00ab0001&lspeed=350&rspeed=-350&duration_ms=50", nil)
	rec := httptest.NewRecorder()
	handleMoveWheelsWithClient(rec, req, "00ab0001", context.Background(), client)
	body := rec.Body.String()
	var out map[string]interface{}
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		t.Fatalf("expected JSON, got %q: %v", body, err)
	}
	if out["lw"] != 200.0 || out["rw"] != -200.0 || out["duration_ms"] != 50.0 {
		t.Fatalf("unexpected clamped move_wheels payload: %+v", out)
	}
	time.Sleep(110 * time.Millisecond)
	if client.stops() != 1 {
		t.Fatalf("expected 1 auto-stop call after duration_ms=50, got %d", client.stops())
	}
}

func TestDriveStraightToFFailClosedAndStandoff(t *testing.T) {
	client := &fakeSDKMotionClient{
		state: &vectorpb.RobotState{Status: 0, ProxData: &vectorpb.ProxData{DistanceMm: 500, IsLiftInFov: true}},
	}
	req := httptest.NewRequest(http.MethodGet, "/api-sdk/drive_straight?serial=00ab0001&dist_mm=120", nil)
	rec := httptest.NewRecorder()
	handleDriveStraightWithClient(rec, req, context.Background(), client)
	if !strings.Contains(rec.Body.String(), "prox_occluded_lift_in_fov") {
		t.Fatalf("expected prox_occluded_lift_in_fov refusal, got %q", rec.Body.String())
	}

	// allow_occluded_tof=true opts in cleanly
	reqOpt := httptest.NewRequest(http.MethodGet, "/api-sdk/drive_straight?serial=00ab0001&dist_mm=120&allow_occluded_tof=true", nil)
	recOpt := httptest.NewRecorder()
	handleDriveStraightWithClient(recOpt, reqOpt, context.Background(), client)
	if !strings.Contains(recOpt.Body.String(), `"ok":true`) {
		t.Fatalf("expected allow_occluded_tof=true success, got %q", recOpt.Body.String())
	}

	// Obstacle at 180mm trims 220mm drive down to 100mm (80mm standoff)
	client.state = &vectorpb.RobotState{Status: 0, ProxData: &vectorpb.ProxData{DistanceMm: 180, FoundObject: true}}
	reqTrim := httptest.NewRequest(http.MethodGet, "/api-sdk/drive_straight?serial=00ab0001&dist_mm=220", nil)
	recTrim := httptest.NewRecorder()
	handleDriveStraightWithClient(recTrim, reqTrim, context.Background(), client)
	var trimmed map[string]interface{}
	if err := json.Unmarshal(recTrim.Body.Bytes(), &trimmed); err != nil {
		t.Fatalf("json parse err: %v (%s)", err, recTrim.Body.String())
	}
	if trimmed["dist_mm"] != 100.0 || trimmed["trimmed"] != true {
		t.Fatalf("expected dist_mm=100 trimmed=true, got %+v", trimmed)
	}
}

func TestTurnHeadLiftAndStopEndpoints(t *testing.T) {
	client := &fakeSDKMotionClient{
		state: &vectorpb.RobotState{Status: sdkStatusOnCharger, ProxData: &vectorpb.ProxData{DistanceMm: 500}},
	}
	// On charger: turn refused, head/lift allowed
	recTurn := httptest.NewRecorder()
	handleTurnInPlaceWithClient(recTurn, httptest.NewRequest(http.MethodGet, "/api-sdk/turn_in_place?serial=00ab0001&angle_deg=90", nil), context.Background(), client)
	if !strings.Contains(recTurn.Body.String(), "on_charger") {
		t.Fatalf("expected on_charger turn refusal, got %q", recTurn.Body.String())
	}

	client.state.Status = 0
	recTurnOK := httptest.NewRecorder()
	handleTurnInPlaceWithClient(recTurnOK, httptest.NewRequest(http.MethodGet, "/api-sdk/turn_in_place?serial=00ab0001&angle_deg=720", nil), context.Background(), client)
	if !strings.Contains(recTurnOK.Body.String(), `"angle_deg":360`) {
		t.Fatalf("expected clamped angle_deg=360, got %q", recTurnOK.Body.String())
	}

	recHead := httptest.NewRecorder()
	handleSetHeadAngleWithClient(recHead, httptest.NewRequest(http.MethodGet, "/api-sdk/set_head_angle?serial=00ab0001&angle_deg=-50", nil), context.Background(), client)
	if !strings.Contains(recHead.Body.String(), `"angle_deg":-22`) {
		t.Fatalf("expected clamped angle_deg=-22, got %q", recHead.Body.String())
	}

	recLift := httptest.NewRecorder()
	handleSetLiftHeightWithClient(recLift, httptest.NewRequest(http.MethodGet, "/api-sdk/set_lift_height?serial=00ab0001&height_pct=50", nil), context.Background(), client)
	if len(client.liftCalls) != 1 || math.Abs(float64(client.liftCalls[0].HeightMm)-62.0) > 1e-3 {
		t.Fatalf("expected lift height 62mm, got %+v", client.liftCalls)
	}

	recStop := httptest.NewRecorder()
	handleStopMotorsWithClient(recStop, httptest.NewRequest(http.MethodGet, "/api-sdk/stop_motors?serial=00ab0001", nil), "00ab0001", context.Background(), client)
	if !strings.Contains(recStop.Body.String(), `"stopped":true`) || client.stops() != 1 {
		t.Fatalf("stop_motors failed: %q stops=%d", recStop.Body.String(), client.stops())
	}
}

func TestMoveWheelsMidMotionCliffAbortLockoutAndReverseEscape(t *testing.T) {
	client := &fakeSDKMotionClient{
		state: &vectorpb.RobotState{Status: 0, ProxData: &vectorpb.ProxData{DistanceMm: 500}},
	}
	// Start long manual forward move_wheels (1000 ms); flip cliff bit mid-motion at 25 ms.
	t0 := time.Now()
	req := httptest.NewRequest(http.MethodGet, "/api-sdk/move_wheels?serial=00ab0002&lspeed=140&rspeed=140&duration_ms=1000", nil)
	rec := httptest.NewRecorder()
	handleMoveWheelsWithClient(rec, req, "00ab0002", context.Background(), client)
	if !strings.Contains(rec.Body.String(), `"ok":true`) {
		t.Fatalf("unexpected start resp: %q", rec.Body.String())
	}
	time.Sleep(25 * time.Millisecond)
	client.mu.Lock()
	client.state = &vectorpb.RobotState{Status: sdkStatusCliffDetected, ProxData: &vectorpb.ProxData{DistanceMm: 500}}
	client.mu.Unlock()
	deadline := time.Now().Add(200 * time.Millisecond)
	for client.stops() == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if client.stops() != 1 {
		t.Fatalf("expected rapid cliff auto-stop, got stops=%d after %v", client.stops(), time.Since(t0))
	}
	// Forward retry must be refused with cliff_lockout while clear=true on safe reverse >= 30 mm lifts it.
	recFwd := httptest.NewRequest(http.MethodGet, "/api-sdk/move_wheels?serial=00ab0002&lspeed=140&rspeed=140", nil)
	wFwd := httptest.NewRecorder()
	handleMoveWheelsWithClient(wFwd, recFwd, "00ab0002", context.Background(), client)
	if !strings.Contains(wFwd.Body.String(), "cliff_lockout") {
		t.Fatalf("expected cliff_lockout refusal on forward retry, got %q", wFwd.Body.String())
	}
	// Pure reverse from cliff (clearing after 15 ms) is allowed and unlocks once >= 30 mm (e.g. -100 mmps * 400 ms = 40 mm).
	wRev := httptest.NewRecorder()
	reqRev := httptest.NewRequest(http.MethodGet, "/api-sdk/move_wheels?serial=00ab0002&lspeed=-100&rspeed=-100&duration_ms=400", nil)
	handleMoveWheelsWithClient(wRev, reqRev, "00ab0002", context.Background(), client)
	if !strings.Contains(wRev.Body.String(), `"ok":true`) {
		t.Fatalf("expected pure reverse escape allowed from cliff, got %q", wRev.Body.String())
	}
	time.Sleep(30 * time.Millisecond)
	client.mu.Lock()
	client.state = &vectorpb.RobotState{Status: 0, ProxData: &vectorpb.ProxData{DistanceMm: 500}}
	client.mu.Unlock()
	time.Sleep(420 * time.Millisecond)
	if why := botconn.WheelForwardLock("00ab0002"); why != "" {
		t.Fatalf("expected lockout cleared after clean >=30mm reverse, still %q", why)
	}
}

func TestMotionHandlersPopulateValidDistinctActionTags(t *testing.T) {
	client := &fakeSDKMotionClient{
		state: &vectorpb.RobotState{Status: 0, ProxData: &vectorpb.ProxData{DistanceMm: 500}},
	}
	recDrive := httptest.NewRecorder()
	handleDriveStraightWithClient(recDrive, httptest.NewRequest(http.MethodGet, "/api-sdk/drive_straight?serial=00ab0001&dist_mm=50", nil), context.Background(), client)
	recTurn := httptest.NewRecorder()
	handleTurnInPlaceWithClient(recTurn, httptest.NewRequest(http.MethodGet, "/api-sdk/turn_in_place?serial=00ab0001&angle_deg=45", nil), context.Background(), client)
	recHead := httptest.NewRecorder()
	handleSetHeadAngleWithClient(recHead, httptest.NewRequest(http.MethodGet, "/api-sdk/set_head_angle?serial=00ab0001&angle_deg=15", nil), context.Background(), client)
	recLift := httptest.NewRecorder()
	handleSetLiftHeightWithClient(recLift, httptest.NewRequest(http.MethodGet, "/api-sdk/set_lift_height?serial=00ab0001&height_pct=25", nil), context.Background(), client)

	if len(client.driveCalls) != 1 || len(client.turnCalls) != 1 || len(client.headCalls) != 1 || len(client.liftCalls) != 1 {
		t.Fatal("not every motion reached the firmware client")
	}
	tags := []int32{client.driveCalls[0].IdTag, client.turnCalls[0].IdTag, client.headCalls[0].IdTag, client.liftCalls[0].IdTag}
	first, last := int32(vectorpb.ActionTagConstants_FIRST_SDK_TAG), int32(vectorpb.ActionTagConstants_LAST_SDK_TAG)
	seen := make(map[int32]bool)
	for _, tag := range tags {
		if tag < first || tag > last || seen[tag] {
			t.Fatalf("invalid or reused SDK action tag %d in %v", tag, tags)
		}
		seen[tag] = true
	}
}

func TestSDKMotionRoutesRequireOptInAndAuthentication(t *testing.T) {
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/drive_straight?serial=00ab0001&dist_mm=120", nil)
	t.Setenv("WIREPOD_SAFE_MOTION", "")
	rec := httptest.NewRecorder()
	SdkapiHandler(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled route returned %d", rec.Code)
	}
	t.Setenv("WIREPOD_SAFE_MOTION", "1")
	rec = httptest.NewRecorder()
	SdkapiHandler(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated route returned %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	req.Method = http.MethodGet
	SdkapiHandler(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("unsafe method returned %d", rec.Code)
	}
}

func TestSDKMotionRejectsFirmwareActionFailure(t *testing.T) {
	status := &vectorpb.ResponseStatus{Code: vectorpb.ResponseStatus_OK}
	result := &vectorpb.ActionResult{Code: vectorpb.ActionResult_ACTION_RESULT_RUNNING}
	if err := checkSDKMotionResponse(status, result, nil); err == nil {
		t.Fatal("a non-success robot action was reported as complete")
	}
}

type stalledSDKStateStream struct{ *fakeSDKMotionClient }

func (s stalledSDKStateStream) OpenRobotStateStream(ctx context.Context) (func() (*vectorpb.RobotState, error), error) {
	return func() (*vectorpb.RobotState, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}, nil
}

func (s stalledSDKStateStream) DriveStraight(ctx context.Context, _ *vectorpb.DriveStraightRequest) error {
	<-ctx.Done()
	return ctx.Err()
}

func TestStalledTelemetryStopsTimedWheelsAndStraightDrive(t *testing.T) {
	for _, route := range []string{"drive_straight", "move_wheels"} {
		t.Run(route, func(t *testing.T) {
			client := stalledSDKStateStream{&fakeSDKMotionClient{
				state: &vectorpb.RobotState{ProxData: &vectorpb.ProxData{DistanceMm: 500}},
			}}
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			req := httptest.NewRequest(http.MethodGet, "/api-sdk/"+route+"?serial=00cc0042&dist_mm=100&lw=100&rw=100&duration_ms=3000", nil)
			rec := httptest.NewRecorder()
			if route == "drive_straight" {
				handleDriveStraightWithClient(rec, req, ctx, client)
				if !strings.Contains(rec.Body.String(), "robot_state_unavailable") {
					t.Fatalf("drive continued without telemetry: %s", rec.Body)
				}
			} else {
				handleMoveWheelsWithClient(rec, req, "00cc0042", ctx, client)
				deadline := time.After(time.Second)
				tick := time.NewTicker(10 * time.Millisecond)
				defer tick.Stop()
				for client.stops() == 0 {
					select {
					case <-deadline:
						t.Fatal("timed wheels did not stop promptly after telemetry stalled")
					case <-tick.C:
					}
				}
			}
			if client.stops() != 1 {
				t.Fatalf("stop calls = %d", client.stops())
			}
		})
	}
}
