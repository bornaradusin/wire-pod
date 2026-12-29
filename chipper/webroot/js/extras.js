// Robot page WallyOS options kept by wire-pod's /api-sdk/robot_extras: "Button & lights" (WallyOS 1.3.4 or later),
// "Sleep & behaviour" (habitat mode, bedtime), scan lines and face overlay on "Screen & eyes", the WallyOS update,
// power and the Test features switch on "Status & updates", the "Test features" tab (style switches), and the Home
// Assistant page.
"use strict";

/* ---------------- Button & lights ---------------- */

const buttonLabels = { listen: "Listen", home_assistant: "Home Assistant action", mute: "Mute", time_weather: "Time & weather" };
const buttonHints = {
  listen: "He listens, like after the wake word.",
  home_assistant: "Runs the Home Assistant script, scene or switch you choose. His back lights blink once.",
  mute: "Turns his microphones off or on.",
  time_weather: "He tells the time, and the weather if it is set up in Voice & AI.",
};
let extras = null; // what wire-pod returned for this robot
let haActions = [];

tabEnter.extras = loadExtras;
tabEnter.behave = loadExtras;
tabEnter.test = () => { loadExtras(); loadTests(); };
tabEnter.region = loadExtras;
tabEnter.look = loadExtras;
const styleHints = {
  viccyware: "The animations and sounds Viccyware added or changed.",
  wallyos: "Wally's own animations, sounds and screen effects.",
};

async function extrasPost(change) {
  const t = await postJSON("/api-sdk/robot_extras", Object.assign({ serial: esn }, change));
  let j;
  try { j = JSON.parse(t); } catch (e) { return t || "no answer"; }
  if (j.error) return j.error;
  extras = j;
  return true;
}

async function loadExtras() {
  const serial = esn;
  setStatus($("packStatus"), "");
  let s, st;
  try {
    [s, st] = await Promise.all([
      getJSON("/api-sdk/robot_extras?serial=" + enc(serial)),
      getJSON("/api-sdk/ha_status").catch(() => ({ actions: [] })),
    ]);
  } catch (e) {
    $("exNote").style.display = "";
    $("exNote").textContent = "Couldn't read these settings from wire-pod.";
    return;
  }
  if (serial !== esn) return;
  extras = s;
  haActions = st.actions || [];
  fillExtras();
}

function fillExtras() {
  const s = extras;
  const hasButton = s.back_button.options.length > 0;
  const hasLights = s.light_pack.options.length > 0;
  $("exNote").style.display = hasButton && hasLights ? "none" : "";
  $("exNote").textContent = "These need WallyOS 1.3.4 or later on " + robotName() + ". He reports what he has a few minutes after he starts.";

  // back button
  const opts = hasButton ? s.back_button.options.map((o) => [o.id, buttonLabels[o.id] || o.id]) : Object.entries(buttonLabels).filter(([k]) => k !== "home_assistant");
  seg($("segButton"), opts, s.back_button.value, async (v) => {
    if (v === "home_assistant" && !s.back_button.action) {
      showActionPicker(true);
      return "choose the action below first";
    }
    const r = await extrasPost({ back_button: v });
    if (r === true) fillButtonHint();
    return r;
  });
  $("segButton").querySelectorAll("button").forEach((b) => (b.disabled = !hasButton));
  showActionPicker(s.home_assistant && (s.back_button.value === "home_assistant" || !!s.back_button.action));
  fillButtonHint();

  // quiet mode, deep sleep, microphone
  const rest = s.rest || {};
  const onOff = (id, key, d, options) => {
    seg($(id), options || [["off", "Off"], ["on", "On"]], d ? d.value : null, (v) => extrasPost({ [key]: v }));
    $(id).querySelectorAll("button").forEach((b) => (b.disabled = !d || !d.available));
  };
  onOff("segQuiet", "quiet", rest.quiet);
  onOff("segDeep", "deep_sleep", rest.deep_sleep, [["off", "Off"], ["sleep", "When he sleeps"], ["on", "Always"]]);
  onOff("segMic", "mic", rest.mic);

  // habitat mode
  const hab = s.habitat || { value: "off", available: false };
  seg($("segHabitat"), [["off", "Off"], ["on", "On"]], hab.value, (v) => extrasPost({ habitat: v }));
  $("segHabitat").querySelectorAll("button").forEach((b) => (b.disabled = !hab.available));

  // light packs
  const box = $("packList");
  box.innerHTML = "";
  const packs = hasLights ? s.light_pack.options : [{ id: "wallyos", name: "WallyOS", credit: "" }];
  packs.forEach((p) => {
    const b = el("button", { type: "button", className: "pack" + (p.id === s.light_pack.value ? " on" : "") }, [el("b", { textContent: p.name }), el("small", { textContent: p.credit })]);
    b.setAttribute("role", "radio");
    b.setAttribute("aria-checked", p.id === s.light_pack.value ? "true" : "false");
    b.disabled = !hasLights;
    b.onclick = async () => {
      if (p.id === "custom") $("customBox").open = true;
      setStatus($("packStatus"), "Saving…");
      const r = await extrasPost({ light_pack: p.id }).catch(() => "couldn't reach wire-pod");
      if (r === true) {
        fillExtras();
        setStatus($("packStatus"), p.name + " is on.", "ok");
      } else {
        setStatus($("packStatus"), "Couldn't save: " + r, "bad");
      }
    };
    box.appendChild(b);
  });
  $("packCredits").textContent = s.light_pack.credits || "";
  $("customBox").style.display = hasLights ? "" : "none";
  fillCustom();
  fillSleepTimes();
  fillStyles();
  fillPowerAndTest();
  fillUpdate();
  fillFace();
}

