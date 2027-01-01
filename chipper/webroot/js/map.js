// The robot page's Map tab: the map Vector keeps of the floor, his position and the way he went
// (/api-sdk/nav_map). It only reads; the buttons move the picture, not him.
"use strict";

const mapPoll = 2000;
const mapLayer = { 1: "floor", 2: "floor", 3: "thing", 4: "wall", 5: "wall", 6: "bump", 7: "drop", 8: "floor", 9: "floor" };
const mapView = { x: 0, y: 0, zoom: 0.2, moved: false, follow: true };
const mapHidden = new Set();
let mapOn = false, mapTimer = 0, mapData = null, mapDue = 0;

tabEnter.map = () => {
  mapOn = true;
  mapData = null;
  mapView.moved = false;
  mapView.follow = true;
  mapButtons();
  setStatus($("mapStatus"), "Asking him for his map…");
  mapDraw();
  mapLoad();
};
tabLeave.map = () => {
  mapOn = false;
  clearTimeout(mapTimer);
};

async function mapLoad() {
  clearTimeout(mapTimer);
  const serial = esn, still = () => mapOn && serial === esn;
  if (!document.hidden) {
    try {
      const got = await getJSON("/api-sdk/nav_map?serial=" + enc(serial) + (mapData ? "&since=" + mapData.seq : ""));
      if (!still()) return;
      got.cells = got.cells || (mapData && mapData.cells) || [];
      const fresh = !mapData || mapData.origin !== got.origin;
      mapData = got;
      // Right after a restart on the charger his map is his charger and a little floor around it:
      // nothing in the way, no edges, and under half a square metre of floor.
      let floor = 0;
      const little = got.cells.every(([, , size, kind]) => {
        if (mapLayer[kind] === "floor") floor += size * size;
        return mapLayer[kind] === "thing" || mapLayer[kind] === "floor";
      }) && floor < 500000;
      setStatus($("mapStatus"), !got.cells.length || little ? "He hasn't mapped much yet. The map fills in while he drives around." : got.age > 10 ? "Nothing new from him for " + got.age + " seconds." : "");
      if (fresh) mapFit();
      else if (mapView.follow && got.pose) mapKeepInView();
      else if (!mapView.moved) mapFit();
      else mapDraw();
    } catch (e) {
      if (!still()) return;
      const old = mapData ? " This is the last map he sent." : "";
      if (mapData) mapData.pose = null, mapData.seq = -1;
      // He sends no map while he's asleep, so that's not an error.
      if (/sent no map/.test(e.message || "")) setStatus($("mapStatus"), "No map from him right now. He doesn't send one while he's asleep, so it shows up when he wakes." + old);
      else setStatus($("mapStatus"), "Couldn't get his map: " + (e.message || "no answer") + "." + old, "bad");
      mapDraw();
    }
  }
  if (still()) mapTimer = setTimeout(mapLoad, mapPoll);
}

function mapSize() {
  const c = $("mapCanvas"), d = window.devicePixelRatio || 1, w = c.clientWidth, h = c.clientHeight;
  if (c.width !== Math.round(w * d) || c.height !== Math.round(h * d)) {
    c.width = Math.round(w * d);
    c.height = Math.round(h * d);
  }
  return [w, h, d];
}

function mapFit() {
  let l = Infinity, r = -Infinity, b = Infinity, t = -Infinity;
  const reach = (x, y, m) => { l = Math.min(l, x - m); r = Math.max(r, x + m); b = Math.min(b, y - m); t = Math.max(t, y + m); };
  if (mapData) {
    mapData.cells.forEach(([x, y, size]) => reach(x, y, size / 2));
    mapData.path.forEach(([x, y]) => reach(x, y, 60));
    if (mapData.pose) reach(mapData.pose[0], mapData.pose[1], 100);
  }
  if (l > r) reach(0, 0, 500);
  const [w, h] = mapSize();
  mapView.x = (l + r) / 2;
  mapView.y = (b + t) / 2;
  mapView.zoom = Math.min(1, Math.max(0.01, Math.min((w - 40) / (r - l), (h - 60) / (t - b))));
  mapView.moved = false;
  mapDraw();
}

// mapKeepInView moves the picture only when he gets near its edge.
function mapKeepInView() {
  const [w, h] = mapSize(), k = mapView.zoom, p = mapData.pose;
  if (Math.abs(p[0] - mapView.x) * k > w * 0.35 || Math.abs(p[1] - mapView.y) * k > h * 0.35) mapCenter();
  else mapDraw();
}

// mapCenter keeps him in the middle at the zoom the picture has.
function mapCenter() {
  mapView.x = mapData.pose[0];
  mapView.y = mapData.pose[1];
  mapDraw();
}

