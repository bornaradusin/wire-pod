package sdkapp

import (
	"path/filepath"
	"testing"
	"time"
)

func bhReset(t *testing.T) {
	t.Helper()
	bhMu.Lock()
	bhRobots, bhLoaded, bhPath = map[string]*bhRobot{}, false, filepath.Join(t.TempDir(), "bh.json")
	bhMu.Unlock()
}

func bhState(on, full, low bool, volts float64) haRobotState {
	s := haRobotState{Online: true, OnCharger: ptr(on), BatteryFull: ptr(full), BatteryLow: ptr(low)}
	if volts > 0 {
		s.BatteryVolts = ptr(volts)
	}
	return s
}

func TestBatteryHistoryFullRunAndCharge(t *testing.T) {
	bhReset(t)
	t0 := time.Date(2026, 12, 30, 14, 0, 0, 0, time.UTC)
	bhNote("ESN1", bhState(true, true, false, 0), t0)                       // full on the charger
	bhNote("esn1", bhState(false, false, false, 4.05), t0.Add(time.Minute)) // drives off
	bhNote("esn1", bhState(false, false, false, 3.8), t0.Add(6*time.Minute))
	bhNote("esn1", bhState(false, false, true, 3.62), t0.Add(12*time.Minute)) // low
	bhNote("esn1", bhState(true, false, true, 3.62), t0.Add(13*time.Minute))  // back home: 12 min run
	bhNote("esn1", bhState(true, true, false, 0), t0.Add(31*time.Minute))     // full: 18 min charge
	s := bhSummarize("esn1", t0.Add(32*time.Minute), time.UTC)
	if s.RunMinutes == nil || *s.RunMinutes != 12 {
		t.Fatalf("run minutes = %v, want 12", s.RunMinutes)
	}
	if s.ChargeMinutes == nil || *s.ChargeMinutes != 18 {
		t.Fatalf("charge minutes = %v, want 18", s.ChargeMinutes)
	}
	if len(s.Days) != 1 || s.Days[0].Date != "2026-12-30" {
		t.Fatalf("days = %+v", s.Days)
	}
	// saved and read back
	bhMu.Lock()
	bhRobots, bhLoaded = map[string]*bhRobot{}, false
	bhMu.Unlock()
	if s := bhSummarize("esn1", t0.Add(33*time.Minute), time.UTC); s.RunMinutes == nil || *s.RunMinutes != 12 {
		t.Fatalf("after reload run minutes = %v", s.RunMinutes)
	}
}

func TestBatteryHistorySkipsPartialRuns(t *testing.T) {
	bhReset(t)
	t0 := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	// left half charged: not a full run
	bhNote("esn2", bhState(true, false, false, 3.85), t0)
	bhNote("esn2", bhState(false, false, false, 3.85), t0.Add(time.Minute))
	bhNote("esn2", bhState(false, false, true, 3.62), t0.Add(8*time.Minute))
	bhNote("esn2", bhState(true, false, true, 3.62), t0.Add(9*time.Minute))
	// left full, came back without a low battery (sent home): not a full run, and no full charge after it
	bhNote("esn2", bhState(true, true, false, 0), t0.Add(60*time.Minute))
	bhNote("esn2", bhState(false, false, false, 4.05), t0.Add(61*time.Minute))
	bhNote("esn2", bhState(true, false, false, 3.95), t0.Add(70*time.Minute))
	bhNote("esn2", bhState(true, true, false, 0), t0.Add(80*time.Minute))
	// left full, back after a minute (picked up and put back)
	bhNote("esn2", bhState(false, false, true, 4.05), t0.Add(81*time.Minute))
	bhNote("esn2", bhState(true, false, true, 4.05), t0.Add(82*time.Minute))
	s := bhSummarize("esn2", t0.Add(90*time.Minute), time.UTC)
	if s.RunMinutes != nil {
		t.Fatalf("run minutes = %v, want none", *s.RunMinutes)
	}
	if s.ChargeMinutes == nil || *s.ChargeMinutes != 51 {
		// the first one docked low at 9 min and was full at 60
		t.Fatalf("charge minutes = %v, want 51", s.ChargeMinutes)
	}
}

func TestBatteryHistoryOfflineEndsRun(t *testing.T) {
	bhReset(t)
	t0 := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	bhNote("esn3", bhState(true, true, false, 0), t0)
	bhNote("esn3", bhState(false, false, false, 4.05), t0.Add(time.Minute))
	bhNote("esn3", haRobotState{Online: false}, t0.Add(5*time.Minute))
	bhNote("esn3", bhState(true, false, true, 3.6), t0.Add(30*time.Minute))
	if s := bhSummarize("esn3", t0.Add(31*time.Minute), time.UTC); s.RunMinutes != nil {
		t.Fatalf("run minutes = %v, want none", *s.RunMinutes)
	}
}

func TestBatteryHistoryFlickers(t *testing.T) {
	bhReset(t)
	t0 := time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)
	for i := 0; i < 6; i++ {
		bhFlicker("esn4", t0.Add(time.Duration(i)*5*time.Minute))
		bhFlicker("esn4", t0.Add(time.Duration(i)*5*time.Minute+10*time.Second)) // flapping: once a minute
	}
	s := bhSummarize("esn4", t0.Add(time.Hour), time.UTC)
	if s.FlickersToday != 6 || !s.FlickerNote {
		t.Fatalf("flickers = %d note %v, want 6 true", s.FlickersToday, s.FlickerNote)
	}
	if s := bhSummarize("esn4", t0.Add(24*time.Hour), time.UTC); s.FlickersToday != 0 || s.FlickerNote {
		t.Fatalf("next day flickers = %d", s.FlickersToday)
	}
}
