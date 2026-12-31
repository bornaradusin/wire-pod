package perf

import (
	"math"
	"testing"
)

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestCPUShare(t *testing.T) {
	// one busy thread on 4 cores for 10 s is a quarter of the device
	if v, ok := CPUSharePct(10, 10, 4); !ok || !near(v, 25) {
		t.Fatalf("one thread on 4 cores: %v %v", v, ok)
	}
	if v, ok := OneCorePct(10, 10); !ok || !near(v, 100) {
		t.Fatalf("one core: %v", v)
	}
	// two full cores in a 1.5-core container is over its limit's worth: 133%
	if v, ok := QuotaSharePct(20, 10, 1.5); !ok || !near(v, 100*20/10/1.5) {
		t.Fatalf("quota: %v", v)
	}
	for _, c := range []struct {
		cpu, wall float64
		n         int
	}{{1, 0, 4}, {1, 1, 0}, {-1, 1, 2}} {
		if _, ok := CPUSharePct(c.cpu, c.wall, c.n); ok {
			t.Fatalf("%+v should be not measured", c)
		}
	}
	if _, ok := QuotaSharePct(1, 1, 0); ok {
		t.Fatal("no limit should be not measured")
	}
}

func TestRAMShare(t *testing.T) {
	if v, ok := RAMSharePct(128*mib, 512*mib); !ok || !near(v, 25) {
		t.Fatalf("128 of 512 MiB: %v", v)
	}
	if _, ok := RAMSharePct(1, 0); ok {
		t.Fatal("unknown total should be not measured")
	}
}

func TestPercentile(t *testing.T) {
	v := []float64{5, 1, 4, 2, 3, 10, 9, 8, 7, 6}
	if p := Percentile(v, 50); p != 5 {
		t.Fatalf("median %v", p)
	}
	if p := Percentile(v, 95); p != 10 {
		t.Fatalf("p95 %v", p)
	}
	if p := Percentile(nil, 50); p != 0 {
		t.Fatalf("empty %v", p)
	}
	if v[0] != 5 {
		t.Fatal("Percentile changed its input")
	}
}

func TestNumNotMeasured(t *testing.T) {
	if num(3, false) != nil || num(math.NaN(), true) != nil || num(math.Inf(1), true) != nil {
		t.Fatal("unmeasured values must be nil, not 0")
	}
	if p := num(0, true); p == nil || *p != 0 {
		t.Fatal("a measured zero must stay zero")
	}
}

func TestMergeRoundsUsesMiddleRound(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	rows := []Workload{
		{Name: "text", CPUDevice: f(10), P95Ms: f(1), Requests: 5, Seconds: 1},
		{Name: "text", CPUDevice: f(90), P95Ms: f(3), Requests: 5, Seconds: 1, Errors: 1},
		{Name: "text", CPUDevice: f(20), P95Ms: f(2), Requests: 5, Seconds: 1},
	}
	m := mergeRounds(rows)[0]
	if *m.CPUDevice != 20 || *m.P95Ms != 3 || m.Requests != 15 || m.Errors != 1 || m.Rounds != 3 || m.Seconds != 3 {
		t.Fatalf("merged %+v", m)
	}
	if m.RAMMiB != nil {
		t.Fatal("missing values must stay missing")
	}
}