/* WallyOS update (Status & updates) */
const blockedText = {
  devtools: "He has a developer install (/anki-devtools on the robot), which stops updates.",
  user: "Updates are turned off on him (/data/data/user-do-not-auto-update on the robot).",
  system: "His system doesn't allow updates (/etc/do-not-auto-update on the robot).",
};
let updTimer = null;

function fillUpdate() {
  const u = extras.update || {};
  const line = (u.version ? "WallyOS " + u.version : "He hasn't reported his WallyOS version yet") +
    (u.latest ? ", newest " + u.latest : u.check_error ? "" : ", checking GitHub for the newest…");
  $("updLine").textContent = line + ".";
  let note = "";
  let label = "Update";
  const busy = u.available && (u.state === "checking" || u.state === "downloading" || u.state === "restarting");
  if (!u.available) {
    note = "He updates by himself overnight. The Update button needs WallyOS 1.3.7 or later.";
  } else if (u.state === "restarting") {
    note = "The update is installed. He is restarting on the new version; that takes a few minutes.";
    label = "Restarting…";
  } else if (u.state === "downloading") {
    note = "Downloading and installing the update. He restarts by himself when it's done.";
    label = "Installing " + u.percent + " %";
  } else if (u.state === "checking") {
    note = "Looking for the update…";
    label = "Checking…";
  } else {
    if (u.state === "blocked") note = blockedText[u.detail] || "Something on the robot stops updates (" + u.detail + ").";
    else if (u.state === "error") note = "The update didn't work: " + u.detail + ".";
    else if (u.newer) note = "WallyOS " + u.latest + " is out.";
    else if (u.latest && u.version) note = "He is up to date.";
  }
  if (u.check_error) note += (note ? " " : "") + "Couldn't check GitHub: " + u.check_error + ".";
  $("updNote").textContent = note;
  // one button: greyed out unless a newer WallyOS is out and nothing is going on
  $("updNow").hidden = !u.available;
  $("updNow").textContent = label;
  $("updNow").disabled = busy || !u.newer;
  // while he works on it, follow along (only while this tab is open)
  clearTimeout(updTimer);
  if (busy || (u.available && !u.latest && !u.check_error)) {
    const serial = esn;
    updTimer = setTimeout(async () => {
      if (curTab !== "net" || serial !== esn) return;
      try {
        extras = await getJSON("/api-sdk/robot_extras?serial=" + enc(serial));
        if (serial === esn) fillUpdate();
      } catch (e) { /* tried again when the tab opens */ }
    }, 5000);
  }
}

