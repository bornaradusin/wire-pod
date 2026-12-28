package sdkapp

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func doMicMute(t *testing.T, method, query string, shell robotShell) (*httptest.ResponseRecorder, map[string]interface{}) {
	t.Helper()
	req := httptest.NewRequest(method, "/api-sdk/mic_mute?"+query, nil)
	rec := httptest.NewRecorder()
	handleMicMuteWith(rec, req, "00ab0001", "192.0.2.1", shell)
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("answer is not JSON: %q", rec.Body.String())
	}
	return rec, body
}

func TestMicMuteReadSendsOnlyTheReadCommand(t *testing.T) {
	for out, want := range map[string]bool{"muted\n": true, "live\n": false} {
		var calls []shellCall
		rec, body := doMicMute(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, out, nil))
		if rec.Code != 200 || body["muted"] != want || body["restarting"] != false {
			t.Fatalf("output %q: unexpected answer %d %v", out, rec.Code, body)
		}
		if len(calls) != 1 || calls[0].cmd != micMuteReadCmd || calls[0].ip != "192.0.2.1" {
			t.Fatalf("unexpected robot commands %v", calls)
		}
	}
	for _, word := range []string{"touch", "rm ", "systemctl", "chown", "chmod"} {
		if strings.Contains(micMuteReadCmd, word) {
			t.Fatalf("the read command can change the robot: contains %q", word)
		}
	}
}

func TestMicMuteSetSendsTheMatchingCommand(t *testing.T) {
	cases := []struct {
		query, out, cmd   string
		muted, restarting bool
	}{
		{"muted=true", "muted restarting\n", micMuteOnCmd, true, true},
		{"muted=true", "muted\n", micMuteOnCmd, true, false},
		{"muted=false", "live restarting\n", micMuteOffCmd, false, true},
		{"muted=false", "live\n", micMuteOffCmd, false, false},
	}
	for _, c := range cases {
		var calls []shellCall
		rec, body := doMicMute(t, http.MethodPost, "serial=00ab0001&"+c.query, fakeShell(&calls, c.out, nil))
		if rec.Code != 200 || body["muted"] != c.muted || body["restarting"] != c.restarting {
			t.Fatalf("%s / %q: unexpected answer %d %v", c.query, c.out, rec.Code, body)
		}
		if len(calls) != 1 || calls[0].cmd != c.cmd {
			t.Fatalf("%s: unexpected robot commands %v", c.query, calls)
		}
	}
}

func TestMicMuteRefusesBadValuesBeforeTouchingTheRobot(t *testing.T) {
	for _, value := range []string{"", "yes", "1", "TRUE", "on", "true;reboot", "true && reboot", "false x"} {
		var calls []shellCall
		req := httptest.NewRequest(http.MethodPost, "/api-sdk/mic_mute", nil)
		q := req.URL.Query()
		q.Set("serial", "00ab0001")
		q.Set("muted", value)
		req.URL.RawQuery = q.Encode()
		rec := httptest.NewRecorder()
		handleMicMuteWith(rec, req, "00ab0001", "192.0.2.1", fakeShell(&calls, "muted\n", nil))
		if rec.Code != http.StatusBadRequest || len(calls) != 0 {
			t.Fatalf("muted=%q: code %d, robot commands %v", value, rec.Code, calls)
		}
	}
}

func TestMicMuteAnswersThatDoNotFitAreRefused(t *testing.T) {
	cases := []struct{ method, query, out string }{
		{http.MethodPost, "muted=true", "live\n"},            // asked to mute, robot says live
		{http.MethodPost, "muted=false", "muted restarting"}, // asked to unmute, robot says muted
		{http.MethodGet, "", "muted restarting"},             // a read never restarts
		{http.MethodGet, "", "live restart_failed"},
		{http.MethodGet, "", ""},
		{http.MethodGet, "", "mute"},
		{http.MethodGet, "", "muted muted"},
		{http.MethodGet, "", "live restarting extra"},
	}
	for _, c := range cases {
		var calls []shellCall
		rec, body := doMicMute(t, c.method, "serial=00ab0001&"+c.query, fakeShell(&calls, c.out, nil))
		if rec.Code != http.StatusBadGateway || body["error"] != "robot_answer_not_understood" {
			t.Fatalf("%s %s %q: %d %v", c.method, c.query, c.out, rec.Code, body)
		}
	}
}

