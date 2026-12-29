package alarms

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

type richProvider struct {
	*fakeProvider
	names map[string]string
	cryo  map[string]bool
}

func (p *richProvider) Name(esn string) string { return p.names[esn] }
func (p *richProvider) DeepSleep(esn string) bool   { return p.cryo[esn] }
func (p *richProvider) Ring(ctx context.Context, plan RingPlan) error {
	return p.fakeProvider.Ring(ctx, plan)
}

func newRichRig(t *testing.T, start time.Time, names map[string]string, esns ...string) (*testRig, *richProvider) {
	t.Helper()
	dir := t.TempDir()
	fp := newFakeProvider(esns...)
	rp := &richProvider{fakeProvider: fp, names: names, cryo: map[string]bool{}}
	r := &testRig{t: t, dir: dir, clock: newFakeClock(start), prov: fp, loc: mustLoc(t, "America/Toronto")}
	r.open()
	r.prov = fp
	r.eng = NewEngine(r.store, r.tones, rp, r.clock)
	return r, rp
}

func TestMultiBotBroadcastAndPerBotVolumeAndRobotTag(t *testing.T) {
	r, _ := newRichRig(t, monMorning, map[string]string{"00ab0001": "Vector-A1B1", "00ab0004": "Vector-A4B4"}, "00ab0001", "00ab0004")
	r.start()
	r.add(Alarm{
		Name: "Wake", Enabled: true, Robots: []string{"00ab0001", "00ab0004"},
		Volume: 80, RobotVolumes: map[string]int{"00ab0001": 35, "00ab0004": 95},
		Message: "Rise {robot}",
		Rules:   []Rule{{Days: []string{"mon"}, Time: "06:45"}},
	})
	r.settle(31*time.Second, time.Second)
	waitFor(t, "both robots ring", func() bool { return r.prov.ringCount() >= 2 })

	r.prov.mu.Lock()
	byESN := map[string]RingPlan{}
	for _, p := range r.prov.rings {
		byESN[p.ESN] = p
	}
	r.prov.mu.Unlock()
	if byESN["00ab0001"].Volume != 35 || byESN["00ab0001"].Say != "Rise Vector-A1B1" {
		t.Fatalf("A1B1 plan mismatch: %+v", byESN["00ab0001"])
	}
	if byESN["00ab0004"].Volume != 95 || byESN["00ab0004"].Say != "Rise Vector-A4B4" {
		t.Fatalf("A4B4 plan mismatch: %+v", byESN["00ab0004"])
	}
}

func TestPerRuleRobotsOverride(t *testing.T) {
	r := newRig(t, monMorning, "00ab0001", "00ab0004", "00ab0005")
	r.start()
	r.add(Alarm{
		Name: "Split", Enabled: true, Robots: []string{"00ab0001"},
		Rules: []Rule{{Days: []string{"mon"}, Time: "06:45", Robots: []string{"00ab0004", "00ab0005"}}},
	})
	r.settle(31*time.Second, time.Second)
	waitFor(t, "rule target rings", func() bool { return r.prov.ringCount() >= 2 })
	r.prov.mu.Lock()
	var seen []string
	for _, p := range r.prov.rings {
		seen = append(seen, p.ESN)
	}
	r.prov.mu.Unlock()
	slices.Sort(seen)
	if !slices.Equal(seen, []string{"00ab0004", "00ab0005"}) {
		t.Fatalf("expected rule override targets only, got %v", seen)
	}
}

func TestMultiBotVoiceSynchronizedAndIndependentDismiss(t *testing.T) {
	// Synchronized alarm (default IndependentDismiss=false) + separate alarm on third bot.
	r := newRig(t, monMorning, "00ab0001", "00ab0004", "00ab0005")
	r.start()
	r.add(Alarm{Name: "Shared", Enabled: true, Robots: []string{"00ab0001", "00ab0004"},
		Rules: []Rule{{Days: []string{"mon"}, Time: "06:45"}}})
	r.add(Alarm{Name: "ThirdOnly", Enabled: true, Robots: []string{"00ab0005"},
		Rules: []Rule{{Days: []string{"mon"}, Time: "06:45"}}})
	r.settle(31*time.Second, time.Second)
	waitFor(t, "all 3 sessions active", func() bool {
		return r.eng.Active("00ab0001") && r.eng.Active("00ab0004") && r.eng.Active("00ab0005")
	})

	reply, handled := r.eng.HandleVoice("00ab0001", "stop")
	if !handled || reply != "Okay. Alarm off." {
		t.Fatalf("sync stop reply: %q handled=%v", reply, handled)
	}
	waitFor(t, "sibling stops too", func() bool { return !r.eng.Active("00ab0001") && !r.eng.Active("00ab0004") })
	if !r.eng.Active("00ab0005") {
		t.Fatal("unrelated alarm on third bot must stay active")
	}

	// IndependentDismiss=true keeps sibling ringing.
	r2 := newRig(t, monMorning, "00ab0001", "00ab0004")
	r2.start()
	r2.add(Alarm{Name: "Solo", Enabled: true, Robots: []string{"00ab0001", "00ab0004"}, IndependentDismiss: true,
		Rules: []Rule{{Days: []string{"mon"}, Time: "06:45"}}})
	r2.settle(31*time.Second, time.Second)
	waitFor(t, "both ringing", func() bool { return r2.eng.Active("00ab0001") && r2.eng.Active("00ab0004") })
	r2.eng.HandleVoice("00ab0001", "stop")
	waitFor(t, "speaking bot stops", func() bool { return !r2.eng.Active("00ab0001") })
	if !r2.eng.Active("00ab0004") {
		t.Fatal("sibling should keep ringing when independent_dismiss=true")
	}
}

