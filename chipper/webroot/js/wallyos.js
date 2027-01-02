// "Set up WallyOS": one guided flow that pairs the robot, puts it on Wi-Fi, installs the newest
// WallyOS when needed, connects and activates it with this wire-pod and applies basic settings.
// Every step can be run again: after a reboot/re-pair the flow re-checks and skips what is done.

const wsSteps = [
  ["connect", "Connect to the robot"],
  ["wifi", "Wi-Fi"],
  ["check", "Check the robot's software"],
  ["unlock", "Unlock (locked robots only)"],
  ["install", "Install WallyOS"],
  ["pod", "Point the robot at this wire-pod"],
  ["activate", "Activate"],
  ["settings", "Robot settings"],
];
const wsLocales = [
  ["en-US", "English (US)"], ["en-GB", "English (GB)"], ["en-AU", "English (AU)"],
  ["de-DE", "German"], ["fr-FR", "French"], ["ja-JP", "Japanese"],
];
const wallySetupPage = "https://wallyos-count.pc5-results.workers.dev/setup/";
const wsVolumes = ["Mute", "Low", "Medium low", "Medium", "Medium high", "High"];
const wsRecoveryText = [
  "This robot runs locked production software. wire-pod can unlock it, but only from recovery mode:",
  "1. Put the robot on the charger.",
  "2. Hold the button for about 15 seconds, until the lights on his back turn dark blue and he restarts.",
  "3. When his screen shows the pairing screen, pair him again here.",
];

let ws = {};

function wsEl(tag, props = {}, children = []) {
  const e = document.createElement(tag);
  Object.assign(e, props);
  children.forEach((c) => e.appendChild(typeof c === "string" ? document.createTextNode(c) : c));
  return e;
}

function wsButton(text, onclick, small = false) {
  return wsEl("button", { textContent: text, onclick, className: small ? "small-button" : "" });
}

function wsSleep(ms) {
  return new Promise((r) => setTimeout(r, ms));
}

function wsText(url, opts) {
  return fetch(url, opts).then((r) => r.text());
}

function wsJSON(url, opts) {
  return wsText(url, opts).then((t) => {
    if (t.startsWith("error")) {
      throw new Error(t.replace(/^error:?\s*/, ""));
    }
    return JSON.parse(t);
  });
}

// form for the /api-wallyos and /api-ssh calls (robot IP + optional SSH key)
function wsForm(extra = {}) {
  const f = new FormData();
  f.append("ip", ws.ip || "");
  if (ws.key) {
    f.append("key", ws.key);
  }
  Object.entries(extra).forEach(([k, v]) => f.append(k, v));
  return { method: "POST", body: f };
}

function wsRenderSteps() {
  const list = document.getElementById("wallySteps");
  list.innerHTML = "";
  wsSteps.forEach(([id, label], i) => {
    const st = ws.steps[id] || { state: "todo", note: "" };
    const icon = { todo: "○", active: "▶", done: "✓", skip: "–", fail: "✗" }[st.state];
    const li = wsEl("div", { className: "ws-step ws-" + st.state }, [
      wsEl("b", { textContent: `${icon} ${i + 1}. ${label}` }),
    ]);
    if (st.note) {
      li.appendChild(wsEl("small", { className: "desc", textContent: " " + st.note }));
    }
    list.appendChild(li);
  });
}

function wsStep(id, state, note = "") {
  ws.steps[id] = { state, note };
  wsRenderSteps();
}

// the area under the step list where the current step asks for input or shows progress
function wsPanel(...children) {
  const p = document.getElementById("wallyPanel");
  p.innerHTML = "";
  children.forEach((c) => p.appendChild(typeof c === "string" ? wsEl("p", { textContent: c }) : c));
  return p;
}

function wsFail(step, msg, retry) {
  wsStep(step, "fail", "");
  const items = [msg];
  if (retry) {
    items.push(wsButton("Try again", retry));
  }
  items.push(wsButton("Start over", wallySetupStart, true));
  wsPanel(...items);
}

function wallySetupShow() {
  if (!ws.started) {
    wallySetupStart();
  }
}

