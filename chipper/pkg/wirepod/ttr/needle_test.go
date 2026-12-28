package wirepod_ttr

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	pb "github.com/digital-dream-labs/api/go/chipperpb"
	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	"github.com/kercre123/wire-pod/chipper/pkg/vtt"
)

func needleServer(t *testing.T, seen *[]map[string]interface{}, reply string, status int) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		if err := json.Unmarshal(raw, &body); err != nil {
			t.Errorf("request is not JSON: %q", raw)
		}
		*seen = append(*seen, body)
		w.WriteHeader(status)
		io.WriteString(w, reply)
	}))
}

func decide(t *testing.T, reply string, status int, min float64, text string) (string, map[string]string, bool, error, []map[string]interface{}) {
	t.Helper()
	var seen []map[string]interface{}
	srv := needleServer(t, &seen, reply, status)
	defer srv.Close()
	intent, params, ok, err := needleDecide(context.Background(), srv.Client(), srv.URL, min, text)
	return intent, params, ok, err, seen
}

func TestNeedleConfidentCallBecomesAnIntentWithParameters(t *testing.T) {
	reply := `{"function_calls":[{"name":"set_timer","arguments":{"seconds":600}}],"confidence":0.77}`
	intent, params, ok, err, seen := decide(t, reply, 200, 0.7, " wake me up in ten minutes ")
	if err != nil || !ok || intent != "intent_clock_settimer_extend" || !reflect.DeepEqual(params, map[string]string{"timer_duration": "600"}) {
		t.Fatalf("got %q %v %v %v", intent, params, ok, err)
	}
	if len(seen) != 1 || seen[0]["query"] != "wake me up in ten minutes" {
		t.Fatalf("unexpected request %v", seen)
	}
	tools, _ := seen[0]["tools"].([]interface{})
	if len(tools) != len(needleCommands) {
		t.Fatalf("sent %d tools, have %d commands", len(tools), len(needleCommands))
	}
}

func TestNeedleBelowTheConfidenceFloorIsNotUsed(t *testing.T) {
	reply := `{"function_calls":[{"name":"go_to_charger","arguments":{}}],"confidence":0.44}`
	if _, _, ok, err, _ := decide(t, reply, 200, 0.7, "tell me a joke"); ok || err != nil {
		t.Fatalf("a 0.44 guess was used (ok=%v err=%v)", ok, err)
	}
	if intent, _, ok, _, _ := decide(t, reply, 200, 0.4, "go home"); !ok || intent != "intent_system_charger" {
		t.Fatalf("the floor is not configurable: %q %v", intent, ok)
	}
}

func TestNeedleNoCallOrSeveralCallsIsNotUsed(t *testing.T) {
	for _, reply := range []string{
		`{"function_calls":[],"confidence":0.9}`,
		`{"function_calls":[{"name":"dance","arguments":{}},{"name":"go_to_sleep","arguments":{}}],"confidence":0.9}`,
		`{"confidence":0.9}`,
	} {
		if _, _, ok, err, _ := decide(t, reply, 200, 0.7, "do things"); ok || err != nil {
			t.Fatalf("%s was used (ok=%v err=%v)", reply, ok, err)
		}
	}
}

func TestNeedleFailuresAreErrorsAndNeverIntents(t *testing.T) {
	for name, c := range map[string]struct {
		reply  string
		status int
	}{"500": {`{"error":"needle failed"}`, 500}, "not json": {"<html>", 200}} {
		if _, _, ok, err, _ := decide(t, c.reply, c.status, 0.7, "dance"); ok || err == nil {
			t.Fatalf("%s: ok=%v err=%v", name, ok, err)
		}
	}
	saved := needleTimeout
	needleTimeout = 100 * time.Millisecond
	defer func() { needleTimeout = saved }()
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { time.Sleep(500 * time.Millisecond) }))
	defer slow.Close()
	started := time.Now()
	if _, _, ok, err := needleDecide(context.Background(), slow.Client(), slow.URL, 0.7, "dance"); ok || err == nil || time.Since(started) > 400*time.Millisecond {
		t.Fatalf("slow sidecar: ok=%v err=%v after %v", ok, err, time.Since(started))
	}
}

func TestNeedleAsksNothingWhenOffOrGivenNothing(t *testing.T) {
	var seen []map[string]interface{}
	srv := needleServer(t, &seen, `{"function_calls":[{"name":"dance","arguments":{}}],"confidence":0.99}`, 200)
	defer srv.Close()
	for _, c := range []struct{ url, text string }{{"", "dance"}, {srv.URL, "  "}, {srv.URL, strings.Repeat("a", needleMaxTextRunes+1)}} {
		if _, _, ok, err := needleDecide(context.Background(), srv.Client(), c.url, 0.7, c.text); ok || err != nil {
			t.Fatalf("%+v: ok=%v err=%v", c, ok, err)
		}
	}
	if len(seen) != 0 {
		t.Fatalf("the sidecar was asked: %v", seen)
	}
	t.Setenv("NEEDLE_URL", "")
	if needleStage(nil, "dance", "00ab0001") {
		t.Fatalf("stage ran with no URL set")
	}
}

