package sdkapp

import "testing"

func TestRestSwitches(t *testing.T) {
	old := wallyReports
	defer func() { wallyReports = old }()
	wallyReports = map[string]map[string]string{
		"0080cccc": {"features": "deep_sleep,mic,listen", "deep_sleep": "on", "mic": "off"},
		"0080dddd": {"features": "button_press"},
		"0080eeee": {"features": "deep_sleep", "deep_sleep": "sleep"},
	}
	s := robotSettings("0080CCCC").Rest
	if s.DeepSleep != (onOffSetting{"on", true}) || s.Mic != (onOffSetting{"off", true}) || s.Quiet != (onOffSetting{"off", true}) {
		t.Fatalf("new robot: %+v", s)
	}
	s = robotSettings("0080dddd").Rest
	if s.DeepSleep != (onOffSetting{"off", false}) || s.Mic != (onOffSetting{"on", false}) || !s.Quiet.Available {
		t.Fatalf("older robot: %+v", s)
	}
	if v := robotSettings("0080eeee").Rest.DeepSleep.Value; v != "sleep" || DeepSleepOn("0080eeee") {
		t.Fatalf("only while he sleeps: %q", v)
	}
	on, bad := "on", "maybe"
	if applySettings("0080dddd", settingsChange{DeepSleep: &on}) == nil {
		t.Fatal("Deep sleep accepted on a robot without it")
	}
	if applySettings("0080cccc", settingsChange{Mic: &bad}) == nil || applySettings("0080cccc", settingsChange{DeepSleep: &bad}) == nil {
		t.Fatal("bad microphone value accepted")
	}
}

func TestCheckCanListen(t *testing.T) {
	for _, c := range []struct {
		rep   map[string]string
		micOn bool
		ok    bool
	}{
		{nil, false, true},
		{map[string]string{"mic": "on", "deep_sleep": "off"}, false, true},
		{map[string]string{"mic": "off"}, false, false}, // a photo doesn't switch his microphone on
		{map[string]string{"mic": "off"}, true, true},
		{map[string]string{"deep_sleep": "on"}, true, false},
	} {
		if err := checkCanListen(c.rep, c.micOn); (err == nil) != c.ok {
			t.Errorf("%v micOn=%v: %v", c.rep, c.micOn, err)
		}
	}
}