async function updatePost(action) {
  const t = await postJSON("/api-sdk/wally_update", { serial: esn, action });
  let j;
  try { j = JSON.parse(t); } catch (e) { return t || "no answer"; }
  if (j.error) return j.error;
  extras.update = j;
  return true;
}

/* scan lines and face overlay (Screen & eyes) */
function fillFace() {
  const f = extras.face || { scanlines: "normal", overlay: "none", overlay_opacity: 80, overlays: [] };
  seg($("segScan"), [["off", "Off"], ["faint", "Faint"], ["light", "Light"], ["normal", "Normal"]], f.scanlines, (v) => extrasPost({ scanlines: v }));
  $("segScan").querySelectorAll("button").forEach((b) => (b.disabled = !f.scanlines_available));
  const sel = $("overlaySel");
  sel.innerHTML = "";
  (f.overlays.length ? f.overlays : [{ id: "none", name: "None" }]).forEach((o) =>
    sel.appendChild(el("option", { value: o.id, textContent: o.name + (o.id === "custom" && !f.custom_image ? " (upload it below)" : "") })));
  sel.value = f.overlay;
  sel.disabled = !f.overlay_available;
  $("overlayOp").value = f.overlay_opacity;
  $("overlayOpV").textContent = f.overlay_opacity;
  $("overlayOp").disabled = !f.overlay_available;
  $("overlayOpRow").style.opacity = f.overlay === "none" ? 0.5 : 1;
  $("overlayFile").disabled = !f.overlay_available;
  $("overlayUpload").disabled = !f.overlay_available || !$("overlayFile").files.length;
}

async function saveFace(change, okMsg) {
  const st = statusOf($("overlaySel"));
  setStatus(st, "Saving…");
  const r = await extrasPost(change).catch(() => "couldn't reach wire-pod");
  fillFace();
  setStatus(st, r === true ? okMsg : "Couldn't save: " + r, r === true ? "ok" : "bad");
}

// size of a picture file in the browser (rejects what isn't a picture)
function imageSize(file) {
  return new Promise((resolve, reject) => {
    const url = URL.createObjectURL(file);
    const img = new Image();
    img.onload = () => { URL.revokeObjectURL(url); resolve([img.naturalWidth, img.naturalHeight]); };
    img.onerror = () => { URL.revokeObjectURL(url); reject(new Error("not a picture")); };
    img.src = url;
  });
}

async function uploadOverlay() {
  const st = statusOf($("overlaySel"));
  const file = $("overlayFile").files[0];
  if (!file) return;
  if (!/\.jpe?g$/i.test(file.name) && file.type !== "image/jpeg") return setStatus(st, "The picture must be a JPEG (.jpg).", "bad");
  if (file.size > 256 * 1024) return setStatus(st, "The picture is too big (at most 256 KB).", "bad");
  try {
    const [w, h] = await imageSize(file);
    if (w !== 184 || h !== 96) return setStatus(st, "The picture must be 184 x 96 pixels (it is " + w + " x " + h + ").", "bad");
  } catch (e) {
    return setStatus(st, "That file isn't a picture.", "bad");
  }
  setStatus(st, "Uploading…");
  try {
    const t = await getText("/api-sdk/face_overlay_upload?serial=" + enc(esn), { method: "POST", headers: { "Content-Type": "image/jpeg" }, body: file });
    const j = JSON.parse(t);
    if (j.error) return setStatus(st, "Couldn't upload: " + j.error, "bad");
    extras = j;
    $("overlayFile").value = "";
    fillFace();
    setStatus(statusOf($("overlaySel")), "Uploaded. He shows it within half a minute.", "ok");
  } catch (e) {
    setStatus(st, "Couldn't upload: couldn't reach wire-pod.", "bad");
  }
}