function wallySetupStart() {
  clearInterval(ws.actPoll);
  clearInterval(ws.poll);
  ws = { started: true, steps: {}, mode: "", key: null };
  wsRenderSteps();
  wsPanel("Checking what this wire-pod can do...");
  const rel = wsJSON("/api-wallyos/latest").then((r) => (ws.release = r)).catch((e) => (ws.releaseErr = e.message));
  const srv = wsJSON("/api-wallyos/server_info").then((r) => (ws.server = r)).catch(() => (ws.server = {}));
  const ble = wsText("/api-ble/init").then((r) => (ws.ble = r.includes("success"))).catch(() => (ws.ble = false));
  Promise.all([rel, srv, ble]).then(wsIntro);
}

function wsIntro() {
  const relText = ws.release
    ? `Newest WallyOS: ${ws.release.version}.`
    : `Couldn't look up the newest WallyOS release (${ws.releaseErr}). Robots that already run WallyOS can still be set up.`;
  const items = [
    wsEl("p", { textContent: relText }),
    wsEl("p", {
      textContent:
        "Works with any Vector: locked robots are unlocked first, then WallyOS is installed and the robot is connected to this wire-pod.",
    }),
  ];
  if (ws.ble) {
    items.push(
      wsEl("p", { textContent: "1. Place the robot on the charger." }),
      wsEl("p", { textContent: "2. Double press the button. A key appears on the screen." }),
      wsButton("Find robot", wsScan),
      wsEl("br"),
      wsButton("Robot is on Wi-Fi: use its IP address", wsAskIP, true)
    );
  } else {
    items.push(
      wsEl("p", {
        textContent:
          "This wire-pod machine can't use Bluetooth. Set the robot up with the WallyOS setup page below on a phone or computer " +
          "with Bluetooth (Chrome or Edge): it pairs him, puts him on Wi-Fi, installs WallyOS and connects him to wire-pod. " +
          "If he is already on Wi-Fi, you can also continue here with his IP address.",
      }),
      wsEl("a", { href: wallySetupPage, target: "_blank", textContent: wallySetupPage }),
      wsEl("br"),
      wsButton("Continue with IP address", wsAskIP)
    );
  }
  wsStep("connect", "active");
  wsPanel(...items);
}

/* ---------- Bluetooth path ---------- */

function wsReinitBLE() {
  return wsText("/api-ble/disconnect").catch(() => "")
    .then(() => wsText("/api-ble/init")).catch(() => "")
    .then((r) => {
      if (!r.includes("success")) {
        throw new Error("Bluetooth couldn't be started on this machine (" + r + ").");
      }
    });
}

function wsScan(note = "") {
  ws.mode = "ble";
  wsStep("connect", "active", "Bluetooth");
  wsPanel("Scanning for robots...");
  wsJSON("/api-ble/scan", { method: "POST" })
    .then((robots) => {
      const items = [];
      if (note) {
        items.push(note);
      }
      if (robots.length === 0) {
        items.push("No robots found. Make sure the robot shows a key on its screen (double press the button), then scan again.");
      } else {
        items.push("Pick your robot (named Vector or Wally and four characters):");
        robots.forEach((r) => items.push(wsButton(r.name || r.address, () => wsConnect(r.id))));
      }
      items.push(wsEl("br"), wsButton("Scan again", () => wsReinitBLE().then(() => wsScan()).catch((e) => wsFail("connect", e.message, () => wsScan())), true));
      wsPanel(...items);
    })
    .catch(() => {
      wsPanel("Scan failed, restarting Bluetooth...");
      wsReinitBLE().then(() => wsScan()).catch((e) => wsFail("connect", e.message, wallySetupStart));
    });
}

function wsConnect(id) {
  wsPanel("Connecting...");
  wsText(`/api-ble/connect?id=${encodeURIComponent(id)}`)
    .then((r) => {
      if (!r.includes("success")) {
        throw new Error(r);
      }
      const pin = wsEl("input", { type: "text", className: "pin-input", placeholder: "PIN", maxLength: 6, inputMode: "numeric", autocomplete: "off" });
      const send = () => wsSendPin(pin.value.trim());
      pin.onkeydown = (e) => { if (e.key === "Enter") send(); };
      wsPanel("Enter the PIN shown on the robot's screen.", pin, wsEl("br"), wsButton("Send PIN", send));
      pin.focus();
    })
    .catch(() => {
      wsPanel("Couldn't connect, restarting Bluetooth...");
      wsReinitBLE().then(() => wsScan("Connecting failed. Make sure the robot still shows its key and try again."))
        .catch((e) => wsFail("connect", e.message, wallySetupStart));
    });
}

