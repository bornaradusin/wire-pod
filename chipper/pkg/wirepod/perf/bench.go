package perf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	processreqs "github.com/kercre123/wire-pod/chipper/pkg/wirepod/preqs"
	ttr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/ttr"
)

// Options: Quick is a short check (15 s quiet parts, one round); a normal test is about 3 minutes.
type Options struct {
	Quick bool `json:"quick"`
}

// how long each part takes
type plan struct {
	idle, recovery time.Duration
	rounds         int
	textRounds     int // passes over the sentence list per round
	speechRuns     int // test sentences per round, one at a time
	sessions       int // test sentences heard at the same time
}

var planFor = func(o Options) plan {
	if o.Quick {
		return plan{idle: 15 * time.Second, recovery: 15 * time.Second, rounds: 1, textRounds: 20, speechRuns: 3, sessions: 3}
	}
	return plan{idle: 60 * time.Second, recovery: 60 * time.Second, rounds: 3, textRounds: 50, speechRuns: 5, sessions: 3}
}

// the sentence list: built from wire-pod's own phrases and plain made-up ones, never from what people said.
// Each kind is counted on its own; "nothing local" goes to the AI, or gets "I don't understand".
var textSuite = []struct{ kind, text string }{
	{"direct", "what time is it"}, {"direct", "good morning"}, {"direct", "come here"}, {"direct", "take a picture"},
	{"direct", "go to sleep"}, {"direct", "what's the weather"}, {"direct", "dance"}, {"direct", "turn around"},
	{"paraphrase", "how warm is it outside"}, {"paraphrase", "could you snap a photo of me"}, {"paraphrase", "show me some moves"},
	{"paraphrase", "head back to your charger"}, {"paraphrase", "what hour is it now"}, {"paraphrase", "time for bed little guy"},
	{"unrelated", "the cat is asleep on the sofa"}, {"unrelated", "we need to buy milk later"}, {"unrelated", "my phone battery died again"},
	{"unrelated", "that film was really long"},
	{"negation", "do not go to sleep"}, {"negation", "don't dance"}, {"negation", "please don't take a picture"}, {"negation", "never come here"},
	{"ambiguous", "you look tired"}, {"ambiguous", "it's cold"}, {"ambiguous", "nice"}, {"ambiguous", "turn"},
	{"parameter", "set a timer for five minutes"}, {"parameter", "change your eye color to blue"}, {"parameter", "set the volume to three"},
	{"parameter", "what's the weather in paris"}, {"parameter", "my name is alex"},
	{"mishear", "what thyme is it"}, {"mishear", "take a pitcher"}, {"mishear", "go to bet"}, {"mishear", "good mourning"},
}

// Workload: one row of the results
type Workload struct {
	Name        string   `json:"name"`
	Label       string   `json:"label"`
	Seconds     float64  `json:"seconds"`
	CPUDevice   *float64 `json:"cpu_pct_of_device"`    // share of all cores
	CPUOneCore  *float64 `json:"cpu_pct_of_one_core"`  // can pass 100 on several cores
	CPUQuota    *float64 `json:"cpu_pct_of_container"` // share of the container's limit, when there is one
	CPUPeak1s   *float64 `json:"cpu_peak_1s_pct_of_device"`
	RAMMiB      *float64 `json:"ram_mib"`      // average over the part
	RAMPeakMiB  *float64 `json:"ram_peak_mib"` // highest one-second reading in the part
	RAMDevice   *float64 `json:"ram_pct_of_device"`
	RAMQuota    *float64 `json:"ram_pct_of_container"`
	HostBusy    *float64 `json:"device_busy_pct"` // everything on the device, wire-pod included
	Requests    int      `json:"requests"`
	Errors      int      `json:"errors"`
	MedianMs    *float64 `json:"median_ms"`
	P95Ms       *float64 `json:"p95_ms"`
	CPUMsPerReq *float64 `json:"cpu_ms_per_request"`
	Rounds      int      `json:"rounds"`
	BackToBack  bool     `json:"back_to_back"` // requests run one after another as fast as they can: a burst, not normal use
}

