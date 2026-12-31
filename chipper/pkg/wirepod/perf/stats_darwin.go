//go:build darwin

// Mac: processor time and peak memory need no special rights; memory in use right now isn't readable
// without asking the system for this task's details, so only the peak is shown.

package perf

import (
	"syscall"

	"golang.org/x/sys/unix"
)

const memoryMeasure = "peak resident memory (Mac shows the peak only)"

func readProc() procStats {
	var s procStats
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		s.cpuSeconds = float64(ru.Utime.Sec) + float64(ru.Utime.Usec)/1e6 + float64(ru.Stime.Sec) + float64(ru.Stime.Usec)/1e6
		s.cpuOK = true
		s.peak, s.peakOK = uint64(ru.Maxrss), true // bytes on a Mac
	}
	return s
}

func readHostRAM() (uint64, bool) {
	v, err := unix.SysctlUint64("hw.memsize")
	return v, err == nil && v > 0
}

func readHostCPU() (busy, all float64, ok bool) {
	return 0, 0, false
}

func readLimits() limits {
	return limits{}
}
