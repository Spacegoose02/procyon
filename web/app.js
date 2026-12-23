"use strict";
// SGIU Procyon web UI. Plain JS, no build step. All text goes through
// textContent (via h()), never innerHTML, so app names can't inject markup.

const $ = (s) => document.querySelector(s);
const state = { status: null, system: null, templates: null };

// Feature modules (terminal.js, files.js, widgets.js, ...) register here:
//   Procyon.pages.terminal = async (view, arg) => { ... }
//   Procyon.nav.push({ page: "terminal", label: "Terminal", order: 50 })  (lower order = higher in the menu)
//   Procyon.appActions.push((app) => h("button", ...))     // extra buttons on app cards
//   Procyon.appsTools.push((apps) => Node or [Node])        // extra buttons in the dashboard's Apps header, before
//                                                          // Install app (bulk.js: Start all, Stop all, Check for updates, Update all)
//   Procyon.appBadges.push((app) => Node)                  // extra pills next to an app card's state (sync; load
//                                                          // data in a dashboardSections hook, which runs first)
//   Procyon.dashboardSections.push(async (sys, apps) => Node) // extra dashboard blocks: a notice pinned to the top, or
//                                                          // a widget users can move, resize and hide when the function
//                                                          // carries { id, title, w (columns of 12), order } (layout.js)
//   Procyon.settingsSections.push(() => Node)             // extra Settings sections (sync; fill async data later)
//   Procyon.onLogin.push(async (status) => {})             // runs once the shell shows, before the first route (plugins.js loads
//                                                          // plugin scripts here); the menu is rebuilt after
// They are loaded after app.js and must not touch other modules' DOM.
//   Procyon.appFormSections.push((app, sys) => Node)       // extra install/edit form sections (single-container mode);
//                                                          // mutate `app` directly. When any is registered, the
//                                                          // built-in Network fields are hidden (network.js owns them).
//   Procyon.stackFormSections.push((app, sys, composeBox) => Node) // the same for multi-container (compose) mode
//   Procyon.appSaved.push(async (app, body) => {})       // after an install/edit succeeds, for settings a module keeps
//                                                          // outside app.json (e.g. the app's proxy hostname)
// The public docs site, built from docs/ on GitHub. Linked from the sidebar and Settings → Help.
const DOCS_URL = "https://notes.sgiu.net/procyon";
window.Procyon = { docsURL: DOCS_URL, pages: {}, nav: [], appActions: [], appsTools: [], appBadges: [], dashboardSections: [], appFormSections: [], stackFormSections: [], appSaved: [], settingsSections: [], onLogin: [], state };

// ---------- theme ----------
// A theme (internal/themes) is a list of hex colors, a font name and effect
// names. applyTheme maps them onto the CSS custom properties and html classes
// that style.css defines, checking every value again, so a theme can never
// add CSS of its own. The last theme is kept in localStorage and applied here,
// before the first paint; themes.js fetches the server's choice after.
// ?theme=default skips the saved theme for one page load (an escape hatch).
const THEME_VARS = { bg: "--bg", panel: "--panel", panel2: "--panel2", line: "--line", text: "--text", muted: "--muted",
  accent: "--indigo", accent2: "--mint", onAccent: "--on-accent", red: "--red", amber: "--amber", green: "--green" };