// Sample: one reading a second
type Sample struct {
	T       float64  `json:"t"`
	Dt      float64  `json:"interval_s"` // a part change cuts a reading short, so each reading belongs to one part
	Part    string   `json:"part"`
	CPU     *float64 `json:"cpu_pct_of_device"`
	RAMMiB  *float64 `json:"ram_mib"`
	HostCPU *float64 `json:"device_busy_pct"`
}

// Result is what the page shows and what testers copy or export: no robot names, serial numbers, addresses,
// keys, sentences people said, audio or settings values beyond on/off.
type Result struct {
	Format  int    `json:"format"`
	Mode    string `json:"mode"`
	Date    string `json:"date"`
	WirePod struct {
		Version string `json:"version"`
		Build   string `json:"build"`
	} `json:"wirepod"`
	Device struct {
		OS            string   `json:"os"`
		Arch          string   `json:"arch"`
		CPUs          int      `json:"cpus"`
		RAMMiB        *float64 `json:"ram_mib"`
		LimitCPUCores *float64 `json:"container_cpu_limit_cores"`
		LimitRAMMiB   *float64 `json:"container_ram_limit_mib"`
		MemoryMeasure string   `json:"memory_measure"`
	} `json:"device"`
	Speech struct {
		Provider       string   `json:"provider"`
		Language       string   `json:"language"`
		OnThisDevice   bool     `json:"on_this_device"`
		Measured       bool     `json:"measured"`
		Note           string   `json:"note,omitempty"`
		Recognisers    *int     `json:"recognisers_before"`
		RecognisersMax *int     `json:"recognisers_peak"`
		RecognisersEnd *int     `json:"recognisers_after"`
		ModelLoadSec   *float64 `json:"model_load_s"`
		ClipSec        float64  `json:"test_sentence_s"`
	} `json:"speech"`
	Settings struct {
		AI         bool `json:"ai_on"`
		AIForAll   bool `json:"ai_answers_unmatched"`
		Grammar    bool `json:"vosk_grammar"`
		Classifier bool `json:"classifier_on"`
	} `json:"settings"`
	Robots struct {
		Known     int `json:"known"`
		Connected int `json:"connected"`
	} `json:"robots"`
	Text struct {
		Sentences  int            `json:"sentences"`
		LocalPct   float64        `json:"matched_locally_pct"`
		NothingPct float64        `json:"nothing_local_pct"`
		ByKind     map[string]int `json:"matched_by_kind"`
		KindTotal  map[string]int `json:"sentences_by_kind"`
		Custom     int            `json:"custom_commands"`
	} `json:"text"`
	Memory struct {
		StartMiB    *float64 `json:"start_mib"`
		PeakMiB     *float64 `json:"peak_mib"`
		EndMiB      *float64 `json:"after_recovery_mib"`
		RetainedMiB *float64 `json:"retained_mib"`
		EverPeakMiB *float64 `json:"peak_since_start_mib"`
	} `json:"memory"`
	Workloads []Workload `json:"workloads"`
	Overhead  struct {
		Samples   int     `json:"samples"`
		SampleMs  float64 `json:"sampling_cpu_ms"`
		TestSec   float64 `json:"test_seconds"`
		Cancelled bool    `json:"cancelled"`
	} `json:"overhead"`
	Verdict Verdict  `json:"verdict"`
	Samples []Sample `json:"samples"`
	Summary string   `json:"summary"`
}

const maxSamples = 900 // 15 minutes of readings at most

type progressFunc func(part string, pct float64)

// sampler: one reading a second while a test runs, never otherwise
type sampler struct {
	mu      sync.Mutex
	start   time.Time
	cpus    int
	part    string
	samples []Sample
	lastCPU float64
	lastT   time.Time
	lastHB  float64
	lastHA  float64
	hostOK  bool
	costCPU float64
	stop    chan struct{}
	done    chan struct{}
}

func newSampler(cpus int) *sampler {
	s := &sampler{start: time.Now(), cpus: cpus, stop: make(chan struct{}), done: make(chan struct{})}
	p := readProc()
	s.lastCPU, s.lastT = p.cpuSeconds, time.Now()
	s.lastHB, s.lastHA, s.hostOK = readHostCPU()
	go s.loop()
	return s
}

// setPart closes the current reading under the old part first
func (s *sampler) setPart(p string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.part != "" {
		s.takeLocked()
	}
	s.part = p
}

func (s *sampler) loop() {
	defer close(s.done)
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-t.C:
			s.take()
		}
	}
}

