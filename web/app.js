"use strict";
// SGIU Procyon web UI. Plain JS, no build step. All text goes through
// textContent (via h()), never innerHTML, so app names can't inject markup.

const $ = (s) => document.querySelector(s);
const state = { status: null, system: null, templates: null };

// Feature modules (terminal.js, files.js, widgets.js, ...) register here:
//   Procyon.pages.terminal = async (view, arg) => { ... }
//   Procyon.nav.push({ page: "terminal", label: "Terminal" })
//   Procyon.appActions.push((app) => h("button", ...))     // extra buttons on app cards
//   Procyon.dashboardSections.push(async (sys, apps) => Node) // extra dashboard blocks
// They are loaded after app.js and must not touch other modules' DOM.
window.Procyon = { pages: {}, nav: [], appActions: [], dashboardSections: [], state };

function h(tag, attrs = {}, ...kids) {
  const el = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k === "class") el.className = v;
    else if (k === "value") el.value = v;
    else if (k === "checked") el.checked = !!v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  for (const kid of kids.flat()) {
    if (kid === null || kid === undefined || kid === false) continue;
    el.append(kid instanceof Node ? kid : document.createTextNode(String(kid)));
  }
  return el;
}

async function api(method, path, body) {
  const opts = { method, headers: { "X-Procyon": "1" } };
  if (body !== undefined) { opts.headers["Content-Type"] = "application/json"; opts.body = JSON.stringify(body); }
  const res = await fetch("/api" + path, opts);
  const ct = res.headers.get("content-type") || "";
  const data = ct.includes("json") ? await res.json() : await res.text();
  if (res.status === 401 && path !== "/login") { showAuth(false); throw new Error("Please log in"); }
  if (!res.ok) { const e = new Error((data && data.error) || res.statusText); e.output = data && data.output; throw e; }
  return data;
}

function toast(msg, bad = false) {
  const t = $("#toast"); t.textContent = msg; t.className = "toast" + (bad ? " bad" : "");
  clearTimeout(toast.t); toast.t = setTimeout(() => t.classList.add("hidden"), bad ? 8000 : 3500);
}
function modal(title, body) { $("#modal-title").textContent = title; $("#modal-body").textContent = body || "(no output)"; $("#modal").classList.remove("hidden"); }
$("#modal-close").onclick = () => $("#modal").classList.add("hidden");

const fmtBytes = (n) => { if (!n) return "0 B"; const u = ["B","KB","MB","GB","TB","PB"]; let i = 0; while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; } return n.toFixed(i ? 1 : 0) + " " + u[i]; };

// ---------- auth ----------
function showAuth(setup) {
  $("#shell").classList.add("hidden"); $("#auth").classList.remove("hidden");
  $("#auth-pass2").classList.toggle("hidden", !setup);
  $("#auth-pass").autocomplete = setup ? "new-password" : "current-password";
  $("#auth-btn").textContent = setup ? "Create password" : "Log in";
  $("#auth-msg").textContent = setup ? "Welcome! Choose an admin password to finish setup." : "Log in to manage your server.";
  $("#auth-form").onsubmit = async (e) => {
    e.preventDefault(); $("#auth-err").textContent = "";
    const pw = $("#auth-pass").value;
    try {
      if (setup) {
        if (pw !== $("#auth-pass2").value) throw new Error("Passwords don't match");
        await api("POST", "/setup", { password: pw });
      } else await api("POST", "/login", { password: pw });
      $("#auth-pass").value = $("#auth-pass2").value = "";
      boot();
    } catch (err) { $("#auth-err").textContent = err.message; }
  };
}
$("#logout").onclick = async () => { await api("POST", "/logout"); showAuth(false); };

function mountNav() {
  const settings = document.querySelector('[data-nav="settings"]');
  for (const n of Procyon.nav) {
    if (document.querySelector(`[data-nav="${n.page}"]`)) continue;
    settings.before(h("a", { href: "#/" + n.page, "data-nav": n.page }, n.label));
  }
}

async function boot() {
  Object.assign(Procyon, { h, api, toast, modal, icon, fmtBytes, route });
  mountNav();
  const st = await (await fetch("/api/status")).json();
  state.status = st;
  if (st.needsSetup) return showAuth(true);
  if (!st.loggedIn) return showAuth(false);
  $("#auth").classList.add("hidden"); $("#shell").classList.remove("hidden");
  $("#host").textContent = st.hostname; $("#ver").textContent = "Version " + st.version;
  route();
}

