// The Alarms page. The alarms themselves live in wire-pod (/api/alarms), which also rings them.
"use strict";

const alDays = [["mon", "Mon"], ["tue", "Tue"], ["wed", "Wed"], ["thu", "Thu"], ["fri", "Fri"], ["sat", "Sat"], ["sun", "Sun"]];
let al = { alarms: [], state: null, tones: [] };
let alEd = null; // the alarm being edited
let alTimer = null;

async function alApi(sub, body) {
  const t = body === undefined ? await getText("/api/alarms/" + sub) : await postJSON("/api/alarms/" + sub, body);
  let j;
  try { j = JSON.parse(t); } catch (e) { throw new Error(t || "no answer"); }
  if (j.error) throw new Error(j.error);
  return j;
}
async function alDo(what, okMsg) {
  try {
    const r = await what();
    setStatus($("alStatus"), okMsg || "", "ok");
    await loadAlarms();
    return r || true;
  } catch (e) {
    setStatus($("alStatus"), "That didn't work: " + e.message, "bad");
    return null;
  }
}
async function loadAlarms() {
  const [list, state] = await Promise.all([alApi("list"), alApi("state")]);
  al.alarms = list.alarms;
  al.state = state;
  drawAlarms();
}

const alRobotName = (serial) => {
  const r = al.state.robots.find((x) => x.esn === serial);
  return (r && r.name) || serial;
};
const alRobotNames = (a) => (a.robots && a.robots.length ? a.robots.map(alRobotName).join(", ") : "all robots");
function alDaysText(rule) {
  if (rule.date) return new Date(rule.date + "T12:00").toLocaleDateString(undefined, { weekday: "short", day: "numeric", month: "long" });
  const d = alDays.filter(([k]) => (rule.days || []).includes(k));
  const ids = d.map(([k]) => k).join();
  if (d.length === 7) return "Every day";
  if (ids === "mon,tue,wed,thu,fri") return "Every weekday";
  if (ids === "sat,sun") return "Weekends";
  return d.map(([, n]) => n).join(", ");
}
function alIn(ms) {
  const m = Math.max(1, Math.round(ms / 60000)), h = Math.floor(m / 60);
  if (h >= 48) return "in " + Math.floor(h / 24) + " days";
  return "in " + (h ? h + " h " : "") + (m % 60) + " min";
}
function alZone() {
  try { new Intl.DateTimeFormat(undefined, { timeZone: al.state.timezone }); return al.state.timezone; } catch (e) { return undefined; }
}
// the next date (in the alarms' time zone) on which it is still going to be this time
function alNextDate(time) {
  const now = new Date(al.state.now);
  const day = (d) => d.toLocaleDateString("sv-SE", { timeZone: alZone() });
  const clock = now.toLocaleTimeString("sv-SE", { timeZone: alZone(), hour: "2-digit", minute: "2-digit" });
  return time > clock ? day(now) : day(new Date(now.getTime() + 86400000));
}
function alLive(a) {
  const now = new Date(al.state.now).toLocaleString("sv-SE", { timeZone: alZone() }).slice(0, 16);
  return a.rules.some((r) => !r.date || r.date + " " + r.time > now);
}

