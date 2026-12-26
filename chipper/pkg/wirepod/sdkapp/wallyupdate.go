package sdkapp

// "Update" for WallyOS robots (WallyOS 1.3.7 or later, feature "update"): wire-pod reads the newest WallyOS
// release on GitHub (cached for an hour, no token needed), compares it with the version the robot reports, and, when
// it is newer, can ask the robot to install it at once (intent_wally_setting "update=now"); he restarts by himself to
// finish. The robot reports how it goes in its settings report (update=idle / checking / downloading:<percent> /
// restarting / blocked:<why> / error:<code> <text>). See docs/wirepod-interface.md in the WallyOS repo.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/webguard"
)

const (
	wallyReleaseKeep     = time.Hour        // the newest release is read again after this
	wallyReleaseRetry    = 5 * time.Minute  // after a failed read
	wallyReleaseMinCheck = 30 * time.Second // "Check now" at most this often (GitHub allows 60 reads an hour)
)

var wallyReleaseURL = "https://api.github.com/repos/bornaradusin/WallyOS/releases/latest"

type wallyRelease struct {
	Version string    // "1.3.6" ("" until known)
	URL     string    // the release page
	Checked time.Time // last successful read
	Tried   time.Time // last attempt
	Err     string    // last error ("" after a successful read)
}

var (
	wallyRelMu   sync.Mutex
	wallyRel     wallyRelease
	wallyRelBusy bool
)

// parseWallyRelease reads GitHub's "latest release" answer
func parseWallyRelease(b []byte) (version, url string, err error) {
	var r struct {
		TagName    string `json:"tag_name"`
		HTMLURL    string `json:"html_url"`
		Draft      bool   `json:"draft"`
		Prerelease bool   `json:"prerelease"`
	}
	if err := json.Unmarshal(b, &r); err != nil {
		return "", "", errors.New("unexpected answer from GitHub")
	}
	v := strings.TrimPrefix(strings.TrimSpace(r.TagName), "v")
	if _, ok := parseVersion(v); !ok || r.Draft || r.Prerelease {
		return "", "", errors.New("no WallyOS release found")
	}
	return v, r.HTMLURL, nil
}

// parseVersion: "1.3.6" or "v1.3.6" -> [1 3 6]
func parseVersion(v string) ([3]int, bool) {
	var out [3]int
	parts := strings.Split(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".")
	if len(parts) != 3 {
		return out, false
	}
	for i, p := range parts {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || p == "" {
			return out, false
		}
		out[i] = n
	}
	return out, true
}

// versionNewer: is a newer than b (false when either can't be read)
func versionNewer(a, b string) bool {
	va, ok1 := parseVersion(a)
	vb, ok2 := parseVersion(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < 3; i++ {
		if va[i] != vb[i] {
			return va[i] > vb[i]
		}
	}
	return false
}

func fetchWallyRelease(ctx context.Context) (version, url string, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, wallyReleaseURL, nil)
	if err != nil {
		return "", "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "wire-pod")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", "", errors.New("couldn't reach GitHub")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", "", errors.New("GitHub answered " + resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", "", errors.New("couldn't read GitHub's answer")
	}
	return parseWallyRelease(b)
}

// refreshWallyRelease reads the newest release now (one read at a time)
func refreshWallyRelease() {
	wallyRelMu.Lock()
	if wallyRelBusy {
		wallyRelMu.Unlock()
		return
	}
	wallyRelBusy = true
	wallyRel.Tried = time.Now()
	wallyRelMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	v, u, err := fetchWallyRelease(ctx)

	wallyRelMu.Lock()
	wallyRelBusy = false
	if err != nil {
		wallyRel.Err = err.Error()
	} else {
		changed := wallyRel.Version != v
		wallyRel.Version, wallyRel.URL, wallyRel.Checked, wallyRel.Err = v, u, time.Now(), ""
		if changed {
			defer haPublishAllSettings()
		}
	}
	wallyRelMu.Unlock()
}

// latestWallyRelease returns what is known now; a stale or missing answer is read again in the background
// (force: "Check now", at most every 30 s)
func latestWallyRelease(force bool) wallyRelease {
	wallyRelMu.Lock()
	rel := wallyRel
	busy := wallyRelBusy
	wallyRelMu.Unlock()
	due := rel.Version == "" || time.Since(rel.Checked) > wallyReleaseKeep
	if rel.Err != "" {
		due = due && time.Since(rel.Tried) > wallyReleaseRetry
	}
	if force {
		due = time.Since(rel.Tried) > wallyReleaseMinCheck
	}
	if due && !busy {
		if force {
			refreshWallyRelease()
			wallyRelMu.Lock()
			rel = wallyRel
			wallyRelMu.Unlock()
		} else {
			go refreshWallyRelease()
		}
	}
	return rel
}

