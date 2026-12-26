package sdkapp

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func powerRequest(t *testing.T, body string, send func(esn, intent string) error) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api-ha/power", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	haPowerHandlerFor(rec, req, func(serial string) (string, bool) { return serial, serial != "unknown" }, send)
	return rec
}

func TestHAPower(t *testing.T) {
	useReports(t, map[string]map[string]string{
		"0080aaaa": {"features": "button_press,power"},
		"0080bbbb": {"features": "button_press"},
	})
	var sent []string
	send := func(esn, intent string) error { sent = append(sent, esn+" "+intent); return nil }

	if rec := powerRequest(t, `{"serial":"0080aaaa","action":"restart"}`, send); rec.Code != http.StatusOK {
		t.Fatalf("restart: %d %s", rec.Code, rec.Body.String())
	}
	if rec := powerRequest(t, `{"serial":"0080aaaa","action":"power_off"}`, send); rec.Code != http.StatusOK {
		t.Fatalf("power off: %d %s", rec.Code, rec.Body.String())
	}
	if len(sent) != 2 || sent[0] != "0080aaaa intent_wally_restart" || sent[1] != "0080aaaa intent_wally_power_off" {
		t.Fatalf("sent %v", sent)
	}

	sent = nil
	for body, code := range map[string]int{
		`{"serial":"0080bbbb","action":"restart"}`: http.StatusBadRequest, // no power feature
		`{"serial":"0080aaaa","action":"reboot"}`:  http.StatusBadRequest,
		`{"serial":"unknown","action":"restart"}`:  http.StatusNotFound,
		`not json`: http.StatusBadRequest,
	} {
		if rec := powerRequest(t, body, send); rec.Code != code {
			t.Errorf("%s: got %d, want %d", body, rec.Code, code)
		}
	}
	if len(sent) != 0 {
		t.Errorf("nothing should be sent, got %v", sent)
	}

	rec := powerRequest(t, `{"serial":"0080aaaa","action":"restart"}`, func(string, string) error { return errors.New("offline") })
	if rec.Code != http.StatusBadGateway {
		t.Errorf("robot unreachable: %d", rec.Code)
	}

	req := httptest.NewRequest(http.MethodGet, "/api-ha/power", nil)
	rec = httptest.NewRecorder()
	haPowerHandlerFor(rec, req, haKnownRobot, send)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}