function wsSendPin(pin) {
  wsPanel("Checking the PIN...");
  wsText("/api-ble/send_pin?pin=" + encodeURIComponent(pin))
    .then((r) => {
      if (r.includes("incorrect pin") || r.includes("length of pin")) {
        wsReinitBLE().then(() => wsScan("Wrong PIN. Double press the button for a new key and pick the robot again."));
        return;
      }
      if (r.startsWith("error")) {
        throw new Error(r);
      }
      wsStep("connect", "done", "Bluetooth");
      wsWifi();
    })
    .catch(() => wsReinitBLE().then(() => wsScan("Sending the PIN failed, pair again.")));
}

function wsWifi() {
  wsStep("wifi", "active");
  wsPanel("Checking Wi-Fi...");
  wsText("/api-ble/get_wifi_status")
    .then((r) => {
      if (r === "1") {
        wsStep("wifi", "done", "already connected");
        wsCheckBLE();
        return;
      }
      wsPanel("Looking for Wi-Fi networks...");
      return wsJSON("/api-ble/scan_wifi").then(wsWifiForm);
    })
    .catch((e) => wsFail("wifi", "Wi-Fi check failed: " + e.message, wsWifi));
}

function wsWifiForm(networks) {
  const seen = new Set();
  networks = networks.filter((n) => n.ssid && !seen.has(n.ssid) && seen.add(n.ssid));
  if (networks.length === 0) {
    wsPanel("The robot found no Wi-Fi networks.", wsButton("Scan again", wsWifi));
    return;
  }
  const last = localStorage.getItem("wallyos.ssid");
  const select = wsEl("select");
  networks.forEach((n, i) => select.appendChild(wsEl("option", { value: i, textContent: n.ssid + (n.authtype === 0 ? " (open)" : ""), selected: n.ssid === last })));
  const pass = wsEl("input", { type: "password", placeholder: "Wi-Fi password", autocomplete: "off" });
  const sync = () => (pass.style.display = networks[select.value].authtype === 0 ? "none" : "");
  select.onchange = sync;
  sync();
  const go = () => {
    const n = networks[select.value];
    wsPanel(`Connecting the robot to ${n.ssid}...`);
    wsText(`/api-ble/connect_wifi?ssid=${encodeURIComponent(n.ssid)}&password=${encodeURIComponent(n.authtype === 0 ? "" : pass.value)}&authType=${n.authtype}`)
      .then((r) => {
        if (!r.includes("255")) {
          wsWifiForm(networks);
          document.getElementById("wallyPanel").prepend(wsEl("p", { textContent: "That didn't work, the password is likely wrong." }));
          return;
        }
        localStorage.setItem("wallyos.ssid", n.ssid);
        wsStep("wifi", "done", n.ssid);
        wsCheckBLE();
      })
      .catch((e) => wsFail("wifi", "Wi-Fi connection failed: " + e.message, wsWifi));
  };
  pass.onkeydown = (e) => { if (e.key === "Enter") go(); };
  wsPanel("Pick the Wi-Fi network for the robot.", select, wsEl("br"), pass, wsEl("br"), wsButton("Connect", go), wsButton("Scan again", wsWifi, true));
}

