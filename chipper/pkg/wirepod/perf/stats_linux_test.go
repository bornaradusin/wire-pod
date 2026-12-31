//go:build linux

package perf

import "testing"

func TestCgroupLimits(t *testing.T) {
	if c, ok := parseCPUMax("max 100000\n"); ok || c != 0 {
		t.Fatal("max is no limit")
	}
	if c, ok := parseCPUMax("150000 100000\n"); !ok || c != 1.5 {
		t.Fatalf("1.5 cores: %v", c)
	}
	if _, ok := parseCFS("-1", "100000"); ok {
		t.Fatal("v1 -1 is no limit")
	}
	if c, ok := parseCFS("200000\n", "100000\n"); !ok || c != 2 {
		t.Fatalf("v1 2 cores: %v", c)
	}
	if _, ok := parseMemLimit("max\n"); ok {
		t.Fatal("max memory is no limit")
	}
	if _, ok := parseMemLimit("9223372036854771712"); ok {
		t.Fatal("v1's huge number is no limit")
	}
	if m, ok := parseMemLimit("536870912\n"); !ok || m != 512*mib {
		t.Fatalf("512 MiB: %v", m)
	}
}

func TestProcStat(t *testing.T) {
	// user nice system idle iowait irq softirq steal guest guest_nice
	busy, all, ok := parseProcStat("cpu  100 0 50 800 50 0 0 0 30 0\ncpu0 1 2 3 4\n")
	if !ok || all != 1000 || busy != 150 {
		t.Fatalf("busy %v all %v", busy, all)
	}
	if _, _, ok := parseProcStat("intr 1 2 3"); ok {
		t.Fatal("not a cpu line")
	}
}

func TestReadsThisProcess(t *testing.T) {
	p := readProc()
	if !p.cpuOK || !p.rssOK || !p.peakOK || p.rss == 0 || p.peak < p.rss {
		t.Fatalf("this process: %+v", p)
	}
	if ram, ok := readHostRAM(); !ok || ram < p.rss {
		t.Fatalf("device memory %v", ram)
	}
	if _, _, ok := readHostCPU(); !ok {
		t.Fatal("device processor time")
	}
}