func TestPerBotPauseAndAPIMetaAndListFilter(t *testing.T) {
	r, rp := newRichRig(t, monMorning, map[string]string{"00ab0001": "Vector-A1B1", "00ab0004": "Vector-A4B4"}, "00ab0001", "00ab0004")
	rp.cryo["00ab0004"] = true
	r.start()
	pausedTrue := true
	code, out := call(t, r, "POST", "robot_meta", map[string]any{"robot": "00ab0001", "nickname": "DeskBot", "paused": &pausedTrue})
	if code != 200 {
		t.Fatalf("robot_meta: %d %v", code, out)
	}
	shared := r.add(Alarm{Name: "Shared", Enabled: true, Robots: []string{"00ab0001", "00ab0004"},
		Rules: []Rule{{Days: []string{"mon"}, Time: "06:45"}}})
	r.add(Alarm{Name: "Other", Enabled: true, Robots: []string{"00ab0004"},
		Rules: []Rule{{Days: []string{"mon"}, Time: "07:00"}}})

	r.settle(31*time.Second, time.Second)
	waitFor(t, "a robot in Deep sleep rings", func() bool { return r.prov.ringCount() >= 1 })
	waitFor(t, "the paused robot is noted", func() bool { return countKind(r.store.Events(), "suppressed") >= 1 })
	r.prov.mu.Lock()
	for _, p := range r.prov.rings {
		if p.ESN == "00ab0001" {
			t.Fatal("paused robot should not ring")
		}
	}
	r.prov.mu.Unlock()

	req := httptest.NewRequest("GET", "/api/alarms/list?robot=00ab0001", nil)
	rec := httptest.NewRecorder()
	r.eng.ServeAPI(rec, req, "list")
	code = rec.Code
	var listOut map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &listOut)
	if code != 200 || len(listOut["alarms"].([]any)) != 1 {
		t.Fatalf("filtered list: %d %v", code, listOut)
	}
	stateCode, stOut := call(t, r, "GET", "state", nil)
	if stateCode != 200 || stOut["config_rev"] == nil {
		t.Fatalf("state missing config_rev: %d %v", stateCode, stOut)
	}
	// Test all targets when robot omitted in apiTest.
	testCode, testOut := call(t, r, "POST", "test", map[string]any{"id": shared.ID})
	if testCode != 200 || len(testOut["robots"].([]any)) != 2 {
		t.Fatalf("multi-bot test ring failed: %d %v", testCode, testOut)
	}
}

func TestVoiceTargetCrossBotAndAllRobots(t *testing.T) {
	r, _ := newRichRig(t, monNight, map[string]string{"00ab0001": "Vector-A1B1", "00ab0004": "Vector-A4B4"}, "00ab0001", "00ab0004")
	r.start()

	reply, handled := r.eng.HandleVoice("00ab0001", "set an alarm on all robots for seven thirty a m")
	if !handled || !strings.HasPrefix(reply, "Alarm set on all robots") {
		t.Fatalf("all robots voice set: %q handled=%v", reply, handled)
	}
	if got := r.store.Alarms()[0]; len(got.Robots) != 0 {
		t.Fatalf("all robots alarm should have empty Robots slice, got %v", got.Robots)
	}

	reply, handled = r.eng.HandleVoice("00ab0001", "set an alarm on a four b four for eight a m")
	if !handled || !strings.Contains(reply, "Vector-A4B4") {
		t.Fatalf("cross-bot set failed: %q handled=%v", reply, handled)
	}
	foundCross := false
	for _, a := range r.store.Alarms() {
		if slices.Equal(a.Robots, []string{"00ab0004"}) {
			foundCross = true
		}
	}
	if !foundCross {
		t.Fatal("expected alarm targeting 00ab0004")
	}

	reply, handled = r.eng.HandleVoice("00ab0001", "pause alarms on Vector-A4B4")
	if !handled || !strings.Contains(reply, "paused on Vector-A4B4") || !r.store.Settings().IsRobotPaused("00ab0004") {
		t.Fatalf("voice per-bot pause failed: %q paused=%v", reply, r.store.Settings().PausedRobots)
	}
}

