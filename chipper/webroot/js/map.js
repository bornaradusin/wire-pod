// The robot page's Map tab: the map Vector keeps of the floor, his position and the way he went
// (/api-sdk/nav_map). It only reads; the buttons move the picture, not him.
"use strict";

const mapPoll = 2000;
const mapLayer = { 1: "floor", 2: "floor", 3: "wall", 4: "wall", 5: "wall", 6: "bump", 7: "drop", 8: "floor", 9: "floor" };
const mapView = { x: 0, y: 0, zoom: 0.2, moved: false };
let mapOn = false, mapTimer = 0, mapData = null, mapDue = 0;

tabEnter.map = () => {
  mapOn = true;
  mapData = null;
  mapView.moved = false;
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
      setStatus($("mapStatus"), !got.cells.length ? "His map is empty. It fills in while he drives around." : got.age > 10 ? "Nothing new from him for " + got.age + " seconds." : "");
      if (fresh || !mapView.moved) mapFit();
      else mapDraw();
    } catch (e) {
      if (!still()) return;
      const old = mapData ? " This is the last map he sent." : "";
      if (mapData) mapData.pose = null, mapData.seq = -1;
      setStatus($("mapStatus"), "Couldn't get his map: " + (e.message || "no answer") + "." + old, "bad");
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
  if (mapData) {
    // floor first, so that an edge or a wall is never hidden under it
    for (const layer of ["floor", "wall", "bump", "drop"]) {
      g.fillStyle = color(layer);
      for (const [x, y, size, kind] of mapData.cells) {
        if (mapLayer[kind] !== layer) continue;
        const p = Math.max(layer === "floor" ? 1 : 3, size * k);
        g.fillRect(X(x) - p / 2, Y(y) - p / 2, p + 0.5, p + 0.5);
      }
    }
    const way = color("way"), pose = mapData.pose;
    g.strokeStyle = way;
    g.lineWidth = 2;
    g.lineJoin = "round";
    g.beginPath();
    mapData.path.concat(pose ? [pose] : []).forEach(([x, y], i) => (i ? g.lineTo(X(x), Y(y)) : g.moveTo(X(x), Y(y))));
    g.stroke();
    if (pose) {
      const r = Math.max(9, 45 * k);
      g.save();
      g.translate(X(pose[0]), Y(pose[1]));
      g.rotate(-pose[2]);
      g.beginPath();
      g.moveTo(r * 1.3, 0); g.lineTo(-r * 0.8, r * 0.85); g.lineTo(-r * 0.4, 0); g.lineTo(-r * 0.8, -r * 0.85);
      g.closePath();
      g.fillStyle = "#fff";
      g.fill();
      g.lineWidth = 3;
      g.stroke();
      g.restore();
    }
  }
  const mm = [50, 100, 200, 500, 1000, 2000, 5000, 10000].find((v) => v * k >= 60) || 20000;
  g.fillStyle = "#e8eaed";
  g.fillRect(14, h - 16, mm * k, 2);
  g.font = "12px Inter, system-ui, sans-serif";
  g.fillText(mm < 1000 ? mm / 10 + " cm" : mm / 1000 + " m", 14, h - 22);
}

function mapZoom(by, px, py) {
  const [w, h] = mapSize(), dx = (px === undefined ? w / 2 : px) - w / 2, dy = h / 2 - (py === undefined ? h / 2 : py), old = mapView.zoom;
  mapView.zoom = Math.min(4, Math.max(0.01, old * by));
  mapMove(dx / old - dx / mapView.zoom, dy / old - dy / mapView.zoom);
}
function mapMove(x, y) {
  mapView.x += x;
  mapView.y += y;
  mapView.moved = true;
  mapDraw();
}

function initMap() {
  const c = $("mapCanvas"), fingers = new Map();
  $("mapIn").onclick = () => mapZoom(1.4);
  $("mapOut").onclick = () => mapZoom(1 / 1.4);
  $("mapFit").onclick = mapFit;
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
  new ResizeObserver(() => { if (mapOn) mapView.moved ? mapDraw() : mapFit(); }).observe(c);
}
initMap();
