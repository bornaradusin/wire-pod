// Alarms section of the wire-pod web UI. Everything user-supplied is written with textContent;
// nothing here builds HTML from data.
(function () {
  "use strict";

  const DAYS = [["mon", "Mon"], ["tue", "Tue"], ["wed", "Wed"], ["thu", "Thu"], ["fri", "Fri"], ["sat", "Sat"], ["sun", "Sun"]];
  const WEEKDAYS = ["mon", "tue", "wed", "thu", "fri"];
  const WEEKEND = ["sat", "sun"];
  const POLL_MS = 2000;

  const S = { alarms: [], state: null, tones: [], editing: null, botFilter: "", timer: null, audio: null, lastRev: 0, lastBotSig: "" };
  const $ = (id) => document.getElementById(id);

  function el(tag, props, ...kids) {
    const node = document.createElement(tag);
    for (const [k, v] of Object.entries(props || {})) {
      if (v === undefined || v === null || v === false) continue;
      if (k === "class") node.className = v;
      else if (k === "text") node.textContent = v;
      else if (k.startsWith("on")) node.addEventListener(k.slice(2), v);
      else if (k === "value") node.value = v;
      else if (v === true) node.setAttribute(k, "");
      else node.setAttribute(k, v);
    }
    if (tag === "button") node.classList.add("btn", "small");
    if (tag === "select" || (tag === "input" && node.type !== "checkbox")) node.classList.add("field");
    for (const kid of kids.flat()) {
      if (kid === null || kid === undefined || kid === false) continue;
      node.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
    }
    return node;
  }

  async function api(method, sub, body, extra, interactive = true) {
    const opts = { method, headers: {} };
    if (body !== undefined && !(body instanceof FormData)) {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body);
    }
    if (body instanceof FormData) {
      opts.body = body;
      opts.headers["X-Requested-With"] = "alarms-ui";
    }
    Object.assign(opts.headers, extra || {});
    const url = "/api/alarms/" + sub;
    let resp = await fetch(url, opts);
    if (resp.status === 401 && interactive && await signIn()) resp = await fetch(url, opts);
    let data = {};
    try { data = await resp.json(); } catch (_) { /* a non-JSON error body is reported below */ }
    if (!resp.ok) throw new Error(data.error || resp.status + " " + resp.statusText);
    return data;
  }

  function note(msg, bad) {
    const box = $("alarmStatus");
    box.textContent = msg;
    box.className = "alarm-status " + (bad ? "alarm-bad" : "alarm-ok");
    clearTimeout(note.t);
    note.t = setTimeout(() => { box.textContent = ""; }, bad ? 12000 : 4000);
  }

  async function guarded(fn) {
    try { await fn(); } catch (e) { note(e.message, true); }
  }

  // ---------- formatting & targets ----------
  function daysText(days) {
    const s = days.join(",");
    if (s === WEEKDAYS.join(",")) return "Weekdays";
    if (s === WEEKEND.join(",")) return "Weekends";
    if (days.length === 7) return "Every day";
    return days.map((d) => DAYS.find((x) => x[0] === d)[1]).join(", ");
  }

  function toneName(id) {
    const t = S.tones.find((x) => x.id === id);
    return t ? t.name : id;
  }

  function robotName(esn) {
    const r = ((S.state || {}).robots || []).find((x) => x.esn === esn);
    return r && r.name ? r.name + " (" + esn + ")" : esn;
  }

  function robotShortName(esn) {
    const r = ((S.state || {}).robots || []).find((x) => x.esn === esn);
    return (r && r.name) || esn;
  }

  function ruleText(r) {
    const when = r.date ? r.date : daysText(r.days || []);
    const bits = [when + " " + r.time];
    if (r.label) bits.unshift(r.label + ":");
    if (r.robots && r.robots.length) bits.push("bots " + r.robots.map(robotShortName).join(", "));
    if (r.tone) bits.push("tone " + toneName(r.tone));
    if (r.volume) bits.push("vol " + r.volume);
    if (r.message) bits.push("“" + r.message + "”");
    return bits.join(" · ");
  }

  function alarmTargetsRobot(a, esn) {
    if (!esn) return true;
    if (!a.robots || !a.robots.length || a.robots.includes(esn)) return true;
    return (a.rules || []).some((r) => r.robots && r.robots.includes(esn));
  }

  function alarmVolumeSummary(a) {
    const rv = a.robot_volumes || {};
    const keys = Object.keys(rv).filter((k) => rv[k] > 0);
    if (!keys.length) return "";
    return " · vol " + keys.map((k) => robotShortName(k) + "=" + rv[k]).join(", ");
  }

  function clockOf(iso) {
    const d = new Date(iso);
    return isNaN(d) ? "" : d.toLocaleTimeString([], { hour: "numeric", minute: "2-digit" });
  }

  function robotDigest(st) {
    return ((st && st.robots) || []).map((r) => [r.esn, r.name || "", r.quiet, r.cryo, r.paused, r.enrolled].join(":")).join("|");
  }

  // ---------- data & adaptive polling ----------
  async function refresh(full) {
    const [state, list] = await Promise.all([api("GET", "state"), full ? api("GET", "list") : null]);
    S.state = state;
    S.lastRev = state.config_rev || 0;
    S.lastBotSig = robotDigest(state);
    if (list) S.alarms = list.alarms;
    if (full || !S.tones.length) S.tones = (await api("GET", "tones")).tones;
    render();
  }

  async function pollTick() {
    if (!$("p-alarms").classList.contains("on")) { stopPolling(); return; }
    if (document.hidden) return;
    try {
      const state = await api("GET", "state", undefined, undefined, false);
      const rev = state.config_rev || 0;
      const sig = robotDigest(state);
      const listChanged = rev !== S.lastRev || sig !== S.lastBotSig;
      S.state = state;
      S.lastRev = rev;
      S.lastBotSig = sig;
      if (listChanged) S.alarms = (await api("GET", "list", undefined, undefined, false)).alarms;
      renderSettings();
      renderBanner();
      renderRobots();
      if (listChanged) renderList();
      renderEvents();
    } catch (_) { /* transient poll errors are ignored until the next tick */ }
  }

  function startPolling() {
    stopPolling();
    S.timer = setInterval(pollTick, POLL_MS);
  }

  function stopPolling() { if (S.timer) { clearInterval(S.timer); S.timer = null; } }

  document.addEventListener("visibilitychange", () => {
    if (!document.hidden && $("p-alarms").classList.contains("on") && S.timer) {
      pollTick();
    }
  });

  // ---------- rendering ----------
  function render() {
    renderSettings();
    renderBanner();
    renderRobots();
    if (S.editing) renderEditor(); else { $("alarmEditor").replaceChildren(); renderList(); }
    renderTones();
    renderEvents();
  }

  function renderSettings() {
    const st = S.state;
    if (!st) return;
    const s = st.settings;
    $("alarmTz").textContent = "Pod time: " + st.timezone + " (" + new Date(st.now).toLocaleTimeString() + ")";
    const btn = $("alarmPauseBtn");
    btn.textContent = s.paused ? "Resume all alarms" : "Pause all alarms";
    $("alarmPaused").style.display = s.paused ? "block" : "none";
    if (document.activeElement !== $("alarmSetTz")) $("alarmSetTz").value = s.timezone || "";
    if (document.activeElement !== $("alarmSetGrace")) $("alarmSetGrace").value = s.grace_sec;
    const err = $("alarmLoadErr");
    err.textContent = st.load_error ? "A data file was unreadable and was kept aside:" + st.load_error : "";
    err.style.display = st.load_error ? "block" : "none";
  }

  function renderRobots() {
    const box = $("alarmRobots");
    if (!box) return;
    const robots = (S.state && S.state.robots) || [];
    if (!robots.length) { box.replaceChildren(); return; }
    const allChip = el("button", {
      type: "button",
      class: "alarm-chip" + (S.botFilter ? "" : " alarm-chip-on"),
      text: "All robots (" + robots.length + ")",
      onclick: () => { S.botFilter = ""; renderRobots(); renderList(); }
    });
    box.replaceChildren(allChip, ...robots.map(robotCard));
  }

  function robotCard(rb) {
    const on = S.botFilter === rb.esn;
    const count = S.alarms.filter((a) => a.enabled && alarmTargetsRobot(a, rb.esn)).length;
    const labelBtn = el("span", {
      class: "alarm-chip" + (on ? " alarm-chip-on" : ""),
      text: (rb.name ? rb.name + " · " + rb.esn : rb.esn) + " (" + count + ")",
      title: "Filter alarms for " + rb.esn,
      onclick: () => { S.botFilter = on ? "" : rb.esn; renderRobots(); renderList(); }
    });
    const badges = [];
    if (rb.active) badges.push(el("span", { class: "alarm-badge alarm-badge-bad", text: "ringing" }));
    if (rb.cryo) badges.push(el("span", { class: "alarm-badge alarm-badge-bad", text: "cryo" }));
    if (rb.quiet) badges.push(el("span", { class: "alarm-badge alarm-badge-warn", text: "quiet" }));
    if (rb.paused) badges.push(el("span", { class: "alarm-badge alarm-badge-warn", text: "paused" }));
    if (!rb.enrolled) badges.push(el("span", { class: "alarm-badge", text: "not enrolled" }));
    const addBtn = el("button", { type: "button", text: "+ Alarm", title: "New alarm on " + robotShortName(rb.esn), onclick: () => { S.editing = blankAlarm(rb.esn); render(); $("alarmEditor").scrollIntoView(); } });
    const pauseBtn = el("button", { type: "button", text: rb.paused ? "Resume" : "Pause", onclick: () => guarded(async () => {
      await api("POST", "robot_meta", { robot: rb.esn, paused: !rb.paused }); await refresh(false); renderList(); }) });
    const renameBtn = el("button", { type: "button", text: "Rename", onclick: () => guarded(async () => {
      const next = prompt("Display name for " + rb.esn + " (blank clears override):", rb.nickname || rb.name || "");
      if (next === null) return;
      await api("POST", "robot_meta", { robot: rb.esn, nickname: next.trim() }); await refresh(false); }) });
    return el("div", { class: "alarm-bot-card" + (on ? " alarm-bot-on" : "") }, labelBtn, ...badges, addBtn, pauseBtn, renameBtn);
  }

  function renderBanner() {
    const box = $("alarmBanner");
    const sessions = (S.state && S.state.sessions) || [];
    const groups = [];
    const byAlarm = new Map();
    sessions.forEach((s) => {
      let g = byAlarm.get(s.alarm_id);
      if (!g) { g = { alarm_id: s.alarm_id, alarm: s.alarm, test: s.test, items: [] }; byAlarm.set(s.alarm_id, g); groups.push(g); }
      g.items.push(s);
    });
    box.replaceChildren(...groups.map(renderBannerGroup));
  }

  function renderBannerGroup(g) {
    if (g.items.length === 1) {
      const s = g.items[0];
      const snoozed = s.state === "snoozed";
      const text = snoozed
        ? "⏰ " + s.alarm + " snoozed on " + robotName(s.robot) + " until " + clockOf(s.snooze_until) + " (" + s.snoozes_left + " snooze" + (s.snoozes_left === 1 ? "" : "s") + " left)"
        : "⏰ " + s.alarm + " is ringing on " + robotName(s.robot) + (s.test ? " (test)" : "");
      return el("div", { class: "alarm-ring" + (snoozed ? " alarm-snoozed" : "") },
        el("span", { text }),
        !snoozed && s.snoozes_left > 0 && el("button", { text: "Snooze", onclick: () => guarded(async () => { await api("POST", "snooze", { robot: s.robot, alarm_id: s.alarm_id }); await refresh(false); }) }),
        el("button", { text: "Dismiss", onclick: () => guarded(async () => { await api("POST", "dismiss", { robot: s.robot, alarm_id: s.alarm_id }); await refresh(false); }) }));
    }
    const anyRinging = g.items.some((s) => s.state !== "snoozed" && s.snoozes_left > 0);
    return el("div", { class: "alarm-ring-group" },
      el("div", { class: "alarm-ring-row" },
        el("b", { text: "⏰ " + g.alarm + " on " + g.items.length + " robots" + (g.test ? " (test)" : "") }),
        anyRinging && el("button", { text: "Snooze all (" + g.items.length + ")", onclick: () => guarded(async () => { await api("POST", "snooze", { alarm_id: g.alarm_id }); await refresh(false); }) }),
        el("button", { text: "Dismiss all (" + g.items.length + ")", onclick: () => guarded(async () => { await api("POST", "dismiss", { alarm_id: g.alarm_id }); await refresh(false); }) })),
      g.items.map((s) => {
        const snz = s.state === "snoozed";
        const desc = robotName(s.robot) + (snz ? " (snoozed until " + clockOf(s.snooze_until) + ")" : " (ringing)");
        return el("div", { class: "alarm-ring-row" },
          el("span", { text: "• " + desc }),
          !snz && s.snoozes_left > 0 && el("button", { text: "Snooze", onclick: () => guarded(async () => { await api("POST", "snooze", { robot: s.robot, alarm_id: s.alarm_id }); await refresh(false); }) }),
          el("button", { text: "Dismiss", onclick: () => guarded(async () => { await api("POST", "dismiss", { robot: s.robot, alarm_id: s.alarm_id }); await refresh(false); }) }));
      }));
  }

  function renderList() {
    const box = $("alarmList");
    const visible = S.alarms.filter((a) => alarmTargetsRobot(a, S.botFilter));
    if (!visible.length) {
      const msg = S.botFilter ? "No alarms target " + robotShortName(S.botFilter) + "." : "No alarms yet. Create one below, or say “set an alarm for seven thirty a m” to a robot.";
      box.replaceChildren(el("p", { class: "desc", text: msg }));
      return;
    }
    box.replaceChildren(...visible.map(alarmCard));
  }

  function alarmCard(a) {
    const toggle = el("input", { type: "checkbox", checked: a.enabled, onchange: (ev) => guarded(async () => {
      await api("POST", "toggle", { id: a.id, enabled: ev.target.checked }); await refresh(true); }) });
    toggle.checked = a.enabled;
    const head = el("div", { class: "alarm-head" }, el("label", { class: "alarm-name" }, toggle, " ", a.name),
      a.enabled && a.next_fire_local ? el("span", { class: "alarm-next", text: "next: " + a.next_fire_local }) : el("span", { class: "alarm-next desc", text: a.enabled ? "no upcoming time" : "off" }));
    const rules = el("ul", { class: "alarm-rules" }, a.rules.map((r, i) => el("li", { class: i === a.next_rule ? "alarm-nextrule" : "", text: ruleText(r) })));
    const meta = el("div", { class: "alarm-meta desc" },
      "robots: " + (a.robots.length ? a.robots.map(robotName).join(", ") : "all") + alarmVolumeSummary(a) +
      " · tone " + toneName(a.tone) + " · snooze " + (a.snooze.disabled ? "off" : a.snooze.minutes + " min × " + a.snooze.max) +
      (a.independent_dismiss ? " · independent dismiss" : ""));
    const skips = (a.skip_dates || []).length ? el("div", { class: "alarm-skips" }, "skipping: ", a.skip_dates.map((d) =>
      el("span", { class: "alarm-chip", text: d + " ✕", title: "Stop skipping this date", onclick: () => guarded(async () => {
        await api("POST", "unskip", { id: a.id, date: d }); await refresh(true); }) }))) : null;
    const warns = (a.warnings || []).map((w) => el("div", { class: "alarm-warn", text: "⚠ " + w }));
    const buttons = el("div", { class: "alarm-buttons" },
      el("button", { text: "Test", onclick: () => guarded(async () => {
        const payload = S.botFilter ? { id: a.id, robot: S.botFilter } : { id: a.id };
        const res = await api("POST", "test", payload);
        note("Test ring started on " + ((res.robots || []).map(robotShortName).join(", ") || "target") + "."); }) }),
      el("button", { text: "Edit", onclick: () => { S.editing = JSON.parse(JSON.stringify(a)); render(); $("alarmEditor").scrollIntoView(); } }),
      el("button", { text: "Clone", onclick: () => {
        const c = JSON.parse(JSON.stringify(a)); c.id = ""; c.name = (a.name + " (copy)").slice(0, 64);
        S.editing = c; render(); $("alarmEditor").scrollIntoView(); } }),
      el("button", { text: "Skip next", onclick: () => guarded(async () => { const r = await api("POST", "skip_next", { id: a.id }); note("Skipping " + r.skipped + "."); await refresh(true); }) }),
      el("button", { class: "alarm-danger", text: "Delete", onclick: () => {
        if (!confirm("Delete the alarm “" + a.name + "”?")) return;
        guarded(async () => { await api("POST", "delete", { id: a.id }); await refresh(true); }); } }));
    return el("div", { class: "alarm-card" + (a.enabled ? "" : " alarm-off") }, head, rules, meta, skips, warns, buttons);
  }

  function renderEvents() {
    const evs = ((S.state && S.state.events) || []).slice().reverse().slice(0, 15);
    $("alarmEvents").replaceChildren(...evs.map((e) => el("div", { class: "alarm-event" + (e.kind === "error" ? " alarm-bad" : "") },
      el("span", { class: "desc", text: new Date(e.at).toLocaleString([], { month: "short", day: "numeric", hour: "numeric", minute: "2-digit", second: "2-digit" }) }),
      " ", el("b", { text: e.kind }), " ", e.detail || e.alarm || "", e.robot ? " [" + robotShortName(e.robot) + "]" : "")));
    if (!evs.length) $("alarmEvents").replaceChildren(el("span", { class: "desc", text: "Nothing has rung yet." }));
  }

  // ---------- tones ----------
  function playTone(id) {
    if (S.audio) { S.audio.pause(); S.audio = null; }
    S.audio = new Audio("/api/alarms/tone_preview?id=" + encodeURIComponent(id));
    S.audio.play().catch((e) => note("Could not play the preview: " + e.message, true));
  }

  function renderTones() {
    $("alarmTones").replaceChildren(...S.tones.map((t) => el("div", { class: "alarm-tone" },
      el("span", { text: t.name }), el("span", { class: "desc", text: " " + t.seconds.toFixed(1) + "s" + (t.describe ? " · " + t.describe : "") }),
      t.id !== "none" && el("button", { text: "▶ Play", onclick: () => playTone(t.id) }),
      !t.builtin && el("button", { class: "alarm-danger", text: "Delete", onclick: () => guarded(async () => {
        await api("POST", "tone_delete", { id: t.id }); await refresh(true); note("Tone removed."); }) }))));
  }

  async function uploadTone() {
    const file = $("alarmToneFile").files[0];
    const name = $("alarmToneName").value.trim();
    if (!file || !name) { note("Pick a WAV file and give the tone a name.", true); return; }
    const form = new FormData();
    form.append("name", name);
    form.append("file", file);
    await api("POST", "tone_upload", form);
    $("alarmToneFile").value = "";
    $("alarmToneName").value = "";
    await refresh(true);
    note("Tone added.");
  }

  // ---------- editor ----------
  function blankAlarm(initialRobot) {
    return {
      id: "", name: "", enabled: true, robots: initialRobot ? [initialRobot] : [], robot_volumes: {}, timezone: "",
      tone: "classic", message: "Wake up. It is {time}.", volume: 80,
      rules: [{ days: WEEKDAYS.slice(), time: "07:00" }],
      ring: { repeat_sec: 30, max_sec: 300, escalate: false },
      snooze: { minutes: 9, max: 3, disabled: false },
      override_quiet: false, independent_dismiss: false, skip_dates: []
    };
  }

  function toneSelect(value, allowInherit, onchange) {
    const sel = el("select", { onchange: (ev) => onchange(ev.target.value) });
    if (allowInherit) sel.append(el("option", { value: "", text: "(alarm's tone)" }));
    S.tones.forEach((t) => sel.append(el("option", { value: t.id, text: t.name })));
    sel.value = value || "";
    return sel;
  }

  function numberInput(value, min, max, onchange, width) {
    const i = el("input", { type: "number", min, max, style: "width:" + (width || 5) + "em" });
    i.value = value;
    i.addEventListener("change", () => onchange(parseInt(i.value, 10) || 0));
    return i;
  }

  function textInput(value, onchange, size, placeholder) {
    const i = el("input", { type: "text", size: size || 30, placeholder: placeholder || "" });
    i.value = value || "";
    i.addEventListener("input", () => onchange(i.value));
    return i;
  }

  function ruleRobotsRow(r, robots) {
    if (!robots.length) return null;
    const custom = !!(r.robots && r.robots.length);
    const chips = robots.map((rb) => {
      const cb = el("input", { type: "checkbox", onchange: (ev) => {
        const set = new Set(r.robots || []); ev.target.checked ? set.add(rb.esn) : set.delete(rb.esn); r.robots = [...set]; renderEditor(); } });
      cb.checked = (r.robots || []).includes(rb.esn);
      return el("label", { class: "alarm-robot" }, cb, " " + (rb.name || rb.esn));
    });
    return el("div", { class: "alarm-sub" },
      el("span", { class: "desc", text: "Rule robots (" + (custom ? "override" : "same as alarm") + "): " }),
      custom && el("button", { type: "button", text: "Reset to alarm", onclick: () => { r.robots = []; renderEditor(); } }),
      chips);
  }

  function ruleEditor(a, idx) {
    const r = a.rules[idx];
    const robots = (S.state && S.state.robots) || [];
    const oneOff = !!r.date;
    const modeSel = el("select", { onchange: (ev) => {
      if (ev.target.value === "date") { r.days = []; r.date = r.date || new Date().toISOString().slice(0, 10); } else { r.date = ""; r.days = r.days && r.days.length ? r.days : WEEKDAYS.slice(); }
      renderEditor(); } }, el("option", { value: "weekly", text: "Repeats weekly" }), el("option", { value: "date", text: "One-off on a date" }));
    modeSel.value = oneOff ? "date" : "weekly";
    const dayRow = el("div", { class: "alarm-days" }, oneOff
      ? (() => { const d = el("input", { type: "date", value: r.date }); const take = (ev) => { if (ev.target.value) r.date = ev.target.value; };
        d.addEventListener("input", take); d.addEventListener("change", take); return d; })()
      : DAYS.map(([k, label]) => el("button", { type: "button", class: "alarm-chip" + ((r.days || []).includes(k) ? " alarm-chip-on" : ""), "aria-pressed": String((r.days || []).includes(k)), text: label, onclick: () => {
        const set = new Set(r.days || []); set.has(k) ? set.delete(k) : set.add(k); r.days = DAYS.map((d) => d[0]).filter((d) => set.has(d)); renderEditor(); } })));
    const presets = oneOff ? null : el("span", { class: "alarm-presets" },
      el("button", { type: "button", text: "Weekdays", onclick: () => { r.days = WEEKDAYS.slice(); renderEditor(); } }),
      el("button", { type: "button", text: "Weekend", onclick: () => { r.days = WEEKEND.slice(); renderEditor(); } }),
      el("button", { type: "button", text: "Every day", onclick: () => { r.days = DAYS.map((d) => d[0]); renderEditor(); } }));
    const timeIn = el("input", { type: "time", value: r.time });
    const takeTime = (ev) => { if (ev.target.value) r.time = ev.target.value; };
    timeIn.addEventListener("input", takeTime);
    timeIn.addEventListener("change", takeTime);
    return el("div", { class: "alarm-rule" },
      el("div", {}, el("b", { text: "Rule " + (idx + 1) + " " }), modeSel, " ", timeIn, " ", presets,
        a.rules.length > 1 && el("button", { type: "button", class: "alarm-danger", text: "Remove rule", onclick: () => { a.rules.splice(idx, 1); renderEditor(); } })),
      dayRow,
      el("div", { class: "alarm-sub" },
        el("label", {}, "Label ", textInput(r.label, (v) => { r.label = v; }, 14, "optional")),
        el("label", {}, " Tone ", toneSelect(r.tone, true, (v) => { r.tone = v; })),
        el("label", {}, " Volume ", numberInput(r.volume || 0, 0, 100, (v) => { r.volume = v; }), el("span", { class: "desc", text: " 0 = alarm's" }))),
      el("div", { class: "alarm-sub" }, el("label", {}, "Message ", textInput(r.message, (v) => { r.message = v; }, 44, "blank = the alarm's message"))),
      ruleRobotsRow(r, robots));
  }

  function renderEditor() {
    const a = S.editing;
    a.robot_volumes = a.robot_volumes || {};
    const robots = ((S.state && S.state.robots) || []);
    const allMode = !a.robots || !a.robots.length;
    const robotBoxes = robots.map((rb) => {
      const cb = el("input", { type: "checkbox", onchange: (ev) => {
        const set = new Set(a.robots); ev.target.checked ? set.add(rb.esn) : set.delete(rb.esn); a.robots = [...set]; renderEditor(); } });
      cb.checked = a.robots.includes(rb.esn);
      return el("label", { class: "alarm-robot" }, cb, " " + (rb.name ? rb.name + " " : "") + rb.esn + (rb.quiet ? " (quiet)" : "") + (rb.cryo ? " (cryo)" : "") + (rb.paused ? " (paused)" : "") + (rb.enrolled ? "" : " (not enrolled)"));
    });
    const volTargets = allMode ? robots : robots.filter((rb) => a.robots.includes(rb.esn));
    const volRow = volTargets.length > 1 || (a.robots.length === 1 && Object.keys(a.robot_volumes).length > 0)
      ? el("div", { class: "alarm-sub" },
        el("b", { text: "Per-robot volume " }),
        el("span", { class: "desc", text: "(0 = default " + a.volume + "):" }),
        el("div", { class: "alarm-vol-grid" }, volTargets.map((rb) =>
          el("label", {}, (rb.name || rb.esn) + " ", numberInput(a.robot_volumes[rb.esn] || 0, 0, 100, (v) => {
            if (v > 0) a.robot_volumes[rb.esn] = v; else delete a.robot_volumes[rb.esn]; }, 4)))))
      : null;
    const multiTarget = allMode || a.robots.length > 1;
    const box = el("div", { class: "alarm-editor" },
      el("h3", { text: a.id ? "Edit alarm" : "New alarm" }),
      el("div", { class: "alarm-sub" }, el("label", {}, "Name ", textInput(a.name, (v) => { a.name = v; }, 28, "e.g. Work mornings")),
        el("label", {}, " ", (() => { const c = el("input", { type: "checkbox", onchange: (ev) => { a.enabled = ev.target.checked; } }); c.checked = a.enabled; return c; })(), " Enabled")),
      el("div", { class: "alarm-sub" },
        el("b", { text: "Robots: " }),
        robots.length ? el("button", { type: "button", class: allMode ? "alarm-chip-on" : "", text: "All robots", onclick: () => { a.robots = []; renderEditor(); } }) : null,
        robotBoxes.length ? robotBoxes : el("span", { class: "desc", text: "none enrolled" }),
        el("span", { class: "desc", text: robots.length ? " (tick none = every robot)" : "" })),
      multiTarget && el("div", { class: "alarm-sub" },
        el("label", {}, (() => { const c = el("input", { type: "checkbox", onchange: (ev) => { a.independent_dismiss = ev.target.checked; } }); c.checked = !!a.independent_dismiss; return c; })(),
          " Independent dismiss/snooze per robot (unchecked = saying stop on one robot stops all)")),
      S.state?.quiet_available && el("div", { class: "alarm-sub" },
        el("label", {}, (() => { const c = el("input", { type: "checkbox", onchange: (ev) => { a.override_quiet = ev.target.checked; } }); c.checked = !!a.override_quiet; return c; })(),
          " Temporarily lift Quiet mode while ringing")),
      el("h3", { text: "Schedule" }),
      el("div", {}, a.rules.map((_, i) => ruleEditor(a, i))),
      el("div", {}, el("button", { type: "button", text: "+ Add a rule", onclick: () => {
        a.rules.push({ days: WEEKEND.slice(), time: "09:00" }); renderEditor(); } })),
      el("h3", { text: "Sound" }),
      el("div", { class: "alarm-sub" }, el("label", {}, "Tone ", toneSelect(a.tone, false, (v) => { a.tone = v; })),
        el("button", { type: "button", text: "▶ Preview", onclick: () => playTone(a.tone) }),
        el("label", {}, " Default volume ", numberInput(a.volume, 1, 100, (v) => { a.volume = v; }))),
      volRow,
      el("div", { class: "alarm-sub" }, el("label", {}, "Message ", textInput(a.message, (v) => { a.message = v; }, 50)),
        el("div", { class: "desc", text: "Spoken after the tone. Tags: {time} {name} {day} {date} {snoozes} {robot}. Spoken at each robot's own volume." })),
      el("h3", { text: "Ringing and snooze" }),
      el("div", { class: "alarm-sub" },
        el("label", {}, "Repeat every ", numberInput(a.ring.repeat_sec, 10, 600, (v) => { a.ring.repeat_sec = v; }), " s"),
        el("label", {}, " give up after ", numberInput(a.ring.max_sec, 30, 1800, (v) => { a.ring.max_sec = v; }), " s"),
        el("label", {}, " ", (() => { const c = el("input", { type: "checkbox", onchange: (ev) => { a.ring.escalate = ev.target.checked; } }); c.checked = a.ring.escalate; return c; })(), " Get louder each time")),
      el("div", { class: "alarm-sub" },
        el("label", {}, "Snooze ", numberInput(a.snooze.minutes, 1, 60, (v) => { a.snooze.minutes = v; }), " min"),
        el("label", {}, " up to ", numberInput(a.snooze.max, 1, 10, (v) => { a.snooze.max = v; }), " times"),
        el("label", {}, " ", (() => { const c = el("input", { type: "checkbox", onchange: (ev) => { a.snooze.disabled = ev.target.checked; } }); c.checked = a.snooze.disabled; return c; })(), " No snooze")),
      el("div", { class: "alarm-sub" },
        el("label", {}, "Time zone ", textInput(a.timezone, (v) => { a.timezone = v; }, 20, "Pod default"))),
      el("div", { class: "alarm-buttons" },
        el("button", { type: "button", text: "Save alarm", onclick: () => guarded(saveEditing) }),
        el("button", { type: "button", text: "Test ring", onclick: () => guarded(async () => {
          const payload = { alarm: cleanForSend(a), rule: 0 };
          if (S.botFilter) payload.robot = S.botFilter;
          const res = await api("POST", "test", payload);
          note("Test ring started on " + ((res.robots || []).map(robotShortName).join(", ") || "target") + "."); }) }),
        el("button", { type: "button", text: "Cancel", onclick: () => { S.editing = null; render(); } })));
    $("alarmEditor").replaceChildren(box);
  }

  function cleanForSend(a) {
    const copy = JSON.parse(JSON.stringify(a));
    for (const k of ["next_fire", "next_fire_local", "next_rule", "warnings"]) delete copy[k];
    if (copy.robot_volumes) {
      const cleaned = {};
      for (const [k, v] of Object.entries(copy.robot_volumes)) if (v > 0) cleaned[k] = v;
      if (Object.keys(cleaned).length) copy.robot_volumes = cleaned; else delete copy.robot_volumes;
    }
    if (!copy.independent_dismiss) delete copy.independent_dismiss;
    copy.rules = copy.rules.map((r) => {
      const o = { time: r.time };
      if (r.date) o.date = r.date; else o.days = r.days;
      if (r.robots && r.robots.length) o.robots = r.robots;
      for (const k of ["label", "tone", "message"]) if (r[k]) o[k] = r[k];
      if (r.volume) o.volume = r.volume;
      return o;
    });
    if (!copy.id) delete copy.id;
    return copy;
  }

  async function saveEditing() {
    await api("POST", "save", cleanForSend(S.editing));
    S.editing = null;
    await refresh(true);
    note("Alarm saved.");
  }

  // ---------- wiring ----------
  const enabledURL = "/api/alarms/enabled";
  fetch(enabledURL).then((resp) => {
    if (resp.ok || resp.status === 401) $("alarmNav").hidden = false;
  }).catch(() => {});

  pageEnter.alarms = () => guarded(async () => {
    let response = await fetch(enabledURL);
    if (response.status === 401 && await signIn()) response = await fetch(enabledURL);
    if (response.status === 404) {
      $("alarmTz").textContent = "Enable alarms by setting WIREPOD_ALARMS=1 for Wire-Pod.";
      return;
    }
    if (!response.ok) throw new Error("Couldn't open alarms.");
    await refresh(true);
    if (!$("p-alarms").classList.contains("on")) return;
    $("alarmControls").hidden = false;
    startPolling();
  });
  pageLeave.alarms = () => { stopPolling(); if (S.audio) S.audio.pause(); };

  $("alarmNewBtn").onclick = () => { S.editing = blankAlarm(S.botFilter); render(); $("alarmEditor").scrollIntoView(); };
  $("alarmUploadBtn").onclick = () => { guarded(uploadTone); };
  $("alarmPauseBtn").onclick = () => {
    guarded(async () => {
      const s = S.state.settings;
      await api("POST", "settings", { timezone: s.timezone, grace_sec: s.grace_sec, paused: !s.paused });
      await refresh(false);
    });
  };
  $("alarmSettingsBtn").onclick = () => {
    guarded(async () => {
      const s = S.state.settings;
      await api("POST", "settings", { timezone: $("alarmSetTz").value.trim(), grace_sec: parseInt($("alarmSetGrace").value, 10) || 600, paused: s.paused });
      await refresh(true);
      note("Settings saved.");
    });
  };
  $("alarmDismissBtn").onclick = () => {
    guarded(async () => { const r = await api("POST", "dismiss", { all: true }); note("Dismissed " + r.dismissed + "."); await refresh(false); });
  };
})();