func TestMicMuteRestartFailureIsReportedWithTheFileState(t *testing.T) {
	var calls []shellCall
	rec, body := doMicMute(t, http.MethodPost, "serial=00ab0001&muted=true", fakeShell(&calls, "live restart_failed\n", nil))
	if rec.Code != http.StatusBadGateway || body["error"] != "restart_failed" || body["muted"] != false || body["ok"] != false {
		t.Fatalf("unexpected answer %d %v", rec.Code, body)
	}
}

func TestMicMuteOtherMethodsAndFailures(t *testing.T) {
	var calls []shellCall
	rec, _ := doMicMute(t, http.MethodDelete, "serial=00ab0001", fakeShell(&calls, "", nil))
	if rec.Code != http.StatusMethodNotAllowed || len(calls) != 0 {
		t.Fatalf("DELETE: code %d calls %v", rec.Code, calls)
	}
	rec, body := doMicMute(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, "", errBacklightNoKey))
	if rec.Code != http.StatusServiceUnavailable || body["error"] != "robot_ssh_not_configured" {
		t.Fatalf("no key: %d %v", rec.Code, body)
	}
	rec, body = doMicMute(t, http.MethodGet, "serial=00ab0001", fakeShell(&calls, "", errors.New("dial tcp: timeout")))
	if rec.Code != http.StatusBadGateway || body["error"] != "robot_ssh_failed" {
		t.Fatalf("ssh failure: %d %v", rec.Code, body)
	}
}

// runOnSh runs one of the robot commands under /bin/sh with the robot's file and the restart
// swapped for a temporary file and a stand-in command. Each swap must find its text exactly once.
func runOnSh(t *testing.T, cmd, file, restart string) string {
	t.Helper()
	swaps := []struct{ old, new string }{
		{micMuteRestart, restart},
		{"chown anki:anki " + micMuteFile, "true"},
		{micMuteFile, file},
	}
	for _, s := range swaps {
		if s.old == micMuteFile {
			if strings.Count(cmd, s.old) == 0 {
				t.Fatalf("command has no %q: %s", s.old, cmd)
			}
			cmd = strings.ReplaceAll(cmd, s.old, s.new)
			continue
		}
		if n := strings.Count(cmd, s.old); n > 1 {
			t.Fatalf("%q appears %d times in %s", s.old, n, cmd)
		}
		cmd = strings.Replace(cmd, s.old, s.new, 1)
	}
	out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput()
	if err != nil {
		t.Fatalf("sh failed: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestMicMuteCommandsRunUnderAShell(t *testing.T) {
	file := filepath.Join(t.TempDir(), "micMuted")
	exists := func() bool { _, err := os.Stat(file); return err == nil }

	if got := runOnSh(t, micMuteReadCmd, file, "true"); got != "live" || exists() {
		t.Fatalf("read with no file: %q exists=%v", got, exists())
	}
	if got := runOnSh(t, micMuteOnCmd, file, "true"); got != "muted restarting" || !exists() {
		t.Fatalf("mute: %q exists=%v", got, exists())
	}
	if info, err := os.Stat(file); err != nil || info.Mode().Perm() != 0o660 {
		t.Fatalf("mute file mode: %v %v", info, err)
	}
	if got := runOnSh(t, micMuteOnCmd, file, "false"); got != "muted" {
		t.Fatalf("mute again restarts or fails: %q", got)
	}
	if got := runOnSh(t, micMuteReadCmd, file, "true"); got != "muted" {
		t.Fatalf("read with file: %q", got)
	}
	if got := runOnSh(t, micMuteOffCmd, file, "false"); got != "muted restart_failed" || !exists() {
		t.Fatalf("unmute with failing restart: %q exists=%v", got, exists())
	}
	if got := runOnSh(t, micMuteOffCmd, file, "true"); got != "live restarting" || exists() {
		t.Fatalf("retry unmute: %q exists=%v", got, exists())
	}
	if got := runOnSh(t, micMuteOnCmd, file, "false"); got != "live restart_failed" || exists() {
		t.Fatalf("mute with failing restart: %q exists=%v", got, exists())
	}
	if got := runOnSh(t, micMuteOnCmd, file, "true"); got != "muted restarting" || !exists() {
		t.Fatalf("retry mute: %q exists=%v", got, exists())
	}
	if got := runOnSh(t, micMuteOffCmd, file, "true"); got != "live restarting" || exists() {
		t.Fatalf("unmute: %q exists=%v", got, exists())
	}
	for _, out := range []string{"muted restarting", "muted", "muted restart_failed", "live restart_failed", "live"} {
		if _, err := parseMicMute(out); err != nil {
			t.Fatalf("a shell output the handler cannot read: %q", out)
		}
	}
}
