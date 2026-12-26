// Robot page WallyOS options kept by wire-pod's /api-sdk/robot_extras: "Button & lights" (WallyOS 1.3.4 or later),
// "Sleep & behaviour" (habitat mode, bedtime), scan lines and face overlay on "Screen & eyes", the WallyOS update,
// power and the Test features switch on "Robot & network", the "Test features" tab (style switches), and the Home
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
tabEnter.test = loadExtras;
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

/* WallyOS update (Robot & network) */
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
  let showUpdate = false;
  let showRestart = false;
  const busy = u.available && (u.state === "checking" || u.state === "downloading");
  if (!u.available) {
    note = "He updates by himself overnight. Update now needs WallyOS 1.3.7 or later.";
  } else if (u.state === "ready") {
    note = "The update is installed. Restart him to finish.";
    showRestart = true;
  } else if (u.state === "downloading") {
    note = "Downloading and installing the update: " + u.percent + " %. He keeps going as usual meanwhile.";
  } else if (u.state === "checking") {
    note = "Looking for the update…";
  } else {
    if (u.state === "blocked") note = blockedText[u.detail] || "Something on the robot stops updates (" + u.detail + ").";
    else if (u.state === "error") note = /^204\b/.test(u.detail) ? "The update files for his version aren't on GitHub yet. Try again in a few minutes." : "The update didn't work: " + u.detail + ".";
    else if (u.newer) note = "WallyOS " + u.latest + " is out.";
    else if (u.latest && u.version) note = "He is up to date.";
    showUpdate = u.newer;
  }
  if (u.check_error) note += (note ? " " : "") + "Couldn't check GitHub: " + u.check_error + ".";
  $("updNote").textContent = note;
  $("updNow").hidden = !showUpdate;
  $("updRestart").hidden = !showRestart;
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

/* power and the Test features switch (Robot & network) */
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
    const row = el("div", { className: "light" }, [el("span", { textContent: st.name }), col, pat, col2]);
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
  $("customList").querySelectorAll(".light").forEach((row) => {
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
    if (!(await confirmDialog("Update " + robotName() + " to WallyOS " + u.latest + " now? He downloads and installs it while he carries on as usual. It is used after a restart.", "Update now"))) return;
    setStatus(st, "Sending…");
    const r = await updatePost("update").catch(() => "couldn't reach wire-pod");
    fillUpdate();
    setStatus(st, r === true ? "Started." : "Couldn't start: " + r, r === true ? "ok" : "bad");
  };
  $("updRestart").onclick = async () => {
    const st = statusOf($("updRestart"));
    if (!(await confirmDialog("Restart " + robotName() + " to finish the update?", "Restart"))) return;
    setStatus(st, "Sending…");
    try {
      const t = await sdkPost("cloud_intent", "intent=" + enc("intent_wally_restart"));
      setStatus(st, okText(t) ? "Restarting. He is back on the new version in a few minutes." : "Couldn't send: " + t, okText(t) ? "ok" : "bad");
    } catch (e) {
      setStatus(st, "Couldn't reach wire-pod.", "bad");
    }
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
    ? "A key is set (ends in " + a.key_hint + ", made " + new Date(a.created).toLocaleDateString() + "). Home Assistant needs it to connect."
    : "No key yet. Make one, then enter it in Home Assistant.";
  $("keyNew").textContent = a.key_set ? "Make a new key" : "Make a key";
  $("keyRemove").style.display = a.key_set ? "" : "none";
  $("lockKeyRow").style.display = "none";
  seg($("segLock"), [["off", "Off"], ["on", "On"]], a.lock_all ? "on" : "off", async (v) => {
    if (v === "on" && !a.key_set) return "make an access key first";
    if (v === "on" && !a.signed_in) {
      $("lockKeyRow").style.display = "";
      $("lockKey").focus();
      return "type the access key and press Lock";
    }
    try {
      await authPost("lock", { lock: v === "on" });
      loadHA();
      return true;
    } catch (e) {
      return e.message;
    }
  });
}

function initHAPage() {
  $("keyNew").onclick = async () => {
    const st = $("keyStatus");
    const had = $("keyRemove").style.display !== "none";
    if (had && !(await confirmDialog("Make a new key? The old one stops working, so Home Assistant asks for the new one.", "Make a new key"))) return;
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
    if (!(await confirmDialog("Remove the access key? Home Assistant can't connect without one, and the page lock turns off.", "Remove"))) return;
    try {
      await authPost("remove_key");
      $("keyShow").style.display = "none";
      setStatus($("keyStatus"), "The key is removed.", "ok");
      loadHA();
    } catch (e) {
      setStatus($("keyStatus"), "Couldn't remove it: " + e.message, "bad");
    }
  };
  $("lockOn").onclick = async () => {
    try {
      await authPost("lock", { lock: true, key: $("lockKey").value.trim() });
      $("lockKey").value = "";
      await loadHA();
      setStatus($("lockStatus"), "Locked. This browser stays signed in.", "ok");
    } catch (e) {
      setStatus($("lockStatus"), "Couldn't lock: " + e.message, "bad");
    }
  };
  $("lockKey").addEventListener("keydown", (e) => { if (e.key === "Enter") $("lockOn").click(); });
}

initExtras();
initHAPage();
