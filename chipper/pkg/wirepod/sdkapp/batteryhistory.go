package sdkapp

// Battery history for the robot page's Battery card: how long a full charge lasts off the charger, how long
// charging to full takes, and how often the charger contact drops while he sits still. Built from the battery
// check wire-pod makes once a minute and the state changes robots already send; nothing extra runs on the robot.
//
// Only full runs count (left the charger full, came back with a low battery) and only full charges (docked
// low, charged to full), so the numbers compare with Anki's figures (about 25 minutes active, about 30 to
// charge). Kept 30 days in batteryHistory.json.

import (
	"encoding/json"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
)

const (
	bhKeep        = 30 * 24 * time.Hour
	bhMinRun      = 3 * time.Minute // shorter: picked up and put back, or a re-dock
	bhMaxRun      = 4 * time.Hour
	bhMaxCharge   = 4 * time.Hour
	bhFullVolts   = 4.0 // left the charger at or above this: a full run
	bhLowVolts    = 3.7 // docked at or below this: a full charge
	bhFlickerNote = 5   // contact drops in a day before the card mentions them
)

type bhEntry struct {
	At      time.Time `json:"at"`
	Minutes float64   `json:"minutes"`
}

type bhRobot struct {
	Runs     []bhEntry   `json:"runs"`
	Charges  []bhEntry   `json:"charges"`
	Flickers []time.Time `json:"flickers"`

	// live tracking, not saved
	known      bool
	onCharger  bool
	offSince   time.Time
	offFull    bool // left the charger full
	offLow     bool // battery went low during this run
	onSince    time.Time
	onLow      bool // docked with a low battery
	lastVolts  float64
	lastFull   bool
	lastLowLvl bool
}

var (
	bhMu     sync.Mutex
	bhRobots = map[string]*bhRobot{}
	bhLoaded bool
	bhPath   = "" // tests set it
)

func bhFile() string {
	if bhPath != "" {
		return bhPath
	}
	return filepath.Join(vars.JdocsDir, "batteryHistory.json")
}

// bhLoad reads the saved history once (bhMu held)
func bhLoad() {
	if bhLoaded {
		return
	}
	bhLoaded = true
	data, err := os.ReadFile(bhFile())
	if err != nil {
		return
	}
	saved := map[string]*bhRobot{}
	if json.Unmarshal(data, &saved) == nil {
		for esn, r := range saved {
			if r != nil {
				bhRobots[esn] = r
			}
		}
	}
}

// bhSave writes the history (bhMu held); drops entries older than 30 days
func bhSave(now time.Time) {
	cut := now.Add(-bhKeep)
	for _, r := range bhRobots {
		r.Runs = bhTrim(r.Runs, cut)
		r.Charges = bhTrim(r.Charges, cut)
		i := 0
		for i < len(r.Flickers) && r.Flickers[i].Before(cut) {
			i++
		}
		r.Flickers = r.Flickers[i:]
	}
	data, err := json.Marshal(bhRobots)
	if err != nil {
		return
	}
	tmp := bhFile() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		os.Rename(tmp, bhFile())
	}
}

func bhTrim(e []bhEntry, cut time.Time) []bhEntry {
	i := 0
	for i < len(e) && e[i].At.Before(cut) {
		i++
	}
	return e[i:]
}

func bhGet(esn string) *bhRobot {
	bhLoad()
	r, ok := bhRobots[esn]
	if !ok {
		r = &bhRobot{}
		bhRobots[esn] = r
	}
	return r
}

