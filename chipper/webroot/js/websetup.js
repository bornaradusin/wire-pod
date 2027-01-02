// "Set up a new robot" in the browser: Web Bluetooth from this page (Chrome or Edge over https or localhost).
// Pair -> Wi-Fi -> unlock (locked robots) -> install WallyOS -> connect to this wire-pod -> name and settings.
// The robot is checked again after every pairing, so the flow carries on where it left off after each restart.
// Bluetooth code: Digital Dream Labs' vector-web-setup (rts.js, sodium.js), loaded only when the setup starts.
(function () {
  "use strict";

  const MIRROR = "https://wallyos-dl.pc5-results.workers.dev"; // robots get its plain-http addresses from latest.json
  const SETUP_PAGE = "https://wallyos-count.pc5-results.workers.dev/setup/";
  const WIREPOD_KEY = "2vMhFgktH3Jrbemm2WHkfGN"; // the session key wire-pod accepts (same as wire-pod's own setup)
  const STEPS = [
    ["pair", "Pair with the robot"],
    ["wifi", "Wi-Fi"],
    ["unlock", "Unlock (locked robots only)"],
    ["install", "Install WallyOS"],
    ["pod", "Connect to this wire-pod"],
    ["settings", "Name and settings"],
    ["ready", "Ready"],
  ];
  const LOCALES = [
    ["en-US", "English (US)"], ["en-GB", "English (GB)"], ["en-AU", "English (AU)"],
    ["de-DE", "German"], ["fr-FR", "French"], ["ja-JP", "Japanese"],
  ];
  const VOLUMES = ["Mute", "Low", "Medium low", "Medium", "Medium high", "High"];

  let S = null;
  let started = false;

  /* ---------- page helpers ---------- */

  const $ = (id) => document.getElementById(id);
  function mk(tag, props = {}, kids = []) {
    const e = document.createElement(tag);
    Object.assign(e, props);
    kids.forEach((k) => e.appendChild(typeof k === "string" ? document.createTextNode(k) : k));
    return e;
  }
  const btn = (text, onclick, cls = "primary") => mk("button", { type: "button", textContent: text, onclick, className: "btn " + cls });
  const big = (text, onclick) => btn(text, onclick, "primary big");
  const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
  function timeout(p, ms, what) {
    return Promise.race([p, new Promise((_, rej) => setTimeout(() => rej(new Error(what + " timed out")), ms))]);
  }
  const mb = (n) => (n / 1048576).toFixed(0) + " MB";
  // a box with what to do with the robot
  const todo = (...lines) => mk("ol", { className: "bs-do" }, lines.map((l) => mk("li", { textContent: l })));
  const field = (label, input) => mk("label", { className: "bs-field" }, [mk("span", { textContent: label }), input]);

  function renderSteps() {
    const list = $("bsSteps");
    list.innerHTML = "";
    for (const [id, label] of STEPS) {
      const st = S.steps[id] || { state: "todo", note: "" };
      const icon = { todo: "○", active: "▶", done: "✓", skip: "–", fail: "✗" }[st.state];
      const li = mk("li", { className: "ws-step ws-" + st.state }, [
        mk("b", { textContent: icon + " " + label }),
        mk("span", { className: "hint", textContent: st.note || "" }),
      ]);
      if (st.state === "active" || st.state === "fail") li.setAttribute("aria-current", "step");
      list.appendChild(li);
    }
  }
  function step(id, state, note = "") {
    S.steps[id] = { state, note };
    renderSteps();
  }
  function panel(...items) {
    const p = $("bsPanel");
    p.innerHTML = "";
    for (const i of items) p.appendChild(typeof i === "string" ? mk("p", { textContent: i }) : i);
    return p;
  }
  function progress(label, frac, detail = "") {
    const bar = mk("progress", { max: 1, value: frac || 0 });
    if (frac == null) bar.removeAttribute("value");
    panel(mk("p", { className: "bs-now", textContent: label }), bar, mk("p", { className: "hint", textContent: detail }),
      mk("p", { className: "hint", textContent: "Keep this page open and the robot on his charger." }));
  }
  // an error with what to try next
  function fail(id, msg, tips, retry, retryLabel = "Try again") {
    step(id, "fail");
    const items = [mk("p", { className: "bs-err", textContent: msg })];
    if (tips && tips.length) items.push(mk("p", { className: "hint", textContent: "What to try:" }), todo(...tips));
    const row = mk("div", { className: "row" });
    if (retry) row.appendChild(big(retryLabel, retry));
    row.appendChild(btn("Start over", startOver, ""));
    items.push(row);
    panel(...items);
  }

  /* ---------- robot software ---------- */

  const versionNums = (v) => (v || "").match(/\d+\.\d+\.\d+(\.\d+)?/g) || [];
  // recovery mode reports 0.9.x (whole version numbers, so 3.0.9.36 or 1.0.9 don't match)
  const isRecovery = (v) => versionNums(v).some((n) => n.startsWith("0.9.0") || n.startsWith("0.9.3"));
  const isDev = (v) => /ankidev|Unlock/.test(v || "");
  // WallyOS robot software is 3.0.2.<N>d with N above 100 (WireOS stops at 3.0.2.36d)
  function wallyBuild(v) {
    for (const n of versionNums(v)) {
      const m = n.match(/^3\.0\.2\.(\d+)$/);
      if (m && Number(m[1]) > 100) return Number(m[1]);
    }
    return 0;
  }

  // from WallyOS 1.3.9 (3.0.2.127d) a robot takes wire-pod's address together with the session key
  const TAKES_ADDRESS = 127;

  /* ---------- loading the Bluetooth code ---------- */

  let libs = null;
  function loadLibs() {
    if (libs) return libs;
    const script = (src) => new Promise((resolve, reject) => {
      const s = mk("script", { src, async: true });
      s.onload = resolve;
      s.onerror = () => reject(new Error("couldn't load " + src));
      document.head.appendChild(s);
    });
    const sodium = new Promise((resolve) => (window.sodium = { onload: resolve }));
    libs = Promise.all([script("js/rts.js"), script("js/sodium.js").then(() => timeout(sodium, 20000, "Loading the encryption code"))])
      .then(([, s]) => s)
      .catch((e) => { libs = null; throw e; });
    return libs;
  }

  /* ---------- Bluetooth ---------- */

  const noSessions = { getSession: () => null, getKeys: () => null, deleteSession() {}, setSession() {}, setKeys() {}, save() {} };
  const PAIR_TIPS = [
    "Put him on the charger.",
    "Double-press the button on his back: a key code (PIN) shows on his screen.",
    "Keep this computer within a few metres of him, then press Pair again.",
  ];

  function disconnect() {
    S.expectDrop = true;
    try { S.vb && S.vb.tryDisconnect(); } catch (e) {}
  }

  function pairIntro(why) {
    step("pair", "active", why ? "pair again" : "");
    const items = [];
    if (why) items.push(mk("p", { textContent: why }));
    items.push(mk("p", { className: "bs-now", textContent: "Get the robot ready to pair:" }),
      todo("Put him on his charger and leave him there until the end.",
        "Double-press the button on his back. A key code (PIN) appears on his screen.",
        "Press Pair, then pick him in the browser's list (named Vector and four letters or digits)."),
      big("Pair", pair));
    panel(...items);
  }

  // called from a button click (the browser only shows its robot list after a click)
  function pair() {
    step("pair", "active");
    panel(mk("p", { className: "bs-now", textContent: "Pick your robot in the browser's list." }),
      mk("p", { className: "hint", textContent: "He is called Vector and four letters or digits, for example Vector A1B2." }));
    let device;
    navigator.bluetooth.requestDevice({ filters: [{ services: [0xfee3] }] })
      .then((d) => {
        device = d;
        progress("Connecting to " + (d.name || "the robot") + "...", null);
        return loadLibs().then((sodium) => openWithRetry(d, sodium));
      })
      .then(askPin)
      .catch((e) => {
        if (e && e.name === "NotFoundError") {
          return fail("pair", "No robot was picked.", ["Make sure his screen shows a key code (double-press his back button).",
            "If he isn't in the list, move this computer closer and check Bluetooth is on."], pair, "Pair");
        }
        disconnect();
        fail("pair", (e && e.message) || "Couldn't connect to the robot.", PAIR_TIPS, pair, "Pair again");
      });
  }

  // Bluetooth often drops right after connecting, mostly on phones: try again before giving up. A drop
  // also ends the robot's pairing mode; pressing his button again makes him reconnect as a new try.
  async function openWithRetry(device, sodium) {
    const session = S;
    for (let n = 1; ; n++) {
      try {
        return await openRobot(device, sodium);
      } catch (e) {
        if (S !== session || !e.dropped || n >= 4) throw e;
        disconnect();
        progress("The Bluetooth connection dropped. Trying again...", null,
          "If no key code shows on his screen, double-press his back button and wait.");
        await new Promise((r) => setTimeout(r, 1500));
        if (S !== session) throw e;
      }
    }
  }

  function dropError(msg) {
    return Object.assign(new Error(msg), { dropped: true });
  }

  function openRobot(device, sodium) {
    return new Promise((resolve, reject) => {
      const R = window.VectorRts;
      if (S.vb) clearInterval(S.vb.tickInterval);
      if (S.rts) { S.rts.cleanup(); S.rts = null; }
      const vb = new R.VectorBluetooth();
      S.vb = vb;
      S.expectDrop = false;
      vb.bleName = device.name;
      vb.bleDevice = device;
      device.addEventListener("gattserverdisconnected", () => { if (S.vb === vb) onDropped(); }, { once: true });
      const t = setTimeout(() => reject(new Error("The robot didn't answer.")), 25000);
      S.onDropped = () => { clearTimeout(t); reject(dropError("The Bluetooth connection dropped.")); };
      vb.onReceive({
        receive(data) {
          if (!(data[0] == 1 && data.length == 5)) return;
          const v = R.IntBuffer.BufferToUInt32(data.slice(1));
          const H = R.handlers[v];
          if (!H) { clearTimeout(t); reject(new Error("This robot speaks an unknown Bluetooth version (" + v + ").")); return; }
          if (S.rts) S.rts.cleanup();
          const rts = new H(vb, sodium, noSessions);
          S.rts = rts;
          S.version = v;
          rts.onReadyForPin(() => { clearTimeout(t); S.onDropped = null; resolve(rts); });
          rts.onEncryptedConnection(() => S.onEncrypted && S.onEncrypted());
          rts.onOtaProgress((p) => S.onOta && S.onOta(p));
          vb.send([1].concat(R.IntBuffer.Int32ToLE(v)));
        },
      });
      device.gatt.connect().then(() => vb.connectToDevice(device)).catch((e) => { clearTimeout(t); reject(dropError("Bluetooth connection failed: " + e.message)); });
    });
  }

  function onDropped() {
    const h = S.onDropped;
    S.onDropped = null;
    if (h) return h();
    if (S.expectDrop) return;
    step("pair", "fail", "connection lost");
    panel(mk("p", { className: "bs-err", textContent: "The Bluetooth connection to the robot was lost." }),
      todo("Double-press his back button so the key code shows again.", "Press Pair again. Steps that are done are skipped."),
      big("Pair again", pair));
  }

  function askPin(rts) {
    const pin = mk("input", { className: "field bs-pin", type: "text", inputMode: "numeric", maxLength: 6, autocomplete: "off", placeholder: "000000", id: "bsPin" });
    const msg = mk("p", { className: "bs-err" });
    const send = () => {
      const v = pin.value.trim();
      if (!/^\d{6}$/.test(v)) { msg.textContent = "The PIN is 6 digits."; pin.focus(); return; }
      progress("Checking the PIN...", null);
      const ok = new Promise((resolve, reject) => {
        S.onEncrypted = resolve;
        S.onDropped = () => reject(new Error("Wrong PIN, or the robot stopped pairing."));
      });
      rts.enterPin(v);
      timeout(ok, 20000, "The PIN check")
        .catch((e) => { throw /timed out/.test(e.message) ? new Error("The robot didn't accept the PIN.") : e; })
        .then(() => { S.onDropped = null; step("pair", "done", S.vb.bleName || ""); return afterPair(); })
        .catch((e) => {
          S.onDropped = null;
          disconnect();
          fail("pair", e.message, ["Double-press his back button for a new key code.", "Pair again and type the new PIN."], pair, "Pair again");
        });
    };
    pin.onkeydown = (e) => { if (e.key === "Enter") send(); };
    panel(mk("p", { className: "bs-now", textContent: "Type the PIN shown on the robot's screen." }),
      field("PIN (6 digits)", pin), msg, big("Continue", send));
    pin.focus();
  }

  const status = () => timeout(S.rts.doStatus(), 15000, "Reading the robot's status").then((m) => m.value);

  /* ---------- after every pairing: check and carry on ---------- */

  async function afterPair() {
    try {
      progress("Asking the robot what he runs...", null);
      S.robot = await status();
      if (S.robot.esn) S.esn = String(S.robot.esn).toLowerCase();
    } catch (e) {
      return fail("pair", "Couldn't read the robot's status: " + e.message, PAIR_TIPS, pair, "Pair again");
    }
    const st = S.robot;
    // a locked robot on its normal software has to go to recovery mode first: no need to ask for Wi-Fi yet
    if (!isRecovery(st.version) && !isDev(st.version)) return decide();
    if (st.wifiState == 1 || st.wifiState == 2) {
      step("wifi", "done", window.VectorRts.RtsCliUtil.convertHexToStr(st.wifiSsidHex || "") || "connected");
      return decide();
    }
    wifiScan();
  }

  function decide() {
    const v = S.robot.version || "";
    const rec = isRecovery(v), dev = isDev(v);
    if (!rec && !dev) {
      // locked robot on its normal software: unlocking only works from recovery mode
      step("unlock", "active", "needs recovery mode");
      disconnect();
      return panel(
        mk("p", { textContent: "This robot runs locked software. He can be unlocked, but only from recovery mode." }),
        mk("p", { className: "bs-now", textContent: "Put him in recovery mode:" }),
        todo("Keep him on the charger.",
          "Hold the button on his back for about 15 seconds, until his back lights turn dark blue and he restarts.",
          "When his screen shows the pairing screen, press Pair again."),
        big("Pair again", pair));
    }
    if (rec && !dev) return unlockOffer();
    if (!S.steps.unlock || S.steps.unlock.state === "todo") step("unlock", "skip", "not needed");
    const have = wallyBuild(v);
    const want = S.latest ? wallyBuild(S.latest.robot_version) : 0;
    if (have && (!want || have >= want)) {
      if (!S.steps.install || S.steps.install.state !== "done") step("install", "skip", "newest WallyOS already");
      return connectPod();
    }
    have ? install() : freshOffer();
  }

  // other firmware on the robot: WallyOS starts him fresh (the robot clears its data once, on his first WallyOS start)
  function freshOffer() {
    step("install", "active");
    panel(
      mk("p", { textContent: "This robot runs other firmware. WallyOS starts him fresh: his name, the faces he knows, photos and settings from it are cleared. " +
        "Wi-Fi and wire-pod stay, and this setup connects him again." }),
      mk("div", { className: "row" }, [big("Install WallyOS", install), btn("Cancel", startOver, "")]));
  }

  /* ---------- Wi-Fi ---------- */

  async function wifiScan() {
    step("wifi", "active");
    progress("The robot is looking for Wi-Fi networks...", null);
    let nets = [];
    try {
      const m = await timeout(S.rts.doWifiScan(), 30000, "The Wi-Fi scan");
      const seen = new Set();
      nets = (m.value.scanResult || [])
        .filter((n) => n.wifiSsidHex && n.wifiSsidHex !== "hidden")
        .map((n) => ({ ssid: window.VectorRts.RtsCliUtil.convertHexToStr(n.wifiSsidHex), auth: n.authType, signal: n.signalStrength }))
        .sort((a, b) => b.signal - a.signal)
        .filter((n) => n.ssid && !seen.has(n.ssid) && seen.add(n.ssid));
    } catch (e) {
      return fail("wifi", "The Wi-Fi scan failed: " + e.message, ["Keep the robot close to your Wi-Fi router.", "Scan again."], wifiScan, "Scan again");
    }
    wifiForm(nets);
  }

  function wifiForm(nets, note = "") {
    const sel = mk("select", { className: "field", id: "bsNet" });
    nets.forEach((n, i) => sel.appendChild(mk("option", { value: i, textContent: n.ssid + (n.auth === 0 ? " (open)" : "") })));
    sel.appendChild(mk("option", { value: "other", textContent: "Other network (type its name)..." }));
    const last = localStorage.getItem("bsWifi");
    const lastIdx = nets.findIndex((n) => n.ssid === last);
    if (lastIdx >= 0) sel.value = String(lastIdx);
    const other = mk("input", { className: "field", type: "text", placeholder: "Network name", autocomplete: "off", id: "bsSsid" });
    const pass = mk("input", { className: "field", type: "password", placeholder: "Wi-Fi password", autocomplete: "off", id: "bsPass" });
    const show = mk("input", { type: "checkbox", onchange: () => (pass.type = show.checked ? "text" : "password") });
    const otherWrap = field("Network name", other);
    const passWrap = mk("div", { className: "flow" }, [field("Wi-Fi password", pass), mk("label", { className: "check" }, [show, "Show the password"])]);
    const sync = () => {
      const n = nets[sel.value];
      otherWrap.classList.toggle("bs-hidden", sel.value !== "other");
      passWrap.classList.toggle("bs-hidden", !!n && n.auth === 0);
    };
    sel.onchange = sync;
    sync();
    const msg = mk("p", { className: "bs-err", textContent: note });
    const go = async () => {
      const n = nets[sel.value];
      const ssid = n ? n.ssid : other.value.trim();
      const auth = n ? n.auth : 6;
      if (!ssid) { msg.textContent = "Type the network name."; other.focus(); return; }
      progress("Connecting the robot to " + ssid + "...", null, "This takes up to a minute.");
      try {
        const m = await timeout(S.rts.doWifiConnect(ssid, auth === 0 ? "" : pass.value, auth, 15), 45000, "Connecting to Wi-Fi");
        if (m.value.wifiState == 1 || m.value.wifiState == 2) {
          localStorage.setItem("bsWifi", ssid);
          step("wifi", "done", ssid);
          S.robot = await status().catch(() => S.robot);
          return decide();
        }
        wifiForm(nets, "The robot couldn't join " + ssid + ". Check the password (it is case-sensitive) and that the network is 2.4 GHz.");
      } catch (e) {
        fail("wifi", "Connecting to Wi-Fi failed: " + e.message, ["Check the password.", "The robot needs a 2.4 GHz network.", "Scan again and pick the network."], wifiScan, "Scan again");
      }
    };
    pass.onkeydown = (e) => { if (e.key === "Enter") go(); };
    other.onkeydown = (e) => { if (e.key === "Enter") pass.focus(); };
    panel(mk("p", { className: "bs-now", textContent: "Pick the Wi-Fi network for the robot." }),
      mk("p", { className: "hint", textContent: "He needs a 2.4 GHz network on the same network as this wire-pod." }),
      field("Network", sel), otherWrap, passWrap, msg,
      mk("div", { className: "row" }, [big("Connect", go), btn("Scan again", wifiScan, "")]));
  }

  /* ---------- robot updates (unlock and WallyOS) ---------- */

  // one ota-start; resolves when the robot reports the download is done (he then restarts by himself)
  function otaOnce(url, label) {
    return new Promise((resolve, reject) => {
      let moved = Date.now(), lastCur = -1, done = false, frac = 0;
      const finish = (err) => {
        if (done) return;
        done = true;
        clearInterval(watch);
        S.onOta = null;
        S.onDropped = null;
        err ? reject(err) : resolve();
      };
      S.onOta = (p) => {
        const st = Number(p.status), cur = Number(p.current), exp = Number(p.expected);
        // only real progress counts: a stalled download keeps sending the same byte count
        if (cur > lastCur) { lastCur = cur; moved = Date.now(); }
        if (st === 3) return finish();
        if (st === 1 || st === 2) {
          if (exp > 0) frac = cur / exp;
          return progress(label, exp > 0 ? frac : null, exp > 0 ? `${mb(cur)} of ${mb(exp)}` : "Starting the download...");
        }
        if (st === 4) return;
        finish(new Error("the robot reported error " + st));
      };
      // the robot restarts right after a finished download, which ends the Bluetooth connection
      S.onDropped = () => (frac > 0.98 ? finish() : finish(new Error("the Bluetooth connection was lost")));
      // no progress for 2 minutes: cancel it on the robot so a new download can start
      const watch = setInterval(() => {
        if (Date.now() - moved < 120000) return;
        S.rts.doOtaCancel().catch(() => {});
        const e = new Error("the download got stuck");
        e.stalled = true;
        finish(e);
      }, 5000);
      progress(label, null, "Starting the download...");
      S.rts.doOtaStart(url).catch((m) => finish(new Error("the robot refused the download (" + ((m && m.value && m.value.status) || "?") + ")")));
    });
  }
  // otaOnce, started once more by itself if the first download stalled
  async function ota(url, label) {
    try {
      return await otaOnce(url, label);
    } catch (e) {
      if (!e.stalled) throw e;
      progress(label, null, "The download got stuck, starting it again...");
      await new Promise((r) => setTimeout(r, 10000));
      return otaOnce(url, label);
    }
  }
  const OTA_TIPS = ["Keep the robot on the charger and this computer close to him.", "Check the robot's Wi-Fi reaches the internet.", "Press Try again; the download starts over."];

  function unlockOffer() {
    step("unlock", "active");
    panel(
      mk("p", { textContent: "This robot is locked. WallyOS needs an unlocked robot, so he is unlocked first. " +
        "Unlocking takes about 7 minutes; then WallyOS is installed." }),
      mk("p", { className: "hint", textContent: "Digital Dream Labs' own app and cloud won't work while he is unlocked." }),
      mk("div", { className: "row" }, [big("Unlock this robot", unlock), btn("Cancel", startOver, "")]));
  }

  async function unlock() {
    step("unlock", "active");
    // the robot downloads over plain http
    const url = (S.latest && S.latest.unlock && S.latest.unlock.url) || MIRROR.replace("https:", "http:") + "/unlock/Unlock-Prod.ota";
    try {
      await ota(url, "Downloading the unlock...");
    } catch (e) {
      return fail("unlock", "The unlock didn't work: " + e.message + ".", OTA_TIPS, unlock);
    }
    step("unlock", "done", "unlocked");
    waitForRestart("The unlock was downloaded. The robot installs it and restarts, which takes a few minutes.");
  }

  async function install() {
    step("install", "active");
    if (!S.latest) {
      try { await loadLatest(); } catch (e) {
        return fail("install", "The newest WallyOS couldn't be looked up (" + e.message + ").", ["Check this computer's internet connection.", "Press Try again."], install);
      }
    }
    const L = S.latest;
    try {
      await ota(L.url, `Downloading WallyOS ${L.version}...`);
    } catch (e) {
      return fail("install", "Installing WallyOS didn't work: " + e.message + ".", OTA_TIPS, install);
    }
    step("install", "done", "WallyOS " + L.version);
    waitForRestart("WallyOS was downloaded and installed. The robot restarts into WallyOS, which takes a few minutes.");
  }

  function waitForRestart(why) {
    S.expectDrop = true;
    disconnect();
    step("pair", "active", "pair again");
    panel(mk("p", { textContent: why }),
      mk("p", { className: "bs-now", textContent: "When he is back:" }),
      todo("Wait until his face is back (or the pairing screen shows by itself).",
        "Double-press the button on his back so a key code shows.",
        "Press Pair again. Steps that are done are skipped."),
      big("Pair again", pair));
  }

  /* ---------- this wire-pod ---------- */

  async function connectPod() {
    step("pod", "active");
    if (!S.rts.doAnkiAuth) {
      return fail("pod", "This robot can't be connected in his current mode.", ["Wait until he has fully restarted.", "Double-press his back button and pair again."], pair, "Pair again");
    }
    if (!S.server) S.server = await fetch("/api-wallyos/server_info", { cache: "no-store" }).then((r) => r.json()).catch(() => ({}));
    const ipMode = S.server.epconfig === false;
    // tell him where this wire-pod is; he gets its certificate himself and remembers both
    const address = wallyBuild(S.robot && S.robot.version) >= TAKES_ADDRESS ? (ipMode ? S.server.address : "escapepod.local") : "";
    // older software in IP mode: wire-pod copies its address and certificate over SSH first
    if (ipMode && !S.podCopied && (!address || S.addressFailed)) return podCopyOffer();
    let guid = "", last = "";
    const how = ipMode
      ? "The robot connects to this wire-pod at " + (S.podCopied || !address ? "the address wire-pod gave him." : address + ".")
      : "The robot finds this wire-pod by the name it announces in your network (escapepod.local).";
    for (let i = 0; i < 5 && !guid; i++) {
      progress(i ? `Looking for this wire-pod again (${i + 1} of 5)...` : "Connecting the robot to this wire-pod...", null, how);
      try {
        // with a name he may know already, every second try leaves the address out
        const withAddress = address && !S.podCopied && (ipMode || i % 2 === 0);
        const m = await timeout(S.rts.doAnkiAuth(WIREPOD_KEY + (withAddress ? "@" + address : "")), 40000, "Connecting to wire-pod");
        if (m.value.success) guid = m.value.clientTokenGuid;
        else last = "status " + m.value.statusCode;
      } catch (e) {
        last = e.message;
      }
      if (!guid) await sleep(5000);
    }
    if (!guid) {
      S.addressFailed = !!address && ipMode;
      const tips = ["Check the robot and this wire-pod are on the same network.", "Restart wire-pod (Updates & look), wait a minute, then press Try again."];
      if (S.server.epconfig !== false) tips.push("Some routers block names like escapepod.local. This wire-pod then has to use its IP address instead.");
      return fail("pod", "The robot couldn't reach this wire-pod (" + last + ").", tips, connectPod);
    }
    step("pod", "done", location.host);
    progress("Finishing the robot's first-time setup...", null);
    const tz = Intl.DateTimeFormat().resolvedOptions().timeZone;
    const sdk = (path, body) => timeout(S.rts.doSdk(guid, "1", path, JSON.stringify(body)), 20000, path).catch(() => null);
    if (tz) await sdk("/v1/update_settings", { settings: { time_zone: tz } });
    await sdk("/v1/send_onboarding_input", { onboarding_mark_complete_and_exit: {} });
    S.expectDrop = true;
    disconnect();
    settings();
  }

  function podCopyOffer() {
    panel(mk("p", { textContent: "This wire-pod uses a fixed address (IP mode), so it copies its address and certificate to the robot over your network. He restarts afterwards and is paired once more." }),
      big("Copy this wire-pod's address to the robot", () => podCopy()));
  }

  async function podCopy(key) {
    step("pod", "active", "copying address");
    progress("Asking the robot for his network address...", null);
    let ip = "";
    try {
      const m = await timeout(S.rts.doWifiIp(), 15000, "Reading his address");
      if (m.value.hasIpV4) ip = Array.from(m.value.ipV4).join(".");
    } catch (e) {}
    if (!ip || ip === "0.0.0.0") return fail("pod", "The robot didn't tell his network address.", ["Check he is on Wi-Fi.", "Pair again."], pair, "Pair again");
    S.ip = ip;
    const f = new FormData();
    f.append("ip", ip);
    if (key) f.append("key", key);
    progress("wire-pod is copying its address to the robot (" + ip + ")...", null);
    const r = await fetch("/api-ssh/setup", { method: "POST", body: f }).then((x) => x.text()).catch((e) => "error: " + e.message);
    if (!r.includes("running")) return fail("pod", "wire-pod couldn't start copying: " + r.replace(/^error:?\s*/, ""), ["Check the robot is unlocked and on the same network.", "Press Try again."], () => podCopy(key));
    for (let i = 0; i < 600; i++) {
      await sleep(1000);
      const s = await fetch("/api-ssh/get_setup_status", { cache: "no-store" }).then((x) => x.text()).catch(() => "");
      if (s.includes("done")) {
        S.podCopied = true;
        return waitForRestart("wire-pod's address was copied and the robot restarts into setup mode.");
      }
      if (s.includes("ssh key rejected")) return askKey();
      if (s.includes("error")) return fail("pod", "Copying wire-pod's address failed: " + s, ["Check the robot is on and on Wi-Fi.", "Press Try again."], () => podCopy(key));
      if (s && !s.startsWith("not running")) progress(s, null, "Robot " + ip);
    }
    fail("pod", "Copying wire-pod's address took too long.", ["Press Try again."], () => podCopy(key));
  }

  function askKey() {
    const file = mk("input", { type: "file" });
    panel(mk("p", { textContent: "The robot didn't take the standard SSH key. Choose his own SSH key file to continue." }),
      field("SSH key file", file),
      big("Continue", () => { if (file.files[0]) podCopy(file.files[0]); }));
  }

  /* ---------- name and settings (through this wire-pod) ---------- */

  async function settings() {
    step("settings", "active");
    progress("Waiting for the robot to show up in this wire-pod...", null, "This takes up to a minute after his setup.");
    let seen = false;
    for (let i = 0; i < 30 && !seen && S.esn; i++) {
      const list = await fetch("/api-sdk/get_active_bots", { cache: "no-store" }).then((r) => r.json()).catch(() => []);
      seen = (list || []).some((b) => String(b.esn).toLowerCase() === S.esn && b.active !== false);
      if (!seen) await sleep(4000);
    }
    if (!seen) {
      step("settings", "fail", "robot not seen yet");
      return panel(mk("p", { className: "bs-err", textContent: "The robot is set up, but he hasn't shown up in this wire-pod yet." }),
        todo("Wait a minute; he may still be starting.", "Press Try again, or skip: his settings are also on his page under Robots."),
        mk("div", { className: "row" }, [big("Try again", settings), btn("Skip", () => ready(false), "")]));
    }
    const tzNow = Intl.DateTimeFormat().resolvedOptions().timeZone || "";
    const srv = S.server || {};
    const nav = navigator.language || "en-US";
    const codes = LOCALES.map((l) => l[0]);
    const locale = codes.includes(srv.language) ? srv.language : codes.find((c) => c === nav) || codes.find((c) => c.slice(0, 2) === nav.slice(0, 2)) || "en-US";
    const unit = (srv.unit || "").toUpperCase();
    let h12 = true;
    try { h12 = new Intl.DateTimeFormat(nav, { hour: "numeric" }).resolvedOptions().hour12 !== false; } catch (e) {}

    const name = mk("input", { className: "field", type: "text", maxLength: 32, placeholder: "e.g. Robo", autocomplete: "off", id: "bsName" });
    const sel = (opts, cur) => {
      const s = mk("select", { className: "field" });
      opts.forEach(([v, n]) => s.appendChild(mk("option", { value: v, textContent: n, selected: v === cur })));
      return s;
    };
    const zones = Intl.supportedValuesOf ? Intl.supportedValuesOf("timeZone") : [tzNow];
    const tz = sel(zones.map((z) => [z, z]), tzNow);
    const loc = sel(LOCALES, locale);
    const temp = sel([["c", "Celsius"], ["f", "Fahrenheit"]], (unit ? unit === "F" : locale === "en-US") ? "f" : "c");
    const clock = sel([["12", "12-hour clock"], ["24", "24-hour clock"]], h12 ? "12" : "24");
    const vol = sel(VOLUMES.map((n, i) => [String(i), n]), "3");
    const place = mk("input", { className: "field", type: "text", placeholder: "City, Country", autocomplete: "off", id: "bsPlace" });
    const msg = mk("p", { className: "hint" });
    const apply = async () => {
      const serial = encodeURIComponent(S.esn);
      const calls = [];
      if (name.value.trim()) calls.push(["name", `/api-sdk/set_bot_name?serial=${serial}&name=${encodeURIComponent(name.value.trim())}`, "POST"]);
      calls.push(["time zone", `/api-sdk/timezone?serial=${serial}&timezone=${encodeURIComponent(tz.value)}`],
        ["language", `/api-sdk/locale?serial=${serial}&locale=${encodeURIComponent(loc.value)}`],
        ["temperature unit", `/api-sdk/${temp.value === "f" ? "temp_f" : "temp_c"}?serial=${serial}`],
        ["clock", `/api-sdk/${clock.value === "24" ? "time_format_24" : "time_format_12"}?serial=${serial}`],
        ["volume", `/api-sdk/volume?serial=${serial}&volume=${vol.value}`]);
      if (place.value.trim()) calls.push(["location", `/api-sdk/location?serial=${serial}&location=${encodeURIComponent(place.value.trim())}`]);
      const failed = [];
      for (const [what, url, method] of calls) {
        progress(`Setting the ${what}...`, null);
        let ok = false;
        // the robot's SDK connection can take a moment to come up right after setup
        for (let i = 0; i < 6 && !ok; i++) {
          const r = await fetch(url, { method: method || "GET", cache: "no-store" }).then((x) => x.text()).catch(() => "error");
          ok = /^(done|success)/.test(r.trim());
          if (!ok) await sleep(5000);
        }
        if (!ok) failed.push(what);
      }
      if (failed.length) {
        step("settings", "fail");
        return panel(mk("p", { className: "bs-err", textContent: "These couldn't be set: " + failed.join(", ") + "." }),
          todo("He may still be starting up: wait a minute and press Try again.", "Or skip: they are also on his page under Robots."),
          mk("div", { className: "row" }, [big("Try again", apply), btn("Skip", () => ready(false), "")]));
      }
      step("settings", "done");
      ready(true);
    };
    place.onkeydown = name.onkeydown = (e) => { if (e.key === "Enter") apply(); };
    panel(mk("p", { className: "bs-now", textContent: "Last step: his name and settings." }),
      mk("p", { className: "hint", textContent: "Filled in from this wire-pod and this browser. All of these can be changed later on his page." }),
      mk("div", { className: "form" }, [
        field("Name shown in wire-pod (optional)", name), field("Time zone", tz), field("Language", loc),
        field("Temperature", temp), field("Clock", clock), field("Volume", vol), field("Location for weather (optional)", place),
      ]),
      msg,
      mk("div", { className: "row" }, [big("Save and finish", apply), btn("Skip", () => ready(false), "")]));
    name.focus();
  }

  function ready(saved) {
    if (!saved) step("settings", "skip");
    step("ready", "done");
    const items = [mk("p", { className: "bs-now", textContent: "All done. The robot runs WallyOS and is connected to this wire-pod." }),
      mk("p", { className: "hint", textContent: "He keeps himself up to date with new WallyOS releases. He can leave the charger now." })];
    const row = mk("div", { className: "row" });
    if (S.esn) row.appendChild(mk("a", { className: "btn primary big", href: "#robot/" + encodeURIComponent(S.esn), textContent: "Open his settings" }));
    row.appendChild(btn("Set up another robot", startOver, ""));
    items.push(row);
    panel(...items);
  }

  /* ---------- start ---------- */

  async function loadLatest() {
    const r = await fetch(MIRROR + "/latest.json", { cache: "no-store" });
    if (!r.ok) throw new Error("HTTP " + r.status);
    S.latest = await r.json();
    return S.latest;
  }

  function startOver() {
    if (S) { S.expectDrop = true; disconnect(); }
    S = { steps: {}, latest: S && S.latest, server: S && S.server, vb: null, rts: null, robot: null, esn: "", expectDrop: false, podCopied: false, addressFailed: false };
    renderSteps();
    intro();
  }

  function intro() {
    const note = mk("p", { className: "hint", textContent: S.latest ? `Newest WallyOS: ${S.latest.version} (${mb(S.latest.size)}).` : "Looking up the newest WallyOS..." });
    const startBtn = big("Start setup", () => pairIntro());
    panel(mk("p", { className: "bs-now", textContent: "Before you start:" }),
      todo("Put the robot on his charger and keep him there until the end.",
        "Keep this computer or phone near him, with Bluetooth on.",
        "It takes about 20 minutes. Locked robots are unlocked first; robots on the newest WallyOS skip the install."),
      startBtn, note,
      mk("p", { className: "hint" }, ["Bluetooth code from Digital Dream Labs' vector-web-setup; unlock by Froggitti and kercre123. ",
        mk("a", { href: "js/THIRD-PARTY.txt", target: "_blank", rel: "noopener", textContent: "Licences" })]));
    if (!S.latest) {
      loadLatest()
        .then((L) => (note.textContent = `Newest WallyOS: ${L.version} (${mb(L.size)}).`))
        .catch((e) => (note.textContent = "Couldn't look up the newest WallyOS (" + e.message + "). Robots that already run it can still be set up."));
    }
    if (navigator.bluetooth.getAvailability) {
      navigator.bluetooth.getAvailability().then((ok) => {
        if (!ok) note.textContent = "This device has no Bluetooth, or it is turned off. Turn it on (or use another computer or an Android phone), then reload this page.";
      }).catch(() => {});
    }
  }

  function fallback() {
    $("bsStepsCard").classList.add("bs-hidden");
    $("bsPanel").closest(".card").classList.add("wide");
    const why = !window.isSecureContext
      ? "This page is open over plain http, so the browser doesn't allow Bluetooth here."
      : "This browser can't use Bluetooth (Safari, Firefox and browsers on iPhone or iPad can't).";
    panel(mk("p", { className: "bs-now", textContent: "Bluetooth works in Chrome or Edge when this page is opened over https; or use the setup page." }),
      mk("p", { className: "hint", textContent: why }),
      mk("a", { className: "btn primary big", href: SETUP_PAGE, target: "_blank", rel: "noopener", textContent: "Open the setup page" }),
      mk("p", { className: "hint", textContent: "The setup page does the same steps and connects the robot to the wire-pod in your network." }));
  }

  // wire-pod's phone app: the setup runs in Chrome on that phone
  function phoneFallback() {
    const here = ["localhost", "127.0.0.1"].includes(location.hostname);
    panel(mk("p", { className: "bs-now", textContent: here ? "Open this page in Chrome." : "Set the robot up on the phone that runs wire-pod." }),
      todo(...(here
        ? ["Open Chrome on this phone. Other browsers can't use Bluetooth here.", "Go to http://localhost:" + (location.port || "80") + " and open Set up a new robot."]
        : ["Open the wire-pod app on that phone.", "Tap Open wire-pod, then Set up a new robot."])));
  }

  // wire-pod's own Bluetooth (wallyos.js) only when this machine has a working adapter
  let serverBle = null;
  function checkServerBle() {
    if (serverBle !== null) return;
    serverBle = false;
    fetch("/api-ble/init", { cache: "no-store" }).then((r) => r.text()).then((t) => {
      serverBle = t.includes("success");
      $("serverBleWrap").classList.toggle("bs-hidden", !serverBle);
    }).catch(() => {});
  }

  window.bsShow = function () {
    checkServerBle();
    if (started) return;
    started = true;
    if (!(window.isSecureContext && navigator.bluetooth)) {
      fallback();
      fetch("/api-wallyos/server_info", { cache: "no-store" }).then((r) => r.json()).then((i) => i.platform === "android" && phoneFallback()).catch(() => {});
      return;
    }
    startOver();
  };
})();