function drawAlarms() {
  // ringing now
  const ring = $("alRing");
  ring.innerHTML = "";
  al.state.sessions.forEach((s) => {
    const sel = { alarm_id: s.alarm_id, robot: s.robot };
    const snoozed = s.state === "snoozed";
    const stop = el("button", { type: "button", className: "btn primary", textContent: "Stop" });
    stop.onclick = () => alDo(() => alApi("dismiss", sel), "Stopped.");
    const kids = [];
    if (!snoozed && s.snoozes_left > 0) {
      const b = el("button", { type: "button", className: "btn", textContent: "Snooze" });
      b.onclick = () => alDo(() => alApi("snooze", sel), "Snoozed.");
      kids.push(b);
    }
    ring.appendChild(el("div", { className: "card ringcard" }, [el("div", { className: "nextal" }, [
      el("div", {}, [el("b", { textContent: (s.alarm || "Alarm") + (snoozed ? " is snoozed" : " is ringing") }),
        el("span", { className: "hint", textContent: snoozed ? "It rings again on " + alRobotName(s.robot) + " at " + new Date(s.snooze_until).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) + "." : "On " + alRobotName(s.robot) + ". You can also touch his back, or say “Stop” or “Snooze”." })]),
      el("div", { className: "row" }, kids.concat(stop)),
    ])]));
  });

  // the next one
  const box = $("alNext");
  box.innerHTML = "";
  const next = al.alarms.filter((a) => a.enabled && a.next_fire).sort((a, b) => a.next_fire.localeCompare(b.next_fire))[0];
  if (al.state.settings.paused) {
    box.append(el("div", { className: "h", textContent: "All alarms are paused" }), el("p", { className: "hint", textContent: "Nothing rings until you switch the pause off under More alarm options." }));
  } else if (!next) {
    box.append(el("div", { className: "h", textContent: "No alarm is on" }), el("p", { className: "hint", textContent: "Add one, or switch one on below." }));
  } else {
    const at = new Date(next.next_fire);
    const who = al.state.robots.filter((r) => (next.robots || []).length === 0 || next.robots.includes(r.esn));
    const saved = who.length > 0 && who.every((r) => r.saved);
    const side = [];
    if (saved) side.push(el("span", { className: "pill ok", textContent: "Saved on " + (who.length > 1 ? "them" : alRobotName(who[0].esn)) + " too" }));
    if (next.rules.some((r) => !r.date)) {
      const skip = el("button", { type: "button", className: "btn", textContent: "Skip this one" });
      skip.onclick = () => alDo(() => alApi("skip_next", { id: next.id }), "Skipped once. The one after it rings as usual.");
      side.push(skip);
    }
    box.append(el("div", { className: "nextal" }, [
      el("div", {}, [el("span", { className: "hint", textContent: "Next alarm" }),
        el("b", { textContent: at.toLocaleDateString(undefined, { weekday: "long", timeZone: alZone() }) + " at " + at.toLocaleTimeString("sv-SE", { hour: "2-digit", minute: "2-digit", timeZone: alZone() }) }),
        el("span", { className: "hint", textContent: (next.name || "Alarm") + ", " + alIn(at - new Date(al.state.now)) })]),
      el("div", { className: "row" }, side),
    ]), el("p", { className: "hint", textContent: saved
      ? "He keeps a copy of his next alarm, so he still rings if wire-pod or your Wi-Fi is down."
      : "wire-pod has to be running for this one. Robots on WallyOS 1.4.5 or later also keep a copy and can ring by themselves." }));
  }

  // all of them
  const list = $("alList");
  list.innerHTML = "";
  al.alarms.slice().sort((a, b) => a.rules[0].time.localeCompare(b.rules[0].time)).forEach((a) => {
    const text = el("div", { className: "d" }, [el("b", { textContent: a.name || "Alarm" }),
      el("span", { className: "hint", textContent: a.rules.map((r, i) => (i ? r.time + " " : "") + alDaysText(r)).join(" · ") + " · " + alRobotNames(a) + ((a.skip_dates || []).length ? " · next one skipped" : "") })]);
    (a.warnings || []).forEach((w) => text.appendChild(el("span", { className: "hint", style: "color: var(--bad)", textContent: w })));
    const right = el("div", { className: "r" });
    if ((a.skip_dates || []).length) {
      const undo = el("button", { type: "button", className: "btn small", textContent: "Undo skip" });
      undo.onclick = () => alDo(() => alApi("unskip", { id: a.id, date: a.skip_dates[a.skip_dates.length - 1] }), "It rings again.");
      right.appendChild(undo);
    }
    const edit = el("button", { type: "button", className: "btn small", textContent: "Edit" });
    edit.onclick = () => editAlarm(a);
    const sw = el("button", { type: "button", className: "sw" });
    sw.setAttribute("role", "switch");
    sw.setAttribute("aria-checked", String(a.enabled));
    sw.setAttribute("aria-label", (a.name || "Alarm") + " on or off");
    sw.onclick = () => alDo(() => {
      if (a.enabled || alLive(a)) return alApi("toggle", { id: a.id, enabled: !a.enabled });
      const again = alPlain(a); // a one-time alarm that has rung: the next time it's that hour
      again.enabled = true;
      again.rules.forEach((r) => { if (r.date) r.date = alNextDate(r.time); });
      return alApi("save", again);
    });
    right.append(edit, sw);
    list.appendChild(el("div", { className: "card alarm" + (a.enabled ? "" : " off") }, [el("div", { className: "t", textContent: a.rules[0].time }), text, right]));
  });

  $("segAlPause").set(al.state.settings.paused ? "on" : "off");
}