func (s *sampler) take() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.takeLocked()
}

func (s *sampler) takeLocked() {
	before := readProc()
	now := time.Now()
	hb, ha, hok := readHostCPU()
	smp := Sample{T: round2(now.Sub(s.start).Seconds()), Dt: round2(now.Sub(s.lastT).Seconds()), Part: s.part}
	if before.cpuOK {
		smp.CPU = num(CPUSharePct(before.cpuSeconds-s.lastCPU, now.Sub(s.lastT).Seconds(), s.cpus))
	}
	if before.rssOK {
		smp.RAMMiB = num(mibOf(before.rss), true)
	}
	if hok && s.hostOK && ha > s.lastHA {
		smp.HostCPU = num(100*(hb-s.lastHB)/(ha-s.lastHA), true)
	}
	s.lastHB, s.lastHA, s.hostOK = hb, ha, hok
	// two part changes a moment apart: too short to mean anything
	if len(s.samples) < maxSamples && smp.Dt >= 0.05 {
		s.samples = append(s.samples, smp)
	}
	after := readProc()
	// what this reading itself cost, left out of the next interval's figure
	s.costCPU += after.cpuSeconds - before.cpuSeconds
	s.lastCPU, s.lastT = after.cpuSeconds, time.Now()
}

func (s *sampler) finish() []Sample {
	close(s.stop)
	<-s.done
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.samples
}

func (s *sampler) since(t float64, part string) []Sample {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Sample
	for _, smp := range s.samples {
		if smp.T >= t && smp.Part == part {
			out = append(out, smp)
		}
	}
	return out
}

func round2(v float64) float64 {
	return float64(int64(v*100+0.5)) / 100
}

// stage measures one part: wall time, processor time and the readings taken during it
type stage struct {
	r       *runner
	name    string
	label   string
	t0      time.Time
	cpu0    float64
	cpuOK   bool
	hb, ha  float64
	hostOK  bool
	sampleT float64
	lat     []float64
	errs    int
}

type runner struct {
	ctx    context.Context
	res    *Result
	smp    *sampler
	cpus   int
	ram    uint64
	ramOK  bool
	lim    limits
	report progressFunc
	steps  float64
	done   float64
}

func (r *runner) begin(name, label string) *stage {
	r.smp.setPart(name)
	p := readProc()
	st := &stage{r: r, name: name, label: label, t0: time.Now(), cpu0: p.cpuSeconds, cpuOK: p.cpuOK,
		sampleT: time.Since(r.smp.start).Seconds()}
	st.hb, st.ha, st.hostOK = readHostCPU()
	r.report(label, 100*r.done/r.steps)
	return st
}

func (st *stage) end() Workload {
	r := st.r
	wall := time.Since(st.t0).Seconds()
	p := readProc()
	w := Workload{Name: st.name, Label: st.label, Seconds: round2(wall), Requests: len(st.lat) + st.errs, Errors: st.errs, Rounds: 1}
	if st.cpuOK && p.cpuOK {
		cpu := p.cpuSeconds - st.cpu0
		w.CPUDevice = num(CPUSharePct(cpu, wall, r.cpus))
		w.CPUOneCore = num(OneCorePct(cpu, wall))
		w.CPUQuota = num(QuotaSharePct(cpu, wall, r.lim.cpuCores))
		if len(st.lat) > 0 {
			w.CPUMsPerReq = num(1000*cpu/float64(len(st.lat)), true)
		}
	}
	if hb, ha, ok := readHostCPU(); ok && st.hostOK && ha > st.ha {
		w.HostBusy = num(100*(hb-st.hb)/(ha-st.ha), true)
	}
	var ramSum, ramPeak, cpuPeak float64
	var nRAM int
	var cpuSeen bool
	for _, s := range r.smp.since(st.sampleT, st.name) {
		if s.RAMMiB != nil {
			ramSum += *s.RAMMiB
			nRAM++
			if *s.RAMMiB > ramPeak {
				ramPeak = *s.RAMMiB
			}
		}
		// only whole seconds count for the busiest second
		if s.CPU != nil && s.Dt >= 0.9 && (!cpuSeen || *s.CPU > cpuPeak) {
			cpuPeak, cpuSeen = *s.CPU, true
		}
	}
	if nRAM == 0 && p.rssOK { // a part shorter than a second
		ramSum, nRAM, ramPeak = mibOf(p.rss), 1, mibOf(p.rss)
	}
	if nRAM > 0 {
		avg := ramSum / float64(nRAM)
		w.RAMMiB = num(avg, true)
		w.RAMPeakMiB = num(ramPeak, true)
		w.RAMDevice = num(RAMSharePct(uint64(avg*mib), r.ram))
		w.RAMQuota = num(RAMSharePct(uint64(avg*mib), r.lim.memory))
	}
	w.CPUPeak1s = num(cpuPeak, cpuSeen)
	if len(st.lat) > 0 {
		w.MedianMs = num(Percentile(st.lat, 50), true)
		w.P95Ms = num(Percentile(st.lat, 95), true)
	}
	r.done++
	return w
}

