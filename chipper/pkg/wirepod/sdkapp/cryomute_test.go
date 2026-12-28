package sdkapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

type cryoCall struct {
	ip        string
	port      int
	pathQuery string
}

func resetCryoTestGate(t *testing.T) {
	t.Helper()
	t.Setenv("WIREPOD_CRYOSLEEP", "1")
	tmp := filepath.Join(t.TempDir(), "cryoMute.json")
	cryoGateMu.Lock()
	cryoMutedESNs = make(map[string]bool)
	cryoLoaded = true
	cryoLoadErr = nil
	cryoStatePath = tmp
	cryoGateMu.Unlock()
}

func doCryoMute(t *testing.T, method, query string, getter consoleGetter) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(method, "/api-sdk/cryo_mute?"+query, nil)
	rec := httptest.NewRecorder()
	handleCryoMuteWith(rec, req, "00ab0001", "192.0.2.1", getter)
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %q", rec.Body.String())
	}
	return rec, body
}

func TestCryoMuteGetTruthTable(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)

	cases := []struct {
		pod      bool
		answers  map[string]string
		wantMute bool
		wantBot  bool
	}{
		{false, map[string]string{"SuppressTriggerResponse": "false<br>\n", "MicData_ForceDisableMicDataProc": "false<br>\n", "RespondsToTriggerWord": "true<br>\n", "SleepCycleForceSleep": "false<br>\n"}, false, false},
		{true, map[string]string{"SuppressTriggerResponse": "true<br>\n", "MicData_ForceDisableMicDataProc": "true<br>\n", "RespondsToTriggerWord": "false<br>\n", "SleepCycleForceSleep": "true<br>\n"}, true, true},
		// If robot rebooted and lost RAM consolevars while pod kept gate, report unmuted so HA drift guard re-applies.
		{true, map[string]string{"SuppressTriggerResponse": "false<br>", "MicData_ForceDisableMicDataProc": "false<br>", "RespondsToTriggerWord": "true<br>", "SleepCycleForceSleep": "false<br>"}, false, false},
		// Partial robot flags do not claim robot_muted=true.
		{true, map[string]string{"SuppressTriggerResponse": "true<br>", "MicData_ForceDisableMicDataProc": "false<br>", "RespondsToTriggerWord": "false<br>", "SleepCycleForceSleep": "true<br>"}, false, false},
		{true, map[string]string{"SuppressTriggerResponse": "true<br>", "MicData_ForceDisableMicDataProc": "true<br>", "RespondsToTriggerWord": "true<br>", "SleepCycleForceSleep": "true<br>"}, false, false},
		{true, map[string]string{"SuppressTriggerResponse": "true<br>", "MicData_ForceDisableMicDataProc": "true<br>", "RespondsToTriggerWord": "false<br>", "SleepCycleForceSleep": "false<br>"}, false, false},
		// If pod restarted without gate while robot still holds RAM vars, muted=false triggers drift guard.
		{false, map[string]string{"SuppressTriggerResponse": "true<br>", "MicData_ForceDisableMicDataProc": "true<br>", "RespondsToTriggerWord": "false<br>", "SleepCycleForceSleep": "true<br>"}, false, true},
	}
	for _, c := range cases {
		setPodCryoMuted("00ab0001", c.pod)
		var calls []cryoCall
		getter := func(_ context.Context, ip string, port int, pq string) (int, string, error) {
			calls = append(calls, cryoCall{ip, port, pq})
			for k, v := range c.answers {
				if strings.Contains(pq, "key="+k) {
					return http.StatusOK, v, nil
				}
			}
			return http.StatusNotFound, "", nil
		}
		rec, body := doCryoMute(t, http.MethodGet, "serial=00ab0001", getter)
		if rec.Code != http.StatusOK || body["ok"] != true || body["muted"] != c.wantMute ||
			body["pod_gated"] != c.pod || body["robot_muted"] != c.wantBot {
			t.Fatalf("pod=%v: unexpected %d %v", c.pod, rec.Code, body)
		}
		if len(calls) != 4 {
			t.Fatalf("expected 4 consolevarget calls, got %v", calls)
		}
		for _, cl := range calls {
			if !strings.HasPrefix(cl.pathQuery, "/consolevarget?key=") || cl.ip != "192.0.2.1" {
				t.Fatalf("read altered or wrong target: %v", cl)
			}
		}
	}
}

