package perf

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/logger"
)

// /api/perf_start (POST {"quick":bool}), /api/perf_status (GET; ?format=state, text or json), /api/perf_cancel (POST).
// They sit under /api/, so the page password protects them like everything else there.
// One test at a time; the last result stays in memory until wire-pod restarts and is never sent anywhere.

type state struct {
	mu      sync.Mutex
	running bool
	part    string
	pct     float64
	started time.Time
	cancel  context.CancelFunc
	result  *Result
}

var st state

// Status is what the page polls while a test runs
type Status struct {
	Running bool    `json:"running"`
	Part    string  `json:"part"`
	Percent float64 `json:"percent"`
	Elapsed float64 `json:"elapsed_s"`
	Result  *Result `json:"result"`
}

// Start begins a test in the background; false when one is already running
func Start(o Options) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.running {
		return false
	}
	ctx, cancel := context.WithCancel(context.Background())
	st.running, st.part, st.pct, st.started, st.cancel = true, "Starting", 0, time.Now(), cancel
	go func() {
		logger.Println("Performance test started (" + map[bool]string{true: "quick", false: "normal"}[o.Quick] + ")")
		res := Run(ctx, o, func(part string, pct float64) {
			st.mu.Lock()
			st.part, st.pct = part, pct
			st.mu.Unlock()
		})
		cancel()
		st.mu.Lock()
		st.running, st.result, st.cancel = false, res, nil
		st.mu.Unlock()
		logger.Println("Performance test finished")
	}()
	return true
}

// Cancel stops a running test; its partial result is kept, marked as stopped
func Cancel() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !st.running || st.cancel == nil {
		return false
	}
	st.cancel()
	return true
}

func current() Status {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := Status{Running: st.running, Part: st.part, Percent: round2(st.pct), Result: st.result}
	if st.running {
		s.Elapsed = round2(time.Since(st.started).Seconds())
		s.Result = nil
	}
	return s
}

// HandleStart: POST, JSON body (or none) with "quick"
func HandleStart(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	var o Options
	if r.ContentLength != 0 {
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&o); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
	}
	if !Start(o) {
		http.Error(w, "a performance test is already running", http.StatusConflict)
		return
	}
	fmt.Fprint(w, "started")
}

// HandleCancel: POST
func HandleCancel(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "use POST", http.StatusMethodNotAllowed)
		return
	}
	if !Cancel() {
		fmt.Fprint(w, "not running")
		return
	}
	fmt.Fprint(w, "stopping")
}

// HandleStatus: JSON for the page; format=state is one line for scripts ("running <pct> <part>", "done", "none"),
// format=text is the plain summary, format=json the full result to save
func HandleStatus(w http.ResponseWriter, r *http.Request) {
	s := current()
	switch r.URL.Query().Get("format") {
	case "state":
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		switch {
		case s.Running:
			fmt.Fprintf(w, "running %.0f %s\n", s.Percent, s.Part)
		case s.Result != nil:
			fmt.Fprintln(w, "done")
		default:
			fmt.Fprintln(w, "none")
		}
	case "text":
		if s.Result == nil {
			http.Error(w, "no finished test yet", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, s.Result.Summary)
	case "json":
		if s.Result == nil {
			http.Error(w, "no finished test yet", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Disposition", `attachment; filename="wire-pod-performance-`+s.Result.Date+`.json"`)
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		enc.Encode(s.Result)
	default:
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s)
	}
}