// ---------- router ----------
window.addEventListener("hashchange", route);
async function route() {
  if ($("#shell").classList.contains("hidden")) return;
  const hash = location.hash.replace(/^#\/?/, "");
  const [page, arg] = hash.split("/");
  document.querySelectorAll("[data-nav]").forEach((a) => a.classList.toggle("active", a.dataset.nav === (page || "dashboard")));
  const view = $("#view"); view.replaceChildren(h("p", { class: "muted" }, "Loading…"));
  try {
    if (!page) await dashboard(view);
    else if (page === "store") await storePage(view);
    else if (page === "new") await editPage(view, null, arg ? decodeURIComponent(arg) : null);
    else if (page === "edit") await editPage(view, decodeURIComponent(arg));
    else if (page === "settings") await settingsPage(view);
    else if (Procyon.pages[page]) await Procyon.pages[page](view, arg ? decodeURIComponent(arg) : null);
    else view.replaceChildren(h("p", {}, "Not found"));
  } catch (err) { view.replaceChildren(h("p", { class: "err" }, err.message)); }
}

// ---------- dashboard ----------
async function dashboard(view) {
  const [sys, list] = await Promise.all([api("GET", "/system"), api("GET", "/apps")]);
  state.system = sys;
  const memUsed = (sys.memory.total || 0) - (sys.memory.available || 0);
  const stat = (k, v, pct) => h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v" }, v),
    pct !== undefined ? h("div", { class: "bar" }, h("i", { style: `width:${Math.min(100, pct).toFixed(0)}%` })) : null);
  const gpus = [sys.gpu.nvidia && "NVIDIA", sys.gpu.dri && "Intel/AMD (/dev/dri)"].filter(Boolean).join(", ") || "None detected";
  const stats = h("div", { class: "stats" },
    stat("Apps running", `${list.filter((a) => a.state === "running").length} / ${list.length}`),
    stat("Memory", `${fmtBytes(memUsed)} / ${fmtBytes(sys.memory.total)}`, (memUsed / sys.memory.total) * 100),
    ...sys.disks.map((d) => stat("Disk " + d.path, `${fmtBytes(d.total - d.free)} / ${fmtBytes(d.total)}`, ((d.total - d.free) / d.total) * 100)),
    stat("GPU", gpus), stat("Load · Uptime", `${sys.load} · ${sys.uptime}`));
  if (!state.status.docker) stats.prepend(h("div", { class: "stat", style: "grid-column:1/-1;border-color:var(--red)" }, h("div", { class: "k" }, "Docker unavailable"), h("div", {}, state.status.dockerError || "")));

  const grid = list.length ? h("div", { class: "grid" }, list.map(appCard))
    : h("div", { class: "empty" }, "No apps yet. ", h("a", { href: "#/store" }, "Browse the App Store"), " or ", h("a", { href: "#/new" }, "add a container"), ".");
  const extra = [];
  for (const fn of Procyon.dashboardSections) { try { const n = await fn(sys, list); if (n) extra.push(n); } catch (e) { console.error(e); } }
  view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Dashboard"), h("button", { class: "btn", onclick: () => route() }, "Refresh")), stats, ...extra,
    h("div", { class: "head" }, h("h2", {}, "Apps"), h("a", { class: "btn primary", href: "#/store" }, "Install app")), grid);
}

function appCard(a) {
  const running = a.state === "running";
  const open = a.webuiPort ? `${location.protocol}//${location.hostname}:${a.webuiPort}${a.webuiPath || ""}` : null;
  const act = (action, label, cls = "") => h("button", { class: "btn sm " + cls, onclick: (e) => doAction(e.target, a.name, action, label) }, label);
  return h("div", { class: "card" },
    h("div", { class: "card-top" }, icon(a.icon), h("div", {}, h("h3", {}, a.title || a.name), h("div", { class: "sub" }, a.image))),
    h("div", {}, h("span", { class: "pill " + a.state }, a.state), " ", h("span", { class: "muted", style: "font-size:12px" }, a.status)),
    h("div", { class: "actions" },
      open && running ? h("a", { class: "btn sm primary", href: open, target: "_blank", rel: "noopener" }, "Open") : null,
      running ? act("stop", "Stop") : act("start", "Start"), act("restart", "Restart"), act("update", "Update"),
      h("a", { class: "btn sm", href: "#/edit/" + encodeURIComponent(a.name) }, "Edit"),
      h("button", { class: "btn sm", onclick: () => showLogs(a.name) }, "Logs"),
      ...Procyon.appActions.map((fn) => { try { return fn(a); } catch (e) { console.error(e); return null; } }),
      h("button", { class: "btn sm danger", onclick: (e) => removeApp(e.target, a.name) }, "Remove")));
}
function icon(src) { return src ? h("img", { class: "icon", src, alt: "", loading: "lazy", onerror: (e) => e.target.replaceWith(h("div", { class: "icon" })) }) : h("div", { class: "icon" }); }

