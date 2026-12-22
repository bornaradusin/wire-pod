function updateColor(id) {
  console.log(id);
  var body_styles = window.getComputedStyle(
    document.getElementsByTagName("body")[0]
  );
  var fgColor = body_styles.getPropertyValue("--fg-color");
  var bgColorAlt = body_styles.getPropertyValue("--gg-color-alt");

  l_id = id.replace("section", "icon");
  let elements = document.getElementsByName("icon");
  for (var i = 0; i < elements.length; i++) {
    elements[i].style.color = bgColorAlt;
  }
  var icon = document.getElementById(l_id);
  if (icon) {
    icon.style.color = fgColor;
  }
}

// WallyOS speaking volume (0 mute, 1-10). The robot can't report it, so the page remembers the last level set here (8 by default).
function setSpeechVolume(level) {
  const status = document.querySelector("#speechVolumeStatus small");
  fetch("/api-sdk/speech_volume?serial=" + esn + "&level=" + level, { method: "POST" })
    .then((r) => r.text())
    .then((t) => {
      if (t == "success") {
        localStorage.setItem("speechVolume-" + esn, level);
        status.textContent = "Set to " + level + ".";
      } else {
        status.textContent = "Couldn't set it: " + t;
      }
    })
    .catch(() => (status.textContent = "Couldn't reach wire-pod."));
}

window.addEventListener("load", () => {
  // the six choices are levels 0, 2, 4, 6, 8, 10; a level set by voice in between shows the nearest one
  let saved = parseInt(localStorage.getItem("speechVolume-" + esn) || "8");
  if (isNaN(saved)) saved = 8;
  saved = Math.min(10, Math.max(0, Math.round(saved / 2) * 2));
  const choice = document.getElementById("speech" + saved);
  if (choice) choice.checked = true;
});

// WallyOS smoother animations (60 fps), off by default. The robot can't report it, so the page remembers the last choice made here.
function setFps60(on) {
  const status = document.querySelector("#fps60Status small");
  fetch("/api-sdk/fps60?serial=" + esn + "&enable=" + on, { method: "POST" })
    .then((r) => r.text())
    .then((t) => {
      if (t == "success") {
        localStorage.setItem("fps60-" + esn, on ? "on" : "off");
        status.textContent = (on ? "On" : "Off") + ". Applies after he restarts.";
      } else {
        status.textContent = "Couldn't set it: " + t;
      }
    })
    .catch(() => (status.textContent = "Couldn't reach wire-pod."));
}

window.addEventListener("load", () => {
  const on = localStorage.getItem("fps60-" + esn) == "on";
  const choice = document.getElementById(on ? "fps60on" : "fps60off");
  if (choice) choice.checked = true;
});

// WallyOS screen brightness: auto, low, medium (default) or high. Remembered on this page like the others.
function setBrightness(level) {
  const status = document.querySelector("#brightnessStatus small");
  fetch("/api-sdk/brightness?serial=" + esn + "&level=" + level, { method: "POST" })
    .then((r) => r.text())
    .then((t) => {
      if (t == "success") {
        localStorage.setItem("brightness-" + esn, level);
        status.textContent = "Set to " + level + ".";
      } else {
        status.textContent = "Couldn't set it: " + t;
      }
    })
    .catch(() => (status.textContent = "Couldn't reach wire-pod."));
}

window.addEventListener("load", () => {
  const level = localStorage.getItem("brightness-" + esn) || "medium";
  const choice = document.getElementById("brightness-" + level);
  if (choice) choice.checked = true;
});

// WallyOS eye size: small (Cozmo-style) or normal (default). Remembered on this page like the others.
function setEyeSize(size) {
  const status = document.querySelector("#eyeSizeStatus small");
  fetch("/api-sdk/eye_size?serial=" + esn + "&size=" + size, { method: "POST" })
    .then((r) => r.text())
    .then((t) => {
      if (t == "success") {
        localStorage.setItem("eyesize-" + esn, size);
        status.textContent = "Set to " + size + ".";
      } else {
        status.textContent = "Couldn't set it: " + t;
      }
    })
    .catch(() => (status.textContent = "Couldn't reach wire-pod."));
}

window.addEventListener("load", () => {
  const size = localStorage.getItem("eyesize-" + esn) || "normal";
  const choice = document.getElementById("eyesize-" + size);
  if (choice) choice.checked = true;
});

// WallyOS extras: settings kept on the robot (question length, speech glow, network name, remote log, robot count).
// Remembered on this page like the others.
const wallyDefaults = { question_len: "8", speech_glow: "on", net_name: "", remote_log: "", count: "on" };
function setWallySetting(key, value) {
  const status = document.querySelector(key == "question_len" ? "#wallyListenStatus small" : "#wallySettingStatus small");
  fetch("/api-sdk/wally_setting?serial=" + esn + "&key=" + key + "&value=" + encodeURIComponent(value), { method: "POST" })
    .then((r) => r.text())
    .then((t) => {
      if (t == "success") {
        localStorage.setItem("wally-" + key + "-" + esn, value);
        status.textContent = "Set " + key.replace("_", " ") + " to " + value + ".";
      } else {
        status.textContent = "Couldn't set it: " + t;
      }
    })
    .catch(() => (status.textContent = "Couldn't reach wire-pod."));
}

function setEndPause(value) {
  const status = document.querySelector("#wallyListenStatus small");
  fetch("/api-sdk/end_pause?serial=" + esn + "&value=" + value, { method: "POST" })
    .then((r) => r.text())
    .then((t) => (status.textContent = t == "success" ? "Pause set to " + value + " s." : "Couldn't set it: " + t))
    .catch(() => (status.textContent = "Couldn't reach wire-pod."));
}

window.addEventListener("load", () => {
  for (const key in wallyDefaults) {
    const v = localStorage.getItem("wally-" + key + "-" + esn) || wallyDefaults[key];
    const el = document.getElementById("wally-" + key);
    if (el && (el.tagName == "SELECT" || el.tagName == "INPUT")) {
      el.value = v;
    } else {
      const choice = document.getElementById("wally-" + key + "-" + v);
      if (choice) choice.checked = true;
    }
  }
  fetch("/api-sdk/end_pause?serial=" + esn)
    .then((r) => r.text())
    .then((t) => {
      const el = document.getElementById("wally-end_pause");
      const v = parseFloat(t);
      if (el && !isNaN(v)) el.value = v.toFixed(1);
    })
    .catch(() => {});
});
