package wirepod_ttr

import (
	"path/filepath"
	"testing"
	"time"
)

func TestParseReminder(t *testing.T) {
	loc, _ := time.LoadLocation("Europe/Zagreb")
	now := time.Date(2026, 12, 22, 14, 15, 0, 0, loc)
	at := func(day, h, m int) time.Time { return time.Date(2026, 12, day, h, m, 0, 0, loc) }
	tests := []struct {
		text string
		kind string
		task string
		conn string
		at   time.Time
	}{
		{"Remind me to take the washing out in 20 minutes.", reminderSet, "take the washing out", "to", at(22, 14, 35)},
		{"remind me in 20 minutes to take the washing out", reminderSet, "take the washing out", "to", at(22, 14, 35)},
		{"Remind me in twenty minutes to take the washing out", reminderSet, "take the washing out", "to", at(22, 14, 35)},
		{"remind me to take the washing out in twenty-five minutes", reminderSet, "take the washing out", "to", at(22, 14, 40)},
		{"remind me to call my mum in an hour", reminderSet, "call your mum", "to", at(22, 15, 15)},
		{"remind me in half an hour to check the oven", reminderSet, "check the oven", "to", at(22, 14, 45)},
		{"remind me in an hour and a half to stretch", reminderSet, "stretch", "to", at(22, 15, 45)},
		{"remind me in 1 hour and 30 minutes to stretch", reminderSet, "stretch", "to", at(22, 15, 45)},
		{"remind me in 2 hours 10 minutes to stretch", reminderSet, "stretch", "to", at(22, 16, 25)},
		{"remind me in a quarter of an hour to stretch", reminderSet, "stretch", "to", at(22, 14, 30)},
		{"remind me in a couple of minutes to stretch", reminderSet, "stretch", "to", at(22, 14, 17)},
		{"remind me in one and a half hours to stretch", reminderSet, "stretch", "to", at(22, 15, 45)},
		{"remind me to stretch 10 minutes from now", reminderSet, "stretch", "to", at(22, 14, 25)},
		{"remind me at 5 pm to call mum", reminderSet, "call mum", "to", at(22, 17, 0)},
		{"Remind me at 5 p.m. to call mum.", reminderSet, "call mum", "to", at(22, 17, 0)},
		{"remind me at 5pm to call mum", reminderSet, "call mum", "to", at(22, 17, 0)},
		{"remind me at 17:30 to call mum", reminderSet, "call mum", "to", at(22, 17, 30)},
		{"remind me to call mum at 5.30 pm", reminderSet, "call mum", "to", at(22, 17, 30)},
		{"remind me to call mum at five thirty", reminderSet, "call mum", "to", at(22, 17, 30)},
		{"remind me at 5 to call mum", reminderSet, "call mum", "to", at(22, 17, 0)},
		{"remind me at half past six to feed the cat", reminderSet, "feed the cat", "to", at(22, 18, 30)},
		{"remind me at quarter to seven to feed the cat", reminderSet, "feed the cat", "to", at(22, 18, 45)},
		{"remind me at 9 to feed the cat", reminderSet, "feed the cat", "to", at(22, 21, 0)},
		{"remind me at 2 to feed the cat", reminderSet, "feed the cat", "to", at(23, 2, 0)},
		{"remind me at 9 am to feed the cat", reminderSet, "feed the cat", "to", at(23, 9, 0)},
		{"remind me tomorrow at 9 to feed the cat", reminderSet, "feed the cat", "to", at(23, 9, 0)},
		{"remind me tomorrow morning at 6 to feed the cat", reminderSet, "feed the cat", "to", at(23, 6, 0)},
		{"remind me to take my pills tonight at 8", reminderSet, "take your pills", "to", at(22, 20, 0)},
		{"remind me at noon to eat", reminderSet, "eat", "to", at(23, 12, 0)},
		{"remind me at 3 o'clock to eat", reminderSet, "eat", "to", at(22, 15, 0)},
		{"set a reminder for 6 pm to put the bins out", reminderSet, "put the bins out", "to", at(22, 18, 0)},
		{"can you set a reminder to put the bins out in 10 minutes please", reminderSet, "put the bins out", "to", at(22, 14, 25)},
		{"remind me that the pizza is in the oven in 12 minutes", reminderSet, "the pizza is in the oven", "that", at(22, 14, 27)},
		{"remind me about the meeting at 4", reminderSet, "the meeting", "about", at(22, 16, 0)},
		{"remind me to put the clothes in a box in 5 minutes", reminderSet, "put the clothes in a box", "to", at(22, 14, 20)},
		{"remind me to look at the oven in 10 minutes", reminderSet, "look at the oven", "to", at(22, 14, 25)},
		{"remind me in 30 seconds", reminderSet, "", "", now.Add(30 * time.Second)},
		{"remind me to take the washing out", reminderSet, "take the washing out", "to", time.Time{}},
		{"what are my reminders", reminderList, "", "", time.Time{}},
		{"do I have any reminders?", reminderList, "", "", time.Time{}},
		{"cancel my reminders", reminderCancel, "", "", time.Time{}},
		{"cancel the reminder", reminderCancel, "", "", time.Time{}},
		{"delete all reminders", reminderCancel, "", "", time.Time{}},
	}
	for _, tt := range tests {
		got, ok := parseReminder(tt.text, now)
		if !ok {
			t.Errorf("%q: not understood as a reminder", tt.text)
			continue
		}
		if got.Kind != tt.kind || got.Task != tt.task || got.Conn != tt.conn || !got.At.Equal(tt.at) || got.HasTime != !tt.at.IsZero() {
			t.Errorf("%q:\n got  %s %q %q %v (time %v)\n want %s %q %q %v", tt.text, got.Kind, got.Task, got.Conn, got.At, got.HasTime, tt.kind, tt.task, tt.conn, tt.at)
		}
	}
}

