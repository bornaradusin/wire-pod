package perf

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kercre123/wire-pod/chipper/pkg/vars"
	processreqs "github.com/kercre123/wire-pod/chipper/pkg/wirepod/preqs"
)

var tiny = plan{idle: 1200 * time.Millisecond, recovery: 1200 * time.Millisecond, rounds: 2, textRounds: 2, speechRuns: 2, sessions: 3}

// fakeSpeech stands in for a recogniser pool: it counts the busy ones like Vosk does
func fakeSpeech(t *testing.T, fail bool) *int32 {
	t.Helper()
	var calls, busy, total int32
	var mu sync.Mutex
	oldB, oldP, oldV, oldF := vars.SttBenchFunc, vars.SttPoolFunc, processreqs.VoiceProcessor, speechTestFile
	vars.SttBenchFunc = func(pcm []byte) error {
		atomic.AddInt32(&calls, 1)
		mu.Lock()
		busy++
		if busy > total {
			total = busy
		}
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		busy--
		mu.Unlock()
		if fail {
			return errors.New("no model")
		}
		return nil
	}
	vars.SttPoolFunc = func() (int, int) { mu.Lock(); defer mu.Unlock(); return int(total), int(busy) }
	processreqs.VoiceProcessor = "vosk"
	pcm := filepath.Join(t.TempDir(), "stttest.pcm")
	if err := os.WriteFile(pcm, make([]byte, 3200), 0o600); err != nil {
		t.Fatal(err)
	}
	speechTestFile = func() string { return pcm }
	t.Cleanup(func() {
		vars.SttBenchFunc, vars.SttPoolFunc, processreqs.VoiceProcessor, speechTestFile = oldB, oldP, oldV, oldF
	})
	return &calls
}

func TestRunMeasuresEveryPart(t *testing.T) {
	calls := fakeSpeech(t, false)
	var parts []string
	res := runPlan(context.Background(), tiny, "test", func(p string, pct float64) { parts = append(parts, p) })
	names := []string{}
	for _, w := range res.Workloads {
		names = append(names, w.Name)
	}
	if strings.Join(names, ",") != "idle,text,speech,concurrent,recovery" {
		t.Fatalf("parts %v", names)
	}
	// warm-up 1 + per round: 2 alone + 3 sessions x 2
	if n := atomic.LoadInt32(calls); n != 1+2*(2+3*2) {
		t.Fatalf("speech calls %d", n)
	}
	for _, w := range res.Workloads {
		if w.CPUDevice == nil || w.RAMMiB == nil {
			t.Errorf("%s: processor or memory not measured on linux: %+v", w.Name, w)
		}
	}
	text := res.Workloads[1]
	if text.Requests != 2*2*len(textSuite) || text.MedianMs == nil || text.Rounds != 2 {
		t.Fatalf("text row %+v", text)
	}
	if c := res.Workloads[3]; c.Requests != 2*3*2 || c.P95Ms == nil {
		t.Fatalf("concurrent row %+v", c)
	}
	if res.Speech.RecognisersMax == nil || *res.Speech.RecognisersMax < 2 {
		t.Fatalf("recogniser peak %v", res.Speech.RecognisersMax)
	}
	if !res.Speech.Measured || res.Overhead.Samples == 0 || res.Overhead.Cancelled {
		t.Fatalf("overhead %+v speech %+v", res.Overhead, res.Speech)
	}
	if parts[len(parts)-1] != "Done" {
		t.Fatalf("last progress %v", parts)
	}
	// nothing people could be identified by, and none of the test sentences
	b, _ := json.Marshal(res)
	for _, s := range textSuite {
		if strings.Contains(string(b), s.text) {
			t.Fatalf("result contains the sentence %q", s.text)
		}
	}
	if res.Workloads[0].BackToBack || !res.Workloads[1].BackToBack {
		t.Fatal("only the busy parts are back to back")
	}
	for _, smp := range res.Samples {
		if smp.Dt <= 0 || smp.Dt > 1.5 {
			t.Fatalf("reading interval %v", smp.Dt)
		}
	}
	if !strings.Contains(res.Summary, "Speech, 3 robots at once (back to back): processor") || !strings.Contains(res.Summary, "not everyday use") {
		t.Fatalf("summary:\n%s", res.Summary)
	}
}

func TestRemoteSpeechIsNotCounted(t *testing.T) {
	calls := fakeSpeech(t, false)
	processreqs.VoiceProcessor = "whisper"
	res := runPlan(context.Background(), plan{idle: 10 * time.Millisecond, recovery: 10 * time.Millisecond, rounds: 1, textRounds: 1, speechRuns: 1, sessions: 2}, "test", func(string, float64) {})
	if atomic.LoadInt32(calls) != 0 || res.Speech.Measured || res.Speech.OnThisDevice || !strings.Contains(res.Speech.Note, "another computer") {
		t.Fatalf("remote speech was tested: %+v", res.Speech)
	}
	if len(res.Workloads) != 3 {
		t.Fatalf("parts %+v", res.Workloads)
	}
}

func TestSpeechErrorsAreCounted(t *testing.T) {
	fakeSpeech(t, true)
	res := runPlan(context.Background(), plan{idle: 10 * time.Millisecond, recovery: 10 * time.Millisecond, rounds: 1, textRounds: 1, speechRuns: 2, sessions: 2}, "test", func(string, float64) {})
	if w := res.Workloads[2]; w.Errors != 2 || w.MedianMs != nil {
		t.Fatalf("errors must not count as timings: %+v", w)
	}
}

func TestCancelAndOneAtATime(t *testing.T) {
	fakeSpeech(t, false)
	old := planFor
	planFor = func(Options) plan {
		return plan{idle: time.Minute, recovery: time.Minute, rounds: 1, textRounds: 1, speechRuns: 1, sessions: 1}
	}
	t.Cleanup(func() { planFor = old })
	if !Start(Options{Quick: true}) {
		t.Fatal("start")
	}
	if Start(Options{}) {
		t.Fatal("a second test started while one runs")
	}
	time.Sleep(200 * time.Millisecond)
	if !Cancel() {
		t.Fatal("cancel")
	}
	deadline := time.Now().Add(5 * time.Second)
	for current().Running {
		if time.Now().After(deadline) {
			t.Fatal("cancel didn't stop the test")
		}
		time.Sleep(20 * time.Millisecond)
	}
	s := current()
	if s.Result == nil || !s.Result.Overhead.Cancelled || !strings.Contains(s.Result.Summary, "stopped before the end") {
		t.Fatalf("cancelled result %+v", s.Result)
	}
	if s.Result.Memory.EndMiB != nil {
		t.Fatal("a stopped test has no after-idle memory")
	}
}