/* bedtime (Sleep & behaviour) */
function fillSleepTimes() {
  const t = extras.sleep_times || { bedtime: "", wakeup: "", available: false };
  if (document.activeElement !== $("bedTime")) $("bedTime").value = t.bedtime || "";
  if (document.activeElement !== $("wakeTime")) $("wakeTime").value = t.wakeup || "";
  ["bedTime", "wakeTime", "sleepSave", "sleepClear"].forEach((id) => ($(id).disabled = !t.available));
  $("sleepSaved").textContent = !t.available ? "" : t.bedtime ? "Saved on " + robotName() + ": bedtime " + t.bedtime + ", up at " + t.wakeup + "." : "No bedtime set: he sleeps when he likes.";
}

async function saveSleepTimes(bedtime, wakeup) {
  const st = statusOf($("sleepSave"));
  if ((bedtime === "") !== (wakeup === "")) return setStatus(st, "Set both times.", "bad");
  setStatus(st, "Saving…");
  const r = await extrasPost({ sleep_times: { bedtime, wakeup } }).catch(() => "couldn't reach wire-pod");
  if (r === true) {
    fillExtras();
    setStatus(statusOf($("sleepSave")), "Saved.", "ok");
  } else {
    setStatus(st, "Couldn't save: " + r, "bad");
  }
}

/* style switches (Test features) */
function fillStyles() {
  const s = extras.styles || { value: [], options: [], available: false };
  const box = $("styleList");
  box.innerHTML = "";
  const groups = s.options.length ? s.options : [{ id: "viccyware", name: "Viccyware" }, { id: "wallyos", name: "WallyOS" }];
  const on = new Set(s.value && s.value.length ? s.value : groups.map((g) => g.id));
  groups.forEach((g) => {
    const cb = el("input", { type: "checkbox", checked: on.has(g.id), disabled: !s.available });
    cb.dataset.style = g.id;
    cb.onchange = saveStyles;
    box.appendChild(el("label", { className: "check" }, [cb, el("span", {}, [el("b", { textContent: g.name }), el("br"), el("small", { className: "hint", textContent: styleHints[g.id] || "" })])]));
  });
}

async function saveStyles() {
  const st = statusOf($("styleList"));
  const boxes = [...$("styleList").querySelectorAll("input[type=checkbox]")];
  const on = boxes.filter((b) => b.checked).map((b) => b.dataset.style);
  setStatus(st, "Saving…");
  const r = await extrasPost({ styles: on }).catch(() => "couldn't reach wire-pod");
  if (r === true) {
    fillStyles();
    setStatus(st, on.length === boxes.length ? "Saved: all styles on." : "Saved.", "ok");
  } else {
    fillStyles();
    setStatus(st, "Couldn't save: " + r, "bad");
  }
}

/* test features for every robot on this wire-pod */
let tests = null;
async function loadTests() {
  try {
    tests = await getJSON("/api/get_test_features");
  } catch (e) {
    return;
  }
  const t = tests, sw = (id, on, change) => seg($(id), [["off", "Off"], ["on", "On"]], on ? "on" : "off", (v) => saveTests(change(v === "on")));
  sw("segFollow", t.follow_up, (on) => ({ follow_up: on }));
  sw("segMotion", t.motion, (on) => ({ motion: on }));
  sw("segTasks", t.tasks.enable, (on) => ({ tasks: Object.assign(tasksForm(), { enable: on }) }));
  sw("segGuess", t.guesser.enable, (on) => ({ guesser: Object.assign(guessForm(), { enable: on }) }));
  $("tkUrl").value = t.tasks.url; $("tkKey").value = t.tasks.token; $("tkList").value = (t.tasks.targets || {})[esn] || ""; $("tkRem").checked = t.tasks.reminders;
  $("gsUrl").value = t.guesser.url; $("gsConf").value = String(t.guesser.min_confidence || 0.7);
}
const guessForm = () => ({ enable: tests.guesser.enable, url: $("gsUrl").value.trim(), min_confidence: parseFloat($("gsConf").value) || 0 });
function tasksForm() {
  const targets = Object.assign({}, tests.tasks.targets);
  const list = $("tkList").value.trim();
  if (list) targets[esn] = list;
  else delete targets[esn];
  return { enable: tests.tasks.enable, url: $("tkUrl").value.trim(), token: $("tkKey").value.trim(), targets, reminders: $("tkRem").checked };
}
async function saveTests(change) {
  const t = await postJSON("/api/set_test_features", change);
  if (!/success/.test(t)) return t;
  Object.assign(tests, change);
  return true;
}
async function saveTestCard(id, change) {
  const st = statusOf($(id));
  setStatus(st, "Saving…");
  const r = await saveTests(change).catch(() => "couldn't reach wire-pod");
  setStatus(st, r === true ? "Saved." : "Couldn't save: " + r, r === true ? "ok" : "bad");
}

