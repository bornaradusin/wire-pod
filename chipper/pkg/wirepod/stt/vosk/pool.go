package wirepod_vosk

import (
	"sync"
	"time"
)

// recPool hands out speech recognisers. Several robots talking at once need one each; afterwards the extra ones
// sit unused. Once nothing has needed them for the grace time they are freed, but one stays ready so the next
// command isn't slower. Measured with the small English model: after 3 at once, freeing gives back about a third
// of the extra memory; the rest is the model's warm-up and pieces the C allocator keeps.
// A grace time of 0 keeps every recogniser, as wire-pod always did.

type recognizer interface {
	Reset()
	Free()
}

type lease[R recognizer] struct {
	rec  R
	used time.Time
}

type recPool[R recognizer] struct {
	mu      sync.Mutex
	idle    []*lease[R] // ready to use, most recently used last
	busy    int
	make    func() (R, error)
	grace   time.Duration
	timer   *time.Timer
	retired bool // the model was reloaded: recognisers are freed when handed back
	after   func(freed int)
	now     func() time.Time
}

func newRecPool[R recognizer](make func() (R, error), grace time.Duration) *recPool[R] {
	return &recPool[R]{make: make, grace: grace, now: time.Now}
}

// warm adds a ready recogniser (made at start-up)
func (p *recPool[R]) warm(r R) {
	p.mu.Lock()
	p.idle = append(p.idle, &lease[R]{rec: r, used: p.now()})
	p.mu.Unlock()
}

// get: the most recently used ready recogniser, or a new one
func (p *recPool[R]) get() (*lease[R], error) {
	p.mu.Lock()
	if n := len(p.idle); n > 0 {
		l := p.idle[n-1]
		p.idle = p.idle[:n-1]
		p.busy++
		p.mu.Unlock()
		return l, nil
	}
	p.busy++ // counted now, so a reload or the clean-up sees it
	p.mu.Unlock()
	r, err := p.make()
	if err != nil {
		p.mu.Lock()
		p.busy--
		p.mu.Unlock()
		return nil, err
	}
	return &lease[R]{rec: r}, nil
}

// put hands a recogniser back: ready again, or freed if its model was replaced
func (p *recPool[R]) put(l *lease[R]) {
	l.rec.Reset()
	p.mu.Lock()
	p.busy--
	if p.retired {
		p.mu.Unlock()
		l.rec.Free()
		return
	}
	l.used = p.now()
	p.idle = append(p.idle, l)
	p.scheduleLocked()
	p.mu.Unlock()
}

// scheduleLocked: a clean-up when there are more recognisers than one
func (p *recPool[R]) scheduleLocked() {
	if p.grace <= 0 || p.timer != nil || p.busy+len(p.idle) <= 1 || len(p.idle) == 0 {
		return
	}
	wait := p.grace
	if oldest := p.idle[0].used; !oldest.IsZero() {
		wait = p.grace - p.now().Sub(oldest)
	}
	if wait < 10*time.Millisecond {
		wait = 10 * time.Millisecond
	}
	p.timer = time.AfterFunc(wait, p.reap)
}

// reap frees ready recognisers unused for the grace time, keeping one in all
func (p *recPool[R]) reap() {
	p.mu.Lock()
	p.timer = nil
	if p.retired {
		p.mu.Unlock()
		return
	}
	now := p.now()
	var keep, free []*lease[R]
	for i := len(p.idle) - 1; i >= 0; i-- { // newest first, so the newest is the one kept
		l := p.idle[i]
		if p.busy+len(keep) == 0 || now.Sub(l.used) < p.grace {
			keep = append([]*lease[R]{l}, keep...)
		} else {
			free = append(free, l)
		}
	}
	p.idle = keep
	p.scheduleLocked()
	after := p.after
	p.mu.Unlock()
	for _, l := range free {
		l.rec.Free()
	}
	if len(free) > 0 && after != nil {
		after(len(free))
	}
}

// retire frees every ready recogniser now and the busy ones when they are handed back (the model is reloading)
func (p *recPool[R]) retire() {
	p.mu.Lock()
	p.retired = true
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, l := range idle {
		l.rec.Free()
	}
}

func (p *recPool[R]) size() (total, busy int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.busy + len(p.idle), p.busy
}