const THEME_FONTS = ["system", "mono", "rounded", "serif", "condensed"];
const THEME_EFFECTS = ["scanlines", "glow", "pixel", "square", "grain", "caps", "hazard"];
function applyTheme(t, remember = true) {
  const root = document.documentElement;
  for (const v of Object.values(THEME_VARS)) root.style.removeProperty(v);
  root.className = root.className.split(/\s+/).filter((c) => c && !/^(fx-|font-|base-)/.test(c)).join(" ");
  if (!t || typeof t !== "object") return;
  for (const [k, v] of Object.entries(t.colors || {})) {
    if (THEME_VARS[k] && /^#(?:[0-9a-f]{3}|[0-9a-f]{6}|[0-9a-f]{8})$/i.test(v)) root.style.setProperty(THEME_VARS[k], v);
  }
  root.classList.add(t.base === "light" ? "base-light" : "base-dark");
  if (THEME_FONTS.includes(t.font) && t.font !== "system") root.classList.add("font-" + t.font);
  for (const e of Array.isArray(t.effects) ? t.effects : []) if (THEME_EFFECTS.includes(e)) root.classList.add("fx-" + e);
  const meta = document.querySelector('meta[name="theme-color"]');
  if (meta && t.colors && /^#[0-9a-f]{6}$/i.test(t.colors.panel)) meta.content = t.colors.panel;
  if (remember) try { localStorage.setItem("procyon.theme", JSON.stringify({ base: t.base, font: t.font, effects: t.effects, colors: t.colors })); } catch { /* private mode */ }
}
const themeOverride = new URLSearchParams(location.search).get("theme") === "default";
if (!themeOverride) { try { applyTheme(JSON.parse(localStorage.getItem("procyon.theme") || "null"), false); } catch { /* ignore */ } }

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
  if (!res.ok) { const e = new Error((data && data.error) || res.statusText); e.output = data && data.output; e.data = data; throw e; }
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
  $("#auth-code").classList.add("hidden"); $("#auth-code").value = "";
  // The one-time code from the installer proves this is the owner, not just someone on the network.
  $("#auth-setup-code").classList.toggle("hidden", !setup); $("#auth-setup-code").required = setup;
  $("#auth-setup-hint").classList.toggle("hidden", !setup);
  // The admin account is root, like Unraid. Other users are for file sharing only.
  $("#auth-user").disabled = setup; if (setup) $("#auth-user").value = "root";
  $("#auth-pass").autocomplete = setup ? "new-password" : "current-password";
  $("#auth-btn").textContent = setup ? "Create password" : "Log in";
  $("#auth-msg").textContent = setup ? "Welcome! Enter this server's setup code, then choose a password for root, the admin account." : "Log in to manage your server.";
  $("#auth-form").onsubmit = async (e) => {
    e.preventDefault(); $("#auth-err").textContent = "";
    const pw = $("#auth-pass").value;
    try {
      if (setup) {
        if (pw !== $("#auth-pass2").value) throw new Error("Passwords don't match");
        await api("POST", "/setup", { password: pw, setupCode: $("#auth-setup-code").value });
        $("#auth-setup-code").value = "";
      } else await api("POST", "/login", { username: $("#auth-user").value, password: pw, code: $("#auth-code").value });
      $("#auth-pass").value = $("#auth-pass2").value = $("#auth-code").value = "";
      boot();
    } catch (err) {
      if (err.data && err.data.twoFactor) {
        // Right password; two-factor is on, so ask for the code.
        $("#auth-code").classList.remove("hidden"); $("#auth-code").focus();
        $("#auth-msg").textContent = "Enter the code from your authenticator app, or a recovery code.";
        return;
      }
      $("#auth-err").textContent = err.message;
    }
  };
}
$("#logout").onclick = async () => { await api("POST", "/logout"); showAuth(false); };

// On phones the sidebar is a drawer behind the menu button in the top bar.
function setDrawer(open) {
  document.body.classList.toggle("nav-open", open);
  $("#menu-btn").setAttribute("aria-expanded", open);
}
$("#menu-btn").onclick = () => setDrawer(!document.body.classList.contains("nav-open"));
$("#scrim").onclick = () => setDrawer(false);
$("#side").addEventListener("click", (e) => { if (e.target.closest("a")) setDrawer(false); });
document.addEventListener("keydown", (e) => { if (e.key === "Escape") setDrawer(false); });

function mountNav() {
  const settings = document.querySelector('[data-nav="settings"]');
  // Modules load in parallel, so sort to keep the menu order stable.
  const nav = [...Procyon.nav].sort((a, b) => (a.order ?? 100) - (b.order ?? 100) || a.label.localeCompare(b.label));
  for (const n of nav) {
    if (document.querySelector(`[data-nav="${n.page}"]`)) continue;
    settings.before(h("a", { href: "#/" + n.page, "data-nav": n.page }, n.label));
  }
}

// Load every feature module the server lists (web/*.js except app.js), so
// adding a module never requires editing index.html.
async function loadModules(names) {
  if (Procyon.modulesLoaded) return;
  Procyon.modulesLoaded = true;
  await Promise.all((names || []).map((n) => new Promise((resolve) => {
    const el = document.createElement("script");
    el.src = n; el.onload = resolve;
    el.onerror = () => { console.error("module failed to load:", n); resolve(); };
    document.body.append(el);
  })));
}

async function boot() {
  Object.assign(Procyon, { h, api, toast, modal, icon, fmtBytes, route, applyTheme, themeOverride });
  const st = await (await fetch("/api/status")).json();
  state.status = st;
  await loadModules(st.modules);
  mountNav();
  if (st.needsSetup) return showAuth(true);
  if (!st.loggedIn) return showAuth(false);
  $("#auth").classList.add("hidden"); $("#shell").classList.remove("hidden");
  $("#host").textContent = st.hostname; $("#ver").textContent = "Version " + st.version;
  for (const fn of Procyon.onLogin) { try { await fn(st); } catch (e) { console.error(e); } }
  mountNav();
  route();
}

// ---------- router ----------
window.addEventListener("hashchange", route);
// Each visit draws into its own #view. A slow page that finishes after the
// user has moved on then draws into a node that's no longer shown, instead of
// over the page they're looking at.
async function route() {
  if ($("#shell").classList.contains("hidden")) return;
  const hash = location.hash.replace(/^#\/?/, "");
  const [page, arg] = hash.split("/");
  document.querySelectorAll("[data-nav]").forEach((a) => a.classList.toggle("active", a.dataset.nav === (page || "dashboard")));
  const cur = document.querySelector(`[data-nav="${page || "dashboard"}"]`);
  $("#topbar-title").textContent = cur ? cur.textContent : "Procyon";
  setDrawer(false);
  const view = h("main", { id: "view" }, h("p", { class: "muted" }, "Loading…")); $("#view").replaceWith(view);
  try {
    if (!page) await dashboard(view);
    else if (page === "store") await storePage(view);
    else if (page === "new") await editPage(view, null, arg ? decodeURIComponent(arg) : null);
    else if (page === "edit") await editPage(view, decodeURIComponent(arg));
    else if (page === "settings") await settingsPage(view);
    else if (Procyon.pages[page]) await Procyon.pages[page](view, arg ? decodeURIComponent(arg) : null);
    else view.replaceChildren(h("div", { class: "page-error" }, h("p", {}, "Not found. ", h("a", { href: "#/" }, "Back to the dashboard"))));
  } catch (err) { view.replaceChildren(h("div", { class: "page-error" }, h("p", { class: "err" }, err.message))); }
  // Pages without a menu entry (edit, install) name themselves in the phone top bar.
  if (!cur && view.isConnected) { const t = view.querySelector("h2"); $("#topbar-title").textContent = t ? t.textContent : "Procyon"; }
}

// ---------- dashboard ----------
// The dashboard is a list of blocks. Blocks with an id are widgets the user
// can move, resize and hide (layout.js arranges them); the rest are notices
// pinned to the top. A dashboardSections function becomes a widget when it
// carries an id: Object.assign(async (sys, apps) => Node, { id, title, w, order }).
async function dashboard(view) {
  const [sys, list] = await Promise.all([api("GET", "/system"), api("GET", "/apps")]);
  state.system = sys;
  const lay = Procyon.layout;
  const memUsed = (sys.memory.total || 0) - (sys.memory.available || 0);
  const bar = (pct) => h("div", { class: "bar" }, h("i", { style: `width:${Math.min(100, pct || 0).toFixed(0)}%` }));
  const stat = (k, v, pct) => h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v" }, v), pct !== undefined ? bar(pct) : null);
  const gpus = [sys.gpu.nvidia && "NVIDIA", sys.gpu.dri && "Intel/AMD (/dev/dri)"].filter(Boolean).join(", ") || "None detected";
  const disks = h("div", { class: "stat" }, h("div", { class: "k" }, sys.disks.length === 1 ? "Disk" : "Disks"),
    sys.disks.map((d) => h("div", { class: "disk-row" }, h("div", { class: "v" }, h("span", {}, d.path), " ", h("small", { class: "muted" }, `${fmtBytes(d.total - d.free)} / ${fmtBytes(d.total)}`)),
      bar(((d.total - d.free) / d.total) * 100))));
  const blocks = [
    { id: "stat-apps", title: "Apps running", w: 3, order: 0, node: stat("Apps running", `${list.filter((a) => a.state === "running").length} / ${list.length}`) },
    { id: "stat-memory", title: "Memory", w: 3, order: 1, node: stat("Memory", `${fmtBytes(memUsed)} / ${fmtBytes(sys.memory.total)}`, (memUsed / sys.memory.total) * 100) },
    { id: "stat-disks", title: "Disks", w: 3, order: 2, node: disks },
    { id: "stat-gpu", title: "GPU", w: 3, order: 3, node: stat("GPU", gpus) },
    { id: "stat-load", title: "Load and uptime", w: 3, order: 4, node: stat("Load · Uptime", `${sys.load} · ${sys.uptime}`) },
  ];
  const notices = [];
  if (!state.status.docker) notices.push(h("div", { class: "stat", style: "border-color:var(--red);margin-bottom:12px" }, h("div", { class: "k" }, "Docker unavailable"), h("div", {}, state.status.dockerError || "")));
  const sections = [...Procyon.dashboardSections].sort((a, b) => (a.order ?? 100) - (b.order ?? 100));
  await Promise.all(sections.map(async (fn) => {
    const meta = { id: fn.id, title: fn.title || fn.id, w: fn.w || 12, order: fn.order ?? 100 };
    // Hidden widgets aren't rendered; layout.js lists them so they can be shown again.
    if (fn.id && lay && lay.hidden(fn.id)) { blocks.push({ ...meta, node: null }); return; }
    try {
      const n = await fn(sys, list);
      if (!n) return;
      if (fn.id) blocks.push({ ...meta, node: n }); else notices.push(Object.assign(n, { _order: meta.order }));
    } catch (e) { console.error(e); }
  }));
  notices.sort((a, b) => (a._order ?? 100) - (b._order ?? 100));
  const grid = list.length ? h("div", { class: "grid" }, list.map(appCard))
    : h("div", { class: "empty" }, "No apps yet. ", h("a", { href: "#/store" }, "Browse the App Store"), " or ", h("a", { href: "#/new" }, "add a container"), ".");
  blocks.push({ id: "apps", title: "Apps", w: 12, order: 1000, node: h("div", {},
    h("div", { class: "head" }, h("h2", {}, "Apps"), h("div", { class: "apps-tools" },
      ...Procyon.appsTools.map((fn) => { try { return fn(list); } catch (e) { console.error(e); return null; } }),
      h("a", { class: "btn primary", href: "#/store" }, "Install app"))), grid) });
  blocks.sort((a, b) => a.order - b.order);
  const tools = h("div", { class: "head-tools" }, h("button", { class: "btn", onclick: () => route() }, "Refresh"));
  const head = h("div", { class: "head" }, h("h2", {}, "Dashboard"), tools);
  if (lay) return lay.arrange(view, { head, tools, notices, blocks });
  view.replaceChildren(head, ...notices, h("div", { class: "stats" }, blocks.filter((b) => b.id.startsWith("stat-")).map((b) => b.node)),
    ...blocks.filter((b) => !b.id.startsWith("stat-") && b.node).map((b) => b.node));
}

// An app counts as up while any of its containers runs, is paused, or crash
// loops: those all need a Stop button, not Start. Same as bulk.Eligible.
const ACTIVE = ["running", "partial", "restarting", "paused"];
const STATE_LABEL = { partial: "partly running", restarting: "crash looping" };
function appCard(a) {
  const running = ACTIVE.includes(a.state);
  const loop = (a.restarting || []).length > 0;
  const host = a.ipv4 || location.hostname;
  const open = a.webuiPort ? `${location.protocol}//${host}:${a.webuiPort}${a.webuiPath || ""}` : null;
  const act = (action, label, cls = "") => h("button", { class: "btn sm " + cls, onclick: (e) => doAction(e.target, a.name, action, label) }, label);
  return h("div", { class: "card" },
    h("div", { class: "card-top" }, icon(a.icon), h("div", {}, h("h3", {}, a.title || a.name), h("div", { class: "sub" }, a.image))),
    h("div", {}, h("span", { class: "pill " + a.state, title: loop ? "Docker keeps restarting " + a.restarting.join(", ") + ". Check the logs." : "" }, STATE_LABEL[a.state] || a.state), " ",
      ...Procyon.appBadges.map((fn) => { try { const b = fn(a); return b ? [b, " "] : null; } catch (e) { console.error(e); return null; } }),
      h("span", { class: "muted", style: "font-size:12px" }, a.status)),
    h("div", { class: "actions" },
      open && (a.state === "running" || a.state === "partial") ? h("a", { class: "btn sm primary", href: open, target: "_blank", rel: "noopener" }, "Open") : null,
      running ? act("stop", "Stop") : act("start", "Start"), act("restart", "Restart"),
      // updates.js shows the update in a dialog with live progress.
      Procyon.updateDialog ? h("button", { class: "btn sm", onclick: () => Procyon.updateDialog(a) }, "Update") : act("update", "Update"),
      Procyon.checkUpdates ? h("button", { class: "btn sm", title: "Ask the registry whether a newer version exists", onclick: () => Procyon.checkUpdates(a) }, "Check for updates") : null,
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
async function loadTemplates(refresh) {
  const r = await api("GET", "/templates" + (refresh ? "?refresh=1" : ""));
  state.templates = r.templates; state.sources = r.sources;
  return r;
}

async function storePage(view) {
  view.replaceChildren(h("p", { class: "muted" }, "Loading the app store… the first load downloads the catalogs."));
  await loadTemplates(false);
  const sources = ["All", ...new Set(state.templates.map((t) => t.source))];
  let src = sources.includes("Procyon Community") ? "Procyon Community" : "All", cat = "All", q = "";
  const grid = h("div", { class: "grid" });
  const count = h("span", { class: "muted" });
  const catSel = h("select", { style: "max-width:180px", onchange: (e) => { cat = e.target.value; draw(); } });
  const fillCats = () => {
    const cats = ["All", ...[...new Set(state.templates.filter((t) => src === "All" || t.source === src).map((t) => t.category || "Other"))].sort()];
    if (!cats.includes(cat)) cat = "All";
    catSel.replaceChildren(...cats.map((c) => h("option", { value: c, selected: c === cat }, c === "All" ? "All categories" : c)));
  };
  const draw = () => {
    const list = state.templates.filter((t) => (src === "All" || t.source === src) && (cat === "All" || (t.category || "Other") === cat) &&
      ((t.title || "") + " " + (t.description || "") + " " + (t.image || "")).toLowerCase().includes(q));
    count.textContent = `${list.length} apps`;
    grid.replaceChildren(...list.slice(0, 300).map(templateCard));
  };
  const tabs = h("div", { class: "tabs" }, sources.map((c) => h("button", { class: "btn sm" + (c === src ? " on" : ""), onclick: (e) => {
    src = c; tabs.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.target)); fillCats(); draw(); } }, c)));
  const errs = (state.sources || []).filter((s) => s.enabled && s.error).map((s) => h("p", { class: "err" }, `${s.name}: ${s.error}`));
  fillCats(); draw();
  view.replaceChildren(
    h("div", { class: "head" }, h("h2", {}, "App Store"),
      h("div", { style: "display:flex;gap:8px" },
        h("input", { placeholder: "Search apps…", style: "max-width:240px", oninput: (e) => { q = e.target.value.toLowerCase(); draw(); } }),
        catSel,
        Procyon.pages.bundles ? h("a", { class: "btn", href: "#/bundles" }, "App Bundles") : null,
        h("button", { class: "btn", onclick: async (e) => { e.target.disabled = true; await loadTemplates(true); route(); } }, "Refresh"))),
    tabs, ...errs, importBox(), h("p", {}, count), grid);
}

function templateCard(t) {
  return h("div", { class: "card" },
    h("div", { class: "card-top" }, icon(t.icon), h("div", {}, h("h3", {}, t.title || t.name), h("div", { class: "sub" }, [t.category, t.source, t.license].filter(Boolean).join(" · ")))),
    h("p", { class: "clamp" }, t.description || t.image || ""),
    h("div", { class: "actions" }, h("a", { class: "btn sm primary", href: "#/new/" + encodeURIComponent(t.id) }, "Install"),
      t.featured ? h("span", { class: "pill" }, "Featured") : null,
      t.compose ? h("span", { class: "pill" }, "multi-container") : null,
      /^https?:\/\//i.test(t.project || "") ? h("a", { class: "btn sm", href: t.project, target: "_blank", rel: "noopener" }, "Project site") : null));
}

function importBox() {
  const url = h("input", { placeholder: "Template URL: Unraid XML, docker-compose.yml or GitHub link" });
  const text = h("textarea", { rows: 6, placeholder: "…or paste an Unraid XML template or a docker-compose.yml here", class: "hidden mono" });
  const err = h("p", { class: "err" });
  const go = async () => {
    err.textContent = "";
    try {
      const t = await api("POST", "/store/import", { url: url.value, text: text.value });
      state.imported = t; location.hash = "#/new/" + encodeURIComponent(t.id);
    } catch (e) { err.textContent = e.message; }
  };
  return h("details", { class: "import" }, h("summary", {}, "Install from an Unraid template, compose file or URL"),
    h("div", { class: "multi", style: "margin-top:10px" }, url,
      h("button", { class: "link", type: "button", onclick: () => text.classList.toggle("hidden") }, "Paste text instead"), text,
      h("div", { class: "foot" }, h("button", { class: "btn primary", onclick: go }, "Open in install form")), err));
}

// ---------- add / edit form (Unraid-style template) ----------
async function editPage(view, editName, templateName) {
  let app = { name: "", title: "", image: "", ports: [], volumes: [], env: [], devices: [], gpu: "", network: "", restart: "unless-stopped" };
  if (editName) app = await api("GET", "/apps/" + encodeURIComponent(editName));
  else if (templateName) {
    let t = state.imported && state.imported.id === templateName ? state.imported : null;
    if (!t) {
      if (!state.templates) await loadTemplates(false);
      t = state.templates.find((x) => x.id === templateName) || state.templates.find((x) => x.name === templateName);
    }
    if (t) app = structuredClone(t);
  }
  const sys = state.system || (state.system = await api("GET", "/system"));
  app.ports ||= []; app.volumes ||= []; app.env ||= []; app.devices ||= [];

  const singleOnly = (el) => { el.classList.add("single-only"); if (app.compose) el.classList.add("hidden"); return el; };
  const field = (label, input, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, input, hint ? h("div", { class: "hint" }, hint) : null));
  const inp = (key, attrs = {}) => h("input", { value: app[key] ?? "", oninput: (e) => (app[key] = attrs.type === "number" ? +e.target.value : e.target.value), ...attrs });

  const listSection = (title, key, cls, blank, cols) => {
    const box = h("div", { class: "multi" });
    const draw = () => box.replaceChildren(...app[key].map((item, i) => h("div", { class: "multi-row " + cls },
      ...cols.map(([f, ph, type]) => type === "check"
        ? h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: item[f], onchange: (e) => (item[f] = e.target.checked) }), " " + ph)
        : type === "select"
        ? h("select", { onchange: (e) => (item[f] = e.target.value) }, ["tcp", "udp"].map((p) => h("option", { value: p, selected: (item[f] || "tcp") === p }, p)))
        : h("input", { placeholder: ph, title: (item && item.desc) || "", type: f === "value" && item.secret ? "password" : (type || "text"), value: key === "devices" ? item : item[f] ?? "",
            oninput: (e) => { if (key === "devices") app.devices[i] = e.target.value; else item[f] = type === "number" ? +e.target.value : e.target.value; } })),
      h("button", { class: "x", type: "button", title: "Remove", onclick: () => { app[key].splice(i, 1); draw(); } }, "×"))));
    draw();
    return h("div", { class: "section" }, h("h3", {}, title, h("button", { class: "btn sm", type: "button", onclick: () => { app[key].push(structuredClone(blank)); draw(); } }, "+ Add")), box);
  };

  const gpuOpt = (val, label, ok, why) => h("label", { class: ok ? "" : "off", title: ok ? "" : why },
    h("input", { type: "radio", name: "gpu", value: val, checked: (app.gpu || "") === val, disabled: !ok && (app.gpu || "") !== val, onchange: () => (app.gpu = val) }), label);
  const g = sys.gpu;

  let isStack = !!app.compose, imageRow;
  const composeBox = h("textarea", { rows: 18, class: "mono", spellcheck: "false", value: app.compose || "",
    placeholder: "services:\n  app:\n    image: ghcr.io/org/app:latest\n    ports: [\"8080:80\"]\n    volumes: [\"/srv/appdata/app:/data\"]",
    oninput: (e) => (app.compose = e.target.value) });
  const stackSection = h("div", { class: "section stack-mode" + (isStack ? "" : " hidden") }, h("h3", {}, "Compose"),
    h("p", { class: "hint" }, "Multi-container app defined by docker compose. Procyon sets the project name and labels; images must be prebuilt (no build:). Keep data under absolute host paths."),
    composeBox,
    ...Procyon.stackFormSections.map((fn) => { try { return fn(app, sys, composeBox); } catch (e) { console.error(e); return null; } }));
  const setMode = (stack) => {
    isStack = stack;
    form.querySelectorAll(".single-mode, .single-only").forEach((el) => el.classList.toggle("hidden", stack));
    stackSection.classList.toggle("hidden", !stack);
    imageRow.querySelector("input").required = !stack;
    if (!stack) app.compose = "";
    else app.compose = composeBox.value;
  };
  const modeToggle = field("Type", h("select", { onchange: (e) => setMode(e.target.value === "stack") },
    h("option", { value: "single", selected: !isStack }, "Single container (form)"),
    h("option", { value: "stack", selected: isStack }, "Multi-container (compose)")));
  const err = h("p", { class: "err" });
  const save = h("button", { class: "btn primary", type: "submit" }, editName ? "Apply" : "Install");
  const form = h("form", { class: "form", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = ""; save.disabled = true; save.textContent = editName ? "Applying…" : "Pulling image and starting…";
      const body = isStack ? { name: app.name, title: app.title, icon: app.icon, description: app.description, webuiPort: app.webuiPort, webuiPath: app.webuiPath, restart: app.restart, compose: app.compose, serviceLimits: app.serviceLimits, widget: app.widget } : { ...app, compose: "", devices: app.devices.filter(Boolean), env: app.env.filter((x) => x.key), ports: app.ports.filter((p) => p.container), volumes: app.volumes.filter((v) => v.host && v.container) };
      for (const k of ["source", "id", "category", "project", "state", "status", "containers"]) delete body[k];
      try {
        await api(editName ? "PUT" : "POST", editName ? "/apps/" + encodeURIComponent(editName) : "/apps", body);
        for (const fn of Procyon.appSaved) { try { await fn(app, body); } catch (e) { toast(e.message, true); } }
        toast(`${body.name} ${editName ? "updated" : "installed"}`); location.hash = "#/";
      } catch (ex) { err.textContent = ex.message + (ex.output ? "\n\n" + ex.output : ""); save.disabled = false; save.textContent = editName ? "Apply" : "Install"; }
    } },
    h("div", { class: "section" }, h("h3", {}, "Basics"),
      h("div", { class: "multi" },
        field("Name", inp("name", { required: true, pattern: "[a-z0-9][a-z0-9_\\-]*", disabled: !!editName, placeholder: "jellyfin" }), "Lowercase. Also used as the container name."),
        modeToggle,
        imageRow = singleOnly(field("Image", inp("image", { required: !isStack, placeholder: "jellyfin/jellyfin:latest" }), "Any Docker Hub or registry image, e.g. ghcr.io/org/app:tag")),
        field("Title", inp("title", { placeholder: "Shown on the dashboard" })),
        field("Icon URL", inp("icon", { placeholder: "https://…/icon.png" })),
        field("Web UI port", inp("webuiPort", { type: "number", min: 0, max: 65535, value: app.webuiPort || "" }), "Host port the Open button links to."),
        Procyon.appFormSections.length ? null : singleOnly(field("Network", h("select", { onchange: (e) => (app.network = e.target.value) },
          [["", "Bridge (default)"], ["host", "Host"], ["none", "None"]].map(([v, l]) => h("option", { value: v, selected: (app.network || "") === v }, l))), "Host networking ignores port mappings.")),
        field("Restart", h("select", { onchange: (e) => (app.restart = e.target.value) },
          ["unless-stopped", "always", "on-failure", "no"].map((v) => h("option", { value: v, selected: app.restart === v }, v)))))),
    h("div", { class: "single-mode" + (isStack ? " hidden" : "") },
    h("div", { class: "section" }, h("h3", {}, "GPU"),
      h("div", { class: "gpu-opts" }, gpuOpt("", "None", true),
        gpuOpt("nvidia", "NVIDIA", g.nvidia && g.nvidiaRuntime, g.nvidia ? "Install nvidia-container-toolkit (re-run the installer)" : "No NVIDIA GPU detected"),
        gpuOpt("intel", "Intel QuickSync", g.dri, "No /dev/dri found"), gpuOpt("amd", "AMD", g.dri, "No /dev/dri found")),
      h("div", { class: "hint", style: "margin-top:6px" }, "Passes the GPU into the container for hardware transcoding or compute.")),
    ...Procyon.appFormSections.map((fn) => { try { return fn(app, sys); } catch (e) { console.error(e); return null; } }),
    listSection("Ports", "ports", "port", { host: "", container: "", protocol: "tcp", label: "" },
      [["label", "Label"], ["host", "Host port", "number"], ["container", "Container port", "number"], ["protocol", "", "select"]]),
    listSection("Paths", "volumes", "vol", { label: "", host: sys.disks[1] ? sys.disks[1].path + "/" + (app.name || "app") : "", container: "", readOnly: false },
      [["label", "Label"], ["host", "Host path"], ["container", "Container path"], ["readOnly", "RO", "check"]]),
    listSection("Variables", "env", "env", { label: "", key: "", value: "" }, [["label", "Label"], ["key", "NAME"], ["value", "Value"]]),
    h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Advanced"),
      h("div", { class: "multi", style: "margin-top:12px" },
        field("Privileged", h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: app.privileged, onchange: (e) => (app.privileged = e.target.checked) }), " Give the container full access to the host (only if the app needs it)")),
        Procyon.appFormSections.length ? null : field("Network name", inp("network", { placeholder: "Custom Docker network (must already exist)" })),
        listSection("Extra devices", "devices", "dev", "", [[null, "/dev/ttyUSB0"]]),
        editName ? h("button", { class: "btn sm", type: "button", onclick: async () => modal("compose.yaml · " + editName, await api("GET", `/apps/${encodeURIComponent(editName)}/compose`)) }, "View generated compose.yaml") : null))),
    stackSection,
    err, h("div", { class: "foot" }, h("a", { class: "btn", href: "#/" }, "Cancel"), save));

  view.replaceChildren(h("div", { class: "head" }, h("h2", {}, editName ? "Edit " + editName : templateName ? "Install " + (app.title || app.name) : "Add Container")), form);
}