/* power and the Test features switch (Status & updates) */
function fillPowerAndTest() {
  const p = extras.power || { available: false };
  $("restartBot").disabled = !p.available;
  $("powerOffBot").disabled = !p.available;
  seg($("segTest"), [["off", "Hidden"], ["on", "Shown"]], extras.test_features ? "on" : "off", async (v) => {
    const r = await extrasPost({ test_features: v === "on" });
    if (r === true) $("testTab").hidden = !extras.test_features;
    return r;
  });
  $("testTab").hidden = !extras.test_features;
}

async function powerAction(intent, question, okLabel, done) {
  const st = statusOf($("powerOffBot"));
  if (!(await confirmDialog(question, okLabel))) return;
  setStatus(st, "Sending…");
  try {
    const t = await sdkPost("cloud_intent", "intent=" + enc(intent));
    setStatus(st, okText(t) ? done : "Couldn't send: " + t, okText(t) ? "ok" : "bad");
  } catch (e) {
    setStatus(st, "Couldn't reach wire-pod.", "bad");
  }
}

function fillButtonHint() {
  const s = extras;
  let h = buttonHints[s.back_button.value] || "";
  if (s.back_button.value === "home_assistant") {
    h = s.back_button.action ? "Runs " + (s.back_button.action_name || s.back_button.action) + "." : "Choose an action below.";
    if (!s.home_assistant) h += " Home Assistant isn't connected right now.";
  } else if (!s.home_assistant) {
    h += " The Home Assistant option appears when Home Assistant is connected (Home Assistant page).";
  }
  $("buttonHint").textContent = h;
}

function showActionPicker(show) {
  $("haActionRow").style.display = show ? "" : "none";
  if (!show) return;
  const sel = $("haAction");
  sel.innerHTML = "";
  sel.appendChild(el("option", { value: "", textContent: haActions.length ? "Choose…" : "Home Assistant hasn't sent any scripts, scenes or switches" }));
  const groups = { script: "Scripts", scene: "Scenes", switch: "Switches" };
  Object.entries(groups).forEach(([d, label]) => {
    const list = haActions.filter((a) => a.entity_id.startsWith(d + "."));
    if (!list.length) return;
    const g = el("optgroup", { label });
    list.forEach((a) => g.appendChild(el("option", { value: a.entity_id, textContent: a.name })));
    sel.appendChild(g);
  });
  const cur = extras.back_button.action;
  if (cur && ![...sel.options].some((o) => o.value === cur)) sel.appendChild(el("option", { value: cur, textContent: cur + " (not in Home Assistant now)" }));
  sel.value = cur || "";
}

/* custom lights */
function patternSelect(cur) {
  const sel = el("select", { className: "field" });
  sel.setAttribute("aria-label", "Pattern");
  sel.appendChild(el("option", { value: "", textContent: "WallyOS (not changed)" }));
  const byCredit = {};
  extras.patterns.forEach((p) => (byCredit[p.credit] = byCredit[p.credit] || []).push(p));
  Object.entries(byCredit).forEach(([credit, list]) => {
    const g = el("optgroup", { label: credit });
    list.forEach((p) => g.appendChild(el("option", { value: p.id, textContent: p.name + (p.swap ? " ⇄" : "") })));
    sel.appendChild(g);
  });
  sel.value = cur || "";
  return sel;
}