func (st *stage) endBurst() Workload {
	w := st.end()
	w.BackToBack = true
	return w
}

func (st *stage) timed(f func() error) {
	t := time.Now()
	if err := f(); err != nil {
		st.errs++
		return
	}
	st.lat = append(st.lat, float64(time.Since(t).Microseconds())/1000)
}

var errCancelled = errors.New("cancelled")

func (r *runner) wait(d time.Duration) error {
	select {
	case <-r.ctx.Done():
		return errCancelled
	case <-time.After(d):
		return nil
	}
}

func (r *runner) cancelled() bool {
	return r.ctx.Err() != nil
}

// Run does one test. It reads settings and runs the matching and speech steps, but never answers, moves or calls anything.
func Run(ctx context.Context, o Options, report progressFunc) *Result {
	mode := "normal"
	if o.Quick {
		mode = "quick"
	}
	return runPlan(ctx, planFor(o), mode, report)
}

func runPlan(ctx context.Context, pl plan, mode string, report progressFunc) *Result {
	res := &Result{Format: 1, Mode: mode, Date: time.Now().UTC().Format("2006-01-02")}
	describe(res)
	r := &runner{ctx: ctx, res: res, cpus: runtime.NumCPU(), lim: readLimits(), report: report}
	r.ram, r.ramOK = readHostRAM()
	speech := vars.SttBenchFunc
	var pcm []byte
	if speech != nil && res.Speech.OnThisDevice {
		var err error
		if pcm, err = os.ReadFile(speechTestFile()); err != nil || len(pcm) == 0 {
			speech = nil
			res.Speech.Note = "the test sentence file (stttest.pcm) wasn't found, so speech wasn't measured"
		}
	} else {
		speech = nil
	}
	res.Speech.Measured = speech != nil
	if speech != nil {
		res.Speech.ClipSec = round2(float64(len(pcm)) / 32000) // 16 kHz, 16-bit, mono
	}
	poolNow := func() (int, int, bool) {
		if vars.SttPoolFunc == nil {
			return 0, 0, false
		}
		t, b := vars.SttPoolFunc()
		return t, b, true
	}
	if t, _, ok := poolNow(); ok {
		res.Speech.Recognisers = &t
	}
	r.steps = 3 + float64(pl.rounds)*3
	if speech == nil {
		r.steps = 3 + float64(pl.rounds)
	}
	start := time.Now()
	r.smp = newSampler(r.cpus)
	p0 := readProc()
	if p0.rssOK {
		res.Memory.StartMiB = num(mibOf(p0.rss), true)
	}

	runText := func(st *stage, rounds int) {
		for i := 0; i < rounds && !r.cancelled(); i++ {
			for _, s := range textSuite {
				text := s.text
				st.timed(func() error { ttr.MatchOnly(text); return nil })
			}
		}
	}
	runSpeech := func(st *stage, runs, sessions int) {
		var mu sync.Mutex
		var wg sync.WaitGroup
		for s := 0; s < sessions; s++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := 0; i < runs && !r.cancelled(); i++ {
					t := time.Now()
					err := speech(pcm)
					ms := float64(time.Since(t).Microseconds()) / 1000
					mu.Lock()
					if err != nil {
						st.errs++
					} else {
						st.lat = append(st.lat, ms)
					}
					mu.Unlock()
				}
			}()
		}
		wg.Wait()
	}
	peakRec := 0
	notePool := func() {
		if t, _, ok := poolNow(); ok && t > peakRec {
			peakRec = t
		}
	}

	var rows []Workload
	// warm up: the first run loads things into memory, so it isn't counted
	st := r.begin("warmup", "Warming up")
	runText(st, 1)
	if speech != nil && !r.cancelled() {
		runSpeech(st, 1, 1)
	}
	st.end()

	if !r.cancelled() {
		st = r.begin("idle", "Idle (nothing to do)")
		r.wait(pl.idle)
		rows = append(rows, st.end())
	}
	var textRows, speechRows, concRows []Workload
	for round := 0; round < pl.rounds && !r.cancelled(); round++ {
		st = r.begin("text", "Matching sentences to commands")
		runText(st, pl.textRounds)
		textRows = append(textRows, st.endBurst())
		if speech == nil || r.cancelled() {
			continue
		}
		st = r.begin("speech", "Speech, one robot at a time")
		runSpeech(st, pl.speechRuns, 1)
		notePool()
		speechRows = append(speechRows, st.endBurst())
		if r.cancelled() {
			break
		}
		st = r.begin("concurrent", fmt.Sprintf("Speech, %d robots at once", pl.sessions))
		runSpeech(st, 2, pl.sessions)
		notePool()
		concRows = append(concRows, st.endBurst())
	}
	rows = append(rows, mergeRounds(textRows)...)
	rows = append(rows, mergeRounds(speechRows)...)
	rows = append(rows, mergeRounds(concRows)...)
	if !r.cancelled() {
		st = r.begin("recovery", "Back to idle")
		r.wait(pl.recovery)
		rows = append(rows, st.end())
	}
	res.Samples = r.smp.finish()
	res.Overhead.Samples = len(res.Samples)
	res.Overhead.SampleMs = round2(r.smp.costCPU * 1000)
	res.Overhead.TestSec = round2(time.Since(start).Seconds())
	res.Overhead.Cancelled = r.cancelled()
	res.Workloads = rows

	pEnd := readProc()
	var peak float64
	for _, s := range res.Samples {
		if s.RAMMiB != nil && *s.RAMMiB > peak {
			peak = *s.RAMMiB
		}
	}
	res.Memory.PeakMiB = num(peak, peak > 0)
	if pEnd.rssOK && !r.cancelled() {
		res.Memory.EndMiB = num(mibOf(pEnd.rss), true)
		if p0.rssOK {
			res.Memory.RetainedMiB = num(mibOf(pEnd.rss)-mibOf(p0.rss), true)
		}
	}
	if pEnd.peakOK {
		res.Memory.EverPeakMiB = num(mibOf(pEnd.peak), true)
	}
	if t, _, ok := poolNow(); ok {
		res.Speech.RecognisersEnd = &t
		if peakRec > 0 {
			res.Speech.RecognisersMax = &peakRec
		}
	}
	textStats(res)
	res.Verdict = judge(res, r.ram, r.lim.memory)
	res.Summary = summary(res)
	report("Done", 100)
	return res
}

