package perf

import (
	"encoding/json"
	"net/http"
	"runtime"
	"sync"
	"time"
)

// /api/perf_live: what wire-pod uses right now, for the Settings page while it's open.
// Nothing runs in the background: each call compares with the previous call's reading.

// Live is one reading
type Live struct {
	CPU        *float64 `json:"cpu_pct_of_device"` // since the last reading; null on the first one
	DeviceBusy *float64 `json:"device_busy_pct"`   // everything on the device, wire-pod included
	RAMMiB     *float64 `json:"ram_mib"`
	RAMDevice  *float64 `json:"ram_pct_of_device"`
	PeakMiB    *float64 `json:"peak_mib"` // the most since wire-pod started
	DeviceMiB  *float64 `json:"device_ram_mib"`
	LimitMiB   *float64 `json:"container_ram_limit_mib"`
	CPUs       int      `json:"cpus"`
	Measure    string   `json:"memory_measure"`
}

var live struct {
	mu       sync.Mutex
	cpu      float64
	cpuOK    bool
	hb, ha   float64
	hostOK   bool
	at       time.Time
	cached   Live
	cachedAt time.Time
}

// LiveNow: a new reading at most once a second; a reading older than a minute isn't compared with
func LiveNow() Live {
	live.mu.Lock()
	defer live.mu.Unlock()
	now := time.Now()
	if now.Sub(live.cachedAt) < time.Second {
		return live.cached
	}
	p := readProc()
	hb, ha, hok := readHostCPU()
	// nothing recent to compare with (the page was just opened): a second reading half a second later
	if gap := now.Sub(live.at).Seconds(); gap <= 0 || gap >= 60 {
		live.cpu, live.cpuOK, live.hb, live.ha, live.hostOK, live.at = p.cpuSeconds, p.cpuOK, hb, ha, hok, now
		time.Sleep(500 * time.Millisecond)
		now = time.Now()
		p = readProc()
		hb, ha, hok = readHostCPU()
	}
	cpus := runtime.NumCPU()
	l := Live{CPUs: cpus, Measure: memoryMeasure}
	if gap := now.Sub(live.at).Seconds(); gap > 0 && gap < 60 {
		if p.cpuOK && live.cpuOK {
			l.CPU = num(CPUSharePct(p.cpuSeconds-live.cpu, gap, cpus))
		}
		if hok && live.hostOK && ha > live.ha {
			l.DeviceBusy = num(100*(hb-live.hb)/(ha-live.ha), true)
		}
	}
	total, totalOK := readHostRAM()
	if totalOK {
		l.DeviceMiB = num(mibOf(total), true)
	}
	if lim := readLimits(); lim.memory > 0 {
		l.LimitMiB = num(mibOf(lim.memory), true)
	}
	if p.rssOK {
		l.RAMMiB = num(mibOf(p.rss), true)
		l.RAMDevice = num(RAMSharePct(p.rss, total))
	}
	if p.peakOK {
		l.PeakMiB = num(mibOf(p.peak), true)
	}
	live.cpu, live.cpuOK, live.hb, live.ha, live.hostOK, live.at = p.cpuSeconds, p.cpuOK, hb, ha, hok, now
	live.cached, live.cachedAt = l, now
	return l
}

// HandleLive: GET
func HandleLive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(LiveNow())
}
