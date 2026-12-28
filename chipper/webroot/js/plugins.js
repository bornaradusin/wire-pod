// Plugin Store section of the wire-pod web UI. Everything user- or catalog-supplied is written
// with textContent; nothing here builds HTML from data.
(function () {
  "use strict";

  const S = { view: null, busy: false, expanded: Object.create(null) };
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
    if (tag === "button") {
      node.type = "button";
      if (!node.className) node.className = "btn";
      else node.classList.add("btn");
    }
    for (const kid of kids.flat()) {
      if (kid === null || kid === undefined || kid === false) continue;
      node.append(kid.nodeType ? kid : document.createTextNode(String(kid)));
    }
    return node;
  }

  function shortHash(sha) {
    return typeof sha === "string" && sha.length >= 12 ? sha.slice(0, 12) + "..." : (sha || "unverified");
  }

  function note(msg, isErr) {
    const st = $("pluginStatus");
    const er = $("pluginErr");
    if (!st || !er) return;
    if (isErr) {
      st.textContent = "";
      er.textContent = msg;
      er.style.display = "block";
    } else {
      er.textContent = "";
      er.style.display = "none";
      st.textContent = msg || "";
      st.className = "plugin-status plugin-ok";
    }
  }

  async function request(path, options) {
    const url = "/api/plugins/" + path;
    let response = await fetch(url, options);
    if (response.status === 401 && await signIn()) response = await fetch(url, options);
    const text = await response.text();
    let data = null;
    try { data = text ? JSON.parse(text) : null; } catch (_) { /* Keep the error text below. */ }
    if (!response.ok) {
      throw new Error((data && data.error) || text || ("HTTP " + response.status));
    }
    return data;
  }

  async function apiJSON(method, path, body) {
    const opts = { method, headers: {} };
    if (method !== "GET") {
      opts.headers["Content-Type"] = "application/json";
      opts.body = JSON.stringify(body === undefined ? {} : body);
    }
    return request(path, opts);
  }

  async function guarded(fn) {
    if (S.busy) return;
    S.busy = true;
    const btn = $("pluginRefreshBtn");
    if (btn) btn.disabled = true;
    try {
      await fn();
    } catch (err) {
      note(err && err.message ? err.message : String(err), true);
    } finally {
      S.busy = false;
      if (btn) btn.disabled = false;
    }
  }

  function renderUpdates(updates) {
    const wrap = $("pluginUpdatesWrap");
    const host = $("pluginUpdates");
    host.textContent = "";
    if (!updates || updates.length === 0) {
      wrap.style.display = "none";
      return {};
    }
    wrap.style.display = "block";
    const byId = Object.create(null);
    for (const u of updates) {
      const e = u.entry;
      byId[e.id] = u;
      host.append(el("div", { class: "plugin-card plugin-update" },
        el("div", { class: "plugin-head" },
          el("strong", { text: e.name || e.id }),
          el("span", { class: "plugin-badge plugin-badge-warn", text: "v" + u.installedVersion + " -> v" + e.version })
        ),
        el("div", { class: "plugin-meta", text: e.id + " · " + (e.versionName || String(e.version)) + " · sha256 " + shortHash(e.bundleSha256) }),
        el("div", { class: "plugin-actions" },
          el("button", { text: "Update", onclick: () => guarded(async () => {
            const res = await apiJSON("POST", "update", { id: e.id });
            S.view = res.store;
            render();
            note("Updated " + e.id + " to v" + res.plugin.version + ".");
          }) })
        )
      ));
    }
    return byId;
  }

  function renderIntentPreview(intents) {
    const box = el("div", { class: "plugin-intents" });
    for (const ci of intents || []) {
      const trig = Array.isArray(ci.utterances) ? ci.utterances.join(", ") : "";
      box.append(el("div", { class: "plugin-intent-row" },
        el("strong", { text: ci.name }),
        el("span", { text: " -> " + ci.intent + (trig ? " (" + trig + ")" : "") })
      ));
    }
    return box;
  }

  function renderInstalled(installed, updateMap) {
    const host = $("pluginInstalled");
    host.textContent = "";
    if (!installed || installed.length === 0) {
      host.append(el("div", { class: "plugin-empty", text: "No plugins installed yet." }));
      return;
    }
    for (const p of installed) {
      const upd = updateMap[p.id];
      const count = Array.isArray(p.ownedIntents) ? p.ownedIntents.length : 0;
      const isOpen = !!S.expanded[p.id];
      const meta = [
        p.id,
        "v" + p.version + (p.versionName && p.versionName !== String(p.version) ? " (" + p.versionName + ")" : ""),
        p.author ? "by " + p.author : "",
        count + (count === 1 ? " intent" : " intents"),
        "sha256 " + shortHash(p.bundleSha256)
      ].filter(Boolean).join(" · ");

      const card = el("div", { class: "plugin-card" + (p.enabled ? "" : " plugin-off") },
        el("div", { class: "plugin-head" },
          el("strong", { text: p.name || p.id }),
          el("span", { class: "plugin-badge " + (p.enabled ? "plugin-badge-ok" : "plugin-badge-warn"), text: p.enabled ? "Enabled" : "Disabled" }),
          el("span", { class: "plugin-badge", text: p.kind || "intent_pack" })
        ),
        p.description ? el("div", { class: "plugin-desc", text: p.description }) : null,
        el("div", { class: "plugin-meta", text: meta }),
        el("div", { class: "plugin-actions" },
          el("button", { text: p.enabled ? "Disable" : "Enable", onclick: () => guarded(async () => {
            const res = await apiJSON("POST", "toggle", { id: p.id, enabled: !p.enabled });
            S.view = res.store;
            render();
            note((res.plugin.enabled ? "Enabled " : "Disabled ") + p.id + ".");
          }) }),
          upd ? el("button", { text: "Update to v" + upd.entry.version, onclick: () => guarded(async () => {
            const res = await apiJSON("POST", "update", { id: p.id });
            S.view = res.store;
            render();
            note("Updated " + p.id + " to v" + res.plugin.version + ".");
          }) }) : null,
          el("button", { text: isOpen ? "Hide intents" : "View intents", onclick: () => {
            S.expanded[p.id] = !isOpen;
            render();
          } }),
          el("button", { class: "plugin-danger", text: "Uninstall", onclick: () => {
            if (!window.confirm("Uninstall " + (p.name || p.id) + " and remove its " + count + " intent(s)?")) return;
            guarded(async () => {
              const res = await apiJSON("POST", "uninstall", { id: p.id });
              delete S.expanded[p.id];
              S.view = res.store;
              render();
              note("Uninstalled " + p.id + ".");
            });
          } })
        ),
        isOpen ? renderIntentPreview(p.ownedIntents) : null
      );
      host.append(card);
    }
  }

  function renderAvailable(available) {
    const host = $("pluginAvailable");
    host.textContent = "";
    if (!available || available.length === 0) {
      host.append(el("div", { class: "plugin-empty", text: "No uninstalled catalog entries. Refresh catalog or import a .wpplugin file." }));
      return;
    }
    for (const e of available) {
      const meta = [
        e.id,
        "v" + e.version + (e.versionName && e.versionName !== String(e.version) ? " (" + e.versionName + ")" : ""),
        e.author ? "by " + e.author : "",
        e.minWirepodVersion ? "min " + e.minWirepodVersion : "",
        "sha256 " + shortHash(e.bundleSha256)
      ].filter(Boolean).join(" · ");

      host.append(el("div", { class: "plugin-card" },
        el("div", { class: "plugin-head" },
          el("strong", { text: e.name || e.id }),
          el("span", { class: "plugin-badge", text: e.kind || "intent_pack" })
        ),
        e.description ? el("div", { class: "plugin-desc", text: e.description }) : null,
        el("div", { class: "plugin-meta", text: meta }),
        el("div", { class: "plugin-actions" },
          el("button", { text: "Install", onclick: () => guarded(async () => {
            const res = await apiJSON("POST", "install", { id: e.id });
            S.view = res.store;
            render();
            note("Installed " + e.id + " v" + res.plugin.version + ".");
          }) })
        )
      ));
    }
  }

  function render() {
    const v = S.view;
    if (!v) return;
    const urlInput = $("pluginCatalogUrl");
    if (urlInput && document.activeElement !== urlInput) {
      urlInput.value = v.catalogUrl || v.defaultCatalogUrl || "";
    }
    const cachedEl = $("pluginCachedAt");
    if (cachedEl) {
      cachedEl.textContent = v.cachedAt ? ("Last synced: " + v.cachedAt) : "Catalog not synced yet";
    }
    if (v.lastError) {
      note(v.lastError, true);
    }
    const updateMap = renderUpdates(v.updates || []);
    renderInstalled(v.installed || [], updateMap);
    renderAvailable(v.available || []);
  }

  async function loadList() {
    S.view = await apiJSON("GET", "list");
    note(S.view.lastError || "", !!S.view.lastError);
    render();
  }

  pageEnter.plugins = () => guarded(loadList);

  $("pluginRefreshBtn").onclick = function () {
    guarded(async () => {
      S.view = await apiJSON("POST", "refresh", {});
      note("Catalog refreshed.");
      render();
    });
  };

  $("pluginSaveBtn").onclick = function () {
    guarded(async () => {
      const url = $("pluginCatalogUrl").value.trim();
      S.view = await apiJSON("POST", "settings", { catalogUrl: url });
      note("Catalog URL saved.");
      render();
    });
  };

  $("pluginResetBtn").onclick = function () {
    guarded(async () => {
      S.view = await apiJSON("POST", "settings", { catalogUrl: "" });
      note(S.view.catalogUrl ? "Catalog URL reset to default." : "Catalog URL cleared.");
      render();
    });
  };

  $("pluginImportBtn").onclick = function () {
    guarded(async () => {
      const input = $("pluginImportFile");
      if (!input || !input.files || input.files.length === 0) {
        throw new Error("Choose a .wpplugin file first.");
      }
      const fd = new FormData();
      fd.append("bundle", input.files[0]);
      const force = $("pluginImportForce") && $("pluginImportForce").checked;
      const data = await request("import" + (force ? "?force=1" : ""), {
        method: "POST", body: fd, headers: { "X-Wirepod-Request": "1" }
      });
      input.value = "";
      if ($("pluginImportForce")) $("pluginImportForce").checked = false;
      S.view = data.store;
      render();
      note("Imported " + data.plugin.id + " v" + data.plugin.version + ".");
    });
  };
})();
