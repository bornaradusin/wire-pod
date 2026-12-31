package perf

// what each platform file (stats_linux.go, stats_darwin.go, stats_windows.go, stats_other.go) provides:
//
//	readProc() procStats            this process: processor time of all its threads, memory now and its peak
//	readHostRAM() (uint64, bool)    the device's physical memory
//	readHostCPU() (busy, all, ok)   the device's processor time so far (busy and total), for how loaded it is
//	readLimits() limits             container limits, when wire-pod runs in one
//	memoryMeasure                   what "memory" means on this platform

type procStats struct {
	cpuSeconds float64
	cpuOK      bool
	rss        uint64 // memory in use now
	rssOK      bool
	peak       uint64 // the most it has used since it started
	peakOK     bool
}

type limits struct {
	cpuCores float64 // 0: no limit, or unknown
	memory   uint64  // 0: no limit, or unknown
}
