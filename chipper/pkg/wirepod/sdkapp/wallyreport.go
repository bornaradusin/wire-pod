package sdkapp

// WallyOS settings report: WallyOS robots send the settings saved on them (persistent/wally) to their wire-pod
// when something changes and every 5 minutes, so the robot page shows what is really set on the robot.

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

const wallyReportFile = "./wally-settings.json"

var (
	wallyReportMu  sync.Mutex
	wallyReports   map[string]map[string]string
	wallySerialRe  = regexp.MustCompile(`^[0-9a-fA-F]{8}$`)
	wallyReportKey = map[string]bool{"brightness": true, "eye_size": true, "fps60": true, "speech_glow": true,
		"question_len": true, "net_name": true, "remote_log": true, "speech_level": true}
)

func loadWallyReports() {
	if wallyReports != nil {
		return
	}
	wallyReports = map[string]map[string]string{}
	if b, err := os.ReadFile(wallyReportFile); err == nil {
		json.Unmarshal(b, &wallyReports)
	}
}

// POST /api-sdk/wally_report?serial=ESN, body "key=value" lines (from the robot)
func wallyReportHandler(w http.ResponseWriter, r *http.Request) {
	serial := strings.ToLower(r.URL.Query().Get("serial")) // not FormValue: that would read the body as a form
	if r.Method != http.MethodPost || !wallySerialRe.MatchString(serial) {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 4096))
	got := map[string]string{"updated": time.Now().UTC().Format(time.RFC3339)}
	for _, line := range strings.Split(string(body), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && wallyReportKey[k] && len(v) <= 64 && !strings.ContainsAny(v, "<>\"'&") {
			got[k] = v
		}
	}
	wallyReportMu.Lock()
	loadWallyReports()
	wallyReports[serial] = got
	b, _ := json.Marshal(wallyReports)
	os.WriteFile(wallyReportFile, b, 0644)
	wallyReportMu.Unlock()
	w.Write([]byte("ok"))
}

// GET /api-sdk/wally_settings?serial=ESN: the last settings that robot reported ({} if none yet)
func wallySettingsHandler(w http.ResponseWriter, r *http.Request) {
	serial := strings.ToLower(r.FormValue("serial"))
	wallyReportMu.Lock()
	loadWallyReports()
	got := wallyReports[serial]
	wallyReportMu.Unlock()
	if got == nil {
		got = map[string]string{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(got)
}