// mergeRounds: the rounds of one part as one row, with the middle round's figures (the median), so one
// slow round doesn't decide it; latency is taken over every request
func mergeRounds(rows []Workload) []Workload {
	if len(rows) == 0 {
		return nil
	}
	if len(rows) == 1 {
		return rows
	}
	mid := func(get func(Workload) *float64) *float64 {
		var v []float64
		for _, w := range rows {
			if p := get(w); p != nil {
				v = append(v, *p)
			}
		}
		if len(v) == 0 {
			return nil
		}
		m := Percentile(v, 50)
		return &m
	}
	max := func(get func(Workload) *float64) *float64 {
		var out *float64
		for _, w := range rows {
			if p := get(w); p != nil && (out == nil || *p > *out) {
				v := *p
				out = &v
			}
		}
		return out
	}
	m := rows[0]
	m.Rounds = len(rows)
	m.Seconds, m.Requests, m.Errors = 0, 0, 0
	for _, w := range rows {
		m.Seconds += w.Seconds
		m.Requests += w.Requests
		m.Errors += w.Errors
	}
	m.Seconds = round2(m.Seconds)
	m.CPUDevice = mid(func(w Workload) *float64 { return w.CPUDevice })
	m.CPUOneCore = mid(func(w Workload) *float64 { return w.CPUOneCore })
	m.CPUQuota = mid(func(w Workload) *float64 { return w.CPUQuota })
	m.CPUPeak1s = max(func(w Workload) *float64 { return w.CPUPeak1s })
	m.RAMMiB = mid(func(w Workload) *float64 { return w.RAMMiB })
	m.RAMPeakMiB = max(func(w Workload) *float64 { return w.RAMPeakMiB })
	m.RAMDevice = mid(func(w Workload) *float64 { return w.RAMDevice })
	m.RAMQuota = mid(func(w Workload) *float64 { return w.RAMQuota })
	m.HostBusy = mid(func(w Workload) *float64 { return w.HostBusy })
	m.MedianMs = mid(func(w Workload) *float64 { return w.MedianMs })
	m.P95Ms = max(func(w Workload) *float64 { return w.P95Ms })
	m.CPUMsPerReq = mid(func(w Workload) *float64 { return w.CPUMsPerReq })
	return []Workload{m}
}