function fillCustom() {
  const box = $("customList");
  box.innerHTML = "";
  const swap = new Set(extras.patterns.filter((p) => p.swap).map((p) => p.id));
  extras.states.forEach((st) => {
    const c = (extras.light_custom || {})[st.id] || {};
    const col = el("input", { type: "color", value: "#" + (c.color || "F2B33D").toLowerCase() });
    col.setAttribute("aria-label", st.name + " colour");
    const col2 = el("input", { type: "color", value: "#" + (c.color2 || "FFFFFF").toLowerCase() });
    col2.setAttribute("aria-label", st.name + " second colour");
    col2.title = "Second colour (⇄ patterns) or the colour of the dim half";
    const pat = patternSelect(c.pattern);
    const row = el("div", { className: "lightrow" }, [el("span", { textContent: st.name }), col, pat, col2]);
    row.dataset.state = st.id;
    row.dataset.color2 = c.color2 ? "1" : "";
    const sync = () => {
      col.disabled = !pat.value;
      col2.disabled = !pat.value;
      col2.style.visibility = pat.value && (swap.has(pat.value) || row.dataset.color2) ? "visible" : "hidden";
    };
    col2.oninput = () => (row.dataset.color2 = "1");
    pat.onchange = () => { if (swap.has(pat.value)) row.dataset.color2 = "1"; sync(); };
    sync();
    box.appendChild(row);
  });
}

async function saveCustom() {
  const custom = {};
  $("customList").querySelectorAll(".lightrow").forEach((row) => {
    const [col, pat, col2] = [row.querySelector("input"), row.querySelector("select"), row.querySelectorAll("input")[1]];
    if (!pat.value) return;
    const c = { color: col.value.slice(1).toUpperCase(), pattern: pat.value };
    if (row.dataset.color2) c.color2 = col2.value.slice(1).toUpperCase();
    custom[row.dataset.state] = c;
  });
  const st = $("customStatus");
  if (!Object.keys(custom).length) return setStatus(st, "Pick a pattern for at least one state.", "bad");
  setStatus(st, "Saving…");
  const r = await extrasPost({ light_custom: custom, light_pack: "custom" }).catch(() => "couldn't reach wire-pod");
  if (r === true) {
    fillExtras();
    $("customBox").open = true;
    setStatus($("customStatus"), "Saved. Custom is on.", "ok");
  } else {
    setStatus(st, "Couldn't save: " + r, "bad");
  }
}

function initExtras() {
  $("tkSave").onclick = () => saveTestCard("tkSave", { tasks: tasksForm() });
  $("gsSave").onclick = () => saveTestCard("gsSave", { guesser: guessForm() });
  $("haActionSave").onclick = async () => {
    const st = statusOf($("haAction"));
    const v = $("haAction").value;
    if (!v) return setStatus(st, "Choose an action first.", "bad");
    setStatus(st, "Saving…");
    let r = await extrasPost({ back_button_action: v }).catch(() => "couldn't reach wire-pod");
    if (r === true && extras.back_button.value !== "home_assistant") r = await extrasPost({ back_button: "home_assistant" }).catch(() => "couldn't reach wire-pod");
    if (r === true) {
      fillExtras();
      setStatus(statusOf($("haAction")), "Saved.", "ok");
    } else {
      setStatus(st, "Couldn't save: " + r, "bad");
    }
  };
  $("customSave").onclick = saveCustom;
  $("sleepSave").onclick = () => saveSleepTimes($("bedTime").value, $("wakeTime").value);
  $("sleepClear").onclick = async () => {
    if (!(await confirmDialog("Remove the bedtime? He will sleep when he likes again.", "Remove"))) return;
    saveSleepTimes("", "");
  };
  $("updNow").onclick = async () => {
    const u = extras.update || {};
    const st = statusOf($("updNow"));
    if (!(await confirmDialog("Update " + robotName() + " to WallyOS " + u.latest + " now? He downloads and installs it, then restarts by himself on the new version.", "Update"))) return;
    setStatus(st, "Sending…");
    const r = await updatePost("update").catch(() => "couldn't reach wire-pod");
    fillUpdate();
    setStatus(st, r === true ? "Started. He restarts by himself when it's installed." : "Couldn't start: " + r, r === true ? "ok" : "bad");
  };
  $("updCheck").onclick = async () => {
    const st = statusOf($("updCheck"));
    setStatus(st, "Checking GitHub…");
    const r = await updatePost("check").catch(() => "couldn't reach wire-pod");
    fillUpdate();
    setStatus(st, r === true ? "" : "Couldn't check: " + r, r === true ? "" : "bad");
  };
  $("overlaySel").onchange = () => {
    const v = $("overlaySel").value;
    if (v === "custom" && !(extras.face || {}).custom_image) {
      fillFace();
      return setStatus(statusOf($("overlaySel")), "Choose your picture below and press Upload.", "bad");
    }
    saveFace({ face_overlay: v }, "Saved.");
  };
  $("overlayOp").oninput = () => ($("overlayOpV").textContent = $("overlayOp").value);
  $("overlayOp").onchange = () => saveFace({ face_overlay_opacity: parseInt($("overlayOp").value, 10) }, "Saved.");
  $("overlayFile").onchange = () => ($("overlayUpload").disabled = !$("overlayFile").files.length || !(extras && extras.face && extras.face.overlay_available));
  $("overlayUpload").onclick = uploadOverlay;
  $("powerOffBot").onclick = () => powerAction("intent_wally_power_off", "Power off " + robotName() + "? To turn him on again, press his back button.", "Power off", "Powering off.");
  $("restartBot").onclick = () => powerAction("intent_wally_restart", "Restart " + robotName() + "?", "Restart", "Restarting.");
  $("customReset").onclick = async () => {
    if (!(await confirmDialog("Clear the custom colours and patterns?", "Clear"))) return;
    setStatus($("customStatus"), "Saving…");
    const r = await extrasPost({ light_custom_reset: true }).catch(() => "couldn't reach wire-pod");
    if (r === true) {
      fillExtras();
      $("customBox").open = true;
      setStatus($("customStatus"), "Cleared.", "ok");
    } else {
      setStatus($("customStatus"), "Couldn't clear: " + r, "bad");
    }
  };
}

