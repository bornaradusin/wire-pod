# Alarms

wire-pod rings alarms on your robots. Set them on the **Alarms** page or by voice. They ring on time, also in
Quiet mode and Deep sleep. Robots on WallyOS 1.4.5 or later keep a copy of their next alarm and ring by
themselves, about 20 seconds late, if wire-pod or the network is down.

## What it does

- **Alarms with rules.** One alarm holds one or more rules. A rule repeats weekly on chosen days or
  fires once on a date, at a local time, and may override the alarm's tone, spoken message and volume.
  "Work mornings": weekdays 06:45 chime "Time for work"; weekends 09:30 gentle "Take it easy".
- **Sounds.** The robot's own alarm sound, just his voice, or your own WAV file (converted to 16 kHz mono,
  kept in `alarm-tones/`).
- **Messages.** Spoken after the sound. Tags: `{time}` `{name}` `{day}` `{date}` `{snoozes}`.
- **Ring until stopped.** At the alarm's own volume, louder each time if you want. Touch his back, say "Hey
  Vector", or press Stop on the page.
- **Snooze.** `minutes` (default 9), `max` times (default 3), or off. Voice: "snooze", "snooze for ten
  minutes", "five more minutes". UI and API too.
- **Skip next**, pause everything, per-alarm time zone, per-robot targeting (none ticked = every robot).
- **Voice.** "set an alarm for seven thirty a m", "wake me up at six forty five tomorrow",
  "set an alarm for six a m every weekday", "set an alarm for ten minutes", "what alarms do I have",
  "cancel my seven thirty alarm", "cancel tomorrow's alarm", "skip my next alarm", "pause all alarms",
  and while one rings: "stop", "I'm up", "snooze", "five more minutes".
  - Bare "stop" / "snooze" / "I'm up" are claimed **only while an alarm is ringing on that robot**;
    while ringing, any short sentence made only of stop-words counts ("okay okay I'm up Vector"),
    anything else ("turn off the lights") is left alone.
  - A cancel names ONE alarm by its time, only among the speaking robot's alarms. Two matches or no
    time: it changes nothing and says so. "Cancel tomorrow's alarm" skips that day instead of
    switching a repeating alarm off. While an alarm rings, "cancel" silences it and nothing else.
  - A voice cancel switches an alarm off (and says it stays off every day); only a voice-made
    one-off is deleted. "Cancel all" tags what it switched off; "turn on all" restores only those.
  - Not claimed: "remind me ..." (the task bridge's), "alarm clock", house/smoke/security alarms,
    questions about alarms in general, "set a timer ..." (the robot's own).
  - An unmarked hour is guessed (earliest of a.m./p.m.) and the reply says so ("I guessed P M").
    "tomorrow at seven" and "wake me up at seven" mean the morning; "tonight", "this afternoon",
    "in the morning" are honoured.

## Where things are

| Piece | File |
|---|---|
| Model, validation | `types.go`, `validate.go` |
| Schedule maths (DST-safe) | `schedule.go` |
| Persistence (`alarms.json`, `alarmState.json`, atomic, 0600) | `store.go` |
| Scheduler, sessions, snooze, quiet-mode lift | `engine.go`, `control.go` |
| Voice parser and commands | `voice.go`, `timeparse.go` |
| Tones, WAV import | `tones.go`, `wav.go` |
| HTTP API (`/api/alarms/<endpoint>`) | `api.go` |
| Robot side (control, tone stream, say) | `../alarmrobot/` |
| Pipeline hook | `../ttr/alarm_bridge.go` + one call in `matchIntentSend.go` |
| Web UI | `webroot/js/alarms.js`, Alarms page in `index.html` |

Alarm data lives next to `customIntents.json`: `alarms.json`, `alarmState.json`, and `alarm-tones/`.
Keep all three when moving an existing installation. Robot assignments refer to enrollment serials.

## Behaviour you should know

- **Per-robot pause.** Pause any robot's alarms by voice. A ring takes full behaviour control, so his own
  behaviours don't interrupt it.
- **At most once.** A fire is recorded before it rings; a restart never rings the same alarm twice.
  A missed alarm rings late only within the grace window (default 10 minutes), otherwise it is
  recorded as missed. Editing an alarm never makes an earlier time today ring retroactively.
- **Spring forward.** A time that does not exist that day (02:30 on the DST jump) fires at the first
  moment after the gap, not an hour early. Fall back fires once.
- **Restart-safe.** Ringing and snoozed sessions are saved and resumed after a restart if their window
  has not passed.
- **Stopping.** The page and the API can stop a ring at any moment. Tests with a simulated Vector check that
  control and sound are released cleanly.

## Tests

`go test -race ./pkg/wirepod/alarms ./pkg/wirepod/alarmrobot`. The fake clock and fake robot are in
`testutil_test.go`.
