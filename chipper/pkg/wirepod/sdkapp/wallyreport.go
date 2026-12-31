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

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	wirepod_ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

const wallyReportFile = "./wally-settings.json"

var (
	wallyReportMu  sync.Mutex
	wallyReports   map[string]map[string]string
	wallySerialRe  = regexp.MustCompile(`^[0-9a-fA-F]{8}$`)
	wallyReportKey = map[string]bool{"brightness": true, "eye_size": true, "fps60": true, "speech_glow": true,
		"question_len": true, "net_name": true, "remote_log": true, "speech_level": true,
		"button_press": true, "light_pack": true, "habitat": true, "friends": true, "version": true, "features": true,
		"os_version": true, "sleep_times": true, "scanlines": true, "face_overlay": true,
		"face_overlay_opacity": true, "update": true, "startle_wait": true,
		"alarm": true, "deep_sleep": true, "mic": true}
)

func init() {
	wirepod_ttr.RobotHas = func(esn string, feature string) bool { return hasFeature(wallyReport(esn), feature) }
}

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
	if _, ok := haKnownRobot(serial); ok {
		vars.MarkBotSeen(serial) // he just reported in himself: he is online
	}
	body, _ := io.ReadAll(io.LimitReader(r.Body, 16384))
	got := map[string]string{"updated": time.Now().UTC().Format(time.RFC3339)}
	for _, line := range strings.Split(string(body), "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		if k == "light_custom" {
			// compact JSON of the custom light states; kept only if it is valid
			if c, err := parseLightCustom(v); err == nil {
				b, _ := json.Marshal(c)
				got[k] = string(b)
			}
			continue
		}
		max := 64
		if k == "features" {
			max = 512 // the list of what the robot can do grows with each version
		}
		if wallyReportKey[k] && len(v) <= max && !strings.ContainsAny(v, "<>\"'&") {
			got[k] = v
		}
	}
	wallyReportMu.Lock()
	loadWallyReports()
	old := wallyReports[serial]
	wallyReports[serial] = got
	b, _ := json.Marshal(wallyReports)
	os.WriteFile(wallyReportFile, b, 0644)
	wallyReportMu.Unlock()
	if settingsChanged(old, got) {
		haPublishSettings(serial)
	}
	if versionChanged(old, got) {
		haPublishRobots()
	}
	w.Write([]byte("ok"))
}

func settingsChanged(a, b map[string]string) bool {
	for _, k := range []string{"button_press", "light_pack", "light_custom", "habitat", "friends", "features", "version",
		"sleep_times", "scanlines", "face_overlay", "face_overlay_opacity", "update", "deep_sleep", "mic"} {
		if a[k] != b[k] {
			return true
		}
	}
	return a == nil
}

// wallyReport returns a copy of what the robot last reported (nil if nothing)
func wallyReport(esn string) map[string]string {
	wallyReportMu.Lock()
	defer wallyReportMu.Unlock()
	loadWallyReports()
	got := wallyReports[strings.ToLower(esn)]
	if got == nil {
		return nil
	}
	cp := make(map[string]string, len(got))
	for k, v := range got {
		cp[k] = v
	}
	return cp
}

// noteWallySetting records a setting wire-pod just sent, until the robot's next report confirms it
func noteWallySetting(esn, key, value string) {
	wallyReportMu.Lock()
	loadWallyReports()
	if rep := wallyReports[strings.ToLower(esn)]; rep != nil {
		rep[key] = value
	}
	wallyReportMu.Unlock()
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