func TestCryoMutePostSequencesAndQueryOrder(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)

	var calls []cryoCall
	echoGetter := func(_ context.Context, ip string, port int, pq string) (int, string, error) {
		calls = append(calls, cryoCall{ip, port, pq})
		if strings.HasPrefix(pq, "/consolevarset?") {
			if i := strings.Index(pq, "&value="); i >= 0 {
				return http.StatusOK, pq[i+7:] + "<br>\n", nil
			}
		}
		return http.StatusOK, "", nil
	}

	rec, body := doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=true", echoGetter)
	if rec.Code != http.StatusOK || body["muted"] != true || body["pod_gated"] != true || body["robot_muted"] != true {
		t.Fatalf("mute failed: %d %v", rec.Code, body)
	}
	if !IsCryoMuted("00AB0001") || !IsCryoMuted("vic:00ab0001") {
		t.Fatalf("pod gate not armed for normalized ESN")
	}
	wantMute := []cryoCall{
		{"192.0.2.1", 8889, "/consolevarset?key=SuppressTriggerResponse&value=true"},
		{"192.0.2.1", 8889, "/consolevarset?key=MicData_ForceDisableMicDataProc&value=true"},
		{"192.0.2.1", 8888, "/consolevarset?key=RespondsToTriggerWord&value=false"},
		{"192.0.2.1", 8889, "/consolefunccall?func=SetAudioParameter&args=Robot_Vic_Volume_Master+0.0"},
		{"192.0.2.1", 8889, "/consolefunccall?func=StopAllAudioEvents"},
		{"192.0.2.1", 8888, "/consolevarset?key=SleepCycleForceSleep&value=true"},
	}
	if len(calls) != len(wantMute) {
		t.Fatalf("mute calls count %d != %d: %v", len(calls), len(wantMute), calls)
	}
	for i := range wantMute {
		if calls[i] != wantMute[i] {
			t.Fatalf("mute call[%d] = %v, want %v", i, calls[i], wantMute[i])
		}
	}

	calls = nil
	rec, body = doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=false", echoGetter)
	if rec.Code != http.StatusOK || body["muted"] != false || body["pod_gated"] != false || body["robot_muted"] != false {
		t.Fatalf("unmute failed: %d %v", rec.Code, body)
	}
	if IsCryoMuted("00ab0001") || IsCryoMuted("vic:00ab0001") {
		t.Fatalf("pod gate still armed after unmute")
	}
	wantUnmute := []cryoCall{
		{"192.0.2.1", 8888, "/consolevarset?key=SleepCycleForceSleep&value=false"},
		{"192.0.2.1", 8889, "/consolevarset?key=MicData_ForceDisableMicDataProc&value=false"},
		{"192.0.2.1", 8889, "/consolevarset?key=SuppressTriggerResponse&value=false"},
		{"192.0.2.1", 8888, "/consolevarset?key=RespondsToTriggerWord&value=true"},
		{"192.0.2.1", 8889, "/consolefunccall?func=SetAudioParameter&args=Robot_Vic_Volume_Master+1.0"},
	}
	if len(calls) != len(wantUnmute) {
		t.Fatalf("unmute calls count %d != %d: %v", len(calls), len(wantUnmute), calls)
	}
	for i := range wantUnmute {
		if calls[i] != wantUnmute[i] {
			t.Fatalf("unmute call[%d] = %v, want %v", i, calls[i], wantUnmute[i])
		}
	}
}

func TestCryoMuteRejectsBadValuesAndMethodsBeforeActing(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)

	for _, bad := range []string{"", "1", "yes", "TRUE", "on", "true;reboot"} {
		called := false
		getter := func(_ context.Context, _ string, _ int, _ string) (int, string, error) {
			called = true
			return http.StatusOK, "true<br>", nil
		}
		rec, body := doCryoMute(t, http.MethodPost, "serial=00ab0001&muted="+url.QueryEscape(bad), getter)
		if rec.Code != http.StatusBadRequest || body["ok"] != false || called || IsCryoMuted("00ab0001") {
			t.Fatalf("muted=%q: code=%d called=%v pod=%v", bad, rec.Code, called, IsCryoMuted("00ab0001"))
		}
	}
	called := false
	rec, _ := doCryoMute(t, http.MethodDelete, "serial=00ab0001", func(_ context.Context, _ string, _ int, _ string) (int, string, error) {
		called = true
		return http.StatusOK, "", nil
	})
	if rec.Code != http.StatusMethodNotAllowed || called {
		t.Fatalf("DELETE: code=%d called=%v", rec.Code, called)
	}
}

