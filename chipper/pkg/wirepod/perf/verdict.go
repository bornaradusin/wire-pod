package perf

import (
	"fmt"
	"math"
)

// Verdict: is this device good for wire-pod? Level is "good", "ok", "bad" or "none" (test stopped early).
type Verdict struct {
	Level   string   `json:"level"`
	Text    string   `json:"text"`
	Reasons []string `json:"reasons"`
}

// the limits, in one place:
// memory: wire-pod's highest use as a share of the device's memory (or the container's limit)
// speech: how long the test sentence took to recognise, the slowest 5%, alone and with 3 robots at once
// idle: wire-pod's processor share with nothing to do
const (
	memOK, memBad       = 50.0, 75.0 // % of memory
	speechOK, speechBad = 2.0, 4.0   // seconds, one robot
	concOK, concBad     = 4.0, 8.0   // seconds, 3 robots at once
	idleOK, idleBad     = 10.0, 25.0 // % of the processor
)

func judge(r *Result, deviceRAM, limit uint64) Verdict {
	if r.Overhead.Cancelled {
		return Verdict{Level: "none", Text: "No verdict: the test was stopped before the end."}
	}
	level := 0 // 0 good, 1 ok, 2 bad
	var reasons []string
	note := func(l int, why string) {
		if l > level {
			level = l
		}
		reasons = append(reasons, why)
	}
	row := func(name string) *Workload {
		for i := range r.Workloads {
			if r.Workloads[i].Name == name {
				return &r.Workloads[i]
			}
		}
		return nil
	}

	// memory
	total, of := deviceRAM, "this device's memory"
	if limit > 0 && (total == 0 || limit < total) {
		total, of = limit, "the memory this container may use"
	}
	peak := r.Memory.PeakMiB
	if peak == nil {
		peak = r.Memory.EverPeakMiB // a Mac only knows the peak
	}
	if peak != nil && total > 0 {
		pct := 100 * *peak / mibOf(total)
		switch {
		case pct > memBad:
			note(2, fmt.Sprintf("wire-pod needed %.0f MB, %.0f%% of %s. That leaves too little for the rest of the device.", *peak, pct, of))
		case pct > memOK:
			note(1, fmt.Sprintf("wire-pod needed %.0f MB, %.0f%% of %s. Memory is getting tight.", *peak, pct, of))
		}
	}

	// speech
	clip := fmt.Sprintf("a %.0f-second sentence", math.Max(1, math.Round(r.Speech.ClipSec)))
	if w := row("speech"); w != nil {
		if w.Errors > 0 {
			note(2, fmt.Sprintf("%d of %d test sentences couldn't be recognised.", w.Errors, w.Requests))
		}
		if w.P95Ms != nil {
			sec := *w.P95Ms / 1000
			switch {
			case sec > speechBad:
				note(2, fmt.Sprintf("Understanding %s took up to %.1f seconds. Your robot would keep you waiting.", clip, sec))
			case sec > speechOK:
				note(1, fmt.Sprintf("Understanding %s took up to %.1f seconds. Answers will feel a little slow.", clip, sec))
			}
		}
	}
	if w := row("concurrent"); w != nil {
		if w.Errors > 0 {
			note(2, fmt.Sprintf("%d of %d sentences failed when several robots talked at once.", w.Errors, w.Requests))
		}
		if w.P95Ms != nil {
			sec := *w.P95Ms / 1000
			switch {
			case sec > concBad:
				note(2, fmt.Sprintf("With 3 robots talking at once, %s took up to %.1f seconds.", clip, sec))
			case sec > concOK:
				note(1, fmt.Sprintf("With 3 robots talking at once, %s took up to %.1f seconds. Fine for one robot.", clip, sec))
			}
		}
	}

	// idle
	if w := row("idle"); w != nil && w.CPUDevice != nil {
		switch {
		case *w.CPUDevice > idleBad:
			note(2, fmt.Sprintf("wire-pod used %.0f%% of the processor while doing nothing.", *w.CPUDevice))
		case *w.CPUDevice > idleOK:
			note(1, fmt.Sprintf("wire-pod used %.0f%% of the processor while doing nothing.", *w.CPUDevice))
		}
	}

	if peak == nil && row("idle") != nil && row("idle").CPUDevice == nil {
		return Verdict{Level: "none", Text: "No verdict: this system doesn't let wire-pod read its own processor and memory use.", Reasons: reasons}
	}
	v := Verdict{Reasons: reasons}
	switch level {
	case 0:
		v.Level, v.Text = "good", "Good: this device runs wire-pod easily."
	case 1:
		v.Level, v.Text = "ok", "OK: wire-pod works on this device, with a catch."
	default:
		v.Level, v.Text = "bad", "Not good: this device struggles with wire-pod."
	}
	if !r.Speech.Measured && r.Speech.OnThisDevice {
		v.Reasons = append(v.Reasons, "Speech wasn't tested, so this only covers wire-pod itself.")
	} else if !r.Speech.OnThisDevice {
		v.Reasons = append(v.Reasons, "Speech is handled by another computer, so this only covers wire-pod itself.")
	}
	return v
}