// the stored fields only: the list adds computed ones the save doesn't take
function alPlain(a) {
  const c = JSON.parse(JSON.stringify(a));
  ["next_fire", "next_fire_local", "next_rule", "warnings"].forEach((k) => delete c[k]);
  return c;
}
function editAlarm(a) {
  alEd = a ? alPlain(a) : { id: "", name: "", enabled: true, robots: al.state.robots.length === 1 ? [al.state.robots[0].esn] : [], rules: [{ time: "07:00", days: ["mon", "tue", "wed", "thu", "fri"] }], tone: "wally", message: "", volume: 80, ring: { repeat_sec: 0, max_sec: 0, escalate: true }, snooze: { minutes: 9, max: 3 } };
  setStatus($("alStatus"), "");
  drawAlarmEditor();
  $("alEditor").scrollIntoView({ block: "center" });
}
function drawAlarmEditor() {
  const box = $("alEditor"), e = alEd;
  box.innerHTML = "";
  if (!e) return;
  const label = (text, node, full) => el("label", { className: full ? "full" : "" }, [text, node]);
  const pick = (opts, cur, set) => {
    const s = el("select", { className: "field" });
    opts.forEach(([v, n]) => s.appendChild(el("option", { value: String(v), textContent: n })));
    s.value = String(cur);
    s.onchange = () => set(s.value);
    return s;
  };
  const card = el("div", { className: "card" }, [el("div", { className: "h", textContent: e.id ? "Edit alarm" : "New alarm" })]);

  if (e.rules.length > 1) {
    card.appendChild(el("p", { className: "hint", textContent: "This alarm has several times: " + e.rules.map((r) => r.time + " " + alDaysText(r)).join(", ") + ". They stay as they are; everything below is for all of them." }));
  } else {
    const rule = e.rules[0];
    const time = el("input", { type: "time", className: "field time", value: rule.time });
    time.onchange = () => { if (time.value) { rule.time = time.value; if (rule.date) rule.date = alNextDate(rule.time); drawAlarmEditor(); } };
    const days = el("div", { className: "days" }, alDays.map(([k, n]) => {
      const b = el("button", { type: "button", className: "day", textContent: n });
      b.setAttribute("aria-pressed", String((rule.days || []).includes(k)));
      b.onclick = () => {
        const on = new Set(rule.days || []);
        if (!on.delete(k)) on.add(k);
        rule.days = [...on];
        if (on.size) delete rule.date;
        else rule.date = alNextDate(rule.time);
        drawAlarmEditor();
      };
      return b;
    }));
    const row = el("div", { className: "row", style: "gap: 20px; align-items: flex-end" }, [el("label", { className: "lbl" }, ["Time", time]), el("div", { className: "lbl" }, ["Repeat on", days])]);
    if (rule.date) {
      const date = el("input", { type: "date", className: "field", value: rule.date });
      date.onchange = () => { if (date.value) rule.date = date.value; };
      row.appendChild(el("label", { className: "lbl" }, ["Date", date]));
    }
    card.append(row, el("p", { className: "hint", textContent: rule.date ? "No days picked, so he rings once, on this date." : "Rings " + alDaysText(rule).toLowerCase() + ". Take all days off to ring only once." }));
  }

  const name = el("input", { className: "field", value: e.name, placeholder: "Work", maxLength: 64 });
  name.oninput = () => (e.name = name.value);
  const say = el("input", { className: "field", value: e.message === "-" ? "" : e.message, placeholder: "Wake up. It is {time}.", maxLength: 240 });
  say.oninput = () => (e.message = say.value);
  const silent = e.message === "-" && e.tone !== "none";
  say.disabled = silent;
  const robots = al.state.robots.filter((r) => r.enrolled).map((r) => [r.esn, r.name || r.esn]);
  const speaks = el("input", { type: "checkbox", checked: !silent, disabled: e.tone === "none" });
  speaks.onchange = () => { e.message = speaks.checked ? "" : "-"; drawAlarmEditor(); };
  const form = el("div", { className: "form" }, [
    label("Name", name),
    label("Who rings", pick([["", "All robots"]].concat(robots), e.robots.length === 1 ? e.robots[0] : "", (v) => (e.robots = v ? [v] : []))),
    label("Sound", pick(al.tones.map((t) => [t.id, t.id === "none" ? "No sound, just his voice" : t.name]), e.tone, (v) => { e.tone = v; if (v === "none" && e.message === "-") e.message = ""; drawAlarmEditor(); })),
    label("Snooze, when you say “Snooze”", pick([[0, "Off"], [5, "5 minutes"], [9, "9 minutes"], [15, "15 minutes"]], e.snooze.disabled ? 0 : e.snooze.minutes, (v) => (e.snooze = v === "0" ? { minutes: 9, max: 3, disabled: true } : { minutes: +v, max: 3 }))),
    label("What he says ({time} becomes the time)", say, true),
  ]);
  const step = Math.max(1, Math.min(5, Math.ceil(e.volume / 20)));
  const volText = el("span", { textContent: String(step) });
  const vol = el("input", { type: "range", min: 1, max: 5, value: step });
  vol.oninput = () => { e.volume = vol.value * 20; volText.textContent = vol.value; };
  const loud = el("input", { type: "checkbox", checked: e.ring.escalate });
  loud.onchange = () => (e.ring.escalate = loud.checked);
  const st = el("p", { className: "status" });

  const save = el("button", { type: "button", className: "btn primary", textContent: "Save" });
  save.onclick = async () => {
    setStatus(st, "Saving…");
    try {
      await alApi("save", Object.assign({}, e, { enabled: true }));
      alEd = null;
      drawAlarmEditor();
      setStatus($("alStatus"), "Saved.", "ok");
      await loadAlarms();
    } catch (err) {
      setStatus(st, "Couldn't save: " + err.message, "bad");
    }
  };
  const tryIt = el("button", { type: "button", className: "btn", textContent: "Try it now" });
  tryIt.onclick = async () => {
    setStatus(st, "Asking him to ring…");
    try {
      await alApi("test", { alarm: Object.assign({}, e, { name: e.name || "Alarm" }), robots: e.robots });
      setStatus(st, "He rings now. Stop it at the top of this page, or touch his back.", "ok");
      await loadAlarms();
    } catch (err) {
      setStatus(st, "He couldn't ring: " + err.message, "bad");
    }
  };
  const cancel = el("button", { type: "button", className: "btn", textContent: "Cancel" });
  cancel.onclick = () => { alEd = null; drawAlarmEditor(); };
  const buttons = el("div", { className: "row" }, [save, tryIt, cancel]);
  if (e.id) {
    const del = el("button", { type: "button", className: "btn danger", textContent: "Delete" });
    del.onclick = async () => {
      if (!(await confirmDialog("Delete the alarm " + (e.name || e.rules[0].time) + "?", "Delete"))) return;
      if (await alDo(() => alApi("delete", { id: e.id }), "Deleted.")) { alEd = null; drawAlarmEditor(); }
    };
    buttons.appendChild(del);
  }
  card.append(form, el("label", { className: "check" }, [speaks, "He also speaks, after the sound"]),
    el("label", { className: "lbl" }, ["Volume, only for this alarm", el("span", { className: "slider", style: "grid-template-columns: 1fr 40px" }, [vol, volText])]),
    el("label", { className: "check" }, [loud, "Start softly and get louder"]), buttons, st);
  box.appendChild(card);
}