function wsCheckBLE() {
  wsStep("check", "active");
  wsPanel("Asking the robot what it runs...");
  wsJSON("/api-ble/get_robot_info")
    .then((info) => {
      ws.esn = info.esn;
      ws.ip = info.ip || ws.ip;
      ws.bleStatus = info.status;
      switch (info.status) {
        case "in_recovery_dev":
          wsStep("check", "done", "dev recovery mode");
          return wsNeedInstall();
        case "in_firmware_dev":
        case "in_firmware_dev_ready":
          return wsCheckSSH();
        case "in_recovery_prod":
          wsStep("check", "done", "locked robot, recovery mode");
          return wsUnlockOffer();
        default:
          wsStep("check", "done", "locked robot");
          wsStep("unlock", "active", "needs recovery mode");
          wsText("/api-ble/disconnect").catch(() => {});
          wsPanel(...wsRecoveryText,
            wsButton("Find robot", () => wsReinitBLE().then(() => wsScan()).catch((e) => wsFail("connect", e.message, wallySetupStart))));
      }
    })
    .catch((e) => wsFail("check", "Couldn't read the robot's status: " + e.message, wsCheckBLE));
}

/* ---------- IP path ---------- */

function wsAskIP() {
  ws.mode = "ip";
  wsText("/api-ble/disconnect").catch(() => {});
  wsStep("connect", "active", "Wi-Fi / SSH");
  const ip = wsEl("input", { type: "text", className: "tinput", placeholder: "Robot IP address", value: localStorage.getItem("wallyos.ip") || "" });
  const go = () => {
    ws.ip = ip.value.trim();
    if (!ws.ip) {
      return;
    }
    localStorage.setItem("wallyos.ip", ws.ip);
    wsStep("connect", "done", ws.ip);
    wsStep("wifi", "done", "already connected");
    wsCheckSSH();
  };
  ip.onkeydown = (e) => { if (e.key === "Enter") go(); };
  wsPanel(
    "Enter the robot's IP address. It is shown on the robot's screen: put it on the charger, double press the button, then lift the arm up and down.",
    ip, wsEl("br"), wsButton("Continue", go)
  );
}

/* ---------- software check / install ---------- */

function wsCheckSSH() {
  wsStep("check", "active");
  if (!ws.ip) {
    return wsFail("check", "The robot has no IP address. Is it on Wi-Fi?", wsCheckBLE);
  }
  wsPanel("Checking the robot's software over SSH...");
  wsJSON("/api-wallyos/check", wsForm())
    .then((info) => {
      ws.esn = info.esn || ws.esn;
      ws.info = info;
      if (info.wallyos) {
        wsStep("check", "done", info.wallyos_version ? "WallyOS " + info.wallyos_version : "WallyOS");
        if (!ws.steps.unlock) {
          wsStep("unlock", "skip", "not needed");
        }
        if (!ws.steps.install || ws.steps.install.state !== "done") {
          wsStep("install", "skip", "already on WallyOS");
        }
        return wsPod();
      }
      wsStep("check", "done", "WireOS " + info.version);
      wsNeedInstall();
    })
    .catch((e) => {
      if (e.message.includes("ssh key rejected")) {
        return wsAskKey();
      }
      if (ws.mode === "ble") {
        // ssh isn't reachable, the robot itself can still be updated over Bluetooth
        wsStep("check", "done", "unlocked robot (software unknown)");
        wsPanel(
          "Couldn't reach the robot over SSH (" + e.message + "), so wire-pod can't tell if it already runs WallyOS.",
          wsButton("Install WallyOS", wsNeedInstall),
          wsEl("br"),
          wsButton("It already runs WallyOS", () => { wsStep("install", "skip", "already on WallyOS"); wsPod(); }, true)
        );
        return;
      }
      wsFail("check", "Couldn't reach the robot over SSH: " + e.message + ". Check the IP address and that the robot is unlocked and on the same network.", wsCheckSSH);
    });
}

function wsAskKey() {
  const file = wsEl("input", { type: "file" });
  wsStep("check", "active", "SSH key needed");
  wsPanel(
    "The standard dev SSH key doesn't work on this robot. Choose the robot's SSH key file to continue.",
    file, wsEl("br"),
    wsButton("Continue", () => {
      if (!file.files[0]) {
        return;
      }
      ws.key = file.files[0];
      wsCheckSSH();
    })
  );
}

/* ---------- unlocking a locked production robot ---------- */

function wsUnlockOffer() {
  wsStep("unlock", "active");
  wsPanel(
    "This robot is locked. WallyOS needs an unlocked robot, so wire-pod unlocks it first.",
    "Keep the robot on the charger the whole time. Unlocking takes about 7 minutes; after it, WallyOS is installed. " +
      "Digital Dream Labs' own app and cloud won't work while he is unlocked.",
    wsButton("Unlock this robot", wsUnlock),
    wsButton("Start over", wallySetupStart, true)
  );
}

