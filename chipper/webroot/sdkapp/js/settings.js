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

// WallyOS speaking volume (1-10). The robot can't report it, so the page remembers the last level set here.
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
  const saved = localStorage.getItem("speechVolume-" + esn);
  const slider = document.getElementById("speechVolume");
  if (saved && slider) {
    slider.value = saved;
    document.getElementById("speechVolumeValue").textContent = saved;
  }
});