func call(name string, args string) needleCall {
	var parsed map[string]interface{}
	if args != "" {
		if err := json.Unmarshal([]byte(args), &parsed); err != nil {
			panic(err)
		}
	}
	return needleCall{Name: name, Arguments: parsed}
}

func TestNeedleResolveMapsEveryKindOfCommand(t *testing.T) {
	cases := []struct {
		call   needleCall
		intent string
		params map[string]string
	}{
		{call("go_to_charger", `{}`), "intent_system_charger", nil},
		{call("go_to_sleep", ``), "intent_system_sleep", nil},
		{call("set_timer", `{"seconds":90}`), "intent_clock_settimer_extend", map[string]string{"timer_duration": "90"}},
		{call("cancel_timer", `{}`), "intent_global_stop_extend", map[string]string{"what_to_stop": "timer"}},
		{call("take_photo", `{"selfie":true}`), "intent_photo_take_extend", map[string]string{"entity_photo_selfie": "photo_selfie"}},
		{call("take_photo", `{}`), "intent_photo_take_extend", map[string]string{"entity_photo_selfie": ""}},
		{call("set_eye_color", `{"color":"Purple"}`), "intent_imperative_eyecolor_specific_extend", map[string]string{"eye_color": "COLOR_PURPLE"}},
		{call("set_volume", `{"level":"medium_high"}`), "intent_imperative_volumelevel_extend", map[string]string{"volume_level": "VOLUME_4"}},
		{call("drive", `{"direction":"around"}`), "intent_imperative_turnaround", nil},
		{call("drive", `{"direction":"backward"}`), "intent_imperative_backup", nil},
		{call("play_with_cube", `{"game":"roll"}`), "intent_play_rollcube", nil},
		{call("remember_my_name", `{"name":"  mary  ann "}`), "intent_names_username_extend", map[string]string{"username": "mary ann"}},
	}
	for _, c := range cases {
		intent, params, ok := needleResolve(c.call)
		if !ok || intent != c.intent || !reflect.DeepEqual(params, c.params) {
			t.Fatalf("%+v: got %q %v %v", c.call, intent, params, ok)
		}
	}
}

func TestNeedleResolveRefusesWhatItCannotCheck(t *testing.T) {
	for _, bad := range []needleCall{
		call("self_destruct", `{}`),
		call("", `{}`),
		call("set_timer", `{}`),
		call("set_timer", `{"seconds":0}`),
		call("set_timer", `{"seconds":90.5}`),
		call("set_timer", `{"seconds":"90"}`),
		call("set_timer", `{"seconds":1000000}`),
		call("set_timer", `{"seconds":90,"extra":1}`),
		call("set_eye_color", `{"color":"plaid"}`),
		call("set_eye_color", `{"color":5}`),
		call("set_volume", `{"level":"eleven"}`),
		call("drive", `{"direction":"up"}`),
		call("play_with_cube", `{"game":"chess"}`),
		call("take_photo", `{"selfie":"yes"}`),
		call("go_to_charger", `{"speed":"fast"}`),
		call("remember_my_name", `{"name":""}`),
		call("remember_my_name", `{"name":"robert'); drop table"}`),
		call("remember_my_name", `{"name":"`+strings.Repeat("a", needleMaxNameRunes+1)+`"}`),
	} {
		if intent, params, ok := needleResolve(bad); ok {
			t.Fatalf("%+v was accepted as %q %v", bad, intent, params)
		}
	}
}

func TestNeedleEveryCommandIsWellFormedAndPointsAtAKnownIntentName(t *testing.T) {
	if needleCommands[0].Name != needleNoCommand {
		t.Fatalf("the do-nothing tool must stay first")
	}
	if intent, _, ok := needleResolve(call(needleNoCommand, ``)); ok || intent != "" {
		t.Fatalf("the do-nothing tool resolved to %q", intent)
	}
	names := map[string]bool{}
	for _, cmd := range needleCommands {
		if cmd.Name == "" || cmd.Description == "" || cmd.Resolve == nil || names[cmd.Name] {
			t.Fatalf("bad command %+v", cmd.Name)
		}
		names[cmd.Name] = true
		for _, key := range cmd.Required {
			if _, ok := cmd.Properties[key]; !ok {
				t.Fatalf("%s requires %q which it does not declare", cmd.Name, key)
			}
		}
	}
	for _, c := range []needleCall{call("go_to_charger", ``), call("tell_time", ``), call("check_timer", ``), call("explore", ``),
		call("come_here", ``), call("look_at_me", ``), call("dance", ``), call("fist_bump", ``), call("play_blackjack", ``),
		call("be_quiet", ``), call("say_my_name", ``)} {
		intent, _, ok := needleResolve(c)
		if !ok || !strings.HasPrefix(intent, "intent_") {
			t.Fatalf("%s resolved to %q %v", c.Name, intent, ok)
		}
	}
	if _, err := json.Marshal(needleTools()); err != nil {
		t.Fatalf("tool list is not JSON: %v", err)
	}
}