// ---------- settings ----------
function sourcesSection() {
  const box = h("div", { class: "multi" });
  let list = [];
  const draw = () => box.replaceChildren(...list.map((src, i) => h("div", { class: "multi-row src" },
      h("input", { type: "checkbox", style: "width:auto", checked: src.enabled, title: "Enabled", onchange: (e) => (src.enabled = e.target.checked) }),
      h("input", { value: src.name, placeholder: "Name", oninput: (e) => (src.name = e.target.value) }),
      h("input", { value: src.url, placeholder: "https://…", oninput: (e) => (src.url = e.target.value) }),
      h("select", { onchange: (e) => (src.kind = e.target.value) }, [["procyon", "Procyon index"], ["casaos", "CasaOS store zip"], ["unraid-repo", "Unraid template repo zip"], ["unraid", "Unraid XML"]]
        .map(([v, l]) => h("option", { value: v, selected: src.kind === v }, l))),
      h("button", { class: "x", type: "button", title: "Remove", onclick: () => { list.splice(i, 1); draw(); } }, "×"))),
    h("div", { class: "foot" },
      h("button", { class: "btn sm", type: "button", onclick: () => { list.push({ name: "", url: "", kind: "procyon", enabled: true }); draw(); } }, "+ Add source"),
      h("button", { class: "btn primary", type: "button", onclick: async () => {
        try { list = await api("PUT", "/store/sources", list); state.templates = null; toast("Store sources saved"); draw(); } catch (e) { toast(e.message, true); } } }, "Save sources")));
  api("GET", "/store/sources").then((l) => { list = l; draw(); }).catch((e) => box.replaceChildren(e.message));
  return h("div", { class: "section" }, h("h3", {}, "App Store sources"),
    h("p", { class: "hint" }, "Catalogs the App Store loads. Procyon index = a store/index.json like Procyon Community's; CasaOS store zip = a CasaOS app store archive; Unraid template repo zip = a GitHub archive of a repo of Unraid XML templates (e.g. https://github.com/linuxserver/templates/archive/refs/heads/main.zip); Unraid XML = one Unraid template."), box);
}

