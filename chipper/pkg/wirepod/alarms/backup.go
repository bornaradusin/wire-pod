package alarms

import (
	"errors"
	"strings"
	"time"
)

// The robot's own copy of its next alarm (WallyOS). If wire-pod or the network is down at that time, he
// rings by himself about 20 seconds late. wire-pod keeps the copy up to date and moves it on to the
// following alarm as soon as its own ring has started.

const (
	backupHandover  = 15 * time.Second // after this, a robot that holds the copy rings by himself
	backupSoon      = 2 * time.Minute  // inside this, a failed update is retried on every scan
	backupRetry     = time.Minute
	prepareAhead    = 75 * time.Second // connect this long before the time, so the ring starts on it
	handedPoll      = 5 * time.Second
	backupVolumeMax = 5
)

// Backup is one alarm kept on the robot. The zero value means none.
type Backup struct {
	At     time.Time
	Volume int // 1-5
	MaxSec int
}

// BackupState is what the robot last said about his copy.
type BackupState struct {
	At      time.Time // zero: none stored
	Ringing bool
}

// BackupKeeper is an optional Provider capability: robots that can keep and ring a copy themselves.
type BackupKeeper interface {
	CanBackup(esn string) bool
	SetBackup(esn string, b Backup) error
	BackupState(esn string) BackupState
}

// Preparer is an optional Provider capability: connect to the robot shortly before an alarm.
type Preparer interface{ Prepare(esn string) }

// RingEnder is an optional Provider capability: the alarm was stopped or snoozed, so give
// control back and restore his own volume.
type RingEnder interface{ RingOver(esn string) }

var (
	// ErrTouched and ErrWoken end a ring cycle: his back was touched, or he heard his wake word.
	ErrTouched = errors.New("his back was touched")
	ErrWoken   = errors.New("he heard his wake word")
)

type backupTrack struct {
	want    Backup
	sent    Backup
	known   bool // sent is what the robot has
	busy    bool
	retryAt time.Time
}

// nextFor is the next time esn has to ring, over all alarms and snoozed sessions. hold is true while a
// ring on esn has not started yet: his copy must stay then.
func (e *Engine) nextFor(esn string, now time.Time) (b Backup, hold bool) {
	set := e.store.Settings()
	take := func(at time.Time, a Alarm, rule int) {
		if !b.At.IsZero() && !at.Before(b.At) {
			return
		}
		r := Rule{}
		if rule >= 0 && rule < len(a.Rules) {
			r = a.Rules[rule]
		}
		vol := a
		vol.Ring.Escalate = false
		b = Backup{At: at, Volume: volumeStep(effectiveVolume(vol, r, esn, 0)), MaxSec: a.Ring.MaxSec}
	}
	e.mu.Lock()
	for _, s := range e.sessions {
		if s.snap.Robot != esn || s.snap.Test || s.stop != "" {
			continue
		}
		if s.snap.State == StateSnoozed {
			take(s.snoozeAt, s.alarm, s.snap.Rule)
		} else if !s.heard {
			hold = true
		}
	}
	e.mu.Unlock()
	if hold || set.Paused || set.IsRobotPaused(esn) {
		return b, hold
	}
	loc := e.DefaultLocation()
	for _, a := range e.store.Alarms() {
		if !a.Enabled {
			continue
		}
		mine := a // only the rules that ring on this robot
		mine.Rules = nil
		var index []int
		for i := range a.Rules {
			for _, t := range e.ruleTargets(a, i) {
				if t == esn {
					mine.Rules = append(mine.Rules, a.Rules[i])
					index = append(index, i)
					break
				}
			}
		}
		if len(mine.Rules) == 0 {
			continue
		}
		if f, ok := mine.NextFire(now, loc); ok {
			take(f.At, a, index[f.Rule])
		}
	}
	return b, false
}

func volumeStep(pct int) int { return min(max((pct+19)/20, 1), backupVolumeMax) }