func TestNeedleMinConfidenceSetting(t *testing.T) {
	for value, want := range map[string]float64{"": 0.7, "0.9": 0.9, "0": 0, "1.5": 0.7, "-1": 0.7, "high": 0.7, "NaN": 0.7} {
		t.Setenv("NEEDLE_MIN_CONFIDENCE", value)
		if got := needleMinConfidence(); got != want {
			t.Fatalf("%q: got %v want %v", value, got, want)
		}
	}
}

func TestNeedleConfidentMissIsCachedButErrorsAreNot(t *testing.T) {
	var count atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		count.Add(1)
		io.WriteString(w, `{"function_calls":[{"name":"not_a_robot_command","arguments":{}}],"confidence":0.99}`)
	}))
	defer srv.Close()
	for i := 0; i < 2; i++ {
		if _, _, ok, err := needleDecide(context.Background(), srv.Client(), srv.URL, 0.7, "Where is my food?"); ok || err != nil {
			t.Fatalf("unexpected miss %v %v", ok, err)
		}
	}
	if got := count.Load(); got != 1 {
		t.Fatalf("confident miss made %d requests", got)
	}
	if _, _, _, err := needleDecide(context.Background(), srv.Client(), srv.URL, 0.8, "Where is my food?"); err != nil {
		t.Fatal(err)
	}
	if got := count.Load(); got != 2 {
		t.Fatalf("confidence change should recheck, got %d", got)
	}
	var failures atomic.Int32
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { failures.Add(1); http.Error(w, "offline", 503) }))
	defer bad.Close()
	for i := 0; i < 2; i++ {
		if _, _, _, err := needleDecide(context.Background(), bad.Client(), bad.URL, 0.7, "Where is my food?"); err == nil {
			t.Fatal("expected error")
		}
	}
	if failures.Load() != 2 {
		t.Fatal("failure was cached")
	}
}

func TestNeedleMissCacheExpires(t *testing.T) {
	key := needleMissKey("http://cache-test", 0.7, "a test")
	now := time.Now()
	needleMissRemember(key, now)
	if !needleMissKnown(key, now.Add(needleMissTTL-time.Millisecond)) {
		t.Fatal("miss expired early")
	}
	if needleMissKnown(key, now.Add(needleMissTTL)) {
		t.Fatal("stale miss retained")
	}
}

type classifierIntentStream struct {
	fakeIntentStream
}

func (*classifierIntentStream) Context() context.Context { return context.Background() }

func TestIntentClassifierRunsAfterStockMatchingAndSkipsGameMode(t *testing.T) {
	var calls atomic.Int32
	sidecar := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		_, _ = io.WriteString(w, `{"function_calls":[{"name":"go_to_sleep","arguments":{}}],"confidence":0.93}`)
	}))
	defer sidecar.Close()
	t.Setenv("NEEDLE_URL", sidecar.URL)
	t.Setenv("NEEDLE_MIN_CONFIDENCE", "0.7")
	language := vars.Config().STT.Language
	vars.UpdateConfig(func(c *vars.APIConfig) { c.STT.Language = "en-US" })
	t.Cleanup(func() { vars.UpdateConfig(func(c *vars.APIConfig) { c.STT.Language = language }) })
	intents := loadTestIntents(t, "en-US")

	check := func(mode pb.RobotMode, phrase, want string, count int32) {
		t.Helper()
		stream := &classifierIntentStream{}
		req := &vtt.IntentRequest{
			Device:   "00ab0001",
			Stream:   stream,
			FirstReq: &pb.StreamingIntentRequest{DeviceId: "00ab0001", Mode: mode},
		}
		matched := ProcessTextAll(req, phrase, intents, true)
		if calls.Load() != count {
			t.Fatalf("%q made %d calls, want %d", phrase, calls.Load(), count)
		}
		if want == "" {
			if matched || len(stream.sent) != 0 {
				t.Fatalf("%q was matched during game mode", phrase)
			}
			return
		}
		if !matched || len(stream.sent) != 1 || stream.sent[0].GetIntentResult().GetAction() != want {
			t.Fatalf("%q matched=%v sent=%v", phrase, matched, stream.sent)
		}
	}
	check(pb.RobotMode_VOICE_COMMAND, "hello", "intent_greeting_hello", 0)
	check(pb.RobotMode_GAME, "could you doze for a spell", "", 0)
	check(pb.RobotMode_VOICE_COMMAND, "could you doze for a spell", "intent_system_sleep", 1)
}
