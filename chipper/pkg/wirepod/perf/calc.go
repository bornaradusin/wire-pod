// Package perf is wire-pod's performance test: how much of the device's processor and memory wire-pod uses,
// measured from the operating system (so speech libraries count too, not only Go's own memory).
// Nothing runs until someone starts a test, and the test never answers or moves a robot.
package perf

import (
	"math"
	"sort"
)

const mib = 1024 * 1024

// CPUSharePct: wire-pod's share of the whole device's processor over an interval.
// One busy thread on a 4-core device is 25%.
func CPUSharePct(cpuSeconds, wallSeconds float64, cpus int) (float64, bool) {
	if wallSeconds <= 0 || cpus <= 0 || cpuSeconds < 0 {
		return 0, false
	}
	return 100 * cpuSeconds / wallSeconds / float64(cpus), true
}

// OneCorePct: the same, counted against a single core (can pass 100% on several cores)
func OneCorePct(cpuSeconds, wallSeconds float64) (float64, bool) {
	if wallSeconds <= 0 || cpuSeconds < 0 {
		return 0, false
	}
	return 100 * cpuSeconds / wallSeconds, true
}

// QuotaSharePct: share of a container's processor limit, given in cores (1.5 = one and a half cores)
func QuotaSharePct(cpuSeconds, wallSeconds, quotaCores float64) (float64, bool) {
	if quotaCores <= 0 {
		return 0, false
	}
	v, ok := OneCorePct(cpuSeconds, wallSeconds)
	return v / quotaCores, ok
}

// RAMSharePct: share of the device's (or container's) memory
func RAMSharePct(bytes, total uint64) (float64, bool) {
	if total == 0 {
		return 0, false
	}
	return 100 * float64(bytes) / float64(total), true
}

// Percentile by nearest rank, p from 0 to 100. Zero values when there are none.
func Percentile(values []float64, p float64) float64 {
	if len(values) == 0 {
		return 0
	}
	s := append([]float64(nil), values...)
	sort.Float64s(s)
	rank := int(math.Ceil(p / 100 * float64(len(s))))
	if rank < 1 {
		rank = 1
	}
	if rank > len(s) {
		rank = len(s)
	}
	return s[rank-1]
}

// num: a measured value, or nil (shown as "not measured" / null) when the platform can't tell
func num(v float64, ok bool) *float64 {
	if !ok || math.IsNaN(v) || math.IsInf(v, 0) {
		return nil
	}
	r := math.Round(v*100) / 100
	return &r
}

func mibOf(b uint64) float64 {
	return float64(b) / mib
}