var speechTestFile = func() string {
	if runtime.GOOS == "android" {
		return vars.AndroidPath + "/static/stttest.pcm"
	}
	return "./stttest.pcm"
}

// providers that do the listening on this device; the others send audio to another computer,
// whose processor and memory don't belong in this device's figures
var onDevice = map[string]bool{"vosk": true, "whisper.cpp": true, "leopard": true, "coqui": true}

func describe(res *Result) {
	res.WirePod.Version = vars.Version
	res.WirePod.Build = vars.CommitSHA
	res.Device.OS = runtime.GOOS
	res.Device.Arch = runtime.GOARCH
	res.Device.CPUs = runtime.NumCPU()
	if ram, ok := readHostRAM(); ok {
		res.Device.RAMMiB = num(mibOf(ram), true)
	}
	l := readLimits()
	res.Device.LimitCPUCores = num(l.cpuCores, l.cpuCores > 0)
	res.Device.LimitRAMMiB = num(mibOf(l.memory), l.memory > 0)
	res.Device.MemoryMeasure = memoryMeasure
	cfg := vars.Config()
	provider := processreqs.VoiceProcessor
	res.Speech.Provider = provider
	res.Speech.Language = cfg.STT.Language
	res.Speech.OnThisDevice = onDevice[provider]
	res.Speech.ModelLoadSec = num(vars.SttLoadSeconds, vars.SttLoadSeconds > 0)
	switch {
	case !res.Speech.OnThisDevice:
		res.Speech.Note = "speech is recognised by another computer (" + provider + "), so its cost isn't part of this device's figures and wasn't tested"
	case vars.SttBenchFunc == nil:
		res.Speech.Note = "this speech provider has no test step yet, so speech wasn't measured"
	}
	res.Settings.AI = cfg.Knowledge.Enable
	res.Settings.AIForAll = cfg.Knowledge.Enable && cfg.Knowledge.IntentGraph
	res.Settings.Grammar = os.Getenv("VOSK_WITH_GRAMMER") == "true"
	res.Settings.Classifier = ttr.ClassifierOn()
	for _, b := range vars.GetBotInfo().Robots {
		res.Robots.Known++
		if vars.BotIsActive(b.Esn) {
			res.Robots.Connected++
		}
	}
	res.Text.Custom = len(vars.GetCustomIntents())
}

func textStats(res *Result) {
	res.Text.ByKind = map[string]int{}
	res.Text.KindTotal = map[string]int{}
	local := 0
	for _, s := range textSuite {
		res.Text.KindTotal[s.kind]++
		if ttr.MatchOnly(s.text) != ttr.MatchNone {
			res.Text.ByKind[s.kind]++
			local++
		}
	}
	res.Text.Sentences = len(textSuite)
	res.Text.LocalPct = round2(100 * float64(local) / float64(len(textSuite)))
	res.Text.NothingPct = round2(100 - res.Text.LocalPct)
}

