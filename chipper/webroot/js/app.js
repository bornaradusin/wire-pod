// wire-pod web UI: one page with a menu (Robots, Voice & AI, Custom commands, Log, Settings)
// and a page per robot. Robot setup is websetup.js (browser Bluetooth); wallyos.js, ble.js and ssh.js are the other ways.
"use strict";

const $ = (id) => document.getElementById(id);
const enc = encodeURIComponent;
var GetLog = false; // used by ble.js

const intentsJson = ["intent_greeting_hello", "intent_names_ask", "intent_imperative_eyecolor", "intent_character_age", "intent_explore_start", "intent_system_charger", "intent_system_sleep", "intent_greeting_goodmorning", "intent_greeting_goodnight", "intent_greeting_goodbye", "intent_seasonal_happynewyear", "intent_seasonal_happyholidays", "intent_imperative_forward", "intent_imperative_turnaround", "intent_imperative_turnleft", "intent_imperative_turnright", "intent_play_rollcube", "intent_play_popawheelie", "intent_play_fistbump", "intent_play_blackjack", "intent_imperative_affirmative", "intent_imperative_negative", "intent_photo_take_extend", "intent_imperative_praise", "intent_imperative_abuse", "intent_weather_extend", "intent_imperative_apologize", "intent_imperative_backup", "intent_imperative_volumedown", "intent_imperative_volumeup", "intent_imperative_lookatme", "intent_imperative_volumelevel_extend", "intent_imperative_shutup", "intent_names_username_extend", "intent_imperative_come", "intent_imperative_love", "intent_knowledge_promptquestion", "intent_clock_checktimer", "intent_global_stop_extend", "intent_clock_settimer_extend", "intent_clock_time", "intent_imperative_quiet", "intent_imperative_dance", "intent_play_pickupcube", "intent_imperative_fetchcube", "intent_imperative_findcube", "intent_play_anytrick", "intent_message_recordmessage_extend", "intent_message_playmessage_extend", "intent_blackjack_hit", "intent_blackjack_stand", "intent_play_keepaway"];

/* ---------------- helpers ---------------- */

async function getText(url, opts) {
  const o = Object.assign({ cache: "no-store" }, opts || {});
  let r = await fetch(url, o);
  // the page is locked with a password (Settings page): sign in once, then try again
  if (r.status === 401 && !url.startsWith("/api-auth/") && (await signIn())) r = await fetch(url, o);
  return (await r.text()).trim();
}

let signingIn = null;
function signIn() {
  if (!signingIn) {
    signingIn = signInDialog().finally(() => setTimeout(() => (signingIn = null), 0));
  }
  return signingIn;
}
async function signInDialog() {
  const st = await fetch("/api-auth/status").then((r) => r.json()).catch(() => ({ pass_set: true }));
  // locks from before the page password use the Home Assistant key
  const what = st.pass_set ? "password" : "key";
  return new Promise((resolve) => {
    const input = el("input", { className: "field", type: "password", placeholder: st.pass_set ? "Password" : "Access key", autocomplete: st.pass_set ? "current-password" : "off" });
    input.setAttribute("aria-label", input.placeholder);
    const msg = el("p", { className: "status" });
    const cancel = el("button", { type: "button", className: "btn", textContent: "Cancel" });
    const ok = el("button", { type: "submit", className: "btn primary", textContent: "Sign in" });
    const forgot = el("button", { type: "button", className: "btn", textContent: "Forgot the " + what + "?" });
    const box = el("form", { className: "dialogBox" }, [
      el("p", { textContent: "This wire-pod is locked. Enter its " + (st.pass_set ? "password" : "access key") + " to continue." }), input, msg, el("div", { className: "row" }, [cancel, ok]), el("div", { className: "row" }, [forgot]),
    ]);
    box.setAttribute("role", "dialog");
    box.setAttribute("aria-modal", "true");
    const overlay = el("div", { className: "dialogOverlay" }, [box]);
    document.body.appendChild(overlay);
    input.focus();
    const close = (v) => { overlay.remove(); resolve(v); };
    cancel.onclick = () => close(false);
    // without the password, the lock only goes off on the device wire-pod runs on
    forgot.onclick = async () => {
      if (!st.on_device) {
        return setStatus(msg, "For safety, you can only turn the lock off on the device wire-pod runs on. Open http://localhost" + (location.port ? ":" + location.port : "") + " in a browser there and press this button again.");
      }
      if (!(await confirmDialog("Turn the page lock off? You can set a new password under Settings. Your robots and Home Assistant keep working.", "Turn the lock off"))) return;
      try {
        const r = await fetch("/api-auth/forgot", { method: "POST", headers: { "Content-Type": "application/json" }, body: "{}" });
        if (r.ok) return close(true);
        setStatus(msg, (await r.json().catch(() => ({}))).error || "Couldn't turn the lock off.", "bad");
      } catch (err) {
        setStatus(msg, "Couldn't reach wire-pod.", "bad");
      }
    };
    box.onsubmit = async (e) => {
      e.preventDefault();
      setStatus(msg, "Checking…");
      try {
        const r = await fetch("/api-auth/sign_in", { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(st.pass_set ? { password: input.value } : { key: input.value.trim() }) });
        if (r.ok) return close(true);
        setStatus(msg, "That " + what + " doesn't match.", "bad");
      } catch (err) {
        setStatus(msg, "Couldn't reach wire-pod.", "bad");
      }
    };
  });
}
async function getJSON(url, opts) {
  const t = await getText(url, opts);
  if (t.startsWith("error")) throw new Error(t.replace(/^error:?\s*/, ""));
  return JSON.parse(t);
}
function postJSON(url, data) {
  return getText(url, { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(data) });
}
const okText = (t) => /^(success|done)$/.test(t);

function setStatus(el, msg, kind) {
  if (!el) return;
  el.textContent = msg || "";
  el.className = "status" + (kind ? " " + kind : "");
}
function statusOf(el) {
  const card = el.closest(".card");
  return card ? card.querySelector(":scope > .status") : null;
}

// a segmented row of buttons. pick(value) saves it and resolves to true or an error text
function seg(el, opts, cur, pick) {
  el.innerHTML = "";
  el.set = (v) => {
    el.value = v == null ? v : String(v);
    [...el.children].forEach((b) => b.classList.toggle("on", b.dataset.v === el.value));
  };
  opts.forEach(([v, label]) => {
    const b = document.createElement("button");
    b.type = "button";
    b.dataset.v = String(v);
    b.textContent = label;
    b.onclick = async () => {
      if (!pick) {
        el.set(v);
        el.dispatchEvent(new Event("change"));
        return;
      }
      const st = statusOf(el);
      setStatus(st, "Saving…");
      let res;
      try {
        res = await pick(String(v));
      } catch (e) {
        res = "couldn't reach wire-pod";
      }
      if (res === true) {
        el.set(v);
        setStatus(st, "Saved.", "ok");
      } else {
        setStatus(st, "Couldn't save: " + (res || "no answer"), "bad");
      }
    };
    el.appendChild(b);
  });
  el.set(cur);
  return el;
}

function el(tag, props, kids) {
  const e = document.createElement(tag);
  Object.assign(e, props || {});
  (kids || []).forEach((k) => e.appendChild(typeof k === "string" ? document.createTextNode(k) : k));
  return e;
}

function confirmDialog(message, confirmText) {
  return new Promise((resolve) => {
    const prev = document.activeElement;
    const cancel = el("button", { type: "button", className: "btn", textContent: "Cancel" });
    const ok = el("button", { type: "button", className: "btn primary", textContent: confirmText || "OK" });
    const box = el("div", { className: "dialogBox" }, [el("p", { textContent: message }), el("div", { className: "row" }, [cancel, ok])]);
    box.setAttribute("role", "alertdialog");
    box.setAttribute("aria-modal", "true");
    const overlay = el("div", { className: "dialogOverlay" }, [box]);
    document.body.appendChild(overlay);
    cancel.focus();
    const close = (r) => {
      document.removeEventListener("keydown", onKey, true);
      overlay.remove();
      if (prev && prev.focus) prev.focus();
      resolve(r);
    };
    const onKey = (e) => {
      if (e.key === "Escape") { e.preventDefault(); close(false); }
    };
    document.addEventListener("keydown", onKey, true);
    cancel.onclick = () => close(false);
    ok.onclick = () => close(true);
    overlay.onclick = (e) => { if (e.target === overlay) close(false); };
  });
}

async function copyText(text) {
  if (navigator.clipboard && window.isSecureContext) {
    try { await navigator.clipboard.writeText(text); return true; } catch (e) { /* fall back */ }
  }
  const ta = el("textarea", { value: text });
  ta.style.position = "fixed";
  ta.style.top = "-1000px";
  document.body.appendChild(ta);
  ta.select();
  let ok = false;
  try { ok = document.execCommand("copy"); } catch (e) { /* nothing */ }
  ta.remove();
  return ok;
}

function download(name, text) {
  const a = el("a", { href: URL.createObjectURL(new Blob([text], { type: "text/plain" })), download: name });
  document.body.appendChild(a);
  a.click();
  setTimeout(() => { URL.revokeObjectURL(a.href); a.remove(); }, 1000);
}

/* colours: Vector's custom eye colour is a hue and a saturation (0-1), shown at full brightness */
function rgbToHsv(r, g, b) {
  r /= 255; g /= 255; b /= 255;
  const max = Math.max(r, g, b), min = Math.min(r, g, b), d = max - min;
  let h = 0;
  if (d) {
    if (max === r) h = ((g - b) / d) % 6;
    else if (max === g) h = (b - r) / d + 2;
    else h = (r - g) / d + 4;
    h /= 6;
    if (h < 0) h += 1;
  }
  return { h, s: max ? d / max : 0 };
}
function hsvToRgb(h, s) {
  const i = Math.floor(h * 6) % 6, f = h * 6 - Math.floor(h * 6);
  const p = 1 - s, q = 1 - f * s, t = 1 - (1 - f) * s;
  const [r, g, b] = [[1, t, p], [q, 1, p], [p, 1, t], [p, q, 1], [t, p, 1], [1, p, q]][i];
  return [Math.round(r * 255), Math.round(g * 255), Math.round(b * 255)];
}
const rgbCss = (c) => "rgb(" + c.join(",") + ")";
const eyePresets = [ // [name, preset index or "custom", rgb]
  ["WallyOS gold", "custom", [242, 179, 61]],
  ["Teal", 0, [0, 200, 190]],
  ["Orange", 1, [255, 120, 30]],
  ["Yellow", 2, [250, 225, 40]],
  ["Lime green", 3, [150, 230, 50]],
  ["Azure blue", 4, [40, 140, 255]],
  ["Purple", 5, [160, 80, 255]],
  ["Green", 6, [40, 220, 110]],
  ["Red", 8, [255, 5, 50], "wally"], // these two only on WallyOS: other software may not know them
  ["Rainbow", 7, [255, 90, 160], "wally"], // moves through all colours by itself, so it is drawn as a rainbow
];
const RAINBOW = 7;
const rainbowCss = "linear-gradient(90deg, #ff3b3b, #ffb03b, #f5e63b, #3bdc6e, #3b9bff, #a35bff)";
function eyeRgbFromSettings(s) {
  if (!s) return null;
  if (s.custom_eye_color && s.custom_eye_color.enabled) return hsvToRgb(s.custom_eye_color.hue || 0, s.custom_eye_color.saturation || 0);
  const p = eyePresets.find((e) => e[1] === s.eye_color);
  return p ? p[2] : null;
}

/* robots */
const batteryCurve = [[3.6, 0], [3.7, 20], [3.8, 40], [3.9, 60], [4.0, 80], [4.1, 100]];
function batteryPercent(v) {
  if (v <= batteryCurve[0][0]) return 0;
  for (let i = 1; i < batteryCurve.length; i++) {
    const [v1, p1] = batteryCurve[i];
    if (v <= v1) {
      const [v0, p0] = batteryCurve[i - 1];
      return Math.round(p0 + ((p1 - p0) * (v - v0)) / (v1 - v0));
    }
  }
  return 100;
}
// battery_level 3 = full: the battery is switched off on the charger, its voltage isn't measured
function batteryFull(b) {
  return !!b && b.battery_level === 3;
}
function batteryText(b) {
  if (batteryFull(b)) return "Full";
  if (!b || !b.battery_volts) return "";
  const lvl = batteryPercent(b.battery_volts) + "%";
  if (b.is_on_charger_platform) return (b.is_charging ? "Charging, " : "Charged, ") + lvl;
  return (b.battery_level === 1 ? "Battery low, " : "Battery ") + lvl;
}
function lastSeenText(secs) {
  if (secs < 0) return "not seen yet";
  if (secs < 60) return "seen " + secs + " s ago";
  if (secs < 3600) return "seen " + Math.floor(secs / 60) + " min ago";
  if (secs < 86400) return "seen " + Math.floor(secs / 3600) + " h ago";
  return "seen " + Math.floor(secs / 86400) + " days ago";
}