function mapButtons() {
  $("mapFollow").setAttribute("aria-pressed", String(mapView.follow));
  document.querySelectorAll("#mapKey button").forEach((b) => b.setAttribute("aria-pressed", String(!mapHidden.has(b.dataset.layer))));
}

function mapDraw() {
  if (!mapDue) mapDue = requestAnimationFrame(mapPaint);
}
function mapPaint() {
  mapDue = 0;
  const [w, h, d] = mapSize(), g = $("mapCanvas").getContext("2d"), k = mapView.zoom;
  const X = (x) => w / 2 + (x - mapView.x) * k, Y = (y) => h / 2 - (y - mapView.y) * k;
  const color = (name) => getComputedStyle(document.querySelector("#mapKey ." + name)).getPropertyValue("--key").trim();
  g.setTransform(d, 0, 0, d, 0, 0);
  g.fillStyle = getComputedStyle($("mapCanvas")).backgroundColor;
  g.fillRect(0, 0, w, h);
  // faint dots that move with the map, so dragging it feels like moving over a floor
  const gap = 24, ox = ((-mapView.x * k) % gap + gap) % gap, oy = ((mapView.y * k) % gap + gap) % gap;
  g.fillStyle = "rgba(255,255,255,0.06)";
  for (let x = (w / 2 + ox) % gap; x < w; x += gap) for (let y = (h / 2 + oy) % gap; y < h; y += gap) g.fillRect(x - 1, y - 1, 2, 2);
  if (mapData) {
    // floor first, so that an edge or a wall is never hidden under it
    for (const layer of ["floor", "thing", "wall", "bump", "drop"]) {
      if (mapHidden.has(layer)) continue;
      g.fillStyle = color(layer);
      // the floor gets soft edges; the rest stays sharp so it's easy to see
      g.filter = layer === "floor" ? "blur(" + Math.min(6, Math.max(1, 12 * k)) + "px)" : "none";
      // one shape per layer, so no thin lines show between neighbouring squares
      g.beginPath();
      for (const [x, y, size, kind] of mapData.cells) {
        if (mapLayer[kind] !== layer) continue;
        const p = Math.max(layer === "floor" ? 1 : 3, size * k);
        g.rect(X(x) - p / 2, Y(y) - p / 2, p, p);
      }
      g.fill();
    }
    g.filter = "none";
    const pose = mapData.pose, way = mapData.path.concat(pose ? [pose] : []);
    if (!mapHidden.has("way")) {
      // his way fades out, the oldest part faintest
      g.strokeStyle = color("way");
      g.lineWidth = 3;
      g.lineCap = "butt"; // round ends would show as dots where two pieces meet
      g.lineJoin = "round";
      // in 12 pieces, each a little brighter; one stroke per piece keeps the line smooth
      const piece = Math.max(1, Math.ceil((way.length - 1) / 12));
      for (let i = 0; i < way.length - 1; i += piece) {
        g.globalAlpha = 0.15 + 0.85 * ((i + piece) / (way.length - 1));
        g.beginPath();
        way.slice(i, i + piece + 1).forEach(([x, y], j) => (j ? g.lineTo(X(x), Y(y)) : g.moveTo(X(x), Y(y))));
        g.stroke();
      }
      g.globalAlpha = 1;
    }
    if (pose) mapRobot(g, X(pose[0]), Y(pose[1]), pose[2], Math.max(0.35, 1.1 * k), color("way"));
  }
  const mm = [50, 100, 200, 500, 1000, 2000, 5000, 10000].find((v) => v * k >= 60) || 20000;
  g.fillStyle = "#e8eaed";
  g.fillRect(14, h - 16, mm * k, 2);
  g.font = "12px Inter, system-ui, sans-serif";
  g.fillText(mm < 1000 ? mm / 10 + " cm" : mm / 1000 + " m", 14, h - 22);
}