function wsUnlock() {
  wsOTA("unlock", "unlock", "Downloading the unlock...", () => {
    wsStep("unlock", "done", "unlocked");
    wsRepair("The unlock was downloaded. The robot installs it and restarts, which takes a few minutes.");
  }, wsUnlockOffer);
}

// one Bluetooth update (url key for /api-ble/start_ota), with a progress bar until the robot has it
function wsOTA(step, key, label, done, retry, again) {
  wsProgress("Starting the download...", 0);
  wsText("/api-ble/start_ota?url=" + key)
    .then((r) => {
      if (!r.includes("success")) {
        throw new Error(r);
      }
      clearInterval(ws.poll);
      // only real progress counts: a stalled download keeps reporting the same percentage
      let best = -1, moved = Date.now();
      const t = (ws.poll = setInterval(() => {
        wsText("/api-ble/get_ota_status").then((s) => {
          const m = s.match(/([\d.]+)%/);
          const pct = m ? parseFloat(m[1]) : 0;
          if (pct > best) { best = pct; moved = Date.now(); }
          if (s.includes("complete")) {
            clearInterval(t);
            done();
          } else if (s.includes("Error")) {
            clearInterval(t);
            wsFail(step, s, retry);
          } else if (Date.now() - moved > 120000) {
            // no progress for 2 minutes: cancel it on the robot and start once more
            clearInterval(t);
            wsText("/api-ble/cancel_ota").catch(() => {});
            if (again) return wsFail(step, "The download got stuck twice.", retry);
            wsProgress("The download got stuck, starting it again...", 0);
            setTimeout(() => wsOTA(step, key, label, done, retry, true), 10000);
          } else {
            wsProgress(label, pct);
          }
        }).catch(() => {});
      }, 2000));
    })
    .catch((e) => wsFail(step, "Couldn't start the download: " + e.message, retry));
}

function wsNeedInstall() {
  if (!ws.steps.unlock) {
    wsStep("unlock", "skip", "not needed");
  }
  wsStep("install", "active");
  if (!ws.release) {
    return wsFail("install", "The newest WallyOS release couldn't be found on GitHub, so it can't be installed right now.", () => wsJSON("/api-wallyos/latest").then((r) => { ws.release = r; wsNeedInstall(); }).catch(() => {}));
  }
  const how = ws.mode === "ble" ? "over Bluetooth" : "over SSH";
  wsPanel(
    `WallyOS ${ws.release.version} (${Math.round(ws.release.size / 1048576)} MB) will be installed ${how}. Keep the robot on the charger. ` +
      "The robot downloads it, installs it and restarts, which takes about 10 minutes.",
    "Coming from other firmware, WallyOS starts him fresh: his name, the faces he knows, photos and settings from it are cleared. " +
      "Wi-Fi and wire-pod stay, and this setup connects him again.",
    wsButton("Install WallyOS", ws.mode === "ble" ? wsInstallBLE : wsInstallSSH)
  );
}

function wsProgress(label, pct) {
  const bar = wsEl("progress", { max: 100, value: pct || 0 });
  bar.style.width = "100%";
  return wsPanel(label, bar);
}

function wsInstallBLE() {
  wsOTA("install", "wallyos", "Downloading WallyOS...", () => {
    wsStep("install", "done", "WallyOS " + ws.release.version);
    wsRepair("WallyOS was downloaded. The robot now installs it and restarts, which takes a few minutes.");
  }, wsNeedInstall);
}

function wsInstallSSH() {
  wsProgress("Starting the install...", 0);
  wsText("/api-wallyos/install_ssh", wsForm())
    .then((r) => {
      if (!r.startsWith("running")) {
        throw new Error(r.replace(/^error:?\s*/, ""));
      }
      wsWaitSSHInstall(Date.now(), false);
    })
    .catch((e) => wsFail("install", "Couldn't start the install: " + e.message, wsNeedInstall));
}

