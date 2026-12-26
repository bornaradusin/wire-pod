package sdkapp

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// tests never read the real GitHub: reads started by other tests (robotSettings) fail at once
func init() { wallyReleaseURL = "http://127.0.0.1:1/" }

// waitReleaseIdle waits for a read still going in the background
func waitReleaseIdle() {
	for i := 0; i < 500; i++ {
		wallyRelMu.Lock()
		busy := wallyRelBusy
		wallyRelMu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestVersionNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"1.3.6", "1.3.5", true},
		{"v1.3.6", "1.3.5", true},
		{"1.4.0", "1.3.9", true},
		{"2.0.0", "1.9.9", true},
		{"1.3.5", "1.3.5", false},
		{"1.3.5", "1.3.6", false},
		{"1.3.10", "1.3.9", true}, // numbers, not text
		{"1.3.6", "", false},
		{"", "1.3.5", false},
		{"1.3", "1.2.9", false},
		{"1.3.x", "1.3.5", false},
		{"3.0.2.124d", "1.3.5", false},
	} {
		if got := versionNewer(c.a, c.b); got != c.want {
			t.Errorf("versionNewer(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

func TestParseWallyRelease(t *testing.T) {
	v, u, err := parseWallyRelease([]byte(`{"tag_name":"v1.3.6","name":"WallyOS 1.3.6","html_url":"https://github.com/bornaradusin/WallyOS/releases/tag/v1.3.6","draft":false,"prerelease":false}`))
	if err != nil || v != "1.3.6" || !strings.HasSuffix(u, "/v1.3.6") {
		t.Fatalf("got %q %q %v", v, u, err)
	}
	for _, bad := range []string{`not json`, `{"tag_name":"base-3.0.2.112d"}`, `{"tag_name":"v1.3.7","prerelease":true}`, `{}`} {
		if _, _, err := parseWallyRelease([]byte(bad)); err == nil {
			t.Errorf("%s: no error", bad)
		}
	}
}

func TestParseUpdateState(t *testing.T) {
	for in, want := range map[string]struct {
		state  string
		pct    int
		detail string
	}{
		"":                  {"idle", 0, ""},
		"idle":              {"idle", 0, ""},
		"checking":          {"checking", 0, ""},
		"downloading:42":    {"downloading", 42, ""},
		"downloading:120":   {"downloading", 100, ""},
		"downloading:x":     {"downloading", 0, ""},
		"restarting":        {"restarting", 0, ""},
		"ready":             {"idle", 0, ""},
		"blocked:devtools":  {"blocked", 0, "devtools"},
		"error:204 no file": {"error", 0, "204 no file"},
		"something":         {"idle", 0, ""},
	} {
		s, p, d := parseUpdateState(in)
		if s != want.state || p != want.pct || d != want.detail {
			t.Errorf("parseUpdateState(%q) = %q %d %q", in, s, p, d)
		}
	}
}

// useRelease points the release check at a test server and forgets what was read
func useRelease(t *testing.T, h http.HandlerFunc) *int32 {
	t.Helper()
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		if r.Header.Get("User-Agent") == "" {
			t.Error("no User-Agent (GitHub requires one)")
		}
		h(w, r)
	}))
	waitReleaseIdle()
	oldURL := wallyReleaseURL
	wallyReleaseURL = srv.URL
	wallyRelMu.Lock()
	wallyRel = wallyRelease{}
	wallyRelMu.Unlock()
	t.Cleanup(func() {
		waitReleaseIdle()
		srv.Close()
		wallyReleaseURL = oldURL
		wallyRelMu.Lock()
		wallyRel = wallyRelease{}
		wallyRelMu.Unlock()
	})
	return &hits
}