async function doAction(btn, name, action, label) {
  btn.disabled = true; btn.textContent = label + "…";
  try { await api("POST", `/apps/${encodeURIComponent(name)}/${action}`); toast(`${name}: ${action} done`); }
  catch (err) { toast(`${name}: ${err.message}`, true); }
  route();
}
async function showLogs(name) {
  try { const r = await api("GET", `/apps/${encodeURIComponent(name)}/logs`); modal("Logs · " + name, r.output); }
  catch (err) { modal("Logs · " + name, err.output || err.message); }
}
async function removeApp(btn, name) {
  if (!confirm(`Remove ${name}? The container is deleted; your app data folders are kept.`)) return;
  btn.disabled = true;
  try { await api("DELETE", `/apps/${encodeURIComponent(name)}`); toast(`${name} removed`); } catch (err) { toast(err.message, true); }
  route();
}

// ---------- store ----------
async function storePage(view) {
  state.templates = await api("GET", "/templates");
  const cats = ["All", ...new Set(state.templates.map((t) => t.category || "Other"))];
  let cat = "All", q = "";
  const grid = h("div", { class: "grid" });
  const draw = () => grid.replaceChildren(...state.templates
    .filter((t) => (cat === "All" || (t.category || "Other") === cat) && (t.title + " " + t.description + " " + t.image).toLowerCase().includes(q))
    .map((t) => h("div", { class: "card" },
      h("div", { class: "card-top" }, icon(t.icon), h("div", {}, h("h3", {}, t.title), h("div", { class: "sub" }, t.category || ""))),
      h("p", {}, t.description),
      h("div", { class: "actions" }, h("a", { class: "btn sm primary", href: "#/new/" + encodeURIComponent(t.name) }, "Install"),
        t.project ? h("a", { class: "btn sm", href: t.project, target: "_blank", rel: "noopener" }, "Project site") : null))));
  const tabs = h("div", { class: "tabs" }, cats.map((c) => h("button", { class: "btn sm" + (c === cat ? " on" : ""), onclick: (e) => { cat = c; tabs.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.target)); draw(); } }, c)));
  draw();
  view.replaceChildren(
    h("div", { class: "head" }, h("h2", {}, "App Store"), h("input", { placeholder: "Search apps…", style: "max-width:260px", oninput: (e) => { q = e.target.value.toLowerCase(); draw(); } })),
    h("p", { class: "muted" }, "Starter apps ship with Procyon. The community store and CasaOS import are coming in the next release."),
    tabs, grid);
}