function wsWaitSSHInstall(started, sawProgress) {
  const elapsed = Date.now() - started;
  if (elapsed > 30 * 60 * 1000) {
    return wsFail("install", "The robot hasn't come back after 30 minutes. Check its screen; if it shows an error code, start over.", wsCheckSSH);
  }
  const again = () => wsSleep(4000).then(() => wsWaitSSHInstall(started, sawProgress));
  wsJSON("/api-wallyos/install_status", wsForm())
    .then(async (s) => {
      if (s.state === "error") {
        return wsFail("install", "The install failed on the robot: " + s.detail, wsNeedInstall);
      }
      if (s.state === "installing") {
        sawProgress = sawProgress || s.expected > 0;
        if (s.expected > 0) {
          wsProgress("Downloading and installing WallyOS...", (100 * s.progress) / s.expected);
        } else {
          wsProgress("Waiting for the download to start...", 0);
        }
        return again();
      }
      if (s.state === "idle" && !sawProgress) {
        if (elapsed > 2 * 60 * 1000) {
          return wsFail("install", "The install didn't start on the robot.", wsNeedInstall);
        }
        return again();
      }
      // done downloading, rebooting or back up: back on the network means it can be checked
      wsProgress("The robot is restarting into WallyOS...", 100);
      if (s.state === "idle") {
        const info = await wsJSON("/api-wallyos/check", wsForm()).catch(() => null);
        if (info && info.wallyos) {
          wsStep("install", "done", "WallyOS " + (info.wallyos_version || ws.release.version));
          wsPanel("WallyOS is installed. Waiting for the robot to finish starting...");
          await wsSleep(30000);
          return wsPod();
        }
      }
      again();
    })
    .catch(again);
}

// after a restart the Bluetooth pairing is gone: the user has to put the robot back in pairing mode
function wsRepair(why) {
  wsStep("connect", "active", "pair again");
  if (ws.mode !== "ble") {
    return;
  }
  wsPanel(
    why,
    "1. Wait until the robot's face is back.",
    "2. Double press the button so the key shows again (if he restarted into recovery mode he shows it by himself).",
    "3. Pair again. Steps that are done are skipped.",
    wsButton("Find robot", () => wsReinitBLE().then(() => wsScan()).catch((e) => wsFail("connect", e.message, wallySetupStart)))
  );
}

/* ---------- wire-pod connection, activation ---------- */

function wsPod() {
  wsStep("pod", "active");
  if (ws.server && ws.server.epconfig) {
    wsStep("pod", "done", "found automatically (escape pod mode)");
    return wsActivate();
  }
  if (ws.mode === "ble" && ws.bleStatus === "in_firmware_dev_ready") {
    wsStep("pod", "done");
    return wsActivate();
  }
  wsPanel("wire-pod runs in IP mode, so its address and certificate are copied to the robot over SSH. The robot then restarts into setup mode.",
    wsButton("Copy wire-pod settings", wsPodSSH));
}

function wsPodSSH() {
  wsPanel("Starting...");
  const start = ws.mode === "ble"
    ? wsText("/api-ble/dev_ssh_setup", wsForm()).then((r) => {
        if (!r.startsWith("running")) {
          throw new Error(r);
        }
      })
    : wsText("/api-ssh/setup", wsForm()).then((r) => {
        if (!r.includes("running")) {
          throw new Error(r);
        }
      });
  start.then(() => {
    clearInterval(ws.poll);
      const t = (ws.poll = setInterval(() => {
      wsText("/api-ssh/get_setup_status").then((s) => {
        if (s.includes("done")) {
          clearInterval(t);
          ws.podDone = true;
          wsStep("pod", "done");
          if (ws.mode === "ble") {
            wsRepair("wire-pod's settings were copied and the robot restarted into setup mode.");
          } else {
            wsActivate();
          }
        } else if (s.includes("ssh key rejected")) {
          clearInterval(t);
          wsAskKey();
        } else if (s.includes("error")) {
          clearInterval(t);
          wsFail("pod", "Copying wire-pod's settings failed: " + s, wsPod);
        } else if (!s.includes("not running")) {
          wsPanel(s);
        }
      });
    }, 1000));
  }).catch((e) => wsFail("pod", "Couldn't start: " + e.message, wsPod));
}