// mapRobot draws him from above, facing along his angle: treads, body, face and lift.
// s is pixels per mm of robot, so he keeps his real size when zoomed in.
function mapRobot(g, x, y, angle, s, accent) {
  const k = Math.max(s, 0.35);
  g.save();
  g.translate(x, y);
  g.rotate(-angle);
  g.fillStyle = accent;
  g.globalAlpha = 0.09;
  g.beginPath();
  g.moveTo(25 * k, 0);
  g.arc(0, 0, 110 * k, -0.5, 0.5);
  g.closePath();
  g.fill();
  g.globalAlpha = 0.12;
  g.beginPath();
  g.arc(0, 0, 40 * k, 0, Math.PI * 2);
  g.fill();
  g.globalAlpha = 1;
  const box = (bx, by, bw, bh, r) => { g.beginPath(); g.roundRect ? g.roundRect(bx, by, bw, bh, r) : g.rect(bx, by, bw, bh); };
  g.fillStyle = "#5a5e65";
  box(-20 * k, -24 * k, 40 * k, 8 * k, 3 * k); g.fill();
  box(-20 * k, 16 * k, 40 * k, 8 * k, 3 * k); g.fill();
  g.fillStyle = "#2b2e33";
  g.strokeStyle = "#e9e7e2";
  g.lineWidth = 1.5;
  box(-24 * k, -18 * k, 48 * k, 36 * k, 10 * k); g.fill(); g.stroke();
  g.fillStyle = accent;
  box(8 * k, -12 * k, 9 * k, 24 * k, 2.5 * k); g.fill();
  g.lineWidth = Math.max(2, 4 * k);
  g.lineJoin = "round";
  g.lineCap = "round";
  g.beginPath();
  g.moveTo(24 * k, -13 * k); g.lineTo(38 * k, -13 * k); g.lineTo(38 * k, 13 * k); g.lineTo(24 * k, 13 * k);
  g.stroke();
  g.restore();
}

function mapZoom(by, px, py) {
  if (mapView.follow && mapData && mapData.pose) {
    // zooming keeps following him, with him in the middle
    mapView.zoom = Math.min(4, Math.max(0.01, mapView.zoom * by));
    return mapCenter();
  }
  const [w, h] = mapSize(), dx = (px === undefined ? w / 2 : px) - w / 2, dy = h / 2 - (py === undefined ? h / 2 : py), old = mapView.zoom;
  mapView.zoom = Math.min(4, Math.max(0.01, old * by));
  mapMove(dx / old - dx / mapView.zoom, dy / old - dy / mapView.zoom);
}
function mapMove(x, y) {
  mapView.x += x;
  mapView.y += y;
  mapView.moved = true;
  if (mapView.follow) {
    mapView.follow = false;
    mapButtons();
  }
  mapDraw();
}

function initMap() {
  const c = $("mapCanvas"), fingers = new Map();
  $("mapIn").onclick = () => mapZoom(1.4);
  $("mapOut").onclick = () => mapZoom(1 / 1.4);
  $("mapFit").onclick = () => {
    mapView.follow = false;
    mapButtons();
    mapFit();
  };
  $("mapFollow").onclick = () => {
    mapView.follow = !mapView.follow;
    mapButtons();
    if (mapView.follow && mapData && mapData.pose) mapCenter();
  };
  document.querySelectorAll("#mapKey button").forEach((b) => (b.onclick = () => {
    const layer = b.dataset.layer;
    mapHidden.has(layer) ? mapHidden.delete(layer) : mapHidden.add(layer);
    mapButtons();
    mapDraw();
  }));
  $("mapSave").onclick = () => c.toBlob((blob) => {
    const a = document.createElement("a");
    a.href = URL.createObjectURL(blob);
    a.download = "map.png";
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 5000);
  });
  c.addEventListener("pointerdown", (e) => { c.setPointerCapture(e.pointerId); fingers.set(e.pointerId, [e.offsetX, e.offsetY]); });
  ["pointerup", "pointercancel"].forEach((n) => c.addEventListener(n, (e) => fingers.delete(e.pointerId)));
  c.addEventListener("pointermove", (e) => {
    const was = fingers.get(e.pointerId), is = [e.offsetX, e.offsetY];
    if (!was) return;
    const other = [...fingers].find(([id]) => id !== e.pointerId);
    fingers.set(e.pointerId, is);
    if (!other) return mapMove((was[0] - is[0]) / mapView.zoom, (is[1] - was[1]) / mapView.zoom);
    const o = other[1], gap = (p) => Math.max(1, Math.hypot(p[0] - o[0], p[1] - o[1]));
    mapZoom(gap(is) / gap(was), o[0], o[1]);
  });
  c.addEventListener("wheel", (e) => { e.preventDefault(); mapZoom(Math.exp(-e.deltaY * (e.ctrlKey ? 0.01 : 0.0015)), e.offsetX, e.offsetY); }, { passive: false });
  c.addEventListener("keydown", (e) => {
    const s = 60 / mapView.zoom, by = { ArrowLeft: [-s, 0], ArrowRight: [s, 0], ArrowUp: [0, s], ArrowDown: [0, -s] }[e.key];
    if (by) mapMove(by[0], by[1]);
    else if (e.key === "+" || e.key === "=") mapZoom(1.3);
    else if (e.key === "-") mapZoom(1 / 1.3);
    else return;
    e.preventDefault();
  });
  new ResizeObserver(() => { if (mapOn) mapView.moved || mapView.follow ? mapDraw() : mapFit(); }).observe(c);
}
initMap();