// summary: the plain-English text the page shows, Copy results copies and the server script prints
func summary(r *Result) string {
	var b strings.Builder
	f := func(p *float64, unit string) string {
		if p == nil {
			return "not measured"
		}
		return fmt.Sprintf("%.2f%s", *p, unit)
	}
	fmt.Fprintf(&b, "%s\n", r.Verdict.Text)
	for _, why := range r.Verdict.Reasons {
		fmt.Fprintf(&b, "- %s\n", why)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "wire-pod performance test (%s, %s)\n", r.Mode, r.Date)
	fmt.Fprintf(&b, "wire-pod %s (build %s) on %s/%s, %d cores, %s memory\n", orText(r.WirePod.Version, "dev build"), orDash(r.WirePod.Build), r.Device.OS, r.Device.Arch, r.Device.CPUs, f(r.Device.RAMMiB, " MiB"))
	if r.Device.LimitCPUCores != nil || r.Device.LimitRAMMiB != nil {
		fmt.Fprintf(&b, "Container limits: processor %s, memory %s\n", f(r.Device.LimitCPUCores, " cores"), f(r.Device.LimitRAMMiB, " MiB"))
	}
	fmt.Fprintf(&b, "Speech: %s (%s)", r.Speech.Provider, orDash(r.Speech.Language))
	if r.Speech.Note != "" {
		fmt.Fprintf(&b, ": %s", r.Speech.Note)
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "Robots: %d connected of %d. AI: %s.\n", r.Robots.Connected, r.Robots.Known, onOff(r.Settings.AI))
	b.WriteString("\n")
	burst := false
	for _, w := range r.Workloads {
		mark := ""
		if w.BackToBack {
			mark, burst = " (back to back)", true
		}
		fmt.Fprintf(&b, "%s%s: processor %s of the device", w.Label, mark, f(w.CPUDevice, "%"))
		if w.CPUQuota != nil {
			fmt.Fprintf(&b, " (%s of the container's limit)", f(w.CPUQuota, "%"))
		}
		peak := "part shorter than a second"
		if w.CPUPeak1s != nil {
			peak = f(w.CPUPeak1s, "%")
		}
		fmt.Fprintf(&b, ", busiest second %s; memory %s (%s of the device", peak, f(w.RAMMiB, " MiB"), f(w.RAMDevice, "%"))
		if w.RAMQuota != nil {
			fmt.Fprintf(&b, ", %s of the container's limit", f(w.RAMQuota, "%"))
		}
		b.WriteString(")")
		if w.MedianMs != nil {
			fmt.Fprintf(&b, "; %d requests, median %s, slowest 5%% from %s, %s processor time each", w.Requests, f(w.MedianMs, " ms"), f(w.P95Ms, " ms"), f(w.CPUMsPerReq, " ms"))
		}
		if w.Errors > 0 {
			fmt.Fprintf(&b, "; %d errors", w.Errors)
		}
		b.WriteString("\n")
	}
	if burst {
		b.WriteString("Back to back: requests one after another as fast as possible, so the processor figure is a burst, not everyday use. A robot sends one sentence at a time, usually minutes apart; the processor time per request is the figure to compare.\n")
	}
	b.WriteString("\n")
	fmt.Fprintf(&b, "Memory: %s at the start, highest %s, %s after going idle again (%s kept)\n", f(r.Memory.StartMiB, " MiB"), f(r.Memory.PeakMiB, " MiB"), f(r.Memory.EndMiB, " MiB"), f(r.Memory.RetainedMiB, " MiB"))
	if r.Speech.Recognisers != nil {
		fmt.Fprintf(&b, "Speech recognisers: %d before, %s at most, %s after\n", *r.Speech.Recognisers, intOr(r.Speech.RecognisersMax), intOr(r.Speech.RecognisersEnd))
	}
	fmt.Fprintf(&b, "Test sentences matched locally: %.0f%% of %d (the other %.0f%% would go to the AI or get \"I don't understand\")\n", r.Text.LocalPct, r.Text.Sentences, r.Text.NothingPct)
	fmt.Fprintf(&b, "Memory measured as %s. %d readings; the readings themselves used %.1f ms of processor time.\n", r.Device.MemoryMeasure, r.Overhead.Samples, r.Overhead.SampleMs)
	if r.Overhead.Cancelled {
		b.WriteString("The test was stopped before the end, so some parts are missing.\n")
	}
	return b.String()
}

func orText(s, alt string) string {
	if s == "" {
		return alt
	}
	return s
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}

func onOff(b bool) string {
	if b {
		return "on"
	}
	return "off"
}

func intOr(p *int) string {
	if p == nil {
		return "-"
	}
	return fmt.Sprint(*p)
}
