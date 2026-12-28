package sdkapp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type shellCall struct{ ip, cmd string }

func fakeShell(calls *[]shellCall, out string, err error) robotShell {
	return func(_ context.Context, ip string, cmd string) (string, error) {
		*calls = append(*calls, shellCall{ip, cmd})
		return out, err
	}
}

func doBacklight(t *testing.T, method, query string, shell robotShell) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(method, "/api-sdk/backlight?"+query, nil)
	rec := httptest.NewRecorder()
	handleBacklightWith(rec, req, "00ab0001", "192.0.2.1", shell)
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %q", rec.Body.String())
	}
	return rec, body
}

func TestBacklightReadSendsOnlyTheReadCommand(t *testing.T) {
	var calls []shellCall
	rec, body := doBacklight(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, "10\n10\n", nil))
	if rec.Code != 200 || body["level"].(float64) != 10 || body["max"].(float64) != 20 {
		t.Fatalf("unexpected answer %d %v", rec.Code, body)
	}
	if len(calls) != 1 || calls[0].cmd != backlightReadCmd || calls[0].ip != "192.0.2.1" {
		t.Fatalf("unexpected robot commands %v", calls)
	}
}

func TestBacklightSetWritesBothSidesAndReportsWhatTheRobotSays(t *testing.T) {
	var calls []shellCall
	rec, body := doBacklight(t, http.MethodPost, "serial=00ab0001&level=0", fakeShell(&calls, "0\n0\n", nil))
	if rec.Code != 200 || body["level"].(float64) != 0 {
		t.Fatalf("unexpected answer %d %v", rec.Code, body)
	}
	want := "echo 0 > " + backlightLeftPath + " && echo 0 > " + backlightRightPath + " && " + backlightReadCmd
	if len(calls) != 1 || calls[0].cmd != want {
		t.Fatalf("unexpected robot commands %v", calls)
	}
	// One side stuck: the lower level is reported, not the requested one.
	_, body = doBacklight(t, http.MethodPost, "serial=00ab0001&level=12", fakeShell(&calls, "12\n3\n", nil))
	if body["level"].(float64) != 3 || body["left"].(float64) != 12 || body["right"].(float64) != 3 {
		t.Fatalf("unexpected answer %v", body)
	}
}

func TestBacklightRefusesBadLevelsBeforeTouchingTheRobot(t *testing.T) {
	for _, level := range []string{"-1", "21", "abc", "", "5;reboot", "5 && reboot", "1e1", "0x5"} {
		var calls []shellCall
		req := httptest.NewRequest(http.MethodPost, "/api-sdk/backlight", strings.NewReader(""))
		q := req.URL.Query()
		q.Set("serial", "00ab0001")
		q.Set("level", level)
		req.URL.RawQuery = q.Encode()
		rec := httptest.NewRecorder()
		handleBacklightWith(rec, req, "00ab0001", "192.0.2.1", fakeShell(&calls, "0\n0\n", nil))
		if rec.Code != http.StatusBadRequest || len(calls) != 0 {
			t.Fatalf("level %q: code %d, robot commands %v", level, rec.Code, calls)
		}
	}
}

func TestBacklightOtherMethodsAndFailures(t *testing.T) {
	var calls []shellCall
	rec, _ := doBacklight(t, http.MethodDelete, "serial=00ab0001", fakeShell(&calls, "", nil))
	if rec.Code != http.StatusMethodNotAllowed || len(calls) != 0 {
		t.Fatalf("DELETE: code %d calls %v", rec.Code, calls)
	}
	rec, body := doBacklight(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, "", errBacklightNoKey))
	if rec.Code != http.StatusServiceUnavailable || body["error"] != "robot_ssh_not_configured" {
		t.Fatalf("no key: %d %v", rec.Code, body)
	}
	rec, body = doBacklight(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, "", errors.New("dial tcp: timeout")))
	if rec.Code != http.StatusBadGateway || body["error"] != "robot_ssh_failed" {
		t.Fatalf("ssh failure: %d %v", rec.Code, body)
	}
	for _, out := range []string{"", "10", "10 10 10", "ten ten", "-1 4", "999 1"} {
		rec, body = doBacklight(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, out, nil))
		if rec.Code != http.StatusBadGateway || body["ok"] != false {
			t.Fatalf("output %q: %d %v", out, rec.Code, body)
		}
	}
}

func TestBacklightSetCmdRange(t *testing.T) {
	for _, level := range []int{-1, 21, 1000} {
		if _, err := backlightSetCmd(level); err == nil {
			t.Fatalf("level %d accepted", level)
		}
	}
	for _, level := range []int{0, 10, 20} {
		if _, err := backlightSetCmd(level); err != nil {
			t.Fatalf("level %d refused: %v", level, err)
		}
	}
}

func TestRobotSettingsRequireConfiguredSSHAndAuthentication(t *testing.T) {
	for _, endpoint := range []struct {
		path string
		call http.HandlerFunc
	}{
		{"/api-sdk/backlight", handleBacklight},
		{"/api-sdk/mic_mute", handleMicMute},
	} {
		t.Run(endpoint.path, func(t *testing.T) {
			t.Setenv("ROBOT_SSH_KEY_PATH", "key-for-test")
			t.Setenv("ROBOT_SSH_KNOWN_HOSTS", "")
			req := httptest.NewRequest(http.MethodGet, endpoint.path+"?serial=00ab0001", nil)
			rec := httptest.NewRecorder()
			endpoint.call(rec, req)
			if rec.Code != http.StatusNotFound {
				t.Fatalf("missing host-key configuration returned %d", rec.Code)
			}
			t.Setenv("ROBOT_SSH_KNOWN_HOSTS", "known-hosts-for-test")
			rec = httptest.NewRecorder()
			endpoint.call(rec, req)
			if rec.Code != http.StatusUnauthorized {
				t.Fatalf("unauthenticated read returned %d", rec.Code)
			}
		})
	}
}
