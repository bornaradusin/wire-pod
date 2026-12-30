package robotlog

import (
	"testing"
	"time"
)

func TestEventsFromLog(t *testing.T) {
	old := Dir
	Dir = t.TempDir()
	t.Cleanup(func() { Dir = old; eventsNow = time.Now })
	at := time.Date(2026, 12, 29, 0, 57, 0, 0, time.Local)
	eventsNow = func() time.Time { return at }
	esn := "00800581"
	feed := func(when time.Time, lines ...string) {
		at = when
		for _, l := range lines {
			noteLine(esn, l)
		}
	}
	d := func(h, m int) time.Time { return time.Date(2026, 12, 29, h, m, 0, 0, time.Local) }
	feed(d(0, 11), "12-29 00:11:30.448 notice\x1fwally-services\x1f801\x1fstarted")                                   // nightly
	feed(d(0, 57), "info logwrapper 17731 update complete", "notice systemd-logind 447 System is rebooting.", "notice wally-services 778 started") // update
	feed(d(2, 13), "notice systemd-logind 443 System is rebooting.", "notice wally-services 783 started")              // asked
	feed(d(9, 52), "warning ankibluetoothd 659 ankibtd - Exiting for signal 15", "notice wally-services 783 started") // switched off
	feed(d(10, 0), "info logwrapper 1009 DisplayFaultCode: 800", "notice wally-services 800 started")              // error
	feed(d(11, 0), "notice wally-services 801 started")                                                             // no warning
	feed(d(12, 0), "notice wally-services 12 say crash dump: vic-anim-2026-12-29T12-00-00.dmp (1234 bytes)")       // crash
	ev := loadEvents(esn)
	want := []string{"nightly", "update", "asked", "switched_off", "error", "no_warning", "crash"}
	if len(ev) != len(want) {
		t.Fatalf("events = %+v", ev)
	}
	for i, k := range want {
		if ev[i].Kind != k {
			t.Errorf("event %d = %s, want %s", i, ev[i].Kind, k)
		}
	}
	if ev[4].Code != 800 {
		t.Errorf("error code = %d", ev[4].Code)
	}
	if ev[6].Program != "vic-anim" {
		t.Errorf("crashed program = %q", ev[6].Program)
	}
	// lines from a source that isn't a robot serial are ignored
	noteLine("192.168.1.5", "notice wally-services 1 started")
	if len(loadEvents("192.168.1.5")) != 0 {
		t.Error("non-robot source recorded")
	}
}
