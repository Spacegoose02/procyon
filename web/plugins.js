"use strict";
// plugins module: install, update, configure and remove plugins, and load the
// web scripts of enabled plugins after login. Backend: internal/plugins.
// See docs/PLUGINS.md for how to write a plugin. Text goes through h().
(() => {
  const P = window.Procyon;

  const css = `
.pl-bar{display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin-bottom:14px}.pl-bar .tabs{margin:0}
.pl-list{display:grid;gap:12px}
.pl-card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px;display:grid;gap:10px}
.pl-card.off{opacity:.75}
.pl-top{display:flex;gap:12px;align-items:flex-start;justify-content:space-between;flex-wrap:wrap}
.pl-top h3{margin:0;font-size:16px}.pl-sub{font-size:12px;color:var(--muted);margin-top:3px}
.pl-acts{display:flex;gap:6px;flex-wrap:wrap;align-items:center}
.pl-perms{margin:0;padding-left:18px;display:grid;gap:3px;font-size:13px}
.pl-perms li.new{color:var(--amber)}
.pl-set{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:10px}
.pl-set label{display:grid;gap:4px}
.pl-chk{display:flex!important;gap:8px;align-items:center}.pl-chk input{width:auto}
.pl-switch{display:flex;gap:6px;align-items:center;font-size:13px;cursor:pointer}.pl-switch input{width:auto}
.pl-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(640px,95vw)}
.pl-dlg::backdrop{background:#000a}.pl-dlg form{padding:18px;display:grid;gap:12px}.pl-dlg h3{margin:0}
.pl-warn{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--amber);border-radius:10px;padding:10px 14px}
.pl-src{display:grid;grid-template-columns:auto 1fr 2fr auto;gap:8px;align-items:center}
.pl-src input[type=checkbox]{width:auto}
@media(max-width:760px){.pl-src{grid-template-columns:auto 1fr auto}.pl-src .url{grid-column:1/-1}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));
  const enc = encodeURIComponent;
  let tab = "installed";

  // ---------- loading plugin UI ----------
  // Plugin scripts run after login. ?safemode in the address skips them, in
  // case a plugin breaks the page (turn it off on the Plugins page).
  P.plugin = (id) => ({
    id,
    api: (method, path, body) => P.api(method, `/plugins/${enc(id)}/api${path.startsWith("/") ? path : "/" + path}`, body),
    settings: async () => Object.fromEntries((await P.api("GET", `/plugins/${enc(id)}/settings`)).map((s) => [s.key, s.value])),
    getData: () => P.api("GET", `/plugins/${enc(id)}/data`),
    setData: (value) => P.api("PUT", `/plugins/${enc(id)}/data`, value),
    file: (path) => `/api/plugins/${enc(id)}/files/${path}`,
  });
  P.safeMode = new URLSearchParams(location.search).has("safemode");
  P.onLogin.push(async () => {
    if (P.pluginsLoaded || P.safeMode) return;
    P.pluginsLoaded = true;
    let list = [];
    try { list = await P.api("GET", "/plugins/ui"); } catch (e) { console.error("plugins:", e); return; }
    await Promise.all(list.map((s) => new Promise((resolve) => {
      const el = document.createElement("script");
      el.src = s.url; el.dataset.plugin = s.plugin; el.onload = resolve;
      el.onerror = () => { console.error("plugin script failed to load:", s.url); resolve(); };
      document.body.append(el);
    })));
  });

  // ---------- dialogs ----------
  function dialog(title, kids, buttons) {
    const h = P.h;
    const err = h("p", { class: "err" });
    const dlg = h("dialog", { class: "pl-dlg", onclose: () => dlg.remove() });
    const foot = h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"));
    for (const b of buttons) {
      const btn = h("button", { class: "btn" + (b.primary ? " primary" : ""), type: "button", onclick: async () => {
        err.textContent = ""; btn.disabled = true; const label = btn.textContent; if (b.busy) btn.textContent = b.busy;
        try { if ((await b.run()) !== false) dlg.close(); } catch (ex) { err.textContent = ex.message; }
        btn.disabled = false; btn.textContent = label;
      } }, b.label);
      foot.append(btn);
    }
    dlg.append(h("form", { method: "dialog", onsubmit: (e) => e.preventDefault() }, h("h3", {}, title), ...kids, err, foot));
    document.body.append(dlg);
    dlg.showModal();
    return dlg;
  }

  // reviewDialog shows what a plugin may do, then installs exactly that
  // manifest (by its sha256).
  async function reviewDialog(ref, rv) {
    const h = P.h;
    rv ||= await P.api("POST", "/plugins/review", ref);
    const m = rv.manifest;
    const updating = !!rv.installed;
    const perms = h("ul", { class: "pl-perms" }, rv.permissions.map((p) => h("li", { class: (rv.newPermissions || []).includes(p) ? "new" : "" }, p)));
    dialog(`${updating ? "Update" : "Install"} ${m.name} ${m.version}`, [
      h("div", { class: "pl-sub" }, [m.author && "By " + m.author, rv.source ? "From " + rv.source : "From " + rv.manifestUrl, updating && "Installed: " + rv.installed].filter(Boolean).join(" · ")),
      m.description ? h("p", { style: "margin:0" }, m.description) : null,
      m.homepage ? h("a", { href: m.homepage, target: "_blank", rel: "noopener" }, m.homepage) : null,
      h("div", {}, h("strong", {}, "This plugin can:"), perms),
      (rv.newPermissions || []).length ? h("div", { class: "pl-warn" }, "This update asks for more than the installed version (highlighted).") : null,
      rv.source ? null : h("div", { class: "pl-warn" }, "This plugin is not from one of your plugin sources. Install it only if you trust where it comes from."),
      h("p", { class: "hint", style: "margin:0" }, "Plugins run with full access to Procyon, like Unraid plugins. Files are checked against their SHA-256 before install."),
    ], [{ label: updating ? "Update" : "Install", primary: true, busy: m.service ? "Pulling the image…" : "Installing…", run: async () => {
      await P.api("POST", "/plugins/install", { ...ref, sha256: rv.sha256 });
      P.toast(`${m.name} ${updating ? "updated" : "installed"}. Reloading…`);
      setTimeout(() => location.reload(), 900);
    } }]);
  }

  // ---------- settings form ----------
  function settingsForm(p) {
    const h = P.h;
    const vals = {};
    const input = (s) => {
      const set = (v) => (vals[s.key] = v);
      switch (s.type) {
        case "bool": return h("label", { class: "pl-chk hint" }, h("input", { type: "checkbox", checked: s.value === "true", onchange: (e) => set(String(e.target.checked)) }), s.label);
        case "select": return h("select", { onchange: (e) => set(e.target.value) }, s.options.map((o) => h("option", { value: o, selected: o === s.value }, o)));
        case "secret": return h("input", { type: "password", autocomplete: "new-password", placeholder: s.set ? "Saved (leave empty to keep)" : "", oninput: (e) => set(e.target.value) });
        case "number": return h("input", { type: "number", step: "any", value: s.value, oninput: (e) => set(e.target.value) });
      }
      return h("input", { value: s.value, oninput: (e) => set(e.target.value) });
    };
    const save = h("button", { class: "btn sm primary", type: "button", onclick: async () => {
      save.disabled = true;
      try { await P.api("PUT", `/plugins/${enc(p.id)}/settings`, vals); P.toast(`${p.name}: settings saved`); } catch (ex) { P.toast(ex.message, true); }
      save.disabled = false;
    } }, "Save settings");
    return h("details", {}, h("summary", {}, "Settings"),
      h("div", { style: "display:grid;gap:10px;margin-top:10px" },
        h("div", { class: "pl-set" }, p.settings.map((s) => s.type === "bool" ? h("div", {}, input(s), s.description ? h("div", { class: "hint" }, s.description) : null)
          : h("label", { class: "hint" }, s.label + (s.required ? " *" : ""), input(s), s.description ? h("div", { class: "hint" }, s.description) : null))),
        h("div", {}, save)));
  }

  // ---------- page ----------
  async function page(view) {
    const h = P.h;
    const reload = () => { if (view.isConnected && location.hash.startsWith("#/plugins")) page(view); };
    const [installed, cat] = await Promise.all([P.api("GET", "/plugins"), P.api("GET", "/plugins/catalog").catch((e) => ({ plugins: [], sources: [], error: e.message }))]);
    const updates = Object.fromEntries(cat.plugins.filter((a) => a.update).map((a) => [a.id, a]));

    const installedCard = (p) => {
      const upd = updates[p.id];
      const svc = p.service ? h("span", { class: "pill " + (p.service === "running" ? "running" : p.service === "stopped" ? "" : "exited") }, "service " + p.service) : null;
      return h("div", { class: "pl-card" + (p.enabled ? "" : " off") },
        h("div", { class: "pl-top" },
          h("div", {}, h("h3", {}, p.name, " ", h("span", { class: "muted", style: "font-size:13px;font-weight:400" }, p.version)),
            h("div", { class: "pl-sub" }, [p.author && "By " + p.author, p.source || "Installed from a URL"].filter(Boolean).join(" · "))),
          h("div", { class: "pl-acts" },
            svc,
            upd ? h("button", { class: "btn sm primary", onclick: async () => {
              try { const r = await P.api("GET", `/plugins/${enc(p.id)}/review-update`); reviewDialog(r.ref, r.review); } catch (ex) { P.toast(ex.message, true); }
            } }, "Update to " + upd.version) : null,
            h("label", { class: "pl-switch" }, h("input", { type: "checkbox", checked: p.enabled, onchange: async (e) => {
              e.target.disabled = true;
              try { await P.api("POST", `/plugins/${enc(p.id)}/enable`, { enabled: e.target.checked }); P.toast(`${p.name} ${e.target.checked ? "on" : "off"}. Reloading…`); setTimeout(() => location.reload(), 700); }
              catch (ex) { P.toast(ex.message, true); e.target.checked = !e.target.checked; e.target.disabled = false; }
            } }), "Enabled"),
            h("button", { class: "btn sm danger", onclick: async () => {
              if (!confirm(`Remove ${p.name}? Its service is stopped. Its data folder and saved data are kept.`)) return;
              try { await P.api("DELETE", "/plugins/" + enc(p.id)); P.toast(`${p.name} removed. Reloading…`); setTimeout(() => location.reload(), 700); } catch (ex) { P.toast(ex.message, true); }
            } }, "Remove"))),
        p.error ? h("p", { class: "err" }, p.error) : null,
        p.description ? h("div", {}, p.description) : null,
        h("details", {}, h("summary", {}, "What it can do"), h("ul", { class: "pl-perms", style: "margin-top:8px" }, p.permissions.map((x) => h("li", {}, x)))),
        p.settings.length ? settingsForm(p) : null);
    };

    const availableCard = (a) => h("div", { class: "pl-card" },
      h("div", { class: "pl-top" },
        h("div", {}, h("h3", {}, a.name, " ", h("span", { class: "muted", style: "font-size:13px;font-weight:400" }, a.version)),
          h("div", { class: "pl-sub" }, [a.author && "By " + a.author, a.source].filter(Boolean).join(" · "))),
        h("div", { class: "pl-acts" },
          a.installed && !a.update ? h("span", { class: "pill running" }, "Installed") : null,
          !a.installed || a.update ? h("button", { class: "btn sm primary", onclick: async (e) => {
            e.target.disabled = true;
            try { await reviewDialog({ source: a.source, id: a.id }); } catch (ex) { P.toast(ex.message, true); }
            e.target.disabled = false;
          } }, a.update ? "Update" : "Install") : null)),
      a.description ? h("div", {}, a.description) : null);

    const urlBox = () => {
      const url = h("input", { placeholder: "https://example.com/my-plugin/plugin.json", class: "mono" });
      return h("details", { class: "import" }, h("summary", {}, "Install from a URL"),
        h("div", { class: "pl-bar", style: "margin-top:10px" }, url,
          h("button", { class: "btn", onclick: async (e) => {
            e.target.disabled = true;
            try { await reviewDialog({ url: url.value }); } catch (ex) { P.toast(ex.message, true); }
            e.target.disabled = false;
          } }, "Review")));
    };

    const sourcesTab = () => {
      const list = cat.sources.map((s) => ({ name: s.name, url: s.url, enabled: s.enabled }));
      const box = h("div", { style: "display:grid;gap:8px" });
      const draw = () => box.replaceChildren(...list.map((s, i) => h("div", { class: "pl-src" },
        h("input", { type: "checkbox", title: "Enabled", checked: s.enabled, onchange: (e) => (s.enabled = e.target.checked) }),
        h("input", { value: s.name, placeholder: "Name", oninput: (e) => (s.name = e.target.value) }),
        h("input", { class: "mono url", value: s.url, placeholder: "https://…/index.json", oninput: (e) => (s.url = e.target.value) }),
        h("button", { class: "x", type: "button", title: "Remove", onclick: () => { list.splice(i, 1); draw(); } }, "×"))));
      draw();
      const status = cat.sources.map((s) => h("div", { class: s.error ? "err" : "hint" }, `${s.name}: ${s.error || (s.enabled ? s.count + " plugins" : "off")}`));
      return h("div", { class: "pl-card" },
        h("p", { class: "hint", style: "margin:0" }, "A plugin source is an index.json that lists plugins. See docs/PLUGINS.md to publish your own."),
        box, ...status,
        h("div", { class: "pl-acts" },
          h("button", { class: "btn sm", onclick: () => { list.push({ name: "", url: "", enabled: true }); draw(); } }, "+ Add source"),
          h("button", { class: "btn sm primary", onclick: async () => {
            try { await P.api("PUT", "/plugins/sources", list); await P.api("GET", "/plugins/catalog?refresh=1").catch(() => {}); P.toast("Plugin sources saved"); reload(); } catch (ex) { P.toast(ex.message, true); }
          } }, "Save sources")));
    };

    const nUpd = Object.keys(updates).length;
    const body = {
      installed: () => installed.length ? h("div", { class: "pl-list" }, installed.map(installedCard))
        : h("div", { class: "empty" }, "No plugins yet. Plugins add pages, settings, dashboard sections and assistant tools. ",
          h("a", { href: "#/plugins", onclick: (e) => { e.preventDefault(); tab = "available"; draw(); } }, "Browse available plugins"), "."),
      available: () => h("div", { class: "pl-list" }, cat.error ? h("p", { class: "err" }, cat.error) : null,
        ...cat.sources.filter((s) => s.error).map((s) => h("p", { class: "err" }, `${s.name}: ${s.error}`)),
        ...(cat.plugins.length ? cat.plugins.map(availableCard) : [h("div", { class: "empty" }, "Your plugin sources offer no plugins.")]), urlBox()),
      sources: sourcesTab,
    };
    const draw = () => view.replaceChildren(...[
      h("div", { class: "head" }, h("h2", {}, "Plugins"),
        h("button", { class: "btn", onclick: async (e) => { e.target.disabled = true; await P.api("GET", "/plugins/catalog?refresh=1").catch(() => {}); reload(); } }, "Check for updates")),
      P.safeMode ? h("div", { class: "pl-warn", style: "margin-bottom:14px" }, "Safe mode: plugin scripts are not loaded. ", h("a", { href: location.pathname + "#/plugins" }, "Leave safe mode")) : null,
      h("div", { class: "pl-bar" }, h("div", { class: "tabs" }, [["installed", `Installed (${installed.length})`], ["available", "Available" + (nUpd ? ` · ${nUpd} update${nUpd > 1 ? "s" : ""}` : "")], ["sources", "Sources"]].map(([k, l]) =>
        h("button", { class: "btn sm" + (tab === k ? " on" : ""), onclick: () => { tab = k; draw(); } }, l)))),
      body[tab](),
      h("p", { class: "hint", style: "margin-top:14px" }, "If a plugin breaks the page, open Procyon with ?safemode at the end of the address (before the #) and turn the plugin off here.")].filter(Boolean));
    draw();
  }

  P.pages.plugins = page;
  P.nav.push({ page: "plugins", label: "Plugins", order: 68 });
})();