func TestReleaseCache(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	hits := useRelease(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"tag_name":"v1.3.6","html_url":"https://example.invalid/v1.3.6"}`))
	})
	// the first look starts a read in the background
	if rel := latestWallyRelease(false); rel.Version != "" {
		t.Fatalf("known before reading: %+v", rel)
	}
	deadline := time.Now().Add(5 * time.Second)
	for latestWallyRelease(false).Version == "" && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if v := latestWallyRelease(false).Version; v != "1.3.6" {
		t.Fatalf("version %q", v)
	}
	// cached: more looks don't read again
	for i := 0; i < 5; i++ {
		latestWallyRelease(false)
	}
	time.Sleep(50 * time.Millisecond)
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Fatalf("%d reads, want 1", n)
	}
	// "Check now" right after a read is held back (GitHub's limit), later it reads at once
	latestWallyRelease(true)
	if n := atomic.LoadInt32(hits); n != 1 {
		t.Fatalf("check now too soon: %d reads", n)
	}
	wallyRelMu.Lock()
	wallyRel.Tried = time.Now().Add(-time.Minute)
	wallyRelMu.Unlock()
	latestWallyRelease(true)
	if n := atomic.LoadInt32(hits); n != 2 {
		t.Fatalf("check now: %d reads, want 2", n)
	}
	// stale after an hour: read again
	wallyRelMu.Lock()
	wallyRel.Checked = time.Now().Add(-2 * time.Hour)
	wallyRelMu.Unlock()
	latestWallyRelease(false)
	deadline = time.Now().Add(5 * time.Second)
	for atomic.LoadInt32(hits) < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := atomic.LoadInt32(hits); n != 3 {
		t.Fatalf("stale: %d reads, want 3", n)
	}
}

func TestReleaseError(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	useRelease(t, func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "rate limited", http.StatusForbidden)
	})
	wallyRelMu.Lock()
	wallyRel.Tried = time.Now().Add(-time.Minute)
	wallyRelMu.Unlock()
	rel := latestWallyRelease(true)
	if rel.Version != "" || !strings.Contains(rel.Err, "403") {
		t.Fatalf("got %+v", rel)
	}
}

func TestUpdateFeatureGating(t *testing.T) {
	useReports(t, map[string]map[string]string{
		"00800581": {"version": "1.3.5", "features": "notify,power,update", "update": "downloading:37"},
		"0080aaaa": {"version": "1.3.5", "features": "notify,power"},
		"0080bbbb": {"version": "1.3.6", "features": "update", "update": "idle"},
	})
	useRelease(t, func(w http.ResponseWriter, r *http.Request) {})
	wallyRelMu.Lock()
	wallyRel = wallyRelease{Version: "1.3.6", Checked: time.Now(), Tried: time.Now()}
	wallyRelMu.Unlock()

	u := robotUpdateInfo(wallyReport("00800581"), false)
	if !u.Available || !u.Newer || u.State != "downloading" || u.Percent != 37 || u.Latest != "1.3.6" {
		t.Errorf("1.3.7 robot: %+v", u)
	}
	u = robotUpdateInfo(wallyReport("0080aaaa"), false)
	if u.Available || !u.Newer || u.Version != "1.3.5" {
		t.Errorf("older robot: %+v", u)
	}
	u = robotUpdateInfo(wallyReport("0080bbbb"), false)
	if !u.Available || u.Newer {
		t.Errorf("up to date: %+v", u)
	}
	// "Update" is refused for a robot without the feature (before anything is sent)
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/wally_update", strings.NewReader(`{"serial":"0080aaaa","action":"update"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	wallyUpdateHandlerFor(rec, req, func(serial string) (string, bool) { return serial, true })
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "1.3.7") {
		t.Errorf("older robot update: %d %s", rec.Code, rec.Body.String())
	}
	// and for a robot on the newest release (the button is greyed out there)
	req = httptest.NewRequest(http.MethodPost, "/api-sdk/wally_update", strings.NewReader(`{"serial":"0080bbbb","action":"update"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	wallyUpdateHandlerFor(rec, req, func(serial string) (string, bool) { return serial, true })
	if rec.Code != http.StatusConflict {
		t.Errorf("up to date robot update: %d %s", rec.Code, rec.Body.String())
	}
}

func TestReportKeepsUpdateAndFaceLines(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	body := "update=downloading:12\nscanlines=faint\nface_overlay=frog\nface_overlay_opacity=60\n"
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/wally_report?serial=00800581", strings.NewReader(body))
	rec := httptest.NewRecorder()
	wallyReportHandler(rec, req)
	r := wallyReport("00800581")
	if r["update"] != "downloading:12" || r["scanlines"] != "faint" || r["face_overlay"] != "frog" || r["face_overlay_opacity"] != "60" {
		t.Fatalf("got %v", r)
	}
}

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		img.Set(x, h/2, color.RGBA{255, uint8(x), 0, 255})
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestCheckFaceOverlay(t *testing.T) {
	if err := checkFaceOverlay(testJPEG(t, 184, 96)); err != nil {
		t.Errorf("good picture: %v", err)
	}
	if err := checkFaceOverlay(testJPEG(t, 200, 100)); err == nil || !strings.Contains(err.Error(), "184 x 96") {
		t.Errorf("wrong size: %v", err)
	}
	var p bytes.Buffer
	png.Encode(&p, image.NewRGBA(image.Rect(0, 0, 184, 96)))
	if err := checkFaceOverlay(p.Bytes()); err == nil {
		t.Error("PNG accepted")
	}
	good := testJPEG(t, 184, 96)
	if err := checkFaceOverlay(good[:len(good)/2]); err == nil {
		t.Error("cut-off JPEG accepted")
	}
	if err := checkFaceOverlay(make([]byte, faceOverlayMaxSize+1)); err == nil {
		t.Error("too big accepted")
	}
}

func TestFaceOverlayImage(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	get := func(q string, hdr map[string]string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api-sdk/face_overlay_image?"+q, nil)
		for k, v := range hdr {
			req.Header.Set(k, v)
		}
		rec := httptest.NewRecorder()
		faceOverlayImageHandler(rec, req)
		return rec
	}
	if rec := get("serial=00800581", nil); rec.Code != http.StatusNotFound {
		t.Fatalf("none yet: %d", rec.Code)
	}
	if rec := get("serial=../../etc", nil); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad serial: %d", rec.Code)
	}
	os.MkdirAll(faceOverlayDir, 0755)
	pic := testJPEG(t, 184, 96)
	os.WriteFile(faceOverlayPath("00800581"), pic, 0644)
	old := time.Now().Add(-time.Hour)
	os.Chtimes(faceOverlayPath("00800581"), old, old)
	if !hasFaceOverlayImage("00800581") {
		t.Fatal("hasFaceOverlayImage")
	}
	rec := get("serial=00800581", nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pic) || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("get: %d", rec.Code)
	}
	// the robot's copy is newer: nothing to download
	if rec := get("serial=00800581", map[string]string{"If-Modified-Since": time.Now().UTC().Format(http.TimeFormat)}); rec.Code != http.StatusNotModified {
		t.Fatalf("if-modified-since: %d", rec.Code)
	}
}
