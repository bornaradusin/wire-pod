package perf

import (
	"strings"
	"testing"
	"time"
)

func f64(v float64) *float64 { return &v }

// a result for a device with 1 GiB: speech alone and with 3 robots, wire-pod idle at 1%
func sample(peakMiB, speechMs, concMs float64) *Result {
	r := &Result{}
	r.Speech.Measured, r.Speech.OnThisDevice, r.Speech.ClipSec = true, true, 6
	r.Memory.PeakMiB = f64(peakMiB)
	r.Workloads = []Workload{
		{Name: "idle", CPUDevice: f64(1)},
		{Name: "speech", P95Ms: f64(speechMs), Requests: 15},
		{Name: "concurrent", P95Ms: f64(concMs), Requests: 18},
	}
	return r
}

func TestVerdictLevels(t *testing.T) {
	gib := uint64(1024 * mib)
	for _, c := range []struct {
		name  string
		r     *Result
		limit uint64
		want  string
		says  string
	}{
		{"fast with room", sample(250, 300, 900), 0, "good", ""},
		{"memory tight", sample(600, 300, 900), 0, "ok", "Memory is getting tight"},
		{"memory short", sample(800, 300, 900), 0, "bad", "too little"},
		{"container limit counts", sample(300, 300, 900), 512 * mib, "ok", "this container may use"},
		{"slow speech", sample(250, 3000, 3500), 0, "ok", "a little slow"},
		{"very slow speech", sample(250, 5000, 9000), 0, "bad", "keep you waiting"},
		{"slow only with 3 robots", sample(250, 900, 5000), 0, "ok", "Fine for one robot"},
	} {
		v := judge(c.r, gib, c.limit)
		if v.Level != c.want || !strings.Contains(strings.Join(v.Reasons, " "), c.says) {
			t.Errorf("%s: %s %v", c.name, v.Level, v.Reasons)
		}
	}
}

func TestVerdictErrorsAndNoVerdict(t *testing.T) {
	r := sample(200, 300, 900)
	r.Workloads[1].Errors = 2
	if v := judge(r, 1024*mib, 0); v.Level != "bad" || !strings.Contains(v.Reasons[0], "2 of 15") {
		t.Fatalf("errors: %+v", v)
	}
	r = sample(200, 300, 900)
	r.Overhead.Cancelled = true
	if v := judge(r, 1024*mib, 0); v.Level != "none" {
		t.Fatalf("stopped test: %+v", v)
	}
	// speech elsewhere: judged on wire-pod alone, and it says so
	r = &Result{}
	r.Memory.PeakMiB = f64(40)
	r.Workloads = []Workload{{Name: "idle", CPUDevice: f64(0.04)}}
	if v := judge(r, 512*mib, 0); v.Level != "good" || !strings.Contains(strings.Join(v.Reasons, " "), "another computer") {
		t.Fatalf("remote speech: %+v", v)
	}
	if !strings.HasPrefix(summary(withVerdict(r)), "Good: this device runs wire-pod easily.") {
		t.Fatal("the summary starts with the verdict")
	}
}

func withVerdict(r *Result) *Result {
	r.Verdict = judge(r, 512*mib, 0)
	return r
}

func TestLiveReading(t *testing.T) {
	first := LiveNow()
	if first.CPU == nil || first.RAMMiB == nil || first.DeviceMiB == nil || first.RAMDevice == nil || first.CPUs == 0 {
		t.Fatalf("first reading %+v", first)
	}
	if again := LiveNow(); again.CPU != first.CPU {
		t.Fatal("a second call within a second must be the same reading")
	}
	time.Sleep(1100 * time.Millisecond)
	if next := LiveNow(); next.CPU == nil {
		t.Fatal("the next reading has a processor figure")
	}
}