// haPublishAllSettings: the newest release changed, so every WallyOS robot's update line may have changed
func haPublishAllSettings() {
	wallyReportMu.Lock()
	loadWallyReports()
	serials := make([]string, 0, len(wallyReports))
	for s := range wallyReports {
		serials = append(serials, s)
	}
	wallyReportMu.Unlock()
	for _, s := range serials {
		haPublishSettings(s)
	}
}

// robotUpdate is the update part of the robot settings (robot page and /api-ha/settings)
type robotUpdate struct {
	Available bool   `json:"available"` // the robot has "Update" (WallyOS 1.3.7 or later)
	Version   string `json:"version"`   // what the robot runs ("" until it reports)
	Latest    string `json:"latest"`    // the newest WallyOS release ("" until known)
	LatestURL string `json:"latest_url"`
	Newer     bool   `json:"newer"`       // the newest release is newer than what he runs
	State     string `json:"state"`       // idle, checking, downloading, restarting, blocked, error
	Percent   int    `json:"percent"`     // while downloading
	Detail    string `json:"detail"`      // blocked: devtools / user / system; error: "<code> <text>"
	Checked   string `json:"checked"`     // when GitHub was last read (RFC 3339, "" never)
	CheckErr  string `json:"check_error"` // why the last read failed
}

// parseUpdateState splits the robot's update= value
func parseUpdateState(v string) (state string, percent int, detail string) {
	state, detail, _ = strings.Cut(strings.TrimSpace(v), ":")
	switch state {
	case "downloading":
		p, err := strconv.Atoi(detail)
		if err != nil || p < 0 {
			p = 0
		}
		if p > 100 {
			p = 100
		}
		return state, p, ""
	case "checking", "restarting", "idle":
		return state, 0, ""
	case "blocked", "error":
		return state, 0, detail
	}
	return "idle", 0, ""
}

func robotUpdateInfo(rep map[string]string, force bool) robotUpdate {
	rel := latestWallyRelease(force)
	u := robotUpdate{
		Available: hasFeature(rep, "update"),
		Version:   strings.TrimPrefix(strings.TrimSpace(rep["version"]), "v"),
		Latest:    rel.Version,
		LatestURL: rel.URL,
		CheckErr:  rel.Err,
	}
	if !rel.Checked.IsZero() {
		u.Checked = rel.Checked.UTC().Format(time.RFC3339)
	}
	u.Newer = versionNewer(u.Latest, u.Version)
	u.State, u.Percent, u.Detail = parseUpdateState(rep["update"])
	return u
}

// POST /api-sdk/wally_update {serial, action: "update" | "check"}: start the update on the robot, or read the
// newest release from GitHub again. Answers with the robot's update info.
func wallyUpdateHandler(w http.ResponseWriter, r *http.Request) {
	wallyUpdateHandlerFor(w, r, haKnownRobot)
}

func wallyUpdateHandlerFor(w http.ResponseWriter, r *http.Request, known func(string) (string, bool)) {
	if r.Method != http.MethodPost {
		haErr(w, http.StatusMethodNotAllowed, "POST only")
		return
	}
	if !webguard.RequireJSON(w, r) {
		return
	}
	var body struct {
		Serial string `json:"serial"`
		Action string `json:"action"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		haErr(w, http.StatusBadRequest, "bad request")
		return
	}
	esn, ok := known(body.Serial)
	if !ok {
		haErr(w, http.StatusNotFound, "unknown robot")
		return
	}
	rep := wallyReport(esn)
	switch body.Action {
	case "check":
		haJSON(w, http.StatusOK, robotUpdateInfo(rep, true))
		return
	case "update":
		if !hasFeature(rep, "update") {
			haErr(w, http.StatusBadRequest, "this robot can't be updated from here (needs WallyOS 1.3.7 or later); he updates by himself overnight")
			return
		}
		if u := robotUpdateInfo(rep, false); u.Latest != "" && !u.Newer {
			haErr(w, http.StatusConflict, "he already runs the newest WallyOS")
			return
		}
		if err := sendWallySetting(esn, "update", "now"); err != nil {
			haErr(w, http.StatusBadGateway, "couldn't reach the robot: "+err.Error())
			return
		}
		noteWallySetting(esn, "update", "checking")
		haPublishSettings(esn)
		haJSON(w, http.StatusOK, robotUpdateInfo(wallyReport(esn), false))
		return
	}
	haErr(w, http.StatusBadRequest, "unknown action")
}