async function settingsPage(view) {
  const set = await api("GET", "/settings");
  const appdata = h("input", { value: set.appDataRoot }), tz = h("input", { value: set.timezone || "" });
  const upd = h("div", { class: "muted" }, "Checking for updates…");
  const row = (l, el) => h("div", { class: "row" }, h("label", {}, l), el);

  view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Settings")),
    h("div", { class: "form" },
      h("div", { class: "section" }, h("h3", {}, "General"), h("div", { class: "multi" },
        row("Default app data folder", appdata), row("Timezone", tz),
        h("div", { class: "foot" }, h("button", { class: "btn primary", onclick: async () => {
          try { await api("PUT", "/settings", { appDataRoot: appdata.value, timezone: tz.value }); toast("Settings saved"); state.templates = null; } catch (e) { toast(e.message, true); } } }, "Save")))),
      sourcesSection(),
      ...Procyon.settingsSections.map((fn) => { try { return fn(); } catch (e) { console.error(e); return null; } }),
      h("div", { class: "section" }, h("h3", {}, "Updates"), upd),
      h("div", { class: "section" }, h("h3", {}, "Help"),
        h("p", {}, "Guides for every page, from installing to backups and remote access, are on the ",
          h("a", { href: DOCS_URL, target: "_blank", rel: "noopener noreferrer" }, "Procyon docs site"),
          ". Found a bug or have an idea? ",
          h("a", { href: "https://github.com/Spacegoose02/procyon/issues", target: "_blank", rel: "noopener noreferrer" }, "Open an issue on GitHub"), "."))));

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
