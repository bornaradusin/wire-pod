//go:build windows

// Windows: the process's working set (its memory in physical RAM) and processor times from kernel32

package perf

import (
	"syscall"
	"unsafe"
)

const memoryMeasure = "working set"

var (
	kernel32              = syscall.NewLazyDLL("kernel32.dll")
	procGetProcessMemInfo = kernel32.NewProc("K32GetProcessMemoryInfo")
	procGlobalMemStatusEx = kernel32.NewProc("GlobalMemoryStatusEx")
	procGetSystemTimes    = kernel32.NewProc("GetSystemTimes")
)

type processMemoryCounters struct {
	cb                         uint32
	pageFaultCount             uint32
	peakWorkingSetSize         uintptr
	workingSetSize             uintptr
	quotaPeakPagedPoolUsage    uintptr
	quotaPagedPoolUsage        uintptr
	quotaPeakNonPagedPoolUsage uintptr
	quotaNonPagedPoolUsage     uintptr
	pagefileUsage              uintptr
	peakPagefileUsage          uintptr
}

type memoryStatusEx struct {
	length               uint32
	memoryLoad           uint32
	totalPhys            uint64
	availPhys            uint64
	totalPageFile        uint64
	availPageFile        uint64
	totalVirtual         uint64
	availVirtual         uint64
	availExtendedVirtual uint64
}

func filetimeSeconds(f syscall.Filetime) float64 {
	return float64(uint64(f.HighDateTime)<<32|uint64(f.LowDateTime)) / 1e7 // 100 ns steps
}

func readProc() procStats {
	var s procStats
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return s
	}
	var created, exited, kernel, user syscall.Filetime
	if syscall.GetProcessTimes(h, &created, &exited, &kernel, &user) == nil {
		s.cpuSeconds = filetimeSeconds(kernel) + filetimeSeconds(user)
		s.cpuOK = true
	}
	var m processMemoryCounters
	m.cb = uint32(unsafe.Sizeof(m))
	if r, _, _ := procGetProcessMemInfo.Call(uintptr(h), uintptr(unsafe.Pointer(&m)), uintptr(m.cb)); r != 0 {
		s.rss, s.rssOK = uint64(m.workingSetSize), true
		s.peak, s.peakOK = uint64(m.peakWorkingSetSize), true
	}
	return s
}

func readHostRAM() (uint64, bool) {
	var m memoryStatusEx
	m.length = uint32(unsafe.Sizeof(m))
	if r, _, _ := procGlobalMemStatusEx.Call(uintptr(unsafe.Pointer(&m))); r == 0 {
		return 0, false
	}
	return m.totalPhys, m.totalPhys > 0
}

func readHostCPU() (busy, all float64, ok bool) {
	var idle, kernel, user syscall.Filetime
	if r, _, _ := procGetSystemTimes.Call(uintptr(unsafe.Pointer(&idle)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user))); r == 0 {
		return 0, 0, false
	}
	all = filetimeSeconds(kernel) + filetimeSeconds(user) // kernel time includes idle time
	return all - filetimeSeconds(idle), all, all > 0
}

func readLimits() limits {
	return limits{}
}
