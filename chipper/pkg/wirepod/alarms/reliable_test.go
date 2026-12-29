package alarms

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const bot = "00ab0001"

// keepProvider is a robot that can hold a copy of his next alarm.
type keepProvider struct {
	*fakeProvider
	state BackupState
	sent  []Backup
	fail  bool
}

func (k *keepProvider) CanBackup(string) bool { return true }
func (k *keepProvider) SetBackup(_ string, b Backup) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.fail {
		return errors.New("offline")
	}
	k.sent, k.state = append(k.sent, b), BackupState{At: b.At}
	return nil
}
func (k *keepProvider) BackupState(string) BackupState {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.state
}
func (k *keepProvider) set(f func()) { k.mu.Lock(); f(); k.mu.Unlock() }

func keepRig(t *testing.T) (*testRig, *keepProvider) {
	r := newRig(t, monMorning, bot)
	k := &keepProvider{fakeProvider: r.prov}
	r.eng = NewEngine(r.store, r.tones, k, r.clock)
	r.start()
	return r, k
}

func TestFailedRingIsTriedAgainWithinSeconds(t *testing.T) {
	r := newRig(t, monMorning, bot)
	r.prov.hook = func(context.Context, RingPlan) error { return errors.New("no answer") }
	r.start()
	r.add(weekdayAlarm("Work", "06:45", bot))
	r.settle(45*time.Second, time.Second) // 15 s past the time
	if n := r.prov.ringCount(); n < 5 {
		t.Fatalf("only %d tries in 15 s", n)
	}
}

func TestTouchStopsAndWakeWordPauses(t *testing.T) {
	r := newRig(t, monMorning, bot)
	r.prov.hook = func(context.Context, RingPlan) error { return ErrWoken }
	r.start()
	r.add(weekdayAlarm("Work", "06:45", bot))
	r.settle(38*time.Second, time.Second)
	if n := r.prov.ringCount(); n != 1 || !r.eng.Active(bot) {
		t.Fatalf("after his wake word he must wait for the command: %d rings", n)
	}
	r.prov.mu.Lock()
	r.prov.hook = func(context.Context, RingPlan) error { return ErrTouched }
	r.prov.mu.Unlock()
	r.settle(12*time.Second, time.Second)
	waitFor(t, "touch stops it", func() bool { return !r.eng.Active(bot) })
	if countKind(r.store.Events(), "dismissed") != 1 {
		t.Fatalf("events: %v", eventKinds(r.store.Events()))
	}
}

// watchProvider notices things between two rings.
type watchProvider struct {
	*fakeProvider
	notice chan error
}

func (w *watchProvider) Watch(ctx context.Context, _ string) error {
	select {
	case err := <-w.notice:
		return err
	case <-ctx.Done():
		return nil
	}
}

func TestTouchAndWakeWordBetweenTwoRings(t *testing.T) {
	r := newRig(t, monMorning, bot)
	w := &watchProvider{fakeProvider: r.prov, notice: make(chan error)}
	r.eng = NewEngine(r.store, r.tones, w, r.clock)
	r.start()
	r.add(weekdayAlarm("Work", "06:45", bot))
	r.settle(31*time.Second, time.Second)
	waitFor(t, "first ring", func() bool { return r.prov.ringCount() > 0 })
	w.notice <- ErrWoken
	time.Sleep(20 * time.Millisecond)
	n := r.prov.ringCount()
	r.settle(10*time.Second, time.Second)
	if r.prov.ringCount() != n {
		t.Fatal("he must stay quiet for the command after his wake word")
	}
	r.settle(4*time.Second, time.Second)
	waitFor(t, "rings again", func() bool { return r.prov.ringCount() > n })
	w.notice <- ErrTouched
	waitFor(t, "touch stops it", func() bool { return !r.eng.Active(bot) })
}

