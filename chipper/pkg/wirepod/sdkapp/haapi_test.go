package sdkapp

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestNotifyParamFitsIntent(t *testing.T) {
	long := strings.Repeat("héllo wörld ", 60)
	for _, urgent := range []bool{false, true} {
		p := notifyParam("announce", urgent, long)
		if len(p) > maxIntentParam {
			t.Fatalf("param is %d bytes", len(p))
		}
		if !utf8.ValidString(p) {
			t.Fatal("param cut inside a character")
		}
		if strings.HasSuffix(p, " ") {
			t.Fatal("param not trimmed")
		}
	}
	if got := notifyParam("message", false, "Dinner | is ready"); got != "message||Dinner | is ready" {
		t.Fatalf("got %q", got)
	}
	if got := notifyParam("announce", true, "Door"); got != "announce|urgent|Door" {
		t.Fatalf("got %q", got)
	}
}

func TestCutTextAtWord(t *testing.T) {
	if got := cutText("one two three four", 12); got != "one two" {
		t.Fatalf("got %q", got)
	}
	if got := cleanText(" a\tb\nc "); got != "a b c" {
		t.Fatalf("got %q", got)
	}
}

func TestParseStyles(t *testing.T) {
	got, err := parseStyles([]string{"WallyOS", "wireos", "wireos"})
	if err != nil || strings.Join(got, ",") != "wireos,wallyos" {
		t.Fatalf("got %v %v", got, err)
	}
	// WallyOS has no switch: it is always added, and turning both others off is allowed
	if got, err := parseStyles([]string{"viccyware"}); err != nil || strings.Join(got, ",") != "viccyware,wallyos" {
		t.Fatalf("got %v %v", got, err)
	}
	if got, err := parseStyles([]string{}); err != nil || strings.Join(got, ",") != "wallyos" {
		t.Fatalf("got %v %v", got, err)
	}
	for _, bad := range [][]string{{"vector"}, {"wireos", ""}} {
		if _, err := parseStyles(bad); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if s := stylesFromReport(""); len(s) != 3 {
		t.Fatalf("not set should be all on, got %v", s)
	}
	if s := stylesFromReport("wireos,viccyware"); len(s) != 3 { // WallyOS was off before 1.4.5
		t.Fatalf("got %v", s)
	}
}

func TestStyleSwitchesOfTheRobot(t *testing.T) {
	ids := func(gs []styleGroup) (out []string) {
		for _, g := range gs {
			out = append(out, g.ID)
		}
		return
	}
	if got := ids(styleOptions(map[string]string{"features": "styles,listen,style_wireos"})); strings.Join(got, ",") != "wireos,viccyware" {
		t.Fatalf("got %v", got)
	}
	if got := ids(styleOptions(map[string]string{"features": "styles"})); strings.Join(got, ",") != "viccyware" {
		t.Fatalf("older robot: got %v", got)
	}
}

func TestSleepTimes(t *testing.T) {
	if v, err := sleepTimesValue("22:30", "07:00"); err != nil || v != "22:30-07:00" {
		t.Fatalf("got %q %v", v, err)
	}
	if v, err := sleepTimesValue("", ""); err != nil || v != "off" {
		t.Fatalf("got %q %v", v, err)
	}
	for _, bad := range [][2]string{{"22:30", ""}, {"7:00", "08:00"}, {"24:00", "07:00"}, {"08:00", "08:00"}, {"22:60", "07:00"}} {
		if _, err := sleepTimesValue(bad[0], bad[1]); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	if b, w := sleepTimesFromReport("22:30-07:00"); b != "22:30" || w != "07:00" {
		t.Fatalf("got %q %q", b, w)
	}
	if b, w := sleepTimesFromReport(""); b != "" || w != "" {
		t.Fatalf("got %q %q", b, w)
	}
}

func TestParseLightCustom(t *testing.T) {
	c, err := parseLightCustom(`{"streaming":{"color":"#1fe3c3","pattern":"p040"},"off":{"color":"FF0000","pattern":"p030","color2":"00ff00"}}`)
	if err != nil {
		t.Fatal(err)
	}
	if c["streaming"].Color != "1FE3C3" || c["off"].Color2 != "00FF00" {
		t.Fatalf("got %+v", c)
	}
	for _, bad := range []string{
		`{"nope":{"color":"FF0000","pattern":"p001"}}`,
		`{"off":{"color":"red","pattern":"p001"}}`,
		`{"off":{"color":"FF0000","pattern":"p999"}}`,
		`{"off":{"color":"FF0000"}}`,
		`[1]`,
	} {
		if _, err := parseLightCustom(bad); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

func TestSplitCustomFitsIntent(t *testing.T) {
	all := map[string]customLight{}
	for _, s := range lightStates {
		all[s.ID] = customLight{Color: "A8F03C", Pattern: "p017", Color2: "112233"}
	}
	parts := splitCustom(all)
	seen := map[string]bool{}
	for _, p := range parts {
		if len("light_custom=")+len(p) > maxIntentParam {
			t.Fatalf("part is %d bytes: %s", len(p), p)
		}
		c, err := parseLightCustom(p)
		if err != nil {
			t.Fatal(err)
		}
		for k := range c {
			seen[k] = true
		}
	}
	if len(seen) != len(lightStates) {
		t.Fatalf("lost states: %v", seen)
	}
}

func TestBatteryPercent(t *testing.T) {
	for v, want := range map[float64]int{3.5: 0, 3.75: 30, 4.0: 80, 4.2: 100} {
		if got := batteryPercent(v); got != want {
			t.Fatalf("%v V: got %d want %d", v, got, want)
		}
	}
}

func TestValidActionID(t *testing.T) {
	for id, want := range map[string]bool{
		"script.lights_on": true, "scene.movie": true, "switch.fan_1": true,
		"lock.front": false, "script.": false, "script.Lights": false, "script.a;b": false, "light": false,
	} {
		if validActionID(id) != want {
			t.Fatalf("%s: want %v", id, want)
		}
	}
}


func TestWallyReportLongFeatures(t *testing.T) {
	useReports(t, map[string]map[string]string{})
	feat := "notify,button_press,light_packs,events,habitat,state_push,styles,sleep_times,power"
	req := httptest.NewRequest(http.MethodPost, "/api-sdk/wally_report?serial=00800581", strings.NewReader("version=1.3.6\nfeatures="+feat+"\n"))
	wallyReportHandler(httptest.NewRecorder(), req)
	if got := wallyReports["00800581"]["features"]; got != feat {
		t.Fatalf("features kept as %q", got)
	}
}
