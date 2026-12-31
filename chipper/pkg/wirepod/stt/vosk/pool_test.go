package wirepod_vosk

import (
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type fakeRec struct {
	id     int
	frees  *int32
	freed  int32
	resets int32
}

func (f *fakeRec) Reset() { atomic.AddInt32(&f.resets, 1) }
func (f *fakeRec) Free() {
	if atomic.AddInt32(&f.freed, 1) > 1 {
		panic("recogniser freed twice")
	}
	atomic.AddInt32(f.frees, 1)
}

func fakePool(grace time.Duration) (*recPool[*fakeRec], *int32, *int32) {
	var made, frees int32
	p := newRecPool(func() (*fakeRec, error) {
		return &fakeRec{id: int(atomic.AddInt32(&made, 1)), frees: &frees}, nil
	}, grace)
	return p, &made, &frees
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for " + what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPoolFreesExtrasKeepsOne(t *testing.T) {
	p, made, frees := fakePool(50 * time.Millisecond)
	var ls []*lease[*fakeRec]
	for i := 0; i < 3; i++ { // three robots at once
		l, _ := p.get()
		ls = append(ls, l)
	}
	if n, b := p.size(); n != 3 || b != 3 || *made != 3 {
		t.Fatalf("size %d busy %d made %d", n, b, *made)
	}
	for _, l := range ls {
		p.put(l)
	}
	if ls[0].rec.resets != 1 {
		t.Fatal("handed-back recogniser wasn't reset")
	}
	waitFor(t, "clean-up", func() bool { n, _ := p.size(); return n == 1 })
	if atomic.LoadInt32(frees) != 2 {
		t.Fatalf("freed %d, want 2", *frees)
	}
	// the one kept is the most recently used, and it's used again
	l, _ := p.get()
	if l != ls[2] || *made != 3 {
		t.Fatalf("got recogniser %d, made %d", l.rec.id, *made)
	}
	p.put(l)
	time.Sleep(120 * time.Millisecond)
	if n, _ := p.size(); n != 1 || atomic.LoadInt32(frees) != 2 {
		t.Fatal("the last recogniser must never be freed")
	}
}

func TestPoolWhileOneIsBusy(t *testing.T) {
	p, _, frees := fakePool(30 * time.Millisecond)
	a, _ := p.get()
	b, _ := p.get()
	p.put(b)
	waitFor(t, "clean-up", func() bool { return atomic.LoadInt32(frees) == 1 })
	if n, busy := p.size(); n != 1 || busy != 1 {
		t.Fatalf("size %d busy %d", n, busy)
	}
	p.put(a)
	time.Sleep(80 * time.Millisecond)
	if n, _ := p.size(); n != 1 || atomic.LoadInt32(frees) != 1 {
		t.Fatal("the busy one coming back is the one kept")
	}
}

func TestPoolNoGraceKeepsAll(t *testing.T) {
	p, _, frees := fakePool(0)
	a, _ := p.get()
	b, _ := p.get()
	p.put(a)
	p.put(b)
	time.Sleep(50 * time.Millisecond)
	if n, _ := p.size(); n != 2 || *frees != 0 {
		t.Fatal("grace 0 must keep every recogniser, as before")
	}
}

func TestPoolRetireFreesEachOnce(t *testing.T) {
	p, _, frees := fakePool(20 * time.Millisecond)
	a, _ := p.get()
	b, _ := p.get()
	p.put(b)
	p.retire() // the model reloads while a robot is still talking
	if atomic.LoadInt32(frees) != 1 {
		t.Fatal("the ready one is freed at once")
	}
	p.put(a)
	if atomic.LoadInt32(frees) != 2 {
		t.Fatal("the busy one is freed when handed back")
	}
	time.Sleep(60 * time.Millisecond)
	if n, _ := p.size(); n != 0 {
		t.Fatal("a retired pool keeps nothing")
	}
}

func TestPoolMakeError(t *testing.T) {
	p := newRecPool(func() (*fakeRec, error) { return nil, errors.New("no model") }, time.Second)
	if _, err := p.get(); err == nil {
		t.Fatal("expected the error")
	}
	if n, b := p.size(); n != 0 || b != 0 {
		t.Fatal("a failed make must not count as busy")
	}
}

// many robots at once, many times, with clean-ups in between: nothing freed twice, nothing lost
func TestPoolConcurrent(t *testing.T) {
	p, made, frees := fakePool(2 * time.Millisecond)
	var wg sync.WaitGroup
	for g := 0; g < 8; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 200; i++ {
				l, _ := p.get()
				time.Sleep(time.Duration(i%3) * time.Millisecond)
				p.put(l)
			}
		}()
	}
	wg.Wait()
	waitFor(t, "clean-up", func() bool { n, _ := p.size(); return n == 1 })
	if atomic.LoadInt32(made)-atomic.LoadInt32(frees) != 1 {
		t.Fatalf("made %d freed %d", *made, *frees)
	}
}