function wsActivate() {
  wsStep("activate", "active");
  if (ws.mode === "ble") {
    wsPanel("Activating the robot with this wire-pod...");
    wsText("/api-ble/do_auth")
      .then((r) => {
        if (r.includes("error")) {
          throw new Error(r);
        }
        wsPanel("Finishing the robot's first-time setup...");
        return wsText("/api-ble/onboard?with_anim=false");
      })
      .then((r) => {
        if (r.includes("error")) {
          throw new Error(r);
        }
        wsStep("activate", "done");
        wsSettings();
      })
      .catch((e) => {
        const items = ["Activation failed (" + e.message + "). Wait 15 seconds and try again."];
        if (ws.server && ws.server.epconfig && !ws.podDone) {
          items.push(wsButton("Copy wire-pod settings over SSH first", wsPodSSH, true));
        }
        wsStep("activate", "fail");
        wsPanel(...items, wsButton("Try again", wsActivate), wsButton("Start over", wallySetupStart, true));
      });
    return;
  }
  // without Bluetooth on this machine the activation runs from a browser that has it
  wsPanel("Checking if wire-pod already knows this robot...");
  const activated = (info) =>
    (info.robots || []).filter((r) => r.activated).map((r) => r.esn.toLowerCase());
  wsJSON("/api-sdk/get_sdk_info").then(activated).catch(() => []).then((known) => {
    const esn = (ws.esn || "").toLowerCase();
    // updating the software keeps the activation; copying wire-pod's settings over SSH resets it
    if (esn && known.includes(esn) && !ws.podDone) {
      wsStep("activate", "done", "already activated");
      return wsSettings();
    }
    const items = [
      "Activation needs Bluetooth, which this wire-pod machine doesn't have. On a phone or computer with Bluetooth (Chrome), open the web setup, pair the robot and finish its setup with this wire-pod:",
      wsEl("a", { href: vectorEpodSetup, target: "_blank", textContent: vectorEpodSetup }),
      wsEl("p", { textContent: "This page continues by itself when the robot shows up in wire-pod." }),
    ];
    if (ws.ble) {
      items.push(wsButton("Pair over Bluetooth instead", () => { clearInterval(ws.actPoll); ws.mode = "ble"; wsRepair("Pair the robot to activate it."); }, true));
    }
    items.push(wsButton("It's activated, continue", () => { clearInterval(ws.actPoll); wsStep("activate", "done"); wsSettings(); }, true));
    wsPanel(...items);
    clearInterval(ws.actPoll);
    ws.actPoll = setInterval(() => {
      wsJSON("/api-sdk/get_sdk_info").then(activated).then((now) => {
        if (esn && now.includes(esn) && !known.includes(esn)) {
          clearInterval(ws.actPoll);
          wsStep("activate", "done");
          wsSettings();
        }
      }).catch(() => {});
    }, 3000);
  });
}

/* ---------- settings ---------- */

function wsDefaults() {
  const saved = JSON.parse(localStorage.getItem("wallyos.settings") || "null");
  if (saved) {
    return saved;
  }
  const codes = wsLocales.map((l) => l[0]);
  const lang = (ws.server && ws.server.language) || "";
  const nav = navigator.language || "en-US";
  let locale = codes.includes(lang) ? lang : codes.find((c) => c === nav) || codes.find((c) => c.slice(0, 2) === nav.slice(0, 2)) || "en-US";
  const unit = ((ws.server && ws.server.unit) || "").toUpperCase();
  let hour12 = true;
  try {
    hour12 = new Intl.DateTimeFormat(nav, { hour: "numeric" }).resolvedOptions().hour12 !== false;
  } catch (e) {}
  return {
    timezone: Intl.DateTimeFormat().resolvedOptions().timeZone || "",
    locale,
    fahrenheit: unit ? unit === "F" : locale === "en-US",
    clock24: !hour12,
    volume: 3,
    location: "",
  };
}