func TestCryoMuteFailurePreservesPodGateAndRejectsBadAnswers(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)

	netFail := func(_ context.Context, _ string, _ int, _ string) (int, string, error) {
		return 0, "", errors.New("dial tcp: timeout")
	}
	rec, body := doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=true", netFail)
	if rec.Code != http.StatusBadGateway || body["error"] != "robot_console_failed" || body["pod_gated"] != true || !IsCryoMuted("00ab0001") {
		t.Fatalf("netFail post: %d %v", rec.Code, body)
	}

	rec, body = doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=false", netFail)
	if rec.Code != http.StatusBadGateway || body["pod_gated"] != true || !IsCryoMuted("00ab0001") {
		t.Fatalf("failed unmute must preserve the gate: %d %v", rec.Code, body)
	}

	varReject := func(_ context.Context, _ string, _ int, _ string) (int, string, error) {
		return http.StatusOK, "Variable not found<br>", nil
	}
	rec, body = doCryoMute(t, http.MethodGet, "serial=00ab0001", varReject)
	if rec.Code != http.StatusBadGateway || body["error"] != "robot_answer_not_understood" {
		t.Fatalf("bad var: %d %v", rec.Code, body)
	}

	funcReject := func(_ context.Context, _ string, _ int, pq string) (int, string, error) {
		if strings.HasPrefix(pq, "/consolevarset?") {
			return http.StatusOK, pq[strings.Index(pq, "&value=")+7:] + "<br>", nil
		}
		return http.StatusOK, "Invalid Arguments, expected 'foo'", nil
	}
	rec, body = doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=true", funcReject)
	if rec.Code != http.StatusBadGateway || body["error"] != "robot_answer_not_understood" {
		t.Fatalf("bad func: %d %v", rec.Code, body)
	}
}

func TestHTTPConsoleGetAgainstLoopbackServer(t *testing.T) {
	var gotURI string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotURI = r.RequestURI
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("false<br>\n"))
	}))
	defer srv.Close()

	u, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(u.Port())
	if err != nil {
		t.Fatal(err)
	}
	code, body, err := httpConsoleGet(context.Background(), u.Hostname(), port, "/consolevarget?key=SuppressTriggerResponse")
	if err != nil || code != http.StatusOK || strings.TrimSpace(body) != "false<br>" ||
		gotURI != "/consolevarget?key=SuppressTriggerResponse" {
		t.Fatalf("code=%d err=%v body=%q uri=%q", code, err, body, gotURI)
	}
}

func TestCryoMutePersistsAndReloadsFromDisk(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)

	cryoGateMu.Lock()
	cryoLoaded = false
	cryoGateMu.Unlock()

	echoGetter := func(_ context.Context, _ string, _ int, pq string) (int, string, error) {
		if i := strings.Index(pq, "&value="); i >= 0 {
			return http.StatusOK, pq[i+7:] + "<br>", nil
		}
		return http.StatusOK, "", nil
	}
	rec, _ := doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=true", echoGetter)
	if rec.Code != http.StatusOK || !IsCryoMuted("00ab0001") {
		t.Fatalf("enable failed: %d", rec.Code)
	}

	// Wipe in-memory state to simulate wire-pod restart while Cryosleep is active.
	cryoGateMu.Lock()
	cryoMutedESNs = make(map[string]bool)
	cryoLoaded = false
	cryoGateMu.Unlock()

	if !IsCryoMuted("00ab0001") {
		t.Fatalf("expected persisted gate to reload after restart")
	}

	rec, _ = doCryoMute(t, http.MethodPost, "serial=00ab0001&muted=false", echoGetter)
	if rec.Code != http.StatusOK || IsCryoMuted("00ab0001") {
		t.Fatalf("disable failed: %d", rec.Code)
	}
	cryoGateMu.Lock()
	cryoMutedESNs = make(map[string]bool)
	cryoLoaded = false
	cryoGateMu.Unlock()
	if IsCryoMuted("00ab0001") {
		t.Fatalf("expected cleared gate to stay cleared after restart")
	}
}

