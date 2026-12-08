"use strict";
// Terminal module: a root shell on the host, a console into app containers and
// SSH to saved hosts, in xterm.js tabs. Sessions stay open while you browse
// other pages and close when you close their tab or the browser tab.
//
// Wire protocol (see internal/terminal): we send text frames "0<input>" or
// "1{cols,rows}"; the server sends binary output and one JSON text frame
// {"exit":n} or {"error":msg} at the end.
(() => {
  const P = window.Procyon;
  const sessions = [];
  let active = null, seq = 0, xtermLoad = null, ui = null;

  P.nav.push({ page: "terminal", label: "Terminal", order: 50 });
  P.appActions.push((a) => (a.state === "running" || a.state === "partial")
    ? P.h("a", { class: "btn sm", href: "#/terminal/" + encodeURIComponent("app:" + a.name), title: "Open a shell inside the container" }, "Console")
    : null);

  // ---------- lazy load xterm.js (≈0.5 MB, only when the page is opened) ----------
  function loadXterm() {
    if (xtermLoad) return xtermLoad;
    const css = document.createElement("link");
    css.rel = "stylesheet"; css.href = "vendor/xterm/xterm.css";
    document.head.append(css);
    const script = (src) => new Promise((ok, fail) => {
      const s = document.createElement("script");
      s.src = src; s.onload = ok; s.onerror = () => fail(new Error("Couldn't load " + src));
      document.head.append(s);
    });
    xtermLoad = script("vendor/xterm/xterm.js").then(() => script("vendor/xterm/addon-fit.js"))
      .catch((e) => { xtermLoad = null; throw e; });
    return xtermLoad;
  }

  const STYLE = `
.term-wrap{display:grid;grid-template-columns:250px 1fr;gap:14px;min-height:calc(100vh - 140px)}
.term-side{display:flex;flex-direction:column;gap:14px;min-width:0}
.term-box{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:12px;display:grid;gap:6px}
.term-box h3{font-size:12px;text-transform:uppercase;letter-spacing:.08em;color:var(--muted);margin:0 0 4px;display:flex;justify-content:space-between;align-items:center}
.term-item{display:flex;align-items:center;gap:6px;padding:6px 8px;border-radius:8px;cursor:pointer;color:var(--text);background:none;border:0;font:inherit;text-align:left;width:100%}
.term-item:hover{background:var(--panel2)}.term-item .grow{flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.term-item small{display:block;color:var(--muted);font-size:11px;overflow:hidden;text-overflow:ellipsis}
.term-item .x{background:none;border:0;color:var(--muted);cursor:pointer;padding:0 4px;font:inherit}.term-item .x:hover{color:var(--text)}
.term-item .x.del:hover{color:var(--red)}
.term-key{font:11px/1.4 ui-monospace,Menlo,Consolas,monospace;word-break:break-all;background:var(--bg);border:1px solid var(--line);border-radius:8px;padding:8px;user-select:all}
.term-main{display:flex;flex-direction:column;min-width:0;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.term-main.full{position:fixed;inset:0;z-index:15;border-radius:0}
.term-tabs{display:flex;align-items:center;gap:2px;padding:6px 6px 0;border-bottom:1px solid var(--line);overflow-x:auto;flex:none}
.term-tab{display:flex;align-items:center;gap:6px;padding:6px 10px;border:1px solid transparent;border-bottom:0;border-radius:8px 8px 0 0;color:var(--muted);cursor:pointer;white-space:nowrap;background:none;font:inherit}
.term-tab.on{color:var(--text);background:#0b0f17;border-color:var(--line)}
.term-tab i{width:7px;height:7px;border-radius:50%;background:var(--muted)}.term-tab i.open{background:var(--green)}.term-tab i.connecting{background:var(--amber)}.term-tab i.error{background:var(--red)}
.term-tab .x{background:none;border:0;color:var(--muted);cursor:pointer;padding:0 0 0 4px;font:inherit}.term-tab .x:hover{color:var(--red)}
.term-tabs .sp{flex:1}
.term-panes{flex:1;position:relative;background:#0b0f17;min-height:300px}
.term-pane{position:absolute;inset:8px 4px 4px 10px}
.term-empty{position:absolute;inset:0;display:grid;place-items:center;color:var(--muted);text-align:center;padding:20px}
.term-form{display:grid;gap:6px}.term-form .two{display:grid;grid-template-columns:1fr 80px;gap:6px}
@media(max-width:900px){.term-wrap{grid-template-columns:1fr}.term-panes{min-height:60vh}}`;

  // replaceChildren that skips null/false and flattens arrays, like h() does.
  const fill = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));

  function ensureStyle() {
    if (document.getElementById("term-style")) return;
    const s = document.createElement("style"); s.id = "term-style"; s.textContent = STYLE;
    document.head.append(s);
  }

  // ---------- sessions ----------
  const THEME = { background: "#0b0f17", foreground: "#e6edf3", cursor: "#5eead4", selectionBackground: "#6366f155",
    black: "#1b2330", brightBlack: "#5c6b80", blue: "#6d8bff", brightBlue: "#93a8ff", cyan: "#5eead4", brightCyan: "#99f6e4",
    green: "#4ade80", brightGreen: "#86efac", magenta: "#c084fc", brightMagenta: "#d8b4fe", red: "#f87171", brightRed: "#fca5a5",
    white: "#cbd5e1", brightWhite: "#f8fafc", yellow: "#fbbf24", brightYellow: "#fde68a" };

  function copyText(text) {
    if (navigator.clipboard && window.isSecureContext) return navigator.clipboard.writeText(text);
    // Plain-http LAN pages have no clipboard API; fall back to execCommand.
    const ta = document.createElement("textarea"); ta.value = text; ta.style.position = "fixed"; ta.style.opacity = "0";
    document.body.append(ta); ta.select();
    try { document.execCommand("copy"); } finally { ta.remove(); }
    return Promise.resolve();
  }

  function openSession(spec) {
    const term = new window.Terminal({
      cursorBlink: true, fontSize: 14, scrollback: 5000, theme: THEME, allowProposedApi: false,
      fontFamily: "ui-monospace, 'Cascadia Mono', Menlo, Consolas, 'DejaVu Sans Mono', 'Liberation Mono', monospace",
    });
    const fit = new window.FitAddon.FitAddon();
    term.loadAddon(fit);
    const s = { id: ++seq, spec, term, fit, ws: null, state: "connecting", el: P.h("div", { class: "term-pane" }), opened: false };
    // Ctrl+Shift+C copies the selection; Ctrl+V and Ctrl+Shift+V paste through the browser.
    term.attachCustomKeyEventHandler((e) => {
      if (e.type !== "keydown" || !e.ctrlKey) return true;
      const k = e.key.toLowerCase();
      if (e.shiftKey && k === "c") { if (term.hasSelection()) copyText(term.getSelection()); e.preventDefault(); return false; }
      if (k === "v") return false; // let the browser fire a paste event
      return true;
    });
    term.onData((d) => {
      if (s.ws && s.ws.readyState === WebSocket.OPEN && s.state === "open") s.ws.send("0" + d);
      else if (d === "\r" && s.state !== "connecting") connect(s);
    });
    term.onResize(({ cols, rows }) => { if (s.ws && s.ws.readyState === WebSocket.OPEN) s.ws.send("1" + JSON.stringify({ cols, rows })); });
    sessions.push(s);
    activate(s);
    connect(s);
    return s;
  }

  function connect(s) {
    const q = new URLSearchParams();
    for (const [k, v] of Object.entries(s.spec)) if (k !== "title" && v !== undefined && v !== "") q.set(k, v);
    q.set("cols", s.term.cols); q.set("rows", s.term.rows);
    s.state = "connecting"; drawTabs();
    const ws = new WebSocket(`${location.protocol === "https:" ? "wss" : "ws"}://${location.host}/api/terminal/ws?${q}`);
    ws.binaryType = "arraybuffer";
    s.ws = ws;
    ws.onopen = () => { if (s.ws !== ws) return; s.state = "open"; drawTabs(); };
    ws.onmessage = (e) => {
      if (typeof e.data !== "string") { s.term.write(new Uint8Array(e.data)); return; }
      let m = {}; try { m = JSON.parse(e.data); } catch { return; }
      if (m.error) { s.state = "error"; s.term.write(`\r\n\x1b[31m${m.error}\x1b[0m\r\n\x1b[90mPress Enter to retry.\x1b[0m\r\n`); }
      else if ("exit" in m) { s.state = "exited"; s.term.write(`\r\n\x1b[90m[exited with code ${m.exit}. Press Enter to start again]\x1b[0m\r\n`); }
      drawTabs();
    };
    ws.onclose = () => {
      if (s.ws !== ws) return;
      if (s.state === "open" || s.state === "connecting") {
        s.state = "error";
        s.term.write("\r\n\x1b[90m[connection lost. Press Enter to reconnect]\x1b[0m\r\n");
      }
      drawTabs();
    };
  }

  function closeSession(s) {
    if (s.ws) { const ws = s.ws; s.ws = null; ws.close(); }
    s.term.dispose(); s.el.remove();
    sessions.splice(sessions.indexOf(s), 1);
    if (active === s) active = sessions[sessions.length - 1] || null;
    if (active) activate(active); else { drawTabs(); drawPanes(); }
  }

  function activate(s) { active = s; drawTabs(); drawPanes(); }

  function fitActive() {
    if (!active || !active.el.isConnected || active.el.clientWidth < 20 || active.el.clientHeight < 20) return;
    try { active.fit.fit(); } catch { /* not laid out yet */ }
  }

  // ---------- page ----------
  function title(s) { return s.spec.title || s.spec.kind; }

  function drawTabs() {
    if (!ui || !ui.tabs.isConnected) return;
    const h = P.h;
    fill(ui.tabs,
      ...sessions.map((s) => h("div", { class: "term-tab" + (s === active ? " on" : ""), title: title(s), onclick: () => activate(s) },
        h("i", { class: s.state }), title(s),
        h("button", { class: "x", title: "Close", onclick: (e) => { e.stopPropagation(); closeSession(s); } }, "×"))),
      h("span", { class: "sp" }),
      sessions.length ? h("button", { class: "btn sm", style: "margin:0 4px 6px", onclick: toggleFull }, ui.main.classList.contains("full") ? "Exit full screen" : "Full screen") : null);
  }

  function toggleFull() {
    ui.main.classList.toggle("full"); drawTabs();
    setTimeout(() => { fitActive(); active && active.term.focus(); }, 0);
  }

  function drawPanes() {
    if (!ui || !ui.panes.isConnected) return;
    for (const s of sessions) s.el.style.visibility = s === active ? "visible" : "hidden";
    const want = sessions.map((s) => s.el);
    if (!sessions.length) want.push(P.h("div", { class: "term-empty" }, "Pick something on the left to open a terminal. Sessions keep running while you visit other pages."));
    ui.panes.replaceChildren(...want);
    for (const s of sessions) if (!s.opened && s === active) { s.term.open(s.el); s.opened = true; }
    fitActive();
    if (active) active.term.focus();
  }

  // ?arg is "shell", "app:<name>[/<container>]" or "ssh:<id>" (from links like the Console button)
  function specFromArg(arg, hosts) {
    if (arg === "shell") return { kind: "shell", title: "Host shell" };
    if (arg.startsWith("app:")) {
      const [app, container] = arg.slice(4).split("/");
      return { kind: "app", app, container, title: container && container !== app ? `${app} › ${container}` : app };
    }
    if (arg.startsWith("ssh:")) {
      const h = hosts.find((x) => x.id === arg.slice(4));
      return h ? { kind: "ssh", id: h.id, title: h.name } : null;
    }
    return null;
  }

  // "user@host:port", "host", "[v6]:port" or a bare IPv6 address.
  function parseQuick(str) {
    let user = "", rest = str.trim(), port = "";
    const at = rest.lastIndexOf("@");
    if (at >= 0) { user = rest.slice(0, at); rest = rest.slice(at + 1); }
    let m;
    if ((m = rest.match(/^\[([^\]]+)\](?::(\d+))?$/))) { rest = m[1]; port = m[2] || ""; }
    else if ((m = rest.match(/^([^:]+):(\d+)$/))) { rest = m[1]; port = m[2]; }
    return { host: rest, user, port };
  }

  P.pages.terminal = async (view, arg) => {
    const h = P.h;
    ensureStyle();
    const [info, hosts, appList] = await Promise.all([
      P.api("GET", "/terminal/info"), P.api("GET", "/terminal/hosts"), P.api("GET", "/apps").catch(() => []), loadXterm()]);
    const open = (spec) => { if (spec) openSession(spec); };

    // Sidebar: this server, apps, saved hosts, quick connect, key.
    const appItems = [];
    for (const a of appList.filter((a) => a.state === "running" || a.state === "partial")) {
      const cs = a.containers && a.containers.length > 1 ? a.containers : [null];
      for (const c of cs) appItems.push(h("button", { class: "term-item", onclick: () => open(specFromArg("app:" + a.name + (c ? "/" + c : ""), hosts)) },
        P.icon(a.icon), h("span", { class: "grow" }, a.title || a.name, c ? h("small", {}, c) : null)));
    }
    appItems.forEach((b) => { const i = b.querySelector(".icon"); if (i) i.style.cssText = "width:22px;height:22px;padding:2px;border-radius:6px"; });

    const hostBox = h("div", { class: "term-box" });
    const drawHosts = (edit) => {
      const items = hosts.map((x) => h("div", { class: "term-item", onclick: () => open({ kind: "ssh", id: x.id, title: x.name }) },
        h("span", { class: "grow" }, x.name, h("small", {}, `${x.user ? x.user + "@" : ""}${x.host}${x.port && x.port !== 22 ? ":" + x.port : ""}`)),
        h("button", { class: "x", title: "Edit", onclick: (e) => { e.stopPropagation(); drawHosts(x); } }, "✎"),
        h("button", { class: "x del", title: "Delete", onclick: async (e) => {
          e.stopPropagation();
          if (!confirm(`Delete saved host ${x.name}?`)) return;
          try { await P.api("DELETE", "/terminal/hosts/" + encodeURIComponent(x.id)); hosts.splice(hosts.indexOf(x), 1); drawHosts(); }
          catch (err) { P.toast(err.message, true); }
        } }, "×")));
      let form = null;
      if (edit) {
        const f = { name: h("input", { placeholder: "Name (e.g. NAS)", value: edit.name || "" }), host: h("input", { placeholder: "Host or IP", required: true, value: edit.host || "" }),
          port: h("input", { placeholder: "22", type: "number", min: 1, max: 65535, value: edit.port || "" }), user: h("input", { placeholder: "User (e.g. root)", value: edit.user || "" }) };
        const err = h("div", { class: "err", style: "font-size:12px" });
        form = h("form", { class: "term-form", onsubmit: async (e) => {
            e.preventDefault(); err.textContent = "";
            const body = { name: f.name.value, host: f.host.value, user: f.user.value, port: +f.port.value || 0 };
            try {
              const saved = await P.api(edit.id ? "PUT" : "POST", "/terminal/hosts" + (edit.id ? "/" + encodeURIComponent(edit.id) : ""), body);
              const i = hosts.findIndex((x) => x.id === saved.id);
              if (i >= 0) hosts[i] = saved; else hosts.push(saved);
              drawHosts();
            } catch (ex) { err.textContent = ex.message; }
          } },
          f.name, h("div", { class: "two" }, f.host, f.port), f.user, err,
          h("div", { style: "display:flex;gap:6px;justify-content:flex-end" },
            h("button", { class: "btn sm", type: "button", onclick: () => drawHosts() }, "Cancel"),
            h("button", { class: "btn sm primary", type: "submit" }, edit.id ? "Save" : "Add host")));
      }
      const quick = h("input", { placeholder: "Quick connect: user@host:port" });
      fill(hostBox,
        h("h3", {}, "SSH hosts", edit ? null : h("button", { class: "btn sm", onclick: () => drawHosts({}) }, "+ Add")),
        ...items, items.length || edit ? null : h("div", { class: "hint" }, "No saved hosts yet."),
        form,
        h("form", { onsubmit: (e) => { e.preventDefault(); const q = parseQuick(quick.value); if (!q.host) return;
            open({ kind: "ssh", ...q, title: quick.value.trim() }); quick.value = ""; } }, quick),
        info.ssh ? null : h("div", { class: "err", style: "font-size:12px" }, "The ssh client isn't installed on this server. Install it with: apt install openssh-client"));
      if (form) form.querySelector("input").focus();
    };
    drawHosts();

    const keyBox = h("div", { class: "term-box" });
    const drawKey = (pub) => fill(keyBox,h("h3", {}, "Procyon SSH key"),
      pub ? [h("div", { class: "term-key" }, pub),
        h("div", { style: "display:flex;gap:6px" }, h("button", { class: "btn sm", onclick: () => copyText(pub).then(() => P.toast("Public key copied")) }, "Copy public key")),
        h("div", { class: "hint" }, "Add it to ~/.ssh/authorized_keys on other machines to log in without a password. From the host shell: ",
          h("code", {}, `ssh-copy-id -i ${info.keyPath}.pub user@host`))]
      : [h("div", { class: "hint" }, "Create a key so you can log in to other machines without typing a password."),
        h("button", { class: "btn sm", disabled: !info.sshKeygen, onclick: async (e) => {
          e.target.disabled = true;
          try { drawKey((await P.api("POST", "/terminal/key")).publicKey); } catch (err) { P.toast(err.message, true); e.target.disabled = false; }
        } }, "Generate key")]);
    drawKey(info.publicKey);

    const tabs = h("div", { class: "term-tabs" }), panes = h("div", { class: "term-panes" });
    const main = h("div", { class: "term-main" }, tabs, panes);
    if (ui && ui.ro) ui.ro.disconnect();
    ui = { tabs, panes, main, ro: new ResizeObserver(() => fitActive()) };
    ui.ro.observe(panes);

    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Terminal"),
        h("button", { class: "btn primary", onclick: () => open(specFromArg("shell")) }, "New host shell")),
      h("div", { class: "term-wrap" },
        h("div", { class: "term-side" },
          h("div", { class: "term-box" }, h("h3", {}, "This server"),
            h("button", { class: "term-item", onclick: () => open(specFromArg("shell")) }, h("span", { class: "grow" }, "Host shell", h("small", {}, info.shell || "")))),
          h("div", { class: "term-box" }, h("h3", {}, "App consoles"), ...(appItems.length ? appItems : [h("div", { class: "hint" }, "No running apps.")])),
          hostBox, keyBox),
        main));

    drawTabs(); drawPanes();
    if (arg) {
      open(specFromArg(arg, hosts));
      history.replaceState(null, "", "#/terminal"); // so a refresh doesn't open another tab
    }
  };
})();
