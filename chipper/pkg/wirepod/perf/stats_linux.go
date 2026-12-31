//go:build linux

// Linux, Android, Docker and LXC: /proc and the cgroup files, which need no special rights

package perf

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"syscall"
)

const memoryMeasure = "resident memory (RSS)"

func readProc() procStats {
	var s procStats
	var ru syscall.Rusage
	// counts every thread, the speech library's too
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) == nil {
		s.cpuSeconds = tvSeconds(ru.Utime) + tvSeconds(ru.Stime)
		s.cpuOK = true
	}
	f, err := os.Open("/proc/self/status")
	if err != nil {
		return s
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		if v, ok := kbField(line, "VmRSS:"); ok {
			s.rss, s.rssOK = v, true
		} else if v, ok := kbField(line, "VmHWM:"); ok {
			s.peak, s.peakOK = v, true
		}
	}
	return s
}

func tvSeconds(t syscall.Timeval) float64 {
	return float64(t.Sec) + float64(t.Usec)/1e6
}

// kbField reads "VmRSS:   34744 kB" style lines, in bytes
func kbField(line, name string) (uint64, bool) {
	if !strings.HasPrefix(line, name) {
		return 0, false
	}
	f := strings.Fields(strings.TrimPrefix(line, name))
	if len(f) == 0 {
		return 0, false
	}
	v, err := strconv.ParseUint(f[0], 10, 64)
	if err != nil {
		return 0, false
	}
	return v * 1024, true
}

func readHostRAM() (uint64, bool) {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if v, ok := kbField(sc.Text(), "MemTotal:"); ok {
			return v, true
		}
	}
	return 0, false
}

func readHostCPU() (busy, all float64, ok bool) {
	b, err := os.ReadFile("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	return parseProcStat(string(b))
}

// parseProcStat: the first "cpu" line; idle and iowait are the idle part
func parseProcStat(s string) (busy, all float64, ok bool) {
	line, _, _ := strings.Cut(s, "\n")
	f := strings.Fields(line)
	if len(f) < 5 || f[0] != "cpu" {
		return 0, 0, false
	}
	var idle float64
	for i, v := range f[1:] {
		if i >= 8 { // guest times are already counted in user and nice
			break
		}
		n, err := strconv.ParseFloat(v, 64)
		if err != nil {
			return 0, 0, false
		}
		all += n
		if i == 3 || i == 4 {
			idle += n
		}
	}
	return all - idle, all, all > 0
}

func readLimits() limits {
	var l limits
	base := "/sys/fs/cgroup"
	if own := ownCgroup(); own != "" {
		if _, err := os.Stat(base + own + "/cpu.max"); err == nil {
			base += own
		}
	}
	if b, err := os.ReadFile(base + "/cpu.max"); err == nil { // cgroup v2
		l.cpuCores, _ = parseCPUMax(string(b))
	} else {
		q, err1 := os.ReadFile("/sys/fs/cgroup/cpu/cpu.cfs_quota_us")
		p, err2 := os.ReadFile("/sys/fs/cgroup/cpu/cpu.cfs_period_us")
		if err1 == nil && err2 == nil {
			l.cpuCores, _ = parseCFS(string(q), string(p))
		}
	}
	if b, err := os.ReadFile(base + "/memory.max"); err == nil {
		l.memory, _ = parseMemLimit(string(b))
	} else if b, err := os.ReadFile("/sys/fs/cgroup/memory/memory.limit_in_bytes"); err == nil {
		l.memory, _ = parseMemLimit(string(b))
	}
	// a "limit" above the device's memory isn't one
	if total, ok := readHostRAM(); ok && l.memory >= total {
		l.memory = 0
	}
	return l
}

// ownCgroup: this process's cgroup v2 path, from "0::/path"
func ownCgroup() string {
	b, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(b), "\n") {
		if p, ok := strings.CutPrefix(line, "0::"); ok && p != "/" {
			return strings.TrimSpace(p)
		}
	}
	return ""
}

// parseCPUMax: cgroup v2 "max 100000" (no limit) or "150000 100000" (1.5 cores)
func parseCPUMax(s string) (float64, bool) {
	f := strings.Fields(s)
	if len(f) != 2 || f[0] == "max" {
		return 0, false
	}
	return parseCFS(f[0], f[1])
}

// parseCFS: cgroup v1 quota and period in microseconds; a quota of -1 is no limit
func parseCFS(quota, period string) (float64, bool) {
	q, err1 := strconv.ParseFloat(strings.TrimSpace(quota), 64)
	p, err2 := strconv.ParseFloat(strings.TrimSpace(period), 64)
	if err1 != nil || err2 != nil || q <= 0 || p <= 0 {
		return 0, false
	}
	return q / p, true
}

// parseMemLimit: "max" (v2) or a byte count; v1 shows "no limit" as a huge number
func parseMemLimit(s string) (uint64, bool) {
	s = strings.TrimSpace(s)
	if s == "max" {
		return 0, false
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil || v == 0 || v >= 1<<60 {
		return 0, false
	}
	return v, true
}
