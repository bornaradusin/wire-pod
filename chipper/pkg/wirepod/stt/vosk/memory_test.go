//go:build linux

package wirepod_vosk

import (
	"bufio"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	vosk "github.com/kercre123/vosk-api/go"
	sr "github.com/kercre123/wire-pod/chipper/pkg/wirepod/speechrequest"
)

// With a real model (VOSK_TEST_MODEL=path/to/model, VOSK_TEST_PCM=stttest.pcm): does the memory of the
// extra recognisers really go back to the system? Skipped without a model.
func TestRealMemoryComesBack(t *testing.T) {
	path, pcmPath := os.Getenv("VOSK_TEST_MODEL"), os.Getenv("VOSK_TEST_PCM")
	if path == "" || pcmPath == "" {
		t.Skip("no model")
	}
	pcm, err := os.ReadFile(pcmPath)
	if err != nil {
		t.Fatal(err)
	}
	vosk.SetLogLevel(-1)
	m, err := vosk.NewModel(path)
	if err != nil {
		t.Fatal(err)
	}
	p := newRecPool(func() (*vosk.VoskRecognizer, error) { return vosk.NewRecognizer(m, 16000) }, 300*time.Millisecond)
	listen := func(l *lease[*vosk.VoskRecognizer]) {
		for _, s := range sr.SplitVAD(pcm) {
			l.rec.AcceptWaveform(s)
		}
		if _, err := recognizeText(l.rec.FinalResult()); err != nil {
			t.Error(err)
		}
	}
	l, _ := p.get()
	listen(l)
	p.put(l)
	one := rssMiB(t)
	var wg sync.WaitGroup
	var ls []*lease[*vosk.VoskRecognizer]
	for i := 0; i < 3; i++ {
		l, _ := p.get()
		ls = append(ls, l)
	}
	for _, l := range ls {
		wg.Add(1)
		go func(l *lease[*vosk.VoskRecognizer]) { defer wg.Done(); listen(l) }(l)
	}
	wg.Wait()
	for _, l := range ls {
		p.put(l)
	}
	three := rssMiB(t)
	waitFor(t, "clean-up", func() bool { n, _ := p.size(); return n == 1 })
	freed := rssMiB(t)
	releaseNativeMemory()
	trimmed := rssMiB(t)
	t.Logf("one recogniser %.1f MiB, three %.1f MiB, extras freed %.1f MiB, memory handed back %.1f MiB", one, three, freed, trimmed)
	// used again afterwards: still works
	l, _ = p.get()
	listen(l)
	p.put(l)
	// about a third comes back: the rest is the model's warm-up (a single recogniser builds it too) and what the
	// C allocator keeps in pieces it can't hand back
	if three-trimmed < 5 {
		t.Errorf("almost nothing came back: %.1f -> %.1f MiB", three, trimmed)
	}
	p.retire()
	m.Free()
}

func rssMiB(t *testing.T) float64 {
	f, err := os.Open("/proc/self/status")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if rest, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
			kb, _ := strconv.ParseFloat(strings.Fields(rest)[0], 64)
			return kb / 1024
		}
	}
	t.Fatal("no VmRSS")
	return 0
}

// one recogniser only, sentence after sentence: how much memory is warm-up, not extra recognisers
func TestRealWarmup(t *testing.T) {
	path, pcmPath := os.Getenv("VOSK_TEST_MODEL"), os.Getenv("VOSK_TEST_PCM")
	if path == "" || pcmPath == "" {
		t.Skip("no model")
	}
	pcm, _ := os.ReadFile(pcmPath)
	vosk.SetLogLevel(-1)
	m, err := vosk.NewModel(path)
	if err != nil {
		t.Fatal(err)
	}
	r, _ := vosk.NewRecognizer(m, 16000)
	var out []string
	for i := 1; i <= 9; i++ {
		for _, s := range sr.SplitVAD(pcm) {
			r.AcceptWaveform(s)
		}
		r.FinalResult()
		r.Reset()
		if i == 1 || i == 3 || i == 9 {
			out = append(out, strconv.Itoa(i)+": "+strconv.FormatFloat(rssMiB(t), 'f', 1, 64))
		}
	}
	t.Logf("one recogniser, sentences heard -> MiB: %s", strings.Join(out, ", "))
	r.Free()
	m.Free()
}
