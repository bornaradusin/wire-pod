//go:build !linux && !darwin && !windows

package perf

const memoryMeasure = "not readable on this system"

func readProc() procStats                       { return procStats{} }
func readHostRAM() (uint64, bool)               { return 0, false }
func readHostCPU() (busy, all float64, ok bool) { return 0, 0, false }
func readLimits() limits                        { return limits{} }