func TestEarlyExitNextFireMatchesCandidates(t *testing.T) {
	loc := mustLoc(t, "America/Toronto")
	cases := []struct {
		alarm Alarm
		now   time.Time
	}{
		{
			Alarm{ID: "w1", Rules: []Rule{{Days: []string{"mon", "thu"}, Time: "06:45"}}, SkipDates: []string{"2026-12-07"}},
			time.Date(2026, 12, 7, 11, 0, 0, 0, time.UTC),
		},
		{
			Alarm{ID: "d1", Rules: []Rule{{Date: "2026-12-20", Time: "09:15"}, {Date: "2026-12-10", Time: "07:00"}}, SkipDates: []string{"2026-12-10"}},
			time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC),
		},
		{
			Alarm{ID: "dst", Timezone: "America/Toronto", Rules: []Rule{{Date: "2026-03-08", Time: "02:30"}}},
			time.Date(2026, 3, 8, 5, 0, 0, 0, time.UTC),
		},
	}
	for _, c := range cases {
		got, ok := c.alarm.NextFire(c.now, loc)
		var want Fire
		wantOK := false
		for _, cand := range c.alarm.Candidates(c.now, c.now.Add(366*24*time.Hour), loc) {
			if !cand.Skipped {
				want, wantOK = cand, true
				break
			}
		}
		if ok != wantOK || (ok && (got.At != want.At || got.Key != want.Key)) {
			t.Fatalf("%s mismatch: got=(%v, %+v) want=(%v, %+v)", c.alarm.ID, ok, got, wantOK, want)
		}
	}
}

func TestToneLibraryCacheLifecycle(t *testing.T) {
	lib, err := NewToneLibrary(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	wav := buildWAV(1, 1, 16000, 16, sineS16(16000, 520, 1.0, 1))
	id, err := lib.AddWAV("Desk Chime", wav)
	if err != nil {
		t.Fatal(err)
	}
	if !lib.Exists(id) {
		t.Fatal("cached tone missing after add")
	}
	if pcm, err := lib.PCM(id); err != nil || len(pcm) == 0 {
		t.Fatalf("PCM failed: %v", err)
	}
	if err := lib.Delete(id); err != nil || lib.Exists(id) {
		t.Fatalf("delete cache miss: %v", err)
	}
}

func TestVoiceBulkAlarmActionsRespectExplicitRobotScope(t *testing.T) {
	names := map[string]string{"00ab0001": "Amber", "00ab0004": "Cedar", "00ab0005": "Maple"}
	r, _ := newRichRig(t, monNight, names, "00ab0001", "00ab0004", "00ab0005")
	for esn, name := range names {
		r.add(weekdayAlarm(name, "07:30", esn))
	}
	for _, c := range []struct {
		phrase              string
		amber, cedar, maple bool
	}{
		{"cancel all alarms on Cedar and Maple", true, false, false},
		{"turn on all alarms on all robots", true, true, true},
		{"cancel all alarms on all robots", false, false, false},
	} {
		if reply, ok := r.eng.HandleVoice("00ab0001", c.phrase); !ok {
			t.Fatalf("%q was unhandled: %s", c.phrase, reply)
		}
		want := map[string]bool{"Amber": c.amber, "Cedar": c.cedar, "Maple": c.maple}
		for _, a := range r.store.Alarms() {
			if a.Enabled != want[a.Name] {
				t.Fatalf("%q changed %s to %v, want %v", c.phrase, a.Name, a.Enabled, want[a.Name])
			}
		}
	}
}

func TestVoiceDuplicateRobotAliasDoesNotSelectEitherRobot(t *testing.T) {
	r, _ := newRichRig(t, monNight, map[string]string{"00ab0001": "Cedar", "00ab0004": "Cedar"}, "00ab0001", "00ab0004")
	reply, ok := r.eng.HandleVoice("00ab0001", "set an alarm for seven on Cedar")
	if !ok || !strings.Contains(reply, "More than one robot") || len(r.store.Alarms()) != 0 {
		t.Fatalf("ambiguous target accepted: %q", reply)
	}
	reply, ok = r.eng.HandleVoice("00ab0001", "set an alarm for seven on 00ab0004")
	if !ok || len(r.store.Alarms()) != 1 || !slices.Equal(r.store.Alarms()[0].Robots, []string{"00ab0004"}) {
		t.Fatalf("unique serial was not resolved: %q", reply)
	}
}

func TestVoiceSkipKeepsLaterDatedRule(t *testing.T) {
	r := newRig(t, monNight, "00ab0001")
	now := r.clock.Now().In(r.loc)
	tomorrow, later := now.AddDate(0, 0, 1).Format(dateLayout), now.AddDate(0, 0, 2).Format(dateLayout)
	a := r.add(Alarm{Name: "Two appointments", Enabled: true, Robots: []string{"00ab0001"},
		Rules: []Rule{{Date: tomorrow, Time: "07:00"}, {Date: later, Time: "07:00"}}})
	reply, ok := r.eng.HandleVoice("00ab0001", "skip tomorrow's alarm")
	updated, exists := r.store.Get(a.ID)
	next, scheduled := updated.NextFire(now, r.loc)
	if !ok || !exists || !updated.Enabled || !scheduled || next.Date != later {
		t.Fatalf("skip failed to preserve the later alarm: %q, alarm=%+v, next=%+v", reply, updated, next)
	}
}
