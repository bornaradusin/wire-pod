package sdkapp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestUpdateSettingsReportsFirmwareFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/update_settings" || r.Method != http.MethodPost ||
			r.Header.Get("Authorization") != "Bearer example-token" {
			t.Error("unexpected robot request")
		}
		var payload struct {
			Update   bool           `json:"update_settings"`
			Settings map[string]int `json:"settings"`
		}
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil ||
			!payload.Update || payload.Settings["master_volume"] != 2 {
			t.Errorf("invalid settings payload: %v, %v", payload, err)
		}
		http.Error(w, "diagnostic body", http.StatusServiceUnavailable)
	}))
	defer server.Close()

	err := updateSettingsWithClient(server.Client(), server.URL, "example-token", map[string]interface{}{"master_volume": 2})
	if err == nil || !strings.Contains(err.Error(), "503") || strings.Contains(err.Error(), "diagnostic body") {
		t.Fatalf("unexpected error: %v", err)
	}
}
