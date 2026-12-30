package robotlog

// What happened: restarts, error numbers and program crashes, read from the log a WallyOS robot already sends.
// Nothing extra runs on the robot. The reason for a restart comes from his last lines before it:
//   update complete            -> restarted to finish an update
//   System is rebooting        -> restarted because someone asked (page, app, SSH)
//   services stopping (signal) -> switched off and on again
//   DisplayFaultCode: N        -> showed error N
//   nothing, 23:50-00:30       -> the nightly restart (not listed)
//   nothing at other times     -> restarted without warning (battery ran out, or he froze)
// A start is "wally-services <pid> started". Kept in robot-logs/<esn>/events.json, last 7 days.

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Event struct {
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`              // update, asked, switched_off, error, no_warning, crash, nightly
	Code    int       `json:"code,omitempty"`    // error number
	Program string    `json:"program,omitempty"` // crashed program
}

const maxEvents = 200

var (
	faultRe   = regexp.MustCompile(`DisplayFaultCode: (\d{3,4})`)
	startRe   = regexp.MustCompile(`\bwally-services \d+ started\b`)
	crashRe   = regexp.MustCompile(`crash dump: ([A-Za-z][A-Za-z0-9_-]*?)(?:[-_.][0-9][^ ]*)? \(`)
	stopRe    = regexp.MustCompile(`Exiting for signal 15|Stopping Victor robot daemon|Stopping Anki Camera Service`)
	eventsMu  sync.Mutex
	pending   = map[string]Event{} // reason seen since his last start, per robot
	eventsNow = time.Now           // tests change it
)

func eventsFile(source string) string { return filepath.Join(Dir, source, "events.json") }

func loadEvents(source string) []Event {
	var ev []Event
	if data, err := os.ReadFile(eventsFile(source)); err == nil {
		json.Unmarshal(data, &ev)
	}
	return ev
}

func addEvent(source string, e Event) {
	ev := loadEvents(source)
	cut := eventsNow().AddDate(0, 0, -keepDays)
	keep := ev[:0]
	for _, x := range ev {
		if x.At.After(cut) {
			keep = append(keep, x)
		}
	}
	keep = append(keep, e)
	if len(keep) > maxEvents {
		keep = keep[len(keep)-maxEvents:]
	}
	if data, err := json.Marshal(keep); err == nil {
		os.MkdirAll(filepath.Join(Dir, source), 0o755)
		tmp := eventsFile(source) + ".tmp"
		if os.WriteFile(tmp, data, 0o644) == nil {
			os.Rename(tmp, eventsFile(source))
		}
	}
}

// noteLine looks at one log line of a robot
func noteLine(source, line string) {
	if !esnRe.MatchString(source) {
		return // only robots that said who they are
	}
	line = strings.ReplaceAll(line, "\x1f", " ")
	eventsMu.Lock()
	defer eventsMu.Unlock()
	now := eventsNow()
	p := pending[source]
	switch {
	case startRe.MatchString(line):
		e := p
		e.At = now
		if e.Kind == "" {
			e.Kind = "no_warning"
			if h, m := now.Hour(), now.Minute(); h == 23 && m >= 50 || h == 0 && m <= 30 {
				e.Kind = "nightly"
			}
		}
		delete(pending, source)
		addEvent(source, e)
	case strings.Contains(line, "update complete"):
		pending[source] = Event{Kind: "update"}
	case strings.Contains(line, "System is rebooting"):
		if p.Kind != "update" && p.Kind != "error" {
			pending[source] = Event{Kind: "asked"}
		}
	case stopRe.MatchString(line):
		if p.Kind == "" {
			pending[source] = Event{Kind: "switched_off"}
		}
	default:
		if m := faultRe.FindStringSubmatch(line); m != nil {
			code, _ := strconv.Atoi(m[1])
			pending[source] = Event{Kind: "error", Code: code}
		} else if m := crashRe.FindStringSubmatch(line); m != nil {
			addEvent(source, Event{At: now, Kind: "crash", Program: m[1]})
		}
	}
}

// GET /api-robotlog/events?serial=ESN: what happened in the last 7 days, newest first (nightly restarts left out)
func eventsHandler(w http.ResponseWriter, r *http.Request) {
	esn := strings.ToLower(strings.TrimSpace(r.FormValue("serial")))
	if !esnRe.MatchString(esn) {
		http.Error(w, "bad serial", http.StatusBadRequest)
		return
	}
	eventsMu.Lock()
	ev := loadEvents(esn)
	eventsMu.Unlock()
	cut := eventsNow().AddDate(0, 0, -keepDays)
	out := []Event{}
	for i := len(ev) - 1; i >= 0; i-- {
		if ev[i].Kind != "nightly" && ev[i].At.After(cut) {
			out = append(out, ev[i])
		}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"events": out, "has_log": len(listDays(esn)) > 0})
}