// ---------- add / edit form (Unraid-style template) ----------
async function editPage(view, editName, templateName) {
  let app = { name: "", title: "", image: "", ports: [], volumes: [], env: [], devices: [], gpu: "", network: "", restart: "unless-stopped" };
  if (editName) app = await api("GET", "/apps/" + encodeURIComponent(editName));
  else if (templateName) {
    state.templates = state.templates || (await api("GET", "/templates"));
    const t = state.templates.find((x) => x.name === templateName);
    if (t) app = structuredClone(t);
  }
  const sys = state.system || (state.system = await api("GET", "/system"));
  app.ports ||= []; app.volumes ||= []; app.env ||= []; app.devices ||= [];

  const field = (label, input, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, input, hint ? h("div", { class: "hint" }, hint) : null));
  const inp = (key, attrs = {}) => h("input", { value: app[key] ?? "", oninput: (e) => (app[key] = attrs.type === "number" ? +e.target.value : e.target.value), ...attrs });

  const listSection = (title, key, cls, blank, cols) => {
    const box = h("div", { class: "multi" });
    const draw = () => box.replaceChildren(...app[key].map((item, i) => h("div", { class: "multi-row " + cls },
      ...cols.map(([f, ph, type]) => type === "check"
        ? h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: item[f], onchange: (e) => (item[f] = e.target.checked) }), " " + ph)
        : type === "select"
        ? h("select", { onchange: (e) => (item[f] = e.target.value) }, ["tcp", "udp"].map((p) => h("option", { value: p, selected: (item[f] || "tcp") === p }, p)))
        : h("input", { placeholder: ph, type: type || "text", value: key === "devices" ? item : item[f] ?? "",
            oninput: (e) => { if (key === "devices") app.devices[i] = e.target.value; else item[f] = type === "number" ? +e.target.value : e.target.value; } })),
      h("button", { class: "x", type: "button", title: "Remove", onclick: () => { app[key].splice(i, 1); draw(); } }, "×"))));
    draw();
    return h("div", { class: "section" }, h("h3", {}, title, h("button", { class: "btn sm", type: "button", onclick: () => { app[key].push(structuredClone(blank)); draw(); } }, "+ Add")), box);
  };

  const gpuOpt = (val, label, ok, why) => h("label", { class: ok ? "" : "off", title: ok ? "" : why },
    h("input", { type: "radio", name: "gpu", value: val, checked: (app.gpu || "") === val, disabled: !ok && (app.gpu || "") !== val, onchange: () => (app.gpu = val) }), label);
  const g = sys.gpu;

  const err = h("p", { class: "err" });
  const save = h("button", { class: "btn primary", type: "submit" }, editName ? "Apply" : "Install");
  const form = h("form", { class: "form", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = ""; save.disabled = true; save.textContent = editName ? "Applying…" : "Pulling image and starting…";
      const body = { ...app, devices: app.devices.filter(Boolean), env: app.env.filter((x) => x.key), ports: app.ports.filter((p) => p.container), volumes: app.volumes.filter((v) => v.host || v.container) };
      try {
        await api(editName ? "PUT" : "POST", editName ? "/apps/" + encodeURIComponent(editName) : "/apps", body);
        toast(`${body.name} ${editName ? "updated" : "installed"}`); location.hash = "#/";
      } catch (ex) { err.textContent = ex.message + (ex.output ? "\n\n" + ex.output : ""); save.disabled = false; save.textContent = editName ? "Apply" : "Install"; }
    } },
    h("div", { class: "section" }, h("h3", {}, "Basics"),
      h("div", { class: "multi" },
        field("Name", inp("name", { required: true, pattern: "[a-z0-9][a-z0-9_\\-]*", disabled: !!editName, placeholder: "jellyfin" }), "Lowercase. Also used as the container name."),
        field("Image", inp("image", { required: true, placeholder: "jellyfin/jellyfin:latest" }), "Any Docker Hub or registry image, e.g. ghcr.io/org/app:tag"),
        field("Title", inp("title", { placeholder: "Shown on the dashboard" })),
        field("Icon URL", inp("icon", { placeholder: "https://…/icon.png" })),
        field("Web UI port", inp("webuiPort", { type: "number", min: 0, max: 65535, value: app.webuiPort || "" }), "Host port the Open button links to."),
        field("Network", h("select", { onchange: (e) => (app.network = e.target.value) },
          [["", "Bridge (default)"], ["host", "Host"], ["none", "None"]].map(([v, l]) => h("option", { value: v, selected: (app.network || "") === v }, l))), "Host networking ignores port mappings."),
        field("Restart", h("select", { onchange: (e) => (app.restart = e.target.value) },
          ["unless-stopped", "always", "on-failure", "no"].map((v) => h("option", { value: v, selected: app.restart === v }, v)))))),
    h("div", { class: "section" }, h("h3", {}, "GPU"),
      h("div", { class: "gpu-opts" }, gpuOpt("", "None", true),
        gpuOpt("nvidia", "NVIDIA", g.nvidia && g.nvidiaRuntime, g.nvidia ? "Install nvidia-container-toolkit (re-run the installer)" : "No NVIDIA GPU detected"),
        gpuOpt("intel", "Intel QuickSync", g.dri, "No /dev/dri found"), gpuOpt("amd", "AMD", g.dri, "No /dev/dri found")),
      h("div", { class: "hint", style: "margin-top:6px" }, "Passes the GPU into the container for hardware transcoding or compute.")),
    listSection("Ports", "ports", "port", { host: "", container: "", protocol: "tcp", label: "" },
      [["label", "Label"], ["host", "Host port", "number"], ["container", "Container port", "number"], ["protocol", "", "select"]]),
    listSection("Paths", "volumes", "vol", { label: "", host: sys.disks[1] ? sys.disks[1].path + "/" + (app.name || "app") : "", container: "", readOnly: false },
      [["label", "Label"], ["host", "Host path"], ["container", "Container path"], ["readOnly", "RO", "check"]]),
    listSection("Variables", "env", "env", { label: "", key: "", value: "" }, [["label", "Label"], ["key", "NAME"], ["value", "Value"]]),
    h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Advanced"),
      h("div", { class: "multi", style: "margin-top:12px" },
        field("Privileged", h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: app.privileged, onchange: (e) => (app.privileged = e.target.checked) }), " Give the container full access to the host (only if the app needs it)")),
        field("Network name", inp("network", { placeholder: "Custom Docker network (must already exist)" })),
        listSection("Extra devices", "devices", "dev", "", [[null, "/dev/ttyUSB0"]]),
        editName ? h("button", { class: "btn sm", type: "button", onclick: async () => modal("compose.yaml · " + editName, await api("GET", `/apps/${encodeURIComponent(editName)}/compose`)) }, "View generated compose.yaml") : null)),
    err, h("div", { class: "foot" }, h("a", { class: "btn", href: "#/" }, "Cancel"), save));

  view.replaceChildren(h("div", { class: "head" }, h("h2", {}, editName ? "Edit " + editName : templateName ? "Install " + (app.title || app.name) : "Add Container")), form);
}