const robots = {}; // esn -> { bot, battery, batteryAt, eye }
async function fetchBots() {
  const list = await getJSON("/api-sdk/get_active_bots");
  (list || []).forEach((b) => {
    robots[b.esn] = robots[b.esn] || {};
    robots[b.esn].bot = b;
  });
  return list || [];
}
async function refreshBattery(esn, force) {
  const r = robots[esn];
  if (!r || !r.bot || !r.bot.active) return;
  if (!force && r.batteryAt && Date.now() - r.batteryAt < 30000) return;
  r.batteryAt = Date.now();
  try {
    r.battery = await getJSON("/api-sdk/get_battery?serial=" + enc(esn));
  } catch (e) { /* keep the last one */ }
}

/* ---------------- pages and routing ---------------- */

let curPage = "";
let curTab = "";
let esn = "";
const pageLeave = {};
const pageEnter = {};

function route() {
  const parts = (location.hash.replace(/^#\/?/, "") || "robots").split("/");
  let page = parts[0];
  if (!$("p-" + page)) page = "robots";
  const newEsn = page === "robot" ? decodeURIComponent(parts[1] || "") : "";
  if (page === "robot" && !newEsn) page = "robots";
  if (curPage && (curPage !== page || newEsn !== esn) && pageLeave[curPage]) pageLeave[curPage]();
  const changed = curPage !== page || newEsn !== esn;
  curPage = page;
  document.querySelectorAll(".page").forEach((p) => p.classList.toggle("on", p.id === "p-" + page));
  document.querySelectorAll(".nav").forEach((n) => n.classList.toggle("on", n.dataset.page === page || (n.dataset.page === "robots" && (page === "robot" || page === "setup"))));
  if (page === "robot") {
    if (changed) openRobot(newEsn);
    showTab(parts[2] || curTab || "drive");
  } else if (changed && pageEnter[page]) {
    pageEnter[page](parts.slice(1));
  } else if (page === "log") {
    showLogTab(parts[1] === "robot" ? "robot" : "wp");
  }
  if (changed) window.scrollTo(0, 0);
}

// the menu button on a phone
function initMenu() {
  const side = document.querySelector(".side");
  const open = (on) => {
    side.classList.toggle("open", on);
    $("menuBtn").setAttribute("aria-expanded", String(on));
  };
  $("menuBtn").onclick = () => open(!side.classList.contains("open"));
  document.addEventListener("click", (e) => {
    if (e.target.closest(".nav") || !side.contains(e.target)) open(false);
  });
  document.addEventListener("keydown", (e) => {
    if (e.key !== "Escape" || !side.classList.contains("open")) return;
    open(false);
    $("menuBtn").focus();
  });
  window.addEventListener("hashchange", () => open(false));
}

function wpStart() {
  fetch("/api/is_api_v3").then((r) => {
    if (!r.ok) alert("This web page doesn't match the wire-pod program. Some things won't work. The last update may have gone wrong.");
  }).catch(() => {});
  getJSON("/api/get_config").then((c) => {
    if (!c.pastinitialsetup) location.href = "/initial.html";
  }).catch(() => {});
  getJSON("/api/get_version_info").then((v) => {
    $("navVersion").textContent = (v.installedversion || v.installedcommit || "") + " · running";
  }).catch(() => ($("navVersion").textContent = "running"));
  initMenu();
  initRobotPage();
  initAI();
  initCmds();
  initLog();
  initUpd();
  initAlarms();
  window.addEventListener("hashchange", route);
  window.addEventListener("pagehide", () => {
    if (pageLeave[curPage]) pageLeave[curPage]();
  });
  route();
}

/* ---------------- Robots ---------------- */

let robotsTimer = null;
pageEnter.robots = () => {
  renderRobots();
  clearInterval(robotsTimer);
  robotsTimer = setInterval(renderRobots, 5000);
};
pageLeave.robots = () => clearInterval(robotsTimer);

const robotCards = {};
async function renderRobots() {
  let list;
  try {
    list = await fetchBots();
  } catch (e) {
    $("robotsNote").textContent = "Couldn't get the robot list from wire-pod.";
    return;
  }
  $("robotsNote").textContent = list.length ? "" : "No robots yet. Set one up to get started.";
  const grid = $("robotCards");
  const seen = new Set();
  for (const b of list) {
    seen.add(b.esn);
    let c = robotCards[b.esn];
    if (!c) {
      c = robotCards[b.esn] = {};
      c.face = el("div", { className: "face" }, [el("span"), el("span")]);
      c.name = el("div", { style: "font-size: 18px; font-weight: 600" });
      c.sub = el("div", { className: "hint" });
      c.pills = el("div", { className: "row", style: "font-size: 13px" });
      c.card = el("button", { type: "button", className: "card robotcard" }, [
        el("div", { className: "row", style: "gap: 14px" }, [c.face, el("div", {}, [c.name, c.sub])]),
        c.pills,
        el("span", { style: "color: var(--accent); font-size: 14px; font-weight: 600", textContent: "Open settings →" }),
      ]);
      c.card.onclick = () => (location.hash = "#robot/" + enc(b.esn));
      grid.insertBefore(c.card, $("newRobotCard"));
    }
    const r = robots[b.esn];
    c.name.textContent = b.name || b.esn;
    c.sub.textContent = b.esn + (b.ip_address ? " · " + b.ip_address : "") + (b.version ? " · " + b.version : "");
    c.card.classList.toggle("off", !b.active);
    if (b.active) {
      refreshBattery(b.esn);
      if (!r.eye && !r.eyeAsked) {
        r.eyeAsked = true;
        getJSON("/api-sdk/get_sdk_settings?serial=" + enc(b.esn)).then((s) => (r.eye = eyeRgbFromSettings(s))).catch(() => (r.eyeAsked = false));
      }
    }
    if (r.eye) c.face.querySelectorAll("span").forEach((s) => (s.style.background = rgbCss(r.eye)));
    c.pills.innerHTML = "";
    c.pills.appendChild(el("span", { className: "pill " + (b.active ? "ok" : "bad"), textContent: b.active ? "Online" : "Offline · " + lastSeenText(b.seconds_since_seen) }));
    const bt = b.active ? batteryText(r.battery) : "";
    if (bt) c.pills.appendChild(el("span", { className: "pill", textContent: bt }));
  }
  for (const k of Object.keys(robotCards)) {
    if (!seen.has(k)) {
      robotCards[k].card.remove();
      delete robotCards[k];
    }
  }
}

/* ---------------- Set up a new robot (websetup.js) ---------------- */

pageEnter.setup = () => bsShow();

/* ---------------- One robot ---------------- */

const sdkURL = (path, params) => "/api-sdk/" + path + "?serial=" + enc(esn) + (params ? "&" + params : "");
function sdkPost(path, params) {
  return getText(sdkURL(path, params), { method: "POST", headers: { "Content-Type": "application/x-www-form-urlencoded" } });
}
async function sdkSet(path, params) {
  const t = await sdkPost(path, params);
  return okText(t) ? true : t.replace(/^error:?\s*/, "");
}
// remembered on this page for robots that can't report their settings (before WallyOS 1.3.3)
const memo = {
  get: (k) => localStorage.getItem(k + "-" + esn),
  set: (k, v) => localStorage.setItem(k + "-" + esn, v),
};
async function wallySet(key, value) {
  const r = await sdkSet("wally_setting", "key=" + key + "&value=" + enc(value));
  if (r === true) memo.set("wally-" + key, value);
  return r;
}

let robotSettings = null;
let wallyReport = {};
let robotLogTarget = "";

function robotName() {
  const r = robots[esn];
  return (r && r.bot && r.bot.name) || esn;
}

async function openRobot(serial) {
  esn = serial;
  robotSettings = null;
  wallyReport = {};
  $("rName").textContent = robotName();
  $("rLine").textContent = "";
  $("rTemps").hidden = true;
  if ($("rWiredWrap")) $("rWiredWrap").hidden = true;
  if ($("botWiredCard")) $("botWiredCard").hidden = true;
  setStatus($("quickStatus"), "");
  document.querySelectorAll("#p-robot .status").forEach((s) => setStatus(s, ""));
  $("faceList").innerHTML = "";
  $("photoList").innerHTML = "";
  $("statsList").innerHTML = "";
  setControl(false, true);
  loadRobotLine();
  // settings saved on the robot first, then what this page remembers
  const [s, w, logs] = await Promise.all([
    getJSON(sdkURL("get_sdk_settings")).catch((e) => ({ error: e.message })),
    getJSON("/api-sdk/wally_settings?serial=" + enc(esn)).catch(() => ({})),
    getJSON("/api-robotlog/list").catch(() => ({})),
  ]);
  if (serial !== esn) return;
  robotLogTarget = logs.wirepod || "";
  wallyReport = w && w.updated ? w : {};
  robotSettings = s && !s.error ? s : null;
  if (!robotSettings) {
    setStatus($("quickStatus"), "He isn't reachable right now, so his settings can't be read. " + ((s && s.error) || ""), "bad");
  }
  fillRobot();
  loadExtras(); // WallyOS options on several tabs (extras.js), and whether the Test features tab shows
}

async function loadRobotLine() {
  try {
    await fetchBots();
  } catch (e) { /* keep going */ }
  const r = robots[esn];
  if (!r || !r.bot) {
    $("rLine").textContent = esn + " · not known to wire-pod";
    return;
  }
  await refreshBattery(esn, true);
  const b = r.bot;
  $("rName").textContent = robotName();
  const parts = [b.active ? "Online" : "Offline, " + lastSeenText(b.seconds_since_seen)];
  const bt = b.active ? batteryText(r.battery) : "";
  if (bt) parts.push(bt);
  parts.push(b.esn);
  if (b.ip_address) parts.push(b.ip_address);
  if (b.version) parts.push(b.version);
  $("rLine").textContent = parts.join(" · ");
  loadTemps();
  $("dispName").value = b.display_name || "";
  $("dispName").placeholder = b.display_name ? "Display name" : b.name || "Display name";
  const hasWired = Boolean(b.ip_address) && (/^WallyOS\b/i.test(b.version || "") || /^3\./.test(b.os_version || "") || Boolean(wallyReport && wallyReport.updated));
  const wiredUrl = hasWired ? "http://" + b.ip_address + ":8080" : "";
  if ($("rWiredLink") && $("rWiredWrap")) {
    if (wiredUrl) {
      $("rWiredLink").href = wiredUrl;
      $("rWiredLink").textContent = "On-robot page (" + b.ip_address + ":8080) — wake word & mods ↗";
      $("rWiredWrap").hidden = false;
    } else {
      $("rWiredWrap").hidden = true;
    }
  }
  if ($("botWiredBtn") && $("botWiredCard")) {
    if (wiredUrl) {
      $("botWiredBtn").href = wiredUrl;
      $("botWiredCard").hidden = false;
    } else {
      $("botWiredCard").hidden = true;
    }
  }
  if ($("botPrompt")) $("botPrompt").value = b.ai_prompt || "";
}

// temperatures the robot reported (WallyOS): battery, CPU and, when it sends it, head
async function loadTemps() {
  const serial = esn;
  const t = await getJSON("/api-sdk/robot_temps?serial=" + enc(serial)).catch(() => ({}));
  if (serial !== esn) return;
  const parts = [["battery_c", "Battery"], ["cpu_c", "CPU"], ["head_c", "Head"]]
    .filter(([k]) => typeof (t || {})[k] === "number")
    .map(([k, label]) => label + " " + Math.round(t[k]) + " °C");
  $("rTemps").textContent = parts.length ? "Temperature: " + parts.join(" · ") : "";
  $("rTemps").hidden = !parts.length;
}

// the saved value of a WallyOS setting: the robot's report, else this page's memory, else the default
function wallyValue(key, memoKey, def) {
  if (key in wallyReport && wallyReport[key] !== "") return wallyReport[key];
  if (key in wallyReport) return def; // reported as not set: the robot uses its default
  const m = memo.get(memoKey);
  return m == null || m === "" ? def : m;
}

function fillRobot() {
  const s = robotSettings || {};
  const reported = !!wallyReport.updated;
  const savedOn = (v) => (reported ? "Saved on " + robotName() + ": " + v : "He hasn't reported his settings (needs WallyOS 1.3.3 or later); this shows what was last set here.");

  // screen & eyes
  seg($("segBright"), [["auto", "Auto"], ["low", "Low"], ["medium", "Medium"], ["high", "High"]], wallyValue("brightness", "brightness", "medium"),
    async (v) => { const r = await sdkSet("brightness", "level=" + v); if (r === true) memo.set("brightness", v); return r; });
  seg($("segEyes"), [["small", "Small"], ["medium", "Medium"], ["normal", "Normal"], ["large", "Large"]], wallyValue("eye_size", "eyesize", "normal"),
    async (v) => { const r = await sdkSet("eye_size", "size=" + v); if (r === true) memo.set("eyesize", v); return r; });
  seg($("segFps"), [["off", "Off"], ["on", "On"]], wallyValue("fps60", "fps60", "off"),
    async (v) => { const r = await sdkSet("fps60", "enable=" + (v === "on")); if (r === true) memo.set("fps60", v); return r; });
  eyeFromRobot(s);

  // sound
  seg($("segVol"), [[0, "Mute"], [1, "Low"], [2, "Medium low"], [3, "Medium"], [4, "Medium high"], [5, "High"]], robotSettings ? s.master_volume : null,
    (v) => sdkSet("volume", "volume=" + v));
  let sp = parseInt(wallyValue("speech_level", "speechVolume", "8"), 10);
  if (isNaN(sp)) sp = 8;
  sp = Math.min(10, Math.max(0, Math.round(sp / 2) * 2));
  seg($("segSpeak"), [[0, "Mute"], [2, "Low"], [4, "Medium low"], [6, "Medium"], [8, "Medium high"], [10, "High"]], sp,
    async (v) => { const r = await sdkSet("speech_volume", "level=" + v); if (r === true) memo.set("speechVolume", v); return r; });
  seg($("segGlow"), [["on", "On"], ["off", "Off"]], wallyValue("speech_glow", "wally-speech_glow", "on") === "off" ? "off" : "on",
    (v) => wallySet("speech_glow", v));

  // listening
  const q = [];
  for (let i = 3; i <= 15; i++) q.push([i, i + " s"]);
  seg($("segQlen"), q, wallyValue("question_len", "wally-question_len", "8"), (v) => wallySet("question_len", v));
  const sw = parseFloat(wallyValue("startle_wait", "wally-startle_wait", "1.2"));
  seg($("segStartle"), ["0", "0.5", "0.8", "1.0", "1.2", "1.5", "2.0", "3.0"].map((v) => [v, v === "0" ? "No wait" : v + " s"]),
    isNaN(sw) ? null : (sw === 0 ? "0" : sw.toFixed(1)), (v) => wallySet("startle_wait", v));

  // network
  const net = wallyValue("net_name", "wally-net_name", "");
  $("netName").value = net;
  $("netSaved").textContent = savedOn(net || "Wally (the default)");
  fillRemoteLog(savedOn);

  // region
  seg($("segClock"), [["12", "12-hour"], ["24", "24-hour"]], robotSettings ? (s.clock_24_hour ? "24" : "12") : null,
    (v) => sdkSet(v === "24" ? "time_format_24" : "time_format_12"));
  seg($("segTemp"), [["c", "°C"], ["f", "°F"]], robotSettings ? (s.temp_is_fahrenheit ? "f" : "c") : null,
    (v) => sdkSet(v === "f" ? "temp_f" : "temp_c"));
  seg($("segLocale"), [["en-US", "English (US)"], ["en-GB", "English (UK)"], ["en-AU", "English (AU)"], ["de-DE", "German"], ["fr-FR", "French"], ["ja-JP", "Japanese"]],
    robotSettings ? s.locale : null, (v) => sdkSet("locale", "locale=" + enc(v)));
  $("locInput").value = s.default_location || "";
  setStatus(statusOf($("locInput")), s.default_location ? "Saved: " + s.default_location : "");
  fillTimeZones(s.time_zone || "");
  setStatus(statusOf($("tzInput")), s.time_zone ? "Saved: " + s.time_zone : "");
}

function fillRemoteLog(savedOn) {
  const v = wallyValue("remote_log", "wally-remote_log", "wire-pod").toLowerCase();
  const isWp = v === "wire-pod" || v === "" || (robotLogTarget && v === robotLogTarget.toLowerCase());
  const mode = isWp ? "wire-pod" : v === "off" ? "off" : "own";
  $("logHost").value = mode === "own" ? v : "";
  $("logHostRow").style.display = mode === "own" ? "" : "none";
  const shown = mode === "wire-pod" ? "wire-pod (kept 7 days)" : mode === "off" ? "off" : v;
  $("logSaved").textContent = savedOn(shown);
  seg($("segLog"), [["wire-pod", "wire-pod (kept 7 days)"], ["off", "Off"], ["own", "Own server"]], mode, async (m) => {
    if (m === "own") {
      $("logHostRow").style.display = "";
      $("logHost").focus();
      return "type the server's address and port, then press Save";
    }
    $("logHostRow").style.display = "none";
    return wallySet("remote_log", m);
  });
}

function fillTimeZones(cur) {
  const sel = $("tzInput");
  let zones = [];
  try { zones = Intl.supportedValuesOf("timeZone"); } catch (e) { zones = []; }
  if (!zones.length) zones = ["GMT", "Europe/London", "Europe/Paris", "America/New_York", "America/Chicago", "America/Los_Angeles", "Asia/Tokyo", "Australia/Sydney"];
  if (cur && !zones.includes(cur)) zones = [cur].concat(zones);
  sel.innerHTML = "";
  zones.forEach((z) => sel.appendChild(el("option", { value: z, textContent: z })));
  sel.value = cur || Intl.DateTimeFormat().resolvedOptions().timeZone || zones[0];
}

/* eye colour */
let eyeSel = null; // preset index, "custom" or null
function eyeFromRobot(s) {
  const rgb = eyeRgbFromSettings(s) || [242, 179, 61];
  eyeSel = s.custom_eye_color && s.custom_eye_color.enabled ? "custom" : s.eye_color;
  setSliders(rgb);
  if (eyeSel === RAINBOW) rainbowPreview();
  renderDots(s.custom_eye_color && s.custom_eye_color.enabled ? s.custom_eye_color : null);
}
function setSliders(rgb) {
  ["R", "G", "B"].forEach((c, i) => {
    $("eye" + c).value = rgb[i];
    $("eye" + c + "v").textContent = rgb[i];
  });
  eyePreview();
}
function sliderRgb() {
  return ["R", "G", "B"].map((c) => parseInt($("eye" + c).value, 10));
}
function eyePreview() {
  const { h, s } = rgbToHsv(...sliderRgb());
  const show = rgbCss(hsvToRgb(h, s));
  rainbowShown = false;
  $("eyePreview").querySelectorAll("span").forEach((x) => (x.style.background = show));
}
let rainbowShown = false; // the preview shows the rainbow, not the sliders' colour
const eyeDot = (idx) => [...$("eyeDots").children].find((b) => b.dataset.eye === String(idx));
function rainbowPreview() {
  rainbowShown = true;
  $("eyePreview").querySelectorAll("span").forEach((x) => (x.style.background = rainbowCss));
}
function renderDots(custom) {
  const box = $("eyeDots");
  box.innerHTML = "";
  eyePresets.forEach(([name, idx, rgb, wally]) => {
    if (wally && !wallyReport.updated && idx !== eyeSel) return;
    let on = idx === eyeSel && idx !== "custom";
    if (idx === "custom" && custom) {
      const g = rgbToHsv(...rgb);
      on = Math.abs(g.h - custom.hue) < 0.01 && Math.abs(g.s - custom.saturation) < 0.03;
    }
    const b = el("button", { type: "button", className: "dot" + (on ? " on" : ""), title: name });
    b.setAttribute("aria-label", name);
    b.dataset.eye = idx;
    b.style.background = idx === RAINBOW ? rainbowCss : rgbCss(rgb);
    b.onclick = async () => {
      setSliders(rgb);
      if (idx === RAINBOW) rainbowPreview();
      const st = $("eyeStatus");
      setStatus(st, "Saving…");
      const r = idx === "custom" ? await sendCustomEye(rgb) : await sdkSet("eye_color", "color=" + idx).catch(() => "couldn't reach wire-pod");
      if (r === true) {
        eyeSel = idx;
        const g = rgbToHsv(...rgb);
        renderDots(idx === "custom" ? { hue: g.h, saturation: g.s } : null);
        setStatus(st, name + " is set.", "ok");
        if (robots[esn]) robots[esn].eye = idx === "custom" ? hsvToRgb(g.h, g.s) : rgb;
      } else {
        setStatus(st, "Couldn't save: " + r, "bad");
      }
    };
    box.appendChild(b);
  });
}
async function sendCustomEye(rgb) {
  const { h, s } = rgbToHsv(...rgb);
  try {
    const t = await sdkPost("custom_eye_color", "hue=" + h.toFixed(3) + "&sat=" + s.toFixed(3));
    return t.startsWith("error") ? t.replace(/^error:?\s*/, "") : true;
  } catch (e) {
    return "couldn't reach wire-pod";
  }
}

/* tabs */
const tabEnter = {};
const tabLeave = {};
function showTab(tab) {
  if (tab === "listen") tab = "sound"; // the Listening cards moved into Sound & voice
  if (!$("t-" + tab)) tab = "drive";
  if (curTab && curTab !== tab && tabLeave[curTab]) tabLeave[curTab]();
  const changed = curTab !== tab;
  curTab = tab;
  document.querySelectorAll("#rTabs .tab").forEach((t) => t.classList.toggle("on", t.dataset.tab === tab));
  document.querySelectorAll("#p-robot .panel").forEach((p) => p.classList.toggle("on", p.id === "t-" + tab));
  if (changed && tabEnter[tab]) tabEnter[tab]();
}
pageLeave.robot = () => {
  if (curTab && tabLeave[curTab]) tabLeave[curTab]();
  curTab = "";
};

function initRobotPage() {
  document.querySelectorAll("#rTabs .tab").forEach((t) => {
    t.onclick = () => history.replaceState(null, "", "#robot/" + enc(esn) + "/" + t.dataset.tab) || route();
  });
  document.querySelectorAll("#quick [data-intent]").forEach((b) => {
    b.onclick = async () => {
      setStatus($("quickStatus"), "Sending…");
      try {
        const t = await sdkPost("cloud_intent", "intent=" + enc(b.dataset.intent));
        setStatus($("quickStatus"), okText(t) ? b.textContent + ": sent." : "Couldn't send: " + t, okText(t) ? "ok" : "bad");
      } catch (e) {
        setStatus($("quickStatus"), "Couldn't reach wire-pod.", "bad");
      }
    };
  });
  $("wakeBtn").onclick = async () => {
    setStatus($("quickStatus"), "Sending…");
    try {
      const t = await sdkPost("trigger_wake_word");
      setStatus($("quickStatus"), t.includes("success") || t.includes("ok") ? "He is listening." : "Couldn't trigger it: " + t, t.includes("success") ? "ok" : "bad");
    } catch (e) {
      setStatus($("quickStatus"), "Couldn't reach wire-pod.", "bad");
    }
  };

  // eye colour sliders
  ["R", "G", "B"].forEach((c) => {
    $("eye" + c).addEventListener("input", () => {
      $("eye" + c + "v").textContent = $("eye" + c).value;
      eyePreview();
    });
  });
  $("eyeUse").onclick = async () => {
    if (rainbowShown) return eyeDot(RAINBOW).click(); // the sliders can't mix a rainbow
    setStatus($("eyeStatus"), "Saving…");
    const rgb = sliderRgb();
    const r = await sendCustomEye(rgb);
    if (r === true) {
      const g = rgbToHsv(...rgb);
      eyeSel = "custom";
      renderDots({ hue: g.h, saturation: g.s });
      if (robots[esn]) robots[esn].eye = hsvToRgb(g.h, g.s);
      setStatus($("eyeStatus"), "Your colour is set.", "ok");
    } else {
      setStatus($("eyeStatus"), "Couldn't save: " + r, "bad");
    }
  };

  initFaces();
  initDrive();
  initNet();

  // region
  $("locSave").onclick = async () => {
    const v = $("locInput").value.trim();
    const st = statusOf($("locInput"));
    if (!v) return setStatus(st, "Type a place first.", "bad");
    setStatus(st, "Saving…");
    const r = await sdkSet("location", "location=" + enc(v)).catch(() => "couldn't reach wire-pod");
    setStatus(st, r === true ? "Saved: " + v : "Couldn't save: " + r, r === true ? "ok" : "bad");
  };
  $("locInput").addEventListener("keydown", (e) => { if (e.key === "Enter") $("locSave").click(); });
  $("tzSave").onclick = async () => {
    const v = $("tzInput").value;
    const st = statusOf($("tzInput"));
    setStatus(st, "Saving…");
    const r = await sdkSet("timezone", "timezone=" + enc(v)).catch(() => "couldn't reach wire-pod");
    setStatus(st, r === true ? "Saved: " + v : "Couldn't save: " + r, r === true ? "ok" : "bad");
  };
}

/* faces */
function initFaces() {
  tabEnter.faces = loadFaces;
  $("faceRefresh").onclick = loadFaces;
  $("faceAdd").onclick = async () => {
    const name = $("faceName").value.trim();
    if (!name) return setStatus($("faceAddStatus"), "Type a name first.", "bad");
    setStatus($("faceAddStatus"), "Sending…");
    const r = await sdkSet("add_face", "name=" + enc(name)).catch(() => "couldn't reach wire-pod");
    setStatus($("faceAddStatus"), r === true ? "He is looking for a face to learn as " + name + "." : "Couldn't: " + r, r === true ? "ok" : "bad");
  };
  $("faceName").addEventListener("keydown", (e) => { if (e.key === "Enter") $("faceAdd").click(); });
}
async function loadFaces() {
  const box = $("faceList");
  setStatus($("faceStatus"), "Loading…");
  let faces;
  try {
    const t = await getText(sdkURL("get_faces"));
    faces = t === "null" || t === "" ? [] : JSON.parse(t);
  } catch (e) {
    return setStatus($("faceStatus"), "Couldn't read his faces.", "bad");
  }
  setStatus($("faceStatus"), faces.length ? "" : "He doesn't know anyone yet. Tell him your name, or use Meet someone new.");
  box.innerHTML = "";
  faces.forEach((f) => {
    const name = el("span", { textContent: f.name });
    const rename = el("button", { type: "button", className: "btn small", textContent: "Rename" });
    const forget = el("button", { type: "button", className: "btn small", textContent: "Forget" });
    const row = el("div", { className: "item" }, [name, el("span", { className: "row", style: "gap: 6px" }, [rename, forget])]);
    rename.onclick = () => {
      const input = el("input", { className: "field grow", value: f.name, maxLength: 64 });
      input.setAttribute("aria-label", "New name");
      const save = el("button", { type: "button", className: "btn small primary", textContent: "Save" });
      const cancel = el("button", { type: "button", className: "btn small", textContent: "Cancel" });
      row.innerHTML = "";
      row.append(input, el("span", { className: "row", style: "gap: 6px" }, [save, cancel]));
      input.focus();
      cancel.onclick = loadFaces;
      const go = async () => {
        const nn = input.value.trim();
        if (!nn) return setStatus($("faceStatus"), "The name can't be empty.", "bad");
        const r = await sdkSet("rename_face", "oldname=" + enc(f.name) + "&id=" + enc(f.face_id) + "&newname=" + enc(nn)).catch(() => "couldn't reach wire-pod");
        setStatus($("faceStatus"), r === true ? "Renamed." : "Couldn't rename: " + r, r === true ? "ok" : "bad");
        if (r === true) loadFaces();
      };
      save.onclick = go;
      input.addEventListener("keydown", (e) => { if (e.key === "Enter") go(); });
    };
    forget.onclick = async () => {
      if (!(await confirmDialog("Forget " + f.name + "?", "Forget"))) return;
      const r = await sdkSet("delete_face", "id=" + enc(f.face_id)).catch(() => "couldn't reach wire-pod");
      setStatus($("faceStatus"), r === true ? "Forgotten." : "Couldn't: " + r, r === true ? "ok" : "bad");
      if (r === true) loadFaces();
    };
    box.appendChild(row);
  });
}

/* drive & camera */
let inControl = false;
let camOn = false;
let mirrorOn = false;
let audioBlob = null;
const held = {};

function setControl(on, quiet) {
  const was = inControl;
  inControl = on;
  $("ctlState").textContent = on ? "You're in control" : "Not in control";
  $("ctlState").className = "pill" + (on ? " ok" : "");
  $("ctlBtn").textContent = on ? "Release" : "Take control";
  $("ctlBtn").classList.toggle("primary", !on);
  document.querySelectorAll("#driveCard .mv, #segMirror button, #sayBtn").forEach((b) => (b.disabled = !on));
  $("audioSend").disabled = !on || !audioBlob;
  $("driveCard").classList.toggle("lock", !on);
  if (!on) {
    $("keysOn").checked = false;
    stopAllMoves();
    if (mirrorOn && !quiet) sdkPost("mirror_mode", "enable=false").catch(() => {});
    mirrorOn = false;
    $("segMirror").set && $("segMirror").set("off");
    if (was && !quiet) sdkPost("release_behavior_control").catch(() => {});
  }
}

let ctlAsk = 0; // a control request still under way when you leave is given back
function releaseOnLeave() {
  ctlAsk++;
  if (camOn) camStop();
  if (inControl) {
    if (mirrorOn) fetch(sdkURL("mirror_mode", "enable=false"), { method: "POST", keepalive: true }).catch(() => {});
    fetch(sdkURL("release_behavior_control"), { method: "POST", keepalive: true }).catch(() => {});
    mirrorOn = false;
    setControl(false, true);
  }
}

function camStart() {
  camOn = true;
  const img = el("img", { alt: "Camera" });
  img.onerror = () => {
    if (!camOn || !img.isConnected) return;
    camStop();
    $("camBox").textContent = "No picture from him. If he is asleep, press Take control to wake him, then try again.";
  };
  img.src = "/cam-stream?serial=" + enc(esn);
  $("camBox").innerHTML = "";
  $("camBox").appendChild(img);
}
function camStop() {
  camOn = false;
  $("camBox").innerHTML = "Camera is off";
  fetch(sdkURL("stop_cam_stream"), { method: "POST", keepalive: true }).catch(() => {});
  $("segCam").set && $("segCam").set("off");
}

// wheels: the target is sent again every 400 ms while a button or key is held. He stops by himself when that ends.
const pad = {};
let wheelsWanted = "0,0";
let wheelsBusy = false;
let wheelsWake = null;
async function sendWheels() {
  if (wheelsBusy) return wheelsWake && wheelsWake();
  wheelsBusy = true;
  const serial = esn;
  for (;;) {
    const now = wheelsWanted;
    const [l, r] = now.split(",");
    const t = await getText("/api-sdk/drive?serial=" + enc(serial) + "&lw=" + l + "&rw=" + r, { method: "POST" }).catch(() => "error: couldn't reach wire-pod");
    if (t.startsWith("error") && now !== "0,0") setStatus($("ctlStatus"), "He didn't move: " + t.replace(/^error:?\s*/, "") + ".", "bad");
    if (now === "0,0" && wheelsWanted === "0,0") break;
    if (now === wheelsWanted) await new Promise((done) => { wheelsWake = done; setTimeout(done, 400); });
    wheelsWake = null;
  }
  wheelsBusy = false;
}
function wheels() {
  const want = inControl ? wheelsForKeys().join(",") : "0,0";
  if (want === wheelsWanted) return;
  wheelsWanted = want;
  sendWheels();
}
const wheelPads = { fwd: "w", back: "s", left: "a", right: "d" };
const moves = {
  headup: ["move_head", "speed=2", "speed=0"],
  headdown: ["move_head", "speed=-2", "speed=0"],
  liftup: ["move_lift", "speed=2", "speed=0"],
  liftdown: ["move_lift", "speed=-2", "speed=0"],
};
function moveStart(m) {
  if (!inControl || held[m]) return;
  held[m] = true;
  if (wheelPads[m]) { pad[wheelPads[m]] = true; return wheels(); }
  sdkPost(moves[m][0], moves[m][1]).catch(() => {});
}
function moveStop(m) {
  if (!held[m]) return;
  held[m] = false;
  if (wheelPads[m]) { pad[wheelPads[m]] = false; return wheels(); }
  sdkPost(moves[m][0], moves[m][2]).catch(() => {});
}
function stopAllMoves() {
  Object.keys(held).forEach(moveStop);
  Object.keys(keys).forEach((k) => (keys[k] = false));
  keyControl();
}

// keyboard: W A S D wheels, T G head, R F lift
const keys = {};
const keyState = { head: 0, lift: 0 };
function wheelsForKeys() {
  const w = keys.w || pad.w, a = keys.a || pad.a, s = keys.s || pad.s, d = keys.d || pad.d;
  if (w && a && !s && !d) return [100, 190];
  if (w && d && !s && !a) return [190, 100];
  if (w && !a && !s && !d) return [140, 140];
  if (s && a && !w && !d) return [-100, -190];
  if (s && d && !w && !a) return [-190, -100];
  if (s && !a && !w && !d) return [-150, -150];
  if (a && !w && !s && !d) return [-150, 150];
  if (d && !w && !s && !a) return [150, -150];
  return [0, 0];
}
function keyControl() {
  wheels();
  const head = keys.t && !keys.g ? 2 : keys.g && !keys.t ? -2 : 0;
  if (head !== keyState.head) {
    keyState.head = head;
    sdkPost("move_head", "speed=" + head).catch(() => {});
  }
  const lift = keys.r && !keys.f ? 2 : keys.f && !keys.r ? -2 : 0;
  if (lift !== keyState.lift) {
    keyState.lift = lift;
    sdkPost("move_lift", "speed=" + lift).catch(() => {});
  }
}
function onKey(e, down) {
  if (!inControl || !$("keysOn").checked || curPage !== "robot" || curTab !== "drive") return;
  if (e.target && /^(INPUT|TEXTAREA|SELECT)$/.test(e.target.tagName) && e.target.type !== "checkbox") return;
  const k = (e.key || "").toLowerCase();
  if (!"wasdtgrf".includes(k) || k.length !== 1) return;
  e.preventDefault();
  if (keys[k] === down) return;
  keys[k] = down;
  keyControl();
}

function initDrive() {
  tabEnter.drive = loadPhotos;
  tabLeave.drive = releaseOnLeave;
  $("ctlBtn").onclick = async () => {
    const st = $("ctlStatus");
    if (inControl) {
      setControl(false);
      setStatus(st, "Released. He is back to his own behaviours.", "ok");
      return;
    }
    setStatus(st, "Taking control…");
    const ask = ++ctlAsk, serial = esn;
    try {
      const t = await sdkPost("assume_behavior_control", "priority=default&wait=true");
      if (ask !== ctlAsk) {
        fetch("/api-sdk/release_behavior_control?serial=" + enc(serial), { method: "POST", keepalive: true }).catch(() => {});
        return;
      }
      if (t.includes("success")) {
        setControl(true);
        setStatus(st, "You're in control. Release him when you're done.", "ok");
      } else {
        setStatus(st, "Couldn't take control: " + t, "bad");
      }
    } catch (e) {
      setStatus(st, "Couldn't reach wire-pod.", "bad");
    }
  };
  seg($("segCam"), [["off", "Camera off"], ["on", "Camera on"]], "off");
  $("segCam").addEventListener("change", () => ($("segCam").value === "on" ? camStart() : camStop()));
  seg($("segMirror"), [["off", "Off"], ["on", "On"]], "off", async (v) => {
    if (!inControl) return "take control first";
    const r = await sdkSet("mirror_mode", "enable=" + (v === "on"));
    if (r === true) mirrorOn = v === "on";
    return r;
  });
  document.querySelectorAll("#driveCard .mv").forEach((b) => {
    const m = b.dataset.move;
    b.addEventListener("pointerdown", (e) => { e.preventDefault(); b.setPointerCapture && b.setPointerCapture(e.pointerId); moveStart(m); });
    ["pointerup", "pointercancel", "lostpointercapture"].forEach((ev) => b.addEventListener(ev, () => moveStop(m)));
    b.addEventListener("keydown", (e) => { if (e.key === " " || e.key === "Enter") { e.preventDefault(); moveStart(m); } });
    b.addEventListener("keyup", (e) => { if (e.key === " " || e.key === "Enter") moveStop(m); });
    b.addEventListener("blur", () => moveStop(m));
  });
  document.addEventListener("keydown", (e) => onKey(e, true));
  document.addEventListener("keyup", (e) => onKey(e, false));
  window.addEventListener("blur", () => { if (inControl) stopAllMoves(); });
  $("keysOn").addEventListener("change", () => {
    if (!$("keysOn").checked) {
      Object.keys(keys).forEach((k) => (keys[k] = false));
      keyControl();
    } else if (!inControl) {
      $("keysOn").checked = false;
      setStatus($("ctlStatus"), "Take control first.", "bad");
    }
  });

  $("sayBtn").onclick = async () => {
    const t = $("sayText").value.trim();
    if (!t) return setStatus($("sayStatus"), "Type something first.", "bad");
    if (!inControl) return setStatus($("sayStatus"), "Take control first.", "bad");
    setStatus($("sayStatus"), "Sending…");
    const r = await sdkSet("say_text", "text=" + enc(t)).catch(() => "couldn't reach wire-pod");
    setStatus($("sayStatus"), r === true ? "Said." : "Couldn't: " + r, r === true ? "ok" : "bad");
  };
  $("sayText").addEventListener("keydown", (e) => { if (e.key === "Enter") $("sayBtn").click(); });

  $("audioFile").addEventListener("change", prepareAudio);
  $("audioSend").onclick = async () => {
    if (!audioBlob || !inControl) return;
    setStatus($("audioStatus"), "Sending…");
    const f = new FormData();
    f.append("sound", audioBlob, "processed.wav");
    try {
      const t = await getText(sdkURL("play_sound"), { method: "POST", body: f });
      setStatus($("audioStatus"), t.startsWith("error") ? "Couldn't play it: " + t : "Playing.", t.startsWith("error") ? "bad" : "ok");
    } catch (e) {
      setStatus($("audioStatus"), "Couldn't reach wire-pod.", "bad");
    }
  };

  $("photoTake").onclick = async () => {
    // he takes photos only through his voice service: wire-pod wakes him and answers with "take a photo"
    if (inControl) {
      setControl(false);
      setStatus($("ctlStatus"), "Released, so he can take the photo.", "ok");
    }
    setStatus($("camStatus"), "Asking him to take a photo…");
    const r = await sdkSet("take_photo").catch(() => "couldn't reach wire-pod");
    if (r !== true) return setStatus($("camStatus"), "Couldn't: " + r, "bad");
    setStatus($("camStatus"), "He is taking a photo. It shows under Photos in a few seconds.", "ok");
    setTimeout(() => { if (curPage === "robot" && curTab === "drive") loadPhotos(); }, 10000);
  };
  $("photoRefresh").onclick = loadPhotos;
}

// the sound is turned into 8000 Hz mono 16-bit WAV, which is what he plays
async function prepareAudio() {
  audioBlob = null;
  $("audioSend").disabled = true;
  const file = $("audioFile").files[0];
  if (!file) return;
  setStatus($("audioStatus"), "Converting…");
  try {
    const ctx = new (window.AudioContext || window.webkitAudioContext)();
    const buf = await ctx.decodeAudioData(await file.arrayBuffer());
    const mono = new Float32Array(buf.length);
    for (let c = 0; c < buf.numberOfChannels; c++) {
      const d = buf.getChannelData(c);
      for (let i = 0; i < buf.length; i++) mono[i] += d[i] / buf.numberOfChannels;
    }
    const rate = 8000;
    const n = Math.round((buf.length * rate) / buf.sampleRate);
    const out = new DataView(new ArrayBuffer(44 + n * 2));
    const str = (o, s) => [...s].forEach((ch, i) => out.setUint8(o + i, ch.charCodeAt(0)));
    str(0, "RIFF"); out.setUint32(4, 36 + n * 2, true); str(8, "WAVE"); str(12, "fmt ");
    out.setUint32(16, 16, true); out.setUint16(20, 1, true); out.setUint16(22, 1, true);
    out.setUint32(24, rate, true); out.setUint32(28, rate * 2, true); out.setUint16(32, 2, true); out.setUint16(34, 16, true);
    str(36, "data"); out.setUint32(40, n * 2, true);
    for (let i = 0; i < n; i++) {
      const pos = (i * buf.sampleRate) / rate, i0 = Math.floor(pos), i1 = Math.min(i0 + 1, mono.length - 1), f = pos - i0;
      const v = Math.max(-1, Math.min(1, mono[i0] * (1 - f) + mono[i1] * f));
      out.setInt16(44 + i * 2, v * 0x7fff, true);
    }
    audioBlob = new Blob([out.buffer], { type: "audio/wav" });
    const a = $("audioOut");
    a.src = URL.createObjectURL(audioBlob);
    a.style.display = "";
    $("audioSend").disabled = !inControl;
    setStatus($("audioStatus"), inControl ? "Ready to play on the robot." : "Ready. Take control to play it on the robot.");
  } catch (e) {
    setStatus($("audioStatus"), "Couldn't read that file as a WAV sound.", "bad");
  }
}

let photosBusy = false;
async function loadPhotos() {
  if (photosBusy) return; // one request at a time: each one asks the robot for his photo list
  photosBusy = true;
  try {
    await loadPhotosNow();
  } finally {
    photosBusy = false;
  }
}
async function loadPhotosNow() {
  const box = $("photoList");
  setStatus($("photoStatus"), "Loading…");
  let ids;
  try {
    const t = await getText(sdkURL("get_image_ids"));
    if (t.startsWith("error")) throw new Error(t);
    ids = t === "null" || t === "" ? [] : JSON.parse(t);
  } catch (e) {
    return setStatus($("photoStatus"), "Couldn't read his photos.", "bad");
  }
  box.innerHTML = "";
  setStatus($("photoStatus"), ids.length ? ids.length + (ids.length === 1 ? " photo." : " photos.") : "No photos yet. Ask him to take one.");
  ids.forEach((id) => {
    const img = el("img", { alt: "Photo " + id, loading: "lazy", src: sdkURL("get_image_thumb", "id=" + enc(id)) });
    const del = el("button", { type: "button", className: "btn small", textContent: "Delete" });
    del.onclick = async () => {
      if (!(await confirmDialog("Delete this photo?", "Delete"))) return;
      const r = await sdkSet("delete_image", "id=" + enc(id)).catch(() => "couldn't reach wire-pod");
      if (r === true) loadPhotos();
      else setStatus($("photoStatus"), "Couldn't delete: " + r, "bad");
    };
    box.appendChild(el("figure", {}, [el("a", { href: sdkURL("get_image", "id=" + enc(id)), target: "_blank" }, [img]), del]));
  });
}

/* network & stats */
let stimTimer = null;
let stimData = [];
function initNet() {
  tabEnter.net = () => { loadStats(); loadBattery(); loadWhat(); startStim(); loadExtras(); };
  tabLeave.net = stopStim;
  $("statsRefresh").onclick = () => { loadStats(); loadBattery(); loadWhat(); };
  $("dispSave").onclick = () => saveDisplayName($("dispName").value.trim());
  $("dispReset").onclick = () => saveDisplayName("");
  if ($("botPromptSave")) $("botPromptSave").onclick = () => saveBotPrompt($("botPrompt").value.trim());
  if ($("botPromptReset")) $("botPromptReset").onclick = () => saveBotPrompt("");
  $("dispName").addEventListener("keydown", (e) => { if (e.key === "Enter") $("dispSave").click(); });
  $("netSave").onclick = async () => {
    const v = $("netName").value.trim();
    const st = statusOf($("netName"));
    if (!/^[A-Za-z0-9](?:[A-Za-z0-9-]{0,30}[A-Za-z0-9])?$/.test(v)) return setStatus(st, "Use letters, digits and dashes (not first or last).", "bad");
    setStatus(st, "Saving…");
    const r = await wallySet("net_name", v).catch(() => "couldn't reach wire-pod");
    setStatus(st, r === true ? "Sent. He uses " + v + ".local within a minute." : "Couldn't save: " + r, r === true ? "ok" : "bad");
  };
  $("netName").addEventListener("keydown", (e) => { if (e.key === "Enter") $("netSave").click(); });
  $("logSave").onclick = async () => {
    const v = $("logHost").value.trim().toLowerCase();
    const st = statusOf($("logHost"));
    if (!/^[a-z0-9.-]+:\d{1,5}$/.test(v)) return setStatus(st, "Type the server as address:port, for example 192.168.1.10:514.", "bad");
    setStatus(st, "Saving…");
    const r = await wallySet("remote_log", v).catch(() => "couldn't reach wire-pod");
    if (r === true) $("segLog").set("own");
    setStatus(st, r === true ? "Saved. He sends his log to " + v + "." : "Couldn't save: " + r, r === true ? "ok" : "bad");
  };
  $("logHost").addEventListener("keydown", (e) => { if (e.key === "Enter") $("logSave").click(); });
  $("copyInfo").onclick = async () => {
    const b = robots[esn] && robots[esn].bot;
    const ok = await copyText("ESN: " + esn + "\nIP: " + ((b && b.ip_address) || "unknown"));
    setStatus(statusOf($("copyInfo")), ok ? "Copied." : "Couldn't copy. ESN " + esn + ", IP " + ((b && b.ip_address) || "unknown"), ok ? "ok" : "");
  };
  $("removeBot").onclick = async () => {
    if (!(await confirmDialog("Remove " + robotName() + " (" + esn + ") from wire-pod?\nHe has to be set up again to use this wire-pod.", "Remove"))) return;
    const st = statusOf($("removeBot"));
    try {
      const t = await getText("/delete_bot?serial=" + enc(esn), { method: "POST" });
      if (t === "success") {
        delete robots[esn];
        location.hash = "#robots";
      } else {
        setStatus(st, "Couldn't remove: " + t.replace(/^error:?\s*/, ""), "bad");
      }
    } catch (e) {
      setStatus(st, "Couldn't reach wire-pod.", "bad");
    }
  };
}
async function saveDisplayName(name) {
  const st = statusOf($("dispName"));
  setStatus(st, "Saving…");
  try {
    const t = await getText("/api-sdk/set_bot_name?serial=" + enc(esn) + "&name=" + enc(name), { method: "POST" });
    if (t !== "success") return setStatus(st, "Couldn't save: " + t.replace(/^error:?\s*/, ""), "bad");
    setStatus(st, name ? "Saved." : "Back to his own name.", "ok");
    await loadRobotLine();
  } catch (e) {
    setStatus(st, "Couldn't reach wire-pod.", "bad");
  }
}
async function saveBotPrompt(prompt) {
  const st = statusOf($("botPrompt"));
  setStatus(st, "Saving…");
  try {
    const body = new URLSearchParams({ serial: esn, prompt });
    const t = await getText("/api-sdk/set_bot_prompt", {
      method: "POST",
      headers: { "Content-Type": "application/x-www-form-urlencoded" },
      body: body.toString(),
    });
    if (t !== "success") return setStatus(st, "Couldn't save: " + t.replace(/^error:?\s*/, ""), "bad");
    $("botPrompt").value = prompt;
    setStatus(st, prompt ? "Saved for " + robotName() + "." : "Using server-wide personality.", "ok");
    await loadRobotLine();
  } catch (e) {
    setStatus(st, "Couldn't reach wire-pod.", "bad");
  }
}
// Battery card: full runs off the charger and full charges, next to Anki's figures (wire-pod's battery history)
async function loadBattery() {
  const list = $("battList"), chart = $("battChart"), flick = $("battFlicker");
  let h;
  try {
    h = await getJSON(sdkURL("battery_history"));
  } catch (e) {
    list.textContent = "";
    return;
  }
  const row = (label, mins, anki) => {
    const a = document.createElement("span"), b = document.createElement("span");
    a.textContent = label;
    b.textContent = mins == null ? "not measured yet" : mins + " min";
    const d = document.createElement("span");
    d.className = "dim";
    d.textContent = " (Anki: about " + anki + ")";
    b.appendChild(d);
    return [a, b];
  };
  list.replaceChildren(...row("A full charge lasts", h.run_minutes, h.anki_run_minutes),
    ...row("Charging to full", h.charge_minutes, h.anki_charge_minutes));
  flick.hidden = !h.flicker_note;
  flick.textContent = h.flicker_note ? "Lost charger contact " + h.flickers_today + " times today while sitting still. Cleaning the contacts usually fixes it." : "";
  const days = h.days || [];
  chart.hidden = !days.length;
  if (!days.length) return;
  const ns = "http://www.w3.org/2000/svg", el = (t, a, txt) => {
    const n = document.createElementNS(ns, t);
    for (const k in a) n.setAttribute(k, a[k]);
    if (txt) n.textContent = txt;
    return n;
  };
  const byDay = {};
  days.forEach((d) => (byDay[d.date] = d.minutes));
  const top = Math.max(30, Math.ceil(Math.max(...days.map((d) => d.minutes)) / 10) * 10);
  const y = (m) => 130 - (m / top) * 110, w = 550 / 30;
  const iso = (d) => d.getFullYear() + "-" + String(d.getMonth() + 1).padStart(2, "0") + "-" + String(d.getDate()).padStart(2, "0");
  const label = (d) => d.getDate() + " " + d.toLocaleString("en", { month: "short" });
  const kids = [el("line", { x1: 40, y1: 130, x2: 590, y2: 130, stroke: "var(--line2)" }),
    el("text", { x: 32, y: y(top) + 4, "text-anchor": "end", fill: "var(--muted)" }, String(top)),
    el("text", { x: 32, y: 134, "text-anchor": "end", fill: "var(--muted)" }, "0")];
  const first = new Date();
  first.setDate(first.getDate() - 29);
  for (let i = 0; i < 30; i++) {
    const d = new Date(first);
    d.setDate(first.getDate() + i);
    const m = byDay[iso(d)];
    if (m == null) continue;
    const bar = el("rect", { x: 40 + i * w + 2, y: y(m), width: w - 4, height: 130 - y(m), rx: 2, fill: "var(--accent)" });
    bar.appendChild(el("title", {}, label(d) + ": " + Math.round(m) + " min"));
    kids.push(bar);
  }
  kids.push(el("line", { x1: 40, y1: y(h.anki_run_minutes), x2: 590, y2: y(h.anki_run_minutes), stroke: "var(--ok)", "stroke-dasharray": "5 5" }),
    el("text", { x: 588, y: y(h.anki_run_minutes) - 5, "text-anchor": "end", fill: "var(--ok)" }, "Anki"),
    el("text", { x: 40, y: 152, fill: "var(--muted)" }, label(first)),
    el("text", { x: 590, y: 152, "text-anchor": "end", fill: "var(--muted)" }, label(new Date())));
  chart.replaceChildren(...kids);
}
// What happened: restarts, error numbers and crashes from the log a WallyOS robot sends (wire-pod's robotlog)
const errorMeaning = [[800, 800, "the program that draws his face and plays his sounds stopped"], [801, 802, "his head couldn't update or talk to his body"],
  [840, 840, "his camera's calibration is missing"], [850, 852, "his identity or login files couldn't be read"], [870, 873, "a microphone isn't working"],
  [890, 893, "a cliff sensor isn't working"], [894, 894, "his distance sensor isn't working"], [950, 950, "his distance sensor isn't working"],
  [895, 895, "his touch sensor isn't working"], [897, 897, "his body reported a fault while starting"], [898, 899, "his head can't reach his body"],
  [909, 911, "a problem while starting, or with his sound"], [913, 923, "one of his programs stopped or didn't start"], [960, 960, "his motion sensor isn't working"],
  [970, 970, "his Wi-Fi hardware isn't working"], [980, 981, "his camera isn't working"], [990, 990, "his screen reported a problem"]];
const programName = { "vic-anim": "face and sound", "vic-engine": "main", "vic-cloud": "voice", "vic-robot": "body", "vic-gateway": "app connection", "vic-switchboard": "Bluetooth setup" };
function whatText(e) {
  switch (e.kind) {
    case "update": return "Restarted to finish an update.";
    case "asked": return "Restarted because he was asked to.";
    case "switched_off": return "Switched off and on again.";
    case "no_warning": return "Restarted without warning: his battery ran out or he froze.";
    case "crash": return "His " + (programName[e.program] ? programName[e.program] + " program" : "program " + e.program) + " stopped and started again by itself.";
    case "error": {
      const m = errorMeaning.find(([a, b]) => e.code >= a && e.code <= b);
      return "Showed error " + e.code + (m ? ": " + m[2] + "." : ".");
    }
  }
  return "";
}
function whatWhen(at) {
  const d = new Date(at), now = new Date(), y = new Date(now);
  y.setDate(now.getDate() - 1);
  const t = d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
  if (d.toDateString() === now.toDateString()) return "Today " + t;
  if (d.toDateString() === y.toDateString()) return "Yesterday " + t;
  return d.toLocaleDateString("en", { weekday: "short" }) + " " + t;
}
async function loadWhat() {
  const card = $("whatCard"), list = $("whatList");
  let j;
  try {
    j = await getJSON("/api-robotlog/events?serial=" + enc(esn));
  } catch (e) {
    card.hidden = true;
    return;
  }
  card.hidden = !j.has_log; // only robots that send their log (WallyOS)
  const rows = [];
  for (const e of (j.events || []).slice(0, 15)) {
    const a = document.createElement("span"), b = document.createElement("span");
    a.textContent = whatWhen(e.at);
    b.textContent = whatText(e);
    if (e.kind === "error") {
      const l = document.createElement("a");
      l.href = "https://github.com/bornaradusin/WallyOS/wiki/Errors";
      l.target = "_blank";
      l.rel = "noopener";
      l.textContent = " What to do";
      b.appendChild(l);
    }
    rows.push(a, b);
  }
  if (!rows.length) {
    const a = document.createElement("span"), b = document.createElement("span");
    a.textContent = "Last 7 days";
    b.textContent = "Nothing: no restarts or errors.";
    rows.push(a, b);
  }
  list.replaceChildren(...rows);
}
async function loadStats() {
  const box = $("statsList");
  const rows = [];
  const r = robots[esn];
  if (r && batteryFull(r.battery)) rows.push(["Battery", "Full"]);
  else if (r && r.battery && r.battery.battery_volts) rows.push(["Battery", r.battery.battery_volts.toFixed(2) + " V · " + batteryText(r.battery)]);
  if (r && r.bot && r.bot.ip_address) rows.push(["IP address", r.bot.ip_address]);
  rows.push(["Serial", esn]);
  try {
    const j = await getJSON(sdkURL("get_robot_stats"));
    rows.push(["Days alive", Math.round((j["Alive.seconds"] || 0) / 86400)]);
    rows.push(["Heard the wake word", (j["BStat.ReactedToTriggerWord"] || 0) + " times"]);
    rows.push(["Utility features used", j["FeatureType.Utility"] || 0]);
    rows.push(["Petted", Math.round((j["Pet.ms"] || 0) / 1000) + " s"]);
    // Odom.Body is millimetres times 100000 (robotStatsTracker.cpp in the robot's engine)
    const metres = (j["Odom.Body"] || 0) / 1e8;
    rows.push(["Distance driven", (metres < 10 ? metres.toFixed(1) : Math.round(metres)) + " m"]);
  } catch (e) {
    rows.push(["Stats", "couldn't be read"]);
  }
  box.innerHTML = "";
  rows.forEach(([k, v]) => box.append(el("span", { textContent: k }), el("span", { textContent: String(v) })));
}
function startStim() {
  stopStim();
  stimData = [];
  drawStim();
  fetch(sdkURL("begin_event_stream"), { method: "POST", keepalive: true }).catch(() => {});
  let busy = false;
  stimTimer = setInterval(async () => {
    if (busy) return;
    busy = true;
    try {
      const t = await getText(sdkURL("get_stim_status"));
      const v = parseFloat(t);
      if (!isNaN(v)) {
        stimData.push(v);
        if (stimData.length > 40) stimData.shift();
        drawStim();
      }
    } catch (e) { /* skip */ }
    busy = false;
  }, 1000);
}
function stopStim() {
  if (stimTimer) {
    clearInterval(stimTimer);
    stimTimer = null;
    fetch(sdkURL("stop_event_stream"), { method: "POST", keepalive: true }).catch(() => {});
  }
}
function drawStim() {
  const c = $("stimChart"), g = c.getContext("2d"), w = c.width, h = c.height;
  g.clearRect(0, 0, w, h);
  g.strokeStyle = "rgba(128,128,128,.35)";
  g.beginPath();
  [0.25, 0.5, 0.75].forEach((y) => { g.moveTo(0, h - y * h); g.lineTo(w, h - y * h); });
  g.stroke();
  if (stimData.length < 2) return;
  g.strokeStyle = getComputedStyle(document.documentElement).getPropertyValue("--accent").trim() || "#f2b33d";
  g.lineWidth = 3;
  g.beginPath();
  stimData.forEach((v, i) => {
    const x = (i / 39) * w, y = h - Math.max(0, Math.min(1, v)) * (h - 6) - 3;
    i ? g.lineTo(x, y) : g.moveTo(x, y);
  });
  g.stroke();
}

/* ---------------- Voice & AI ---------------- */

let kgLoaded = {};
const weatherNeedsKey = (provider) => provider && provider !== "environment-canada";
function showWeatherKey() {
  $("weatherKey").style.display = weatherNeedsKey($("segWeather").value) ? "" : "none";
}
function initAI() {
  pageEnter.ai = loadAI;
  seg($("segWeather"), [["", "Off"], ["openweathermap.org", "OpenWeatherMap"], ["weatherapi.com", "WeatherAPI"], ["environment-canada", "Environment Canada"]], "");
  $("segWeather").addEventListener("change", showWeatherKey);
  showWeatherKey();
  $("weatherSave").onclick = async () => {
    setStatus($("weatherStatus"), "Saving…");
    try {
      const provider = $("segWeather").value;
      const key = weatherNeedsKey(provider) ? $("weatherKey").value.trim() : "";
      const t = await postJSON("/api/set_weather_api", { provider, key });
      setStatus($("weatherStatus"), t || "Saved.", /error|invalid/i.test(t) ? "bad" : "ok");
    } catch (e) {
      setStatus($("weatherStatus"), "Couldn't reach wire-pod.", "bad");
    }
  };
  seg($("segKG"), [["", "Off"], ["openai", "OpenAI"], ["together", "Together"], ["houndify", "Houndify"], ["custom", "Own server"]], "");
  $("segKG").addEventListener("change", kgProviderChanged);
  seg($("segVoice"), [["fable", "Fable"], ["alloy", "Alloy"], ["echo", "Echo"], ["onyx", "Onyx"], ["nova", "Nova"], ["shimmer", "Shimmer"]], "fable");
  $("kgSave").onclick = saveKG;
  $("chatsDelete").onclick = async () => {
    if (!(await confirmDialog("Delete all saved chats?", "Delete"))) return;
    await getText("/api/delete_chats").catch(() => "");
    setStatus($("kgStatus"), "Saved chats deleted.", "ok");
  };
  seg($("segSTT"), [["vosk", "Vosk"], ["whisper.cpp", "Whisper on this computer"], ["whisper", "Your Whisper server"]], null);
  $("segSTT").addEventListener("change", sttShow);
  $("sttSave").onclick = setSTTLanguage;
  $("backupBtn").onclick = async () => {
    setStatus($("backupStatus"), "Making the backup…");
    try {
      let r = await fetch("/api/backup", { cache: "no-store" });
      if (r.status === 401 && (await signIn())) r = await fetch("/api/backup", { cache: "no-store" });
      if (!r.ok) throw new Error(await r.text());
      const name = (/filename="([^"]+)"/.exec(r.headers.get("Content-Disposition") || "") || [])[1] || "wire-pod-backup.zip";
      const a = document.createElement("a");
      a.href = URL.createObjectURL(await r.blob());
      a.download = name;
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 10000);
      setStatus($("backupStatus"), "Saved " + name + ".", "ok");
    } catch (e) {
      setStatus($("backupStatus"), "Couldn't make the backup.", "bad");
    }
  };
  $("restoreBtn").onclick = () => $("restoreFile").click();
  $("restoreFile").onchange = async () => {
    const f = $("restoreFile").files[0];
    $("restoreFile").value = "";
    if (!f) return;
    if (!(await confirmDialog("Restore " + f.name + "? It replaces this wire-pod's settings, robots, alarms and reminders, then wire-pod restarts.", "Restore"))) return;
    setStatus($("backupStatus"), "Restoring…");
    const t = await getText("/api/restore", { method: "POST", headers: { "Content-Type": "application/zip" }, body: f }).catch(() => "error: couldn't reach wire-pod");
    let j = null;
    try { j = JSON.parse(t); } catch (e) {}
    if (!j || !j.ok) return setStatus($("backupStatus"), "Couldn't restore: " + t.replace(/^error:?\s*/, ""), "bad");
    if (j.restart === "app") return setStatus($("backupStatus"), "Restored. Close and reopen the WirePod app to finish.", "ok");
    setStatus($("backupStatus"), "Restored. wire-pod is restarting…");
    await new Promise((res) => setTimeout(res, 3000));
    for (let i = 0; i < 60; i++) {
      if (await fetch("/api-auth/status", { cache: "no-store" }).then((r) => r.ok).catch(() => false)) return location.reload();
      await new Promise((res) => setTimeout(res, 2000));
    }
    setStatus($("backupStatus"), "Restored, but wire-pod hasn't come back yet. Reload this page in a minute.", "bad");
  };
  perfInit();
  $("restartBtn").onclick = async () => {
    if (!(await confirmDialog("Restart the voice service? Robots can't be heard for a few seconds.", "Restart"))) return;
    setStatus($("restartStatus"), "Restarting…");
    const t = await getText("/api-chipper/restart").catch(() => "");
    setStatus($("restartStatus"), t === "done" ? "Restarted." : "Couldn't restart: " + t, t === "done" ? "ok" : "bad");
  };
}
/* ---------------- performance (Settings) ---------------- */
// live figures only while Settings is open and visible; the test result stays in this page and in wire-pod's memory
let perfTimer = null;
let perfLiveTimer = null;
let perfResult = null;
const mb = (v) => Math.round(v) + " MB";
async function perfLive() {
  clearTimeout(perfLiveTimer);
  if (curPage !== "upd" || document.hidden) return;
  try {
    const l = await getJSON("/api/perf_live");
    const parts = [];
    parts.push("processor " + (l.cpu_pct_of_device == null ? "…" : l.cpu_pct_of_device.toFixed(1) + "%"));
    if (l.ram_mib != null) parts.push("memory " + mb(l.ram_mib) + (l.ram_pct_of_device != null ? " (" + Math.round(l.ram_pct_of_device) + "% of " + mb(l.device_ram_mib) + ")" : ""));
    else if (l.peak_mib != null) parts.push("memory at most " + mb(l.peak_mib));
    $("perfLive").textContent = "wire-pod right now: " + parts.join(", ") + ".";
  } catch (e) {
    $("perfLive").textContent = "Couldn't read wire-pod's use right now.";
  }
  perfLiveTimer = setTimeout(perfLive, 3000);
}
function perfShow(s) {
  const running = !!(s && s.running);
  $("perfRun").disabled = running;
  $("perfQuick").disabled = running;
  $("perfStop").style.display = running ? "" : "none";
  if (running) {
    $("perfVerdict").style.display = "none";
    $("perfDetails").style.display = "none";
    setStatus($("perfStatus"), Math.round(s.percent) + "% · " + s.part + " · " + Math.round(s.elapsed_s) + " s");
    return;
  }
  perfResult = s && s.result;
  $("perfVerdict").style.display = perfResult ? "" : "none";
  $("perfDetails").style.display = perfResult ? "" : "none";
  if (!perfResult) return setStatus($("perfStatus"), "");
  const v = perfResult.verdict || { level: "none", text: "", reasons: [] };
  setStatus($("perfStatus"), "");
  $("perfLevel").textContent = v.text;
  $("perfLevel").className = "pill" + (v.level === "good" ? " ok" : v.level === "bad" ? " bad" : "");
  $("perfReasons").innerHTML = "";
  (v.reasons || []).forEach((r) => $("perfReasons").appendChild(el("li", { textContent: r })));
  $("perfOut").textContent = perfResult.summary;
}
async function perfPoll() {
  clearTimeout(perfTimer);
  try {
    const s = await getJSON("/api/perf_status");
    perfShow(s);
    if (s.running) perfTimer = setTimeout(perfPoll, 2000);
  } catch (e) {
    setStatus($("perfStatus"), "Couldn't reach wire-pod.", "bad");
    perfTimer = setTimeout(perfPoll, 5000);
  }
}
async function perfStart(quick) {
  setStatus($("perfStatus"), "Starting…");
  const t = await postJSON("/api/perf_start", { quick: quick }).catch(() => "error: couldn't reach wire-pod");
  if (t !== "started") return setStatus($("perfStatus"), t.includes("already running") ? "A test is already running." : "Couldn't start: " + t.replace(/^error:?\s*/, ""), "bad");
  perfPoll();
}
function perfInit() {
  $("perfRun").onclick = () => perfStart(false);
  $("perfQuick").onclick = () => perfStart(true);
  $("perfStop").onclick = async () => {
    await getText("/api/perf_cancel", { method: "POST" }).catch(() => "");
    perfPoll();
  };
  $("perfCopy").onclick = async () => {
    if (!perfResult) return;
    const ok = await copyText(perfResult.summary);
    setStatus($("perfStatus"), ok ? "Copied." : "Couldn't copy. Use Save as a file instead.", ok ? "ok" : "bad");
  };
  $("perfExport").onclick = () => {
    if (perfResult) download("wire-pod-performance-" + perfResult.date + ".json", JSON.stringify(perfResult, null, 2));
  };
  document.addEventListener("visibilitychange", () => { if (!document.hidden && curPage === "upd") perfLive(); });
}
// Settings opened: live figures, and a test that is running or finished shows up
function perfEnter() {
  perfLive();
  perfPoll();
}
function perfLeave() {
  clearTimeout(perfLiveTimer);
  clearTimeout(perfTimer);
}
async function loadAI() {
  loadTests(); // "The AI can move him" (extras.js)
  getText("/api/end_pause").then((v) => {
    seg($("segPause"), ["0.2", "0.3", "0.4", "0.5", "0.6", "0.8", "1.0", "1.2", "1.5"].map((x) => [x, x + " s"]), isNaN(parseFloat(v)) ? null : parseFloat(v).toFixed(1),
      async (x) => { const t = await postJSON("/api/end_pause", { value: parseFloat(x) }); return okText(t) ? true : t; });
  }).catch(() => {});
  getJSON("/api/get_stt_info").then((s) => {
    sttInfo = s;
    const ok = ["vosk", "whisper.cpp", "whisper"].includes(s.provider);
    $("segSTT").style.display = s.can_switch ? "" : "none";
    $("segSTT").set(ok ? s.provider : null);
    [...$("segSTT").children].forEach((b) => (b.disabled = b.dataset.v === "whisper.cpp" && !s.here_available));
    $("sttURL").value = s.whisper_url || "";
    $("sttKey").value = s.whisper_key || "";
    $("languageSelection").disabled = !ok;
    $("sttSave").disabled = !ok;
    if (s.language) $("languageSelection").value = s.language;
    sttShow();
    setStatus($("sttStatus"), ok ? "" : "This wire-pod uses " + s.provider + " speech recognition, which can't be changed here.");
  }).catch(() => setStatus($("sttStatus"), "Couldn't read the speech settings.", "bad"));
  getJSON("/api/get_weather_api").then((w) => {
    $("segWeather").set(w.enable ? w.provider || "" : "");
    $("weatherKey").value = w.key || "";
    showWeatherKey();
  }).catch(() => {});
  getJSON("/api/get_kg_api").then((k) => {
    kgLoaded = k || {};
    $("segKG").set(kgLoaded.provider || "");
    kgFill(kgLoaded);
    kgShow();
  }).catch(() => {});
}
function kgFill(k) {
  $("kgKey").value = k.provider === "houndify" ? "" : k.key || "";
  $("houndKey").value = k.provider === "houndify" ? k.key || "" : "";
  $("houndID").value = k.id || "";
  $("kgModel").value = k.model || "";
  $("customAIEndpoint").value = k.endpoint || "";
  $("kgPrompt").value = k.openai_prompt || "";
  $("segVoice").set(k.openai_voice || "fable");
  $("intentyes").checked = !!k.intentgraph;
  $("commandYes").checked = !!k.commands_enable;
  $("saveChatYes").checked = !!k.save_chat;
  $("voiceEnglishYes").checked = !!k.openai_voice_with_english;
}
function kgProviderChanged() {
  const p = $("segKG").value;
  // keys belong to one provider: show the saved ones only for the saved provider
  kgFill(p === kgLoaded.provider ? kgLoaded : { provider: p, openai_voice: "fable", intentgraph: kgLoaded.intentgraph, commands_enable: kgLoaded.commands_enable, save_chat: kgLoaded.save_chat });
  $("kgModel").placeholder = p === "together" ? "meta-llama/Llama-3-70b-chat-hf (default)" : p === "custom" ? "llama3" : "";
  $("customAIEndpoint").placeholder = "http://localhost:11434/v1";
  kgShow();
}
function kgShow() {
  const p = $("segKG").value;
  document.querySelectorAll("#p-ai [data-for]").forEach((e) => {
    e.style.display = p && e.dataset.for.split(" ").includes(p) ? "" : "none";
  });
  $("kgModel").placeholder = p === "together" ? "meta-llama/Llama-3-70b-chat-hf (default)" : p === "custom" ? "llama3" : "";
}
async function saveKG() {
  const p = $("segKG").value;
  const data = Object.assign({}, kgLoaded, {
    enable: !!p, provider: p, key: "", model: "", id: "", intentgraph: false,
    openai_prompt: "", openai_voice: "", openai_voice_with_english: false, save_chat: false, commands_enable: false, endpoint: "",
  });
  data.robotName = kgLoaded.robotName || "";
  if (p === "openai") {
    Object.assign(data, { key: $("kgKey").value.trim(), openai_prompt: $("kgPrompt").value, openai_voice: $("segVoice").value || "fable", openai_voice_with_english: $("voiceEnglishYes").checked });
  } else if (p === "together") {
    Object.assign(data, { key: $("kgKey").value.trim(), model: $("kgModel").value.trim(), openai_prompt: $("kgPrompt").value });
  } else if (p === "custom") {
    Object.assign(data, { key: $("kgKey").value.trim(), model: $("kgModel").value.trim(), openai_prompt: $("kgPrompt").value, endpoint: $("customAIEndpoint").value.trim() });
  } else if (p === "houndify") {
    Object.assign(data, { key: $("houndKey").value.trim(), id: $("houndID").value.trim() });
  }
  if (p) data.intentgraph = $("intentyes").checked;
  if (p && p !== "houndify") Object.assign(data, { save_chat: $("saveChatYes").checked, commands_enable: $("commandYes").checked });
  setStatus($("kgStatus"), "Saving…");
  try {
    const t = await postJSON("/api/set_kg_api", data);
    const bad = /error|invalid|must/i.test(t);
    setStatus($("kgStatus"), t || "Saved.", bad ? "bad" : "ok");
    if (!bad) loadAI();
  } catch (e) {
    setStatus($("kgStatus"), "Couldn't reach wire-pod.", "bad");
  }
}
let sttInfo = {};
const sttText = {
  vosk: "Light and quick: works out what you say while you're still talking. Good for a Raspberry Pi.",
  "whisper.cpp": "Understands the most, but works harder: fine on a PC, slow on a Raspberry Pi. It starts when you stop talking. The model (43 MB) downloads the first time.",
  whisper: "Sends what you say to a Whisper server you run yourself, or to OpenAI.",
};
function sttShow() {
  const e = $("segSTT").value;
  $("sttAbout").textContent = (sttText[e] || "") + (e === "whisper.cpp" && !sttInfo.here_available ? " Not available here: not part of this wire-pod build, or the processor is too old for it." : "");
  $("sttServer").style.display = e === "whisper" ? "" : "none";
}
async function setSTTLanguage() {
  const engine = $("segSTT").value || sttInfo.provider;
  const body = { engine, language: $("languageSelection").value };
  if (engine === "whisper") Object.assign(body, { whisper_url: $("sttURL").value, whisper_key: $("sttKey").value });
  setStatus($("sttStatus"), "Saving…");
  $("sttSave").disabled = true;
  let t;
  try {
    t = await postJSON("/api/set_stt_info", body);
  } catch (e) {
    $("sttSave").disabled = false;
    return setStatus($("sttStatus"), "Couldn't reach wire-pod.", "bad");
  }
  if (!t.includes("downloading")) {
    $("sttSave").disabled = false;
    setStatus($("sttStatus"), t, /success/.test(t) ? "ok" : "bad");
    return loadAI();
  }
  setStatus($("sttStatus"), "Starting the download…");
  const iv = setInterval(async () => {
    const s = await getText("/api/get_download_status").catch(() => "");
    if (!s || s.includes("not downloading")) return;
    if (s.includes("success") || s.includes("error")) {
      clearInterval(iv);
      $("sttSave").disabled = false;
      setStatus($("sttStatus"), s.replace(/^success: /, "").replace(/^error: /, "Couldn't change it: "), s.includes("success") ? "ok" : "bad");
      if (s.includes("success")) loadAI();
      return;
    }
    setStatus($("sttStatus"), s.replace(/^Model download status: /, "Downloading the Vosk model: "));
  }, 1000);
}