/* more options */
function drawAlarmTones() {
  const box = $("alTones");
  box.innerHTML = "";
  al.tones.filter((t) => !t.builtin).forEach((t) => {
    const del = el("button", { type: "button", className: "btn small", textContent: "Delete" });
    del.onclick = async () => {
      if (!(await confirmDialog("Delete the sound " + t.name + "? Alarms that use it ring with his own sound.", "Delete"))) return;
      await alDo(() => alApi("tone_delete", { id: t.id }), "Deleted.");
      loadAlarmTones();
    };
    box.appendChild(el("div", { className: "item" }, [el("span", { textContent: t.name + " (" + t.seconds.toFixed(1) + " s)" }), del]));
  });
}
async function loadAlarmTones() {
  al.tones = (await alApi("tones")).tones;
  drawAlarmTones();
}
async function saveAlarmSettings(change) {
  const s = al.state.settings;
  await alApi("settings", Object.assign({ timezone: s.timezone, grace_sec: s.grace_sec, paused: s.paused }, change));
  await loadAlarms();
}

function initAlarms() {
  pageEnter.alarms = async () => {
    try {
      await Promise.all([loadAlarms(), loadAlarmTones()]);
    } catch (e) {
      return setStatus($("alStatus"), "Couldn't read the alarms: " + e.message, "bad");
    }
    const tz = $("alTz");
    tz.innerHTML = "";
    const cur = al.state.settings.timezone;
    let zones = [];
    try { zones = Intl.supportedValuesOf("timeZone"); } catch (e) { zones = cur ? [cur] : []; }
    [["", "Same as wire-pod (" + al.state.timezone + ")"]].concat(zones.map((z) => [z, z])).forEach(([v, n]) => tz.appendChild(el("option", { value: v, textContent: n })));
    tz.value = cur;
    clearInterval(alTimer);
    alTimer = setInterval(() => loadAlarms().catch(() => {}), 2000);
  };
  pageLeave.alarms = () => clearInterval(alTimer);
  $("alAdd").onclick = () => { if (al.state) editAlarm(null); };
  seg($("segAlPause"), [["off", "Off"], ["on", "On"]], "off", async (v) => {
    try { await saveAlarmSettings({ paused: v === "on" }); return true; } catch (e) { return e.message; }
  });
  $("alTzSave").onclick = async () => {
    const st = statusOf($("alTz"));
    try { await saveAlarmSettings({ timezone: $("alTz").value }); setStatus(st, "Saved.", "ok"); } catch (e) { setStatus(st, "Couldn't save: " + e.message, "bad"); }
  };
  $("alToneAdd").onclick = async () => {
    const st = statusOf($("alToneAdd")), file = $("alToneFile").files[0], name = $("alToneName").value.trim();
    if (!file || !name) return setStatus(st, "Choose a WAV file and give it a name.", "bad");
    const f = new FormData();
    f.append("name", name);
    f.append("file", file);
    setStatus(st, "Adding…");
    try {
      const j = JSON.parse(await getText("/api/alarms/tone_upload", { method: "POST", headers: { "X-Requested-With": "alarms-ui" }, body: f }));
      if (j.error) throw new Error(j.error);
      $("alToneFile").value = $("alToneName").value = "";
      await loadAlarmTones();
      setStatus(st, "Added.", "ok");
    } catch (e) {
      setStatus(st, "Couldn't add it: " + e.message, "bad");
    }
  };
}