// ---------- settings ----------
async function settingsPage(view) {
  const set = await api("GET", "/settings");
  const appdata = h("input", { value: set.appDataRoot }), tz = h("input", { value: set.timezone || "" });
  const cur = h("input", { type: "password", placeholder: "Current password", autocomplete: "current-password" });
  const nxt = h("input", { type: "password", placeholder: "New password (8+ characters)", autocomplete: "new-password" });
  const upd = h("div", { class: "muted" }, "Checking for updates…");
  const row = (l, el) => h("div", { class: "row" }, h("label", {}, l), el);

  view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Settings")),
    h("div", { class: "form" },
      h("div", { class: "section" }, h("h3", {}, "General"), h("div", { class: "multi" },
        row("Default app data folder", appdata), row("Timezone", tz),
        h("div", { class: "foot" }, h("button", { class: "btn primary", onclick: async () => {
          try { await api("PUT", "/settings", { appDataRoot: appdata.value, timezone: tz.value }); toast("Settings saved"); state.templates = null; } catch (e) { toast(e.message, true); } } }, "Save")))),
      h("div", { class: "section" }, h("h3", {}, "Password"), h("div", { class: "multi" }, row("Current", cur), row("New", nxt),
        h("div", { class: "foot" }, h("button", { class: "btn", onclick: async () => {
          try { await api("POST", "/password", { current: cur.value, next: nxt.value }); cur.value = nxt.value = ""; toast("Password changed"); } catch (e) { toast(e.message, true); } } }, "Change password")))),
      h("div", { class: "section" }, h("h3", {}, "Updates"), upd)));

  try {
    const c = await api("GET", "/upgrade");
    if (!c.available) upd.replaceChildren(`You're on ${c.current}. Latest release is ${c.latest}.`);
    else {
      const btn = h("button", { class: "btn primary", onclick: async () => {
        btn.disabled = true; btn.textContent = "Upgrading…";
        try { const r = await api("POST", "/upgrade"); toast(`Upgraded to ${r.version}. Reloading…`); setTimeout(() => location.reload(), 5000); }
        catch (e) { toast(e.message, true); btn.disabled = false; btn.textContent = "Upgrade now"; } } }, "Upgrade now");
      upd.replaceChildren(h("p", {}, `Procyon ${c.latest} is available (you have ${c.current}). `, h("a", { href: c.url, target: "_blank", rel: "noopener" }, "Release notes")), btn);
    }
  } catch (e) { upd.replaceChildren(`Couldn't check for updates: ${e.message}`); }
}

window.addEventListener("DOMContentLoaded", boot);