/* ---------------- Custom commands ---------------- */

let cmdEditing = 0; // number of the command being edited (1-based), 0 for a new one
function initCmds() {
  pageEnter.cmds = loadCmds;
  const sel = $("cIntent");
  intentsJson.forEach((i) => sel.appendChild(el("option", { value: i, textContent: i })));
  $("cmdNew").onclick = () => openCmdForm(0, null);
  $("cmdCancel").onclick = () => ($("cmdForm").style.display = "none");
  $("cmdSave").onclick = saveCmd;
}
async function loadCmds() {
  const box = $("cmdList");
  let list;
  try {
    list = (await getJSON("/api/get_custom_intents_json")) || [];
  } catch (e) {
    list = [];
  }
  box.innerHTML = "";
  let shown = 0;
  list.forEach((c, i) => {
    if (c.issystem) return;
    shown++;
    const edit = el("button", { type: "button", className: "btn small", textContent: "Edit" });
    const del = el("button", { type: "button", className: "btn small", textContent: "Delete" });
    edit.onclick = () => openCmdForm(i + 1, c);
    del.onclick = async () => {
      if (!(await confirmDialog("Delete the command " + c.name + "?", "Delete"))) return;
      const t = await postJSON("/api/remove_custom_intent", { number: i + 1 }).catch(() => "couldn't reach wire-pod");
      setStatus($("cmdStatus"), t, /error|couldn't/i.test(t) ? "bad" : "ok");
      $("cmdForm").style.display = "none";
      loadCmds();
    };
    box.appendChild(el("div", { className: "cmd" }, [
      el("div", {}, [el("div", { style: "font-weight: 600", textContent: c.name }), el("div", { className: "hint", textContent: "“" + (c.utterances || []).join("”, “") + "”" })]),
      el("span", { className: "row", style: "gap: 6px" }, [edit, del]),
    ]));
  });
  box.style.display = shown ? "" : "none";
  if (!shown) setStatus($("cmdStatus"), "No custom commands yet.");
}
function openCmdForm(number, c) {
  cmdEditing = number;
  c = c || {};
  $("cmdFormTitle").textContent = number ? "Edit " + c.name : "New command";
  $("cName").value = c.name || "";
  $("cDesc").value = c.description || "";
  $("cUtt").value = (c.utterances || []).join(",");
  $("cIntent").value = c.intent || intentsJson[0];
  $("cPName").value = (c.params && c.params.paramname) || "";
  $("cPValue").value = (c.params && c.params.paramvalue) || "";
  $("cExec").value = c.exec || "";
  $("cArgs").value = (c.execargs || []).join(",");
  $("cLua").value = c.luascript || "";
  setStatus($("cmdFormStatus"), "");
  $("cmdForm").style.display = "";
  $("cName").focus();
}
async function saveCmd() {
  const data = {
    name: $("cName").value.trim(),
    description: $("cDesc").value.trim(),
    utterances: $("cUtt").value.split(",").map((s) => s.trim()).filter(Boolean),
    intent: $("cIntent").value,
    params: { paramname: $("cPName").value, paramvalue: $("cPValue").value },
    exec: $("cExec").value,
    execargs: $("cArgs").value ? $("cArgs").value.split(",") : [],
    luascript: $("cLua").value,
  };
  if (!data.name || !data.description || !data.utterances.length) {
    return setStatus($("cmdFormStatus"), "A name, a description and at least one phrase are needed.", "bad");
  }
  setStatus($("cmdFormStatus"), "Saving…");
  let t;
  try {
    t = cmdEditing ? await postJSON("/api/edit_custom_intent", Object.assign({ number: cmdEditing }, data)) : await postJSON("/api/add_custom_intent", data);
  } catch (e) {
    return setStatus($("cmdFormStatus"), "Couldn't reach wire-pod.", "bad");
  }
  if (/error|invalid|must|missing/i.test(t)) return setStatus($("cmdFormStatus"), t, "bad");
  $("cmdForm").style.display = "none";
  setStatus($("cmdStatus"), t || "Saved.", "ok");
  loadCmds();
}

/* ---------------- Log ---------------- */

let logTab = "wp";
let logTimer = null;
let rlList = null;
function initLog() {
  pageEnter.log = (parts) => showLogTab(parts[0] === "robot" ? "robot" : "wp");
  pageLeave.log = () => clearInterval(logTimer);
  document.querySelectorAll("#logTabs .tab").forEach((t) => {
    t.onclick = () => {
      history.replaceState(null, "", t.dataset.log === "robot" ? "#log/robot" : "#log");
      showLogTab(t.dataset.log);
    };
  });
  $("logCopy").onclick = async () => {
    const ok = await copyText($("logBox").textContent);
    $("logCopy").textContent = ok ? "Copied" : "Couldn't copy";
    setTimeout(() => ($("logCopy").textContent = "Copy"), 1500);
  };
  $("logDownload").onclick = () => download("wire-pod.log", $("logBox").textContent);
  $("logShare").onclick = () => {
    const q = new URLSearchParams();
    if (logTab === "robot" && $("rlRobot").value && $("rlDay").value) {
      q.set("serial", $("rlRobot").value);
      q.set("day", $("rlDay").value);
    }
    if ($("logShareSpeech").checked) q.set("speech", "1");
    $("logShare").href = "/api/share_log?" + q;
  };
  $("logDebug").onchange = pollWpLog;
  $("rlRobot").onchange = () => { fillDays(); loadRobotLog(); };
  $("rlDay").onchange = loadRobotLog;
  $("rlFollow").onchange = loadRobotLog;
}
function showLogTab(tab) {
  logTab = tab;
  clearInterval(logTimer);
  document.querySelectorAll("#logTabs .tab").forEach((t) => t.classList.toggle("on", t.dataset.log === tab));
  $("logToolsWp").style.display = tab === "wp" ? "" : "none";
  $("logToolsRobot").style.display = tab === "robot" ? "" : "none";
  $("rlNote").style.display = "none";
  $("logBox").textContent = "loading…";
  if (tab === "wp") {
    pollWpLog();
    logTimer = setInterval(pollWpLog, 1000);
  } else {
    openRobotLogs();
  }
}
async function pollWpLog() {
  if (logTab !== "wp") return;
  try {
    const t = await getText($("logDebug").checked ? "/api/get_debug_logs" : "/api/get_logs");
    showLogText(t || "Nothing yet. Say a command to a robot; this updates by itself.", $("logFollow").checked);
  } catch (e) { /* try again */ }
}
function showLogText(t, follow) {
  const box = $("logBox");
  const atEnd = box.scrollTop + box.clientHeight >= box.scrollHeight - 30;
  if (box.textContent !== t) box.textContent = t;
  if (follow || atEnd) box.scrollTop = box.scrollHeight;
}
async function openRobotLogs() {
  try {
    rlList = await getJSON("/api-robotlog/list");
  } catch (e) {
    rlList = { robots: {} };
  }
  try { await fetchBots(); } catch (e) { /* names only */ }
  const sel = $("rlRobot");
  const prev = sel.value;
  sel.innerHTML = "";
  Object.keys(rlList.robots || {}).sort().forEach((k) => {
    const r = robots[k];
    sel.appendChild(el("option", { value: k, textContent: r && r.bot ? (r.bot.name || k) + " (" + k + ")" : k }));
  });
  if (!sel.options.length) {
    $("logBox").textContent = "";
    $("rlNote").style.display = "";
    $("rlNote").textContent = "No robot logs yet. Robots on WallyOS 1.3.3 or later send their log here when their Remote log setting (Status & updates) is wire-pod, the default. wire-pod keeps the last 7 days.";
    return;
  }
  if (prev && [...sel.options].some((o) => o.value === prev)) sel.value = prev;
  fillDays();
  loadRobotLog();
}
function fillDays() {
  const days = (rlList.robots || {})[$("rlRobot").value] || [];
  const sel = $("rlDay");
  sel.innerHTML = "";
  const today = new Date().toLocaleDateString("sv-SE");
  days.forEach((d) => sel.appendChild(el("option", { value: d, textContent: d === today ? "Today" : d })));
}
async function loadRobotLog() {
  clearInterval(logTimer);
  if (logTab !== "robot") return;
  const s = $("rlRobot").value, d = $("rlDay").value;
  if (!s || !d) return;
  const url = "/api-robotlog/get?serial=" + enc(s) + "&day=" + enc(d);
  $("rlDownload").href = url + "&download=1";
  $("rlDownload").setAttribute("download", s + "-" + d + ".log");
  $("rlNote").style.display = "";
  $("rlNote").textContent = "Showing the last 2000 lines. Download has the whole day.";
  const get = async () => {
    if (logTab !== "robot") return;
    try {
      showLogText(await getText(url + "&lines=2000"), $("rlFollow").checked);
    } catch (e) { /* try again */ }
  };
  await get();
  if ($("rlFollow").checked) logTimer = setInterval(get, 3000);
}

/* ---------------- Settings ---------------- */

const accents = [["#f2b33d", "Amber"], ["#00c8be", "Teal"], ["#ff7a2e", "Orange"], ["#f5d63d", "Yellow"], ["#9be05a", "Lime"], ["#4aa3ff", "Sapphire"], ["#b07cff", "Purple"], ["#3ddc84", "Green"]];
function initUpd() {
  pageEnter.upd = () => {
    loadAutostart();
    loadPagePassword();
    checkUpdate();
    perfEnter();
  };
  pageLeave.upd = perfLeave;
  $("verCheck").onclick = checkUpdate;
  $("updateNowButton").onclick = updateNow;
  seg($("segTheme"), [["dark", "Dark"], ["light", "Light"]], localStorage.getItem("wpTheme") === "light" ? "light" : "dark", async (v) => {
    localStorage.setItem("wpTheme", v);
    document.documentElement.classList.toggle("light", v === "light");
    return true;
  });
  seg($("segAccent"), accents.map(([c, n]) => [c, n]), localStorage.getItem("wpAccent") || "#f2b33d", async (v) => {
    localStorage.setItem("wpAccent", v);
    document.documentElement.style.setProperty("--accent", v);
    return true;
  });
}
// Settings: whether wire-pod starts by itself when the computer (or Raspberry Pi) starts
async function loadAutostart() {
  let i;
  try {
    i = await getJSON("/api/get_autostart");
  } catch (e) {
    $("autoLine").textContent = "Couldn't reach wire-pod.";
    return;
  }
  const lines = {
    windows: "On: wire-pod starts by itself when Windows starts.",
    mac: "On: wire-pod starts by itself when the Mac starts.",
    service: "On: wire-pod starts by itself in the background when this computer starts.",
    docker: "Always on: Docker starts wire-pod again by itself.",
    android: "Not possible on Android.",
    manual: "Not possible here.",
  };
  $("autoLine").textContent = lines[i.kind] || "";
  $("autoNote").textContent = i.note || "";
  const s = $("segAuto");
  s.style.display = i.can_switch ? "" : "none";
  if (i.can_switch) {
    seg(s, [["on", "On"], ["off", "Off"]], i.on ? "on" : "off", async (v) => {
      const t = await postJSON("/api/set_autostart", { on: v === "on" });
      return okText(t) ? true : t.replace(/^error:?\s*/, "");
    });
  }
}
let appDownloadURL = ""; // set in the Android, Windows and Mac apps, which are updated with a new download
async function checkUpdate() {
  $("verLine").textContent = "Checking for updates…";
  $("verCommit").textContent = "";
  let t;
  try {
    t = await getText("/api/get_version_info");
  } catch (e) {
    $("verLine").textContent = "Couldn't reach wire-pod.";
    return;
  }
  if (t.includes("error")) {
    $("verLine").textContent = "Couldn't check: " + t;
    $("relNotes").style.display = "none";
    return;
  }
  const v = JSON.parse(t);
  if (v.fromsource) {
    $("verTitle").textContent = "wire-pod (from source)";
    $("verCommit").textContent = "Commit " + v.installedcommit;
    $("verLine").textContent = v.avail ? "A newer commit (" + v.currentcommit + ") is available." : "Up to date.";
    $("relNotes").style.display = v.avail ? "" : "none";
    return;
  }
  $("verTitle").textContent = "wire-pod " + v.installedversion;
  $("verCommit").textContent = "Based on wire-pod commit " + v.installedcommit + ".";
  $("verLine").textContent = v.avail ? "wire-pod " + v.currentversion + " is available." : "Up to date.";
  appDownloadURL = v.download || "";
  $("updateNowButton").textContent = appDownloadURL ? "Download" : "Update now";
  $("updateNowButton").style.display = v.avail ? "" : "none";
  $("relNotes").style.display = v.avail ? "" : "none";
}
// wire-pod downloads the newest release and restarts; the page waits for it to come back
async function updateNow() {
  if (appDownloadURL) {
    window.open(appDownloadURL, "_blank", "noopener");
    setStatus($("updateProgress"), "Open the downloaded file to install the new version. Your robots and settings are kept.");
    return;
  }
  if (!(await confirmDialog("Update wire-pod now? It restarts by itself, which takes a minute.", "Update"))) return;
  $("updateNowButton").style.display = "none";
  setStatus($("updateProgress"), "Downloading the update… wire-pod restarts by itself; this page notices when it's back.");
  let t;
  try {
    t = await getText("/api/update_now", { method: "POST" });
  } catch (e) {
    setStatus($("updateProgress"), "The update couldn't start: " + e.message, "bad");
    $("updateNowButton").style.display = "";
    return;
  }
  if (t.startsWith("error")) {
    setStatus($("updateProgress"), "The update couldn't start: " + t.replace(/^error:?\s*/, ""), "bad");
    $("updateNowButton").style.display = "";
    return;
  }
  const started = Date.now();
  const poll = setInterval(async () => {
    try {
      const v = await getJSON("/api/get_version_info");
      if (!v.avail) {
        clearInterval(poll);
        setStatus($("updateProgress"), "Updated to wire-pod " + v.installedversion + ". Reload the page to use the new version.", "ok");
        checkUpdate();
      } else if (Date.now() - started > 10 * 60 * 1000) {
        clearInterval(poll);
        setStatus($("updateProgress"), "The update didn't finish within 10 minutes. wire-pod keeps running the old version; try again later.", "bad");
        $("updateNowButton").style.display = "";
      }
    } catch (e) { /* restarting */ }
  }, 5000);
}
