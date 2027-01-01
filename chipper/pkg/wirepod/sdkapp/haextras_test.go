package sdkapp

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

func knownTest(serial string) (string, bool) { return serial, serial != "unknown" }

func TestHACommand(t *testing.T) {
	var sent []string
	send := func(_ context.Context, esn, command string) error { sent = append(sent, esn+" "+command); return nil }
	post := func(body string, send func(context.Context, string, string) error) int {
		req := httptest.NewRequest(http.MethodPost, "/api-ha/command", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		haCommandHandlerFor(rec, req, knownTest, send)
		return rec.Code
	}
	for _, c := range haCommandList() {
		if code := post(`{"serial":"0080aaaa","command":"`+c+`"}`, send); code != http.StatusOK {
			t.Errorf("%s: %d", c, code)
		}
	}
	want := []string{"0080aaaa dance", "0080aaaa explore", "0080aaaa fetch_cube", "0080aaaa go_home", "0080aaaa listen", "0080aaaa sleep"}
	if !reflect.DeepEqual(sent, want) {
		t.Errorf("sent %v, want %v", sent, want)
	}
	sent = nil
	for body, code := range map[string]int{
		`{"serial":"0080aaaa","command":"intent_wally_power_off"}`: http.StatusBadRequest, // only the listed ones
		`{"serial":"0080aaaa"}`:                  http.StatusBadRequest,
		`{"serial":"unknown","command":"dance"}`: http.StatusNotFound,
		`not json`:                               http.StatusBadRequest,
	} {
		if got := post(body, send); got != code {
			t.Errorf("%s: got %d, want %d", body, got, code)
		}
	}
	if sent != nil {
		t.Errorf("nothing should be sent, got %v", sent)
	}
	if got := post(`{"serial":"0080aaaa","command":"dance"}`, func(context.Context, string, string) error { return errors.New("offline") }); got != http.StatusBadGateway {
		t.Errorf("robot unreachable: %d", got)
	}
	rec := httptest.NewRecorder()
	haCommandHandlerFor(rec, httptest.NewRequest(http.MethodGet, "/api-ha/command", nil), knownTest, send)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET: %d", rec.Code)
	}
}

func TestHACamera(t *testing.T) {
	get := func(serial string, err error) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		haCameraHandlerFor(rec, httptest.NewRequest(http.MethodGet, "/api-ha/camera?serial="+serial, nil), knownTest,
			func(context.Context, string) ([]byte, error) { return []byte("jpeg"), err })
		return rec
	}
	if rec := get("0080aaaa", nil); rec.Code != http.StatusOK || rec.Body.String() != "jpeg" || rec.Header().Get("Content-Type") != "image/jpeg" {
		t.Errorf("picture: %d %q %q", rec.Code, rec.Body, rec.Header())
	}
	if rec := get("0080aaaa", errors.New("off")); rec.Code != http.StatusBadGateway {
		t.Errorf("no picture: %d", rec.Code)
	}
	if rec := get("unknown", nil); rec.Code != http.StatusNotFound {
		t.Errorf("unknown robot: %d", rec.Code)
	}
}

func TestRobotBasics(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	old := vars.JdocsPath
	vars.JdocsPath = t.TempDir() + "/jdocs.json"
	t.Cleanup(func() { vars.JdocsPath = old })
	read := func(esn, doc string) basicSettings {
		vars.AddJdoc("vic:"+esn, "vic.RobotSettings", vars.AJdoc{JsonDoc: doc})
		return robotBasics(strings.ToUpper(esn))
	}
	if b := read("0080aa01", `{"master_volume":3,"eye_color":5}`); !b.Available || b.Volume != 3 || b.EyeColor != "purple" {
		t.Errorf("preset: %+v", b)
	}
	if b := read("0080aa02", `{"master_volume":0,"eye_color":0,"custom_eye_color":{"enabled":true,"hue":0.4,"saturation":1}}`); !b.Available || b.Volume != 0 || b.EyeColor != "custom" {
		t.Errorf("custom: %+v", b)
	}
	for esn, doc := range map[string]string{"0080aa03": `{"eye_color":1}`, "0080aa04": `broken`} {
		if b := read(esn, doc); b.Available {
			t.Errorf("%s: %+v", doc, b)
		}
	}
	if robotBasics("0080aa05").Available {
		t.Error("a robot that never sent his settings has none")
	}
}

func TestBasicChange(t *testing.T) {
	got, err := basicChange(settingsChange{Volume: ptr(4), EyeColor: ptr("lime")}, false)
	want := map[string]any{"master_volume": 4, "eye_color": 3, "custom_eye_color": map[string]any{"enabled": false}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, %v", got, err)
	}
	if got, err := basicChange(settingsChange{}, true); got != nil || err != nil {
		t.Errorf("nothing to change: %v, %v", got, err)
	}
	for name, ch := range map[string]settingsChange{"loud": {Volume: ptr(6)}, "negative": {Volume: ptr(-1)}, "colour": {EyeColor: ptr("custom")}} {
		if _, err := basicChange(ch, false); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Quiet mode puts the old volume back when it ends, so a change would be lost
	if _, err := basicChange(settingsChange{Volume: ptr(2)}, true); err == nil {
		t.Error("volume in Quiet mode: accepted")
	}
	if _, err := basicChange(settingsChange{EyeColor: ptr("teal")}, true); err != nil {
		t.Errorf("eye colour in Quiet mode: %v", err)
	}
}

func TestStats(t *testing.T) {
	s, err := parseStats(`{"Alive.seconds":7200,"Pet.ms":90000,"Odom.Body":250000000000,"BStat.ReactedToTriggerWord":12}`)
	if err != nil || *s.TimeOnS != 7200 || *s.PettedS != 90 || *s.DistanceM != 2500 || *s.WakeWords != 12 {
		t.Errorf("got %+v, %v", s, err)
	}
	if s, err := parseStats(`{"Alive.seconds":"x"}`); err != nil || s.TimeOnS != nil || s.DistanceM != nil {
		t.Errorf("missing values stay empty: %+v, %v", s, err)
	}

	var c statsCache
	asked := 0
	var fail error
	pull := func(string) (haStats, error) { asked++; return haStats{TimeOnS: ptr(float64(asked))}, fail }
	now := time.Now()
	if _, ok := c.get("a", false, now, pull); ok || asked != 0 {
		t.Error("a robot that is off isn't asked")
	}
	c.get("a", true, now, pull)
	c.get("a", true, now.Add(29*time.Minute), pull)
	if asked != 1 {
		t.Errorf("asked %d times within 30 minutes", asked)
	}
	fail = errors.New("busy")
	if s, ok := c.get("a", true, now.Add(31*time.Minute), pull); asked != 2 || !ok || *s.TimeOnS != 1 {
		t.Errorf("the last statistics stay when he doesn't answer: %v %v, asked %d", s, ok, asked)
	}
}
