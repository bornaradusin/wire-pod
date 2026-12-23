package sdkapp

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func mustTime(h int) time.Time { return time.Date(2026, 1, 1, h, 0, 0, 0, time.Local) }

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

func TestQuietHours(t *testing.T) {
	for h, want := range map[int]bool{22: false, 23: true, 0: true, 6: true, 7: false, 12: false} {
		tm := mustTime(h)
		if quietHours(tm) != want {
			t.Fatalf("%d:00 want %v", h, want)
		}
	}
}