// syncRobots connects ahead of the next alarm and keeps each robot's own copy up to date.
func (e *Engine) syncRobots(now time.Time) {
	prep, canPrepare := e.prov.(Preparer)
	keep, canKeep := e.prov.(BackupKeeper)
	if !canPrepare && !canKeep {
		return
	}
	for _, raw := range e.prov.Enrolled() {
		esn, err := NormalizeESN(raw)
		if err != nil {
			continue
		}
		want, hold := e.nextFor(esn, now)
		if hold {
			continue
		}
		if wait := want.At.Sub(now); canPrepare && !want.At.IsZero() && wait > 0 && wait <= prepareAhead {
			go prep.Prepare(esn)
		}
		if canKeep && keep.CanBackup(esn) {
			e.pushBackup(keep, esn, want, now)
		}
	}
}

func (e *Engine) pushBackup(keep BackupKeeper, esn string, want Backup, now time.Time) {
	e.mu.Lock()
	t := e.backups[esn]
	if t == nil {
		t = &backupTrack{}
		e.backups[esn] = t
	}
	if !want.same(t.want) {
		t.want, t.retryAt = want, time.Time{}
	}
	if st := keep.BackupState(esn); t.known && !t.busy && !st.Ringing && st.At.Unix() != t.sent.At.Unix() {
		t.known = false // he lost it, for example after his data was cleared
	}
	if t.busy || (t.known && t.sent.same(want)) || now.Before(t.retryAt) {
		e.mu.Unlock()
		return
	}
	t.busy = true
	e.mu.Unlock()
	go func() {
		err := keep.SetBackup(esn, want)
		e.mu.Lock()
		t.busy = false
		if err == nil {
			t.sent, t.known = want, true
		} else if want.At.IsZero() || want.At.Sub(now) > backupSoon {
			t.retryAt = now.Add(backupRetry)
		}
		again := err == nil && !t.want.same(want)
		e.mu.Unlock()
		if err != nil {
			Logf("could not save the next alarm on %s: %v", esn, err)
		}
		if again {
			e.Wake()
		}
	}()
}

func (b Backup) same(o Backup) bool {
	return b.At.Unix() == o.At.Unix() && b.Volume == o.Volume && b.MaxSec == o.MaxSec
}

// handedOver reports whether esn now rings this session by himself: he held the copy, and wire-pod
// could not start its own ring in time.
func (e *Engine) handedOver(s *session) bool {
	keep, ok := e.prov.(BackupKeeper)
	if !ok || s.snap.Test {
		return false
	}
	e.mu.Lock()
	heard, handed, due, esn := s.heard, s.handed, s.dueAt, s.snap.Robot
	e.mu.Unlock()
	if handed {
		return true
	}
	if heard || e.clock.Now().Sub(due) < backupHandover || !keep.CanBackup(esn) {
		return false
	}
	st := keep.BackupState(esn)
	if !st.Ringing && st.At.Unix() != due.Unix() {
		return false
	}
	e.mu.Lock()
	s.handed = true
	e.mu.Unlock()
	e.event("handed-over", &s.alarm, esn, "wire-pod could not reach him in time, so he rings by himself")
	return true
}

// handedDone reports whether the robot stopped ringing by himself (touched, told to stop, or given up).
func (e *Engine) handedDone(s *session) bool {
	keep, ok := e.prov.(BackupKeeper)
	if !ok {
		return true
	}
	st := keep.BackupState(s.snap.Robot)
	return !st.Ringing && st.At.Unix() != s.dueAt.Unix()
}

// Saved reports whether esn holds a copy of his next alarm (for the page).
func (e *Engine) Saved(esn string) bool {
	e.mu.Lock()
	defer e.mu.Unlock()
	t := e.backups[strings.ToLower(esn)]
	return t != nil && t.known && !t.sent.At.IsZero() && t.sent.same(t.want)
}