/* ---------------- Home Assistant page ---------------- */

let haTimer = null;
pageEnter.ha = () => {
  loadHA();
  clearInterval(haTimer);
  haTimer = setInterval(loadHAConn, 10000);
};
pageLeave.ha = () => {
  clearInterval(haTimer);
  $("keyShow").style.display = "none";
  $("keyValue").value = "";
};

async function authPost(action, body) {
  const r = await fetch("/api-auth/" + action, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body || {}) });
  const j = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(j.error || "HTTP " + r.status);
  return j;
}

async function loadHAConn() {
  try {
    const st = await getJSON("/api-sdk/ha_status");
    const pill = $("haConn");
    pill.textContent = st.connected ? "Connected" : st.recent ? "Connected recently" : "Not connected";
    pill.className = "pill " + (st.connected ? "ok" : st.recent ? "" : "bad");
    $("haConnLine").textContent = st.connected || st.recent ? "Home Assistant offers " + st.actions.length + " scripts, scenes and switches for the back button." : "";
  } catch (e) {
    $("haConn").textContent = "Unknown";
  }
}

async function loadHA() {
  loadHAConn();
  let a;
  try {
    a = await getJSON("/api-auth/status");
  } catch (e) {
    $("keyLine").textContent = "Couldn't reach wire-pod.";
    return;
  }
  $("keyLine").textContent = a.key_set
    ? "Home Assistant connects with this key (ends in " + a.key_hint + ", made " + new Date(a.created).toLocaleDateString() + "). It's only for Home Assistant."
    : "Only for Home Assistant. Make a key, then enter it there.";
  $("keyNew").textContent = a.key_set ? "Replace key" : "Make a key";
  $("keyNew").className = a.key_set ? "btn" : "btn primary";
  keyLocksPage = a.lock_all && !a.pass_set;
  $("keyRemove").style.display = a.key_set ? "" : "none";
}

// a lock from before the page password: the Home Assistant key also opens the page
let keyLocksPage = false;