function wsSettings() {
  wsStep("settings", "active");
  const d = wsDefaults();
  const tz = wsEl("select");
  const zones = Intl.supportedValuesOf ? Intl.supportedValuesOf("timeZone") : [d.timezone];
  zones.forEach((z) => tz.appendChild(wsEl("option", { value: z, textContent: z, selected: z === d.timezone })));
  const loc = wsEl("select");
  wsLocales.forEach(([c, n]) => loc.appendChild(wsEl("option", { value: c, textContent: n, selected: c === d.locale })));
  const vol = wsEl("select");
  wsVolumes.forEach((n, i) => vol.appendChild(wsEl("option", { value: i, textContent: n, selected: i === Number(d.volume) })));
  const temp = wsEl("select");
  [["c", "Celsius"], ["f", "Fahrenheit"]].forEach(([v, n]) => temp.appendChild(wsEl("option", { value: v, textContent: n, selected: (v === "f") === d.fahrenheit })));
  const clock = wsEl("select");
  [["12", "12-hour clock"], ["24", "24-hour clock"]].forEach(([v, n]) => clock.appendChild(wsEl("option", { value: v, textContent: n, selected: (v === "24") === d.clock24 })));
  const place = wsEl("input", { type: "text", className: "tinput", placeholder: "Location for weather (optional, e.g. City, Country)", value: d.location });
  const row = (label, input) => wsEl("div", {}, [wsEl("small", { className: "desc", textContent: label }), wsEl("br"), input]);
  wsPanel(
    "Settings for the robot, prefilled from this wire-pod and this browser:",
    row("Time zone", tz), row("Language", loc), row("Temperature", temp), row("Clock", clock), row("Volume", vol), row("Location", place),
    wsButton("Apply settings", () => {
      const s = { timezone: tz.value, locale: loc.value, fahrenheit: temp.value === "f", clock24: clock.value === "24", volume: Number(vol.value), location: place.value.trim() };
      localStorage.setItem("wallyos.settings", JSON.stringify(s));
      wsApplySettings(s);
    }),
    wsButton("Skip", wsFinish, true)
  );
}

async function wsApplySettings(s) {
  const serial = encodeURIComponent(ws.esn || "");
  const calls = [
    ["time zone", `/api-sdk/timezone?serial=${serial}&timezone=${encodeURIComponent(s.timezone)}`],
    ["language", `/api-sdk/locale?serial=${serial}&locale=${encodeURIComponent(s.locale)}`],
    ["temperature unit", `/api-sdk/${s.fahrenheit ? "temp_f" : "temp_c"}?serial=${serial}`],
    ["clock", `/api-sdk/${s.clock24 ? "time_format_24" : "time_format_12"}?serial=${serial}`],
    ["volume", `/api-sdk/volume?serial=${serial}&volume=${s.volume}`],
  ];
  if (s.location) {
    calls.push(["location", `/api-sdk/location?serial=${serial}&location=${encodeURIComponent(s.location)}`]);
  }
  const failed = [];
  for (const [name, url] of calls) {
    wsPanel(`Setting the ${name}...`);
    let ok = false;
    // the robot's SDK connection can take a moment to come up right after activation
    for (let i = 0; i < 6 && !ok; i++) {
      const r = await wsText(url).catch(() => "error");
      ok = r.includes("done");
      if (!ok) {
        await wsSleep(5000);
      }
    }
    if (!ok) {
      failed.push(name);
    }
  }
  if (failed.length) {
    wsStep("settings", "fail", "");
    wsPanel(`These couldn't be set: ${failed.join(", ")}. The robot may still be starting up.`,
      wsButton("Try again", () => wsApplySettings(s)), wsButton("Skip", wsFinish, true));
    return;
  }
  wsStep("settings", "done");
  wsFinish();
}

function wsFinish() {
  if (ws.steps.settings.state !== "done") {
    wsStep("settings", "skip");
  }
  const items = ["Setup is complete. The robot runs WallyOS and is connected to this wire-pod. It keeps itself up to date with new WallyOS releases."];
  if (ws.esn) {
    items.push(wsEl("a", { href: "/#robot/" + encodeURIComponent(ws.esn), textContent: "Open the robot's settings" }), wsEl("br"));
  }
  items.push(wsButton("Set up another robot", wallySetupStart, true));
  wsPanel(...items);
}