func TestCryoReconcileReappliesConsoleAfterRobotReboot(t *testing.T) {
	resetCryoTestGate(t)
	defer resetCryoTestGate(t)

	setPodCryoMuted("00ab0001", true)
	var writes []cryoCall
	robotRebootedGetter := func(_ context.Context, ip string, port int, pq string) (int, string, error) {
		if strings.HasPrefix(pq, "/consolevarget?") {
			val := "false<br>"
			if strings.Contains(pq, "RespondsToTriggerWord") {
				val = "true<br>"
			}
			return http.StatusOK, val, nil
		}
		writes = append(writes, cryoCall{ip, port, pq})
		if i := strings.Index(pq, "&value="); i >= 0 {
			return http.StatusOK, pq[i+7:] + "<br>", nil
		}
		return http.StatusOK, "", nil
	}
	reconcileCryoOnce(context.Background(), func(esn string) (string, error) {
		if esn == "00ab0001" {
			return "192.0.2.1", nil
		}
		return "", errors.New("not found")
	}, robotRebootedGetter)
	if len(writes) != len(cryoMuteSteps) {
		t.Fatalf("expected %d re-mute calls after reboot, got %d (%v)", len(cryoMuteSteps), len(writes), writes)
	}

	writes = nil
	alreadyMutedGetter := func(_ context.Context, ip string, port int, pq string) (int, string, error) {
		if strings.HasPrefix(pq, "/consolevarget?") {
			val := "true<br>"
			if strings.Contains(pq, "RespondsToTriggerWord") {
				val = "false<br>"
			}
			return http.StatusOK, val, nil
		}
		writes = append(writes, cryoCall{ip, port, pq})
		return http.StatusOK, "", nil
	}
	reconcileCryoOnce(context.Background(), func(string) (string, error) { return "192.0.2.1", nil }, alreadyMutedGetter)
	if len(writes) != 0 {
		t.Fatalf("expected no writes when robot already muted, got %v", writes)
	}
}

func TestCryosleepRoutes(t *testing.T) {
	resetCryoTestGate(t)
	const esn = "00ab0001"
	t.Setenv("WIREPOD_CRYOSLEEP", "0")
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/cryo_mute?serial="+esn+"&muted=true", nil)
	rec := httptest.NewRecorder()
	handleCryoMute(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("disabled endpoint returned %d", rec.Code)
	}

	t.Setenv("WIREPOD_CRYOSLEEP", "1")
	rec = httptest.NewRecorder()
	handleCryoMute(rec, req)
	if rec.Code != http.StatusUnauthorized || IsCryoMuted(esn) {
		t.Fatalf("unauthenticated endpoint returned %d, gate=%v", rec.Code, IsCryoMuted(esn))
	}

	cameraContext, cancelCamera := context.WithCancel(context.Background())
	defer cancelCamera()
	robot := &Robot{ESN: esn, camFeed: &camFeed{cancel: cancelCamera}}
	robotsMu.Lock()
	robots[esn] = robot
	robotsMu.Unlock()
	t.Cleanup(func() {
		robotsMu.Lock()
		delete(robots, esn)
		robotsMu.Unlock()
	})

	if err := setPodCryoMuted(esn, true); err != nil {
		t.Fatal(err)
	}
	if cameraContext.Err() == nil {
		t.Fatal("existing camera feed was left running")
	}
	frames, unsubscribe := robot.subscribeCam()
	defer unsubscribe()
	if _, open := <-frames; open {
		t.Fatal("camera subscription was opened during Cryosleep")
	}

	req = httptest.NewRequest(http.MethodGet, "/cam-stream?serial="+esn, nil)
	rec = httptest.NewRecorder()
	camStreamHandler(rec, req)
	if rec.Code != http.StatusLocked {
		t.Fatalf("camera returned %d", rec.Code)
	}

	req = httptest.NewRequest(http.MethodPost, "/api-sdk/trigger_wake_word?serial="+esn, nil)
	rec = httptest.NewRecorder()
	SdkapiHandler(rec, req)
	if rec.Code != http.StatusLocked {
		t.Fatalf("trigger_wake_word returned %d", rec.Code)
	}
}