function initHAPage() {
  $("keyNew").onclick = async () => {
    const st = $("keyStatus");
    const had = $("keyRemove").style.display !== "none";
    if (had && !(await confirmDialog("Replace the key? Home Assistant disconnects until you enter the new key there.", "Replace key"))) return;
    setStatus(st, "Making a key…");
    try {
      const j = await authPost("new_key");
      $("keyValue").value = j.key;
      $("keyShow").style.display = "";
      $("keyValue").select();
      setStatus(st, "");
      loadHA();
    } catch (e) {
      setStatus(st, "Couldn't make a key: " + e.message, "bad");
    }
  };
  $("keyCopy").onclick = async () => {
    const ok = await copyText($("keyValue").value);
    $("keyCopy").textContent = ok ? "Copied" : "Couldn't copy";
    setTimeout(() => ($("keyCopy").textContent = "Copy"), 1500);
  };
  $("keyRemove").onclick = async () => {
    if (!(await confirmDialog("Delete the key? Home Assistant disconnects and can't control your robots until you make a new one." + (keyLocksPage ? " This key also locks this page, so the lock turns off." : ""), "Delete key"))) return;
    try {
      await authPost("remove_key");
      $("keyShow").style.display = "none";
      setStatus($("keyStatus"), "The key is deleted.", "ok");
      loadHA();
    } catch (e) {
      setStatus($("keyStatus"), "Couldn't delete it: " + e.message, "bad");
    }
  };
}

/* page password (Settings) */
function showPwForm(on) {
  $("pwForm").style.display = on ? "" : "none";
  $("pwButtons").style.display = on ? "none" : "";
  $("pwNew").value = $("pwAgain").value = "";
  $("pwShow").checked = false;
  $("pwNew").type = $("pwAgain").type = "password";
  if (on) $("pwNew").focus();
}

async function loadPagePassword() {
  let a;
  try {
    a = await getJSON("/api-auth/status");
  } catch (e) {
    $("pwLine").textContent = "Couldn't reach wire-pod.";
    return;
  }
  const pill = $("pwPill");
  pill.style.display = "";
  pill.textContent = a.lock_all ? "On" : "Off";
  pill.className = "pill " + (a.lock_all ? "ok" : "");
  $("pwLine").textContent = !a.lock_all
    ? "Anyone on your network can open this page and control your robots. Set a password to ask for it first. Your robots and Home Assistant keep working."
    : a.pass_set
      ? "This page and the robot controls ask for your password. Your robots and Home Assistant keep working."
      : "This page is locked with the Home Assistant key. Set a password of your own to use instead.";
  $("pwSet").textContent = a.pass_set ? "Change password" : "Set a password";
  $("pwOff").style.display = a.lock_all ? "" : "none";
  showPwForm(false);
}

function initPagePassword() {
  const st = $("pwStatus");
  $("pwSet").onclick = () => { setStatus(st, ""); showPwForm(true); };
  $("pwCancel").onclick = () => { setStatus(st, ""); showPwForm(false); };
  $("pwShow").onchange = () => ($("pwNew").type = $("pwAgain").type = $("pwShow").checked ? "text" : "password");
  $("pwForm").onsubmit = async (e) => {
    e.preventDefault();
    const pw = $("pwNew").value;
    if ([...pw].length < 6) return setStatus(st, "Use at least 6 characters.", "bad");
    if (pw !== $("pwAgain").value) return setStatus(st, "The two passwords are different.", "bad");
    setStatus(st, "");
    if (!(await confirmDialog("Lock this page with this password? Write it down first: wire-pod can't show it again. If you forget it, you can only turn the lock off on the device wire-pod runs on.", "Lock the page"))) return;
    try {
      await authPost("set_password", { password: pw });
      await loadPagePassword();
      setStatus(st, "Saved. This browser stays signed in, other browsers ask for the password.", "ok");
    } catch (err) {
      setStatus(st, "Couldn't save it: " + err.message, "bad");
    }
  };
  $("pwOff").onclick = async () => {
    if (!(await confirmDialog("Turn the password off? Anyone on your network can open this page and control your robots again.", "Turn off"))) return;
    try {
      await authPost("unlock");
      await loadPagePassword();
      setStatus(st, "The password is off.", "ok");
    } catch (err) {
      setStatus(st, "Couldn't turn it off: " + err.message, "bad");
    }
  };
}

initPagePassword();
initExtras();
initHAPage();