func TestNotAReminder(t *testing.T) {
	now := time.Date(2026, 12, 22, 14, 15, 0, 0, time.UTC)
	for _, text := range []string{
		"set a timer for 10 minutes",
		"cancel the timer",
		"what time is it",
		"remind me what you can do",
		"remind me who you are",
		"remind me of your name",
		"what's the weather in 2 hours",
		"look at me",
	} {
		if got, ok := parseReminder(text, now); ok {
			t.Errorf("%q: taken as a reminder (%+v)", text, got)
		}
	}
}

func TestReminderReplies(t *testing.T) {
	remMu.Lock()
	remPath = filepath.Join(t.TempDir(), "reminders.json")
	remLoaded, remList = false, nil
	remMu.Unlock()
	loc, _ := time.LoadLocation("Europe/Zagreb")
	now := time.Date(2026, 12, 22, 14, 15, 0, 0, loc)
	steps := []struct{ text, want string }{
		{"what are my reminders", "You don't have any reminders."},
		{"remind me to take the washing out in 20 minutes", "Okay, I'll remind you to take the washing out at 14:35."},
		{"remind me tomorrow at 9 to call mum", "Okay, I'll remind you to call mum tomorrow at 09:00."},
		{"what are my reminders", "You have 2 reminders: to take the washing out at 14:35, and to call mum tomorrow at 09:00."},
		{"remind me to take the washing out", "Sorry, I didn't catch when. Say it with a time, like: remind me to take the washing out in 20 minutes, or at 5 PM."},
		{"cancel my reminders", "Okay, I cancelled all 2 of your reminders."},
		{"cancel the reminder", "You don't have any reminders to cancel."},
	}
	for _, s := range steps {
		got, ok := handleReminderText("00800581", s.text, now, true)
		if !ok || got != s.want {
			t.Errorf("%q:\n got  %q\n want %q", s.text, got, s.want)
		}
	}
	// saved to disk and read back after a restart
	handleReminderText("00800581", "remind me in 5 minutes to stretch", now, false)
	remMu.Lock()
	remLoaded, remList = false, nil
	remMu.Unlock()
	if rs := remindersFor("00800581"); len(rs) != 1 || rs[0].Task != "stretch" {
		t.Errorf("not kept on disk: %+v", rs)
	}
	if got, _ := handleReminderText("00800581", "what are my reminders", now, false); got != "You have one reminder: to stretch at 2:20 PM." {
		t.Errorf("12-hour clock: %q", got)
	}
	cancelRemindersFor("00800581")
}

func TestReminderSpeech(t *testing.T) {
	items := []Reminder{{Task: "take the washing out", Conn: "to"}, {Task: "the pizza is in the oven", Conn: "that"}}
	if got := reminderSpeech("Borna", items[:1], false); got != "Hey Borna, it's time to take the washing out!" {
		t.Errorf("got %q", got)
	}
	if got := reminderSpeech("", items, false); got != "Reminder: it's time to take the washing out, and remember that the pizza is in the oven!" {
		t.Errorf("got %q", got)
	}
}