// bhNote follows a robot's state: called with every state update (battery check, pushed changes)
func bhNote(esn string, s haRobotState, now time.Time) {
	esn = strings.ToLower(esn)
	bhMu.Lock()
	defer bhMu.Unlock()
	r := bhGet(esn)
	if !s.Online || s.OnCharger == nil {
		if !s.Online {
			// offline: whatever run or charge was going on can't be measured
			r.known, r.offSince, r.onSince = false, time.Time{}, time.Time{}
		}
		return
	}
	full := s.BatteryFull != nil && *s.BatteryFull
	lowLvl := s.BatteryLow != nil && *s.BatteryLow
	volts := 0.0
	if s.BatteryVolts != nil {
		volts = *s.BatteryVolts
	}
	on := *s.OnCharger
	saved := false

	if r.known && on != r.onCharger {
		if !on {
			// left the charger: full if the last reading on the charger said so
			r.offSince = now
			r.offFull = r.lastFull || r.lastVolts >= bhFullVolts
			r.offLow = false
			r.onSince = time.Time{}
		} else {
			// back on the charger
			if !r.offSince.IsZero() {
				d := now.Sub(r.offSince)
				if r.offFull && (r.offLow || lowLvl) && d >= bhMinRun && d <= bhMaxRun {
					r.Runs = append(r.Runs, bhEntry{At: now, Minutes: d.Minutes()})
					saved = true
				}
			}
			r.onSince = now
			r.onLow = r.offLow || lowLvl || r.lastLowLvl || (r.lastVolts > 0 && r.lastVolts <= bhLowVolts)
			r.offSince = time.Time{}
		}
	}
	if !on && (lowLvl || (volts > 0 && volts <= bhLowVolts)) {
		r.offLow = true
	}
	if on && full && !r.onSince.IsZero() {
		d := now.Sub(r.onSince)
		if r.onLow && d <= bhMaxCharge {
			r.Charges = append(r.Charges, bhEntry{At: now, Minutes: d.Minutes()})
			saved = true
		}
		r.onSince = time.Time{}
	}

	r.known, r.onCharger = true, on
	r.lastFull, r.lastLowLvl = full, lowLvl
	if volts > 0 && !full {
		r.lastVolts = volts
	}
	if saved {
		bhSave(now)
	}
}

// bhFlicker counts a charger contact drop while he sat still and charging (WallyOS tells wire-pod; for other
// robots the Home Assistant state stream sees it)
func bhFlicker(esn string, now time.Time) {
	bhMu.Lock()
	defer bhMu.Unlock()
	r := bhGet(strings.ToLower(esn))
	// a flapping contact counts once a minute (also keeps a flood of events from growing the file)
	if n := len(r.Flickers); n > 0 && now.Sub(r.Flickers[n-1]) < time.Minute {
		return
	}
	r.Flickers = append(r.Flickers, now)
	bhSave(now)
}

type bhDay struct {
	Date    string  `json:"date"`
	Minutes float64 `json:"minutes"`
}

type bhSummary struct {
	RunMinutes        *float64 `json:"run_minutes"`    // average of the last 5 full runs
	ChargeMinutes     *float64 `json:"charge_minutes"` // the last full charge
	Days              []bhDay  `json:"days"`           // average full run per day, last 30 days
	FlickersToday     int      `json:"flickers_today"`
	FlickerNote       bool     `json:"flicker_note"`
	AnkiRunMinutes    int      `json:"anki_run_minutes"`
	AnkiChargeMinutes int      `json:"anki_charge_minutes"`
}

func bhSummarize(esn string, now time.Time, loc *time.Location) bhSummary {
	bhMu.Lock()
	defer bhMu.Unlock()
	r := bhGet(strings.ToLower(esn))
	out := bhSummary{Days: []bhDay{}, AnkiRunMinutes: 25, AnkiChargeMinutes: 30}
	cut := now.Add(-bhKeep)
	runs := bhTrim(append([]bhEntry(nil), r.Runs...), cut)
	if n := len(runs); n > 0 {
		last := runs[max(0, n-5):]
		sum := 0.0
		for _, e := range last {
			sum += e.Minutes
		}
		out.RunMinutes = ptr(math.Round(sum / float64(len(last))))
		byDay := map[string][]float64{}
		for _, e := range runs {
			d := e.At.In(loc).Format("2006-01-02")
			byDay[d] = append(byDay[d], e.Minutes)
		}
		for d, m := range byDay {
			s := 0.0
			for _, x := range m {
				s += x
			}
			out.Days = append(out.Days, bhDay{Date: d, Minutes: math.Round(s/float64(len(m))*10) / 10})
		}
		sort.Slice(out.Days, func(i, j int) bool { return out.Days[i].Date < out.Days[j].Date })
	}
	if c := bhTrim(append([]bhEntry(nil), r.Charges...), cut); len(c) > 0 {
		out.ChargeMinutes = ptr(math.Round(c[len(c)-1].Minutes))
	}
	today := now.In(loc).Format("2006-01-02")
	for _, f := range r.Flickers {
		if f.In(loc).Format("2006-01-02") == today {
			out.FlickersToday++
		}
	}
	out.FlickerNote = out.FlickersToday >= bhFlickerNote
	return out
}

// GET /api-sdk/battery_history?serial=ESN
func batteryHistoryHandler(w http.ResponseWriter, r *http.Request) {
	esn := strings.ToLower(strings.TrimSpace(r.FormValue("serial")))
	if !isValidSerialASCII(esn) {
		http.Error(w, "bad serial", http.StatusBadRequest)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(bhSummarize(esn, time.Now(), time.Local))
}