func TestCopyOnTheRobotMovesOnOnceTheRingStarted(t *testing.T) {
	r, k := keepRig(t)
	k.set(func() { k.hook = func(_ context.Context, p RingPlan) error { p.Started(); return nil } })
	r.add(weekdayAlarm("Work", "06:45", bot))
	due := monMorning.Add(30 * time.Second)
	waitFor(t, "copy saved", func() bool { return k.BackupState(bot).At.Equal(due) && r.eng.Saved(bot) })
	r.settle(33*time.Second, time.Second)
	waitFor(t, "copy moved to Tuesday", func() bool { return k.BackupState(bot).At.Equal(due.Add(24 * time.Hour)) })
	r.eng.Snooze(Selector{}, 5)
	waitFor(t, "copy is the snooze", func() bool {
		at := k.BackupState(bot).At
		return at.After(due) && at.Before(due.Add(10*time.Minute))
	})
}

func TestRobotRingsHisCopyWhenWirePodCantReachHim(t *testing.T) {
	r, k := keepRig(t)
	k.set(func() { k.hook = func(context.Context, RingPlan) error { return errors.New("no answer") } })
	r.add(weekdayAlarm("Work", "06:45", bot))
	waitFor(t, "copy saved", func() bool { return r.eng.Saved(bot) })
	k.set(func() { k.fail = true })
	r.settle(50*time.Second, time.Second)
	waitFor(t, "handed over", func() bool { return countKind(r.store.Events(), "handed-over") == 1 })
	n := r.prov.ringCount()
	k.set(func() { k.state = BackupState{Ringing: true} })
	r.settle(20*time.Second, time.Second)
	if r.prov.ringCount() != n || !r.eng.Active(bot) {
		t.Fatal("wire-pod must leave him to ring by himself, and still show it")
	}
	k.set(func() { k.state = BackupState{} }) // touched
	r.settle(10*time.Second, time.Second)
	waitFor(t, "over", func() bool { return !r.eng.Active(bot) })
}

func TestTwelveSkippedWeeksStillLeaveANextOne(t *testing.T) {
	loc := mustLoc(t, "America/Toronto")
	a := Alarm{ID: "a", Rules: []Rule{{Days: []string{"mon"}, Time: "06:45"}}}
	for i := range maxSkipDates {
		a.SkipDates = append(a.SkipDates, monMorning.In(loc).AddDate(0, 0, 7*i).Format(dateLayout))
	}
	f, ok := a.NextFire(monMorning, loc)
	if !ok || f.Date != monMorning.In(loc).AddDate(0, 0, 7*maxSkipDates).Format(dateLayout) {
		t.Fatalf("next: %v %v", f, ok)
	}
}

func TestVoiceActsOnEveryRobotNamed(t *testing.T) {
	r := newRig(t, monMorning, bot, "00ab0002")
	r.start()
	r.add(weekdayAlarm("One", "08:00", bot))
	r.add(weekdayAlarm("Two", "09:00", "00ab0002"))
	if reply, _ := r.eng.HandleVoice(bot, "cancel all alarms on all robots"); !strings.HasPrefix(reply, "I turned off 2 alarms") {
		t.Fatalf("reply %q", reply)
	}
}

func TestCancelOneDateKeepsTheOthers(t *testing.T) {
	r := newRig(t, monMorning, bot)
	r.start()
	a := r.add(Alarm{Name: "Trip", Enabled: true, Robots: []string{bot},
		Rules: []Rule{{Date: "2026-12-08", Time: "06:00"}, {Date: "2026-12-10", Time: "06:00"}}})
	r.eng.HandleVoice(bot, "cancel tomorrow's alarm")
	got, ok := r.store.Get(a.ID)
	if !ok || !got.Enabled {
		t.Fatal("the alarm on the later date is gone")
	}
	if f, ok := got.NextFire(r.clock.Now(), r.loc); !ok || f.Date != "2026-12-10" {
		t.Fatalf("next %v %v", f, ok)
	}
}

func TestSharedNameIsNotGuessed(t *testing.T) {
	r := newRig(t, monMorning, bot, "00ab0002")
	name := "Dexter"
	for _, esn := range []string{bot, "00ab0002"} {
		if _, err := r.store.SetRobotMeta(esn, &name, nil); err != nil {
			t.Fatal(err)
		}
	}
	r.start()
	reply, ok := r.eng.HandleVoice(bot, "set an alarm for seven a m on dexter")
	if !ok || !strings.HasPrefix(reply, "More than one robot") || len(r.store.Alarms()) != 0 {
		t.Fatalf("%q %v", reply, ok)
	}
}
