"use strict";
// remote module: Remote access. Reach the server from outside the home
// network through Tailscale (no ports to open) or a WireGuard server (one
// UDP port), set up from here like Unraid's VPN manager.
// Backend: internal/remote. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "remote", label: "Remote access", order: 46 });

  const ADMIN = "https://login.tailscale.com/admin/machines";
  const css = `
.ra-intro{color:var(--muted);margin:0 0 14px;max-width:900px}
.ra-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,460px),1fr));gap:14px;align-items:start}
.ra-card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:16px;display:grid;gap:14px;min-width:0}
.ra-card h3{margin:0;display:flex;align-items:center;gap:10px;font-size:16px}.ra-card h3 .pill{font-weight:400}
.ra-sub{color:var(--muted);font-size:13px;margin-top:-8px}
.ra-form{display:grid;gap:10px}.ra-form .two{display:grid;grid-template-columns:1fr 1fr;gap:10px}
.ra-form label{display:grid;gap:4px;font-size:12px;color:var(--muted)}
.ra-form label.check{display:flex;gap:8px;align-items:flex-start;color:var(--text);font-size:13px}.ra-form label.check input{width:auto;margin-top:3px}
.ra-form label.check small{display:block;color:var(--muted);font-size:12px}
.ra-inline{display:flex;gap:6px}.ra-inline input{flex:1;min-width:0}
.ra-kv{margin:0;display:grid;grid-template-columns:max-content 1fr;gap:6px 14px;font-size:13px}.ra-kv dt{color:var(--muted)}.ra-kv dd{margin:0;min-width:0;overflow-wrap:anywhere}
.ra-banner{border-radius:10px;padding:10px 14px;font-size:13px;display:grid;gap:6px}
.ra-banner.info{border:1px solid var(--sel-line);background:var(--sel)}.ra-banner.warn{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--warn-text)}
.ra-banner.err{border:1px solid var(--bad-line);background:var(--bad-bg);color:var(--bad-text);white-space:pre-wrap}
.ra-login{display:flex;gap:16px;align-items:center;flex-wrap:wrap}.ra-login canvas{border-radius:8px;background:#fff;padding:6px}
.ra-table{width:100%;border-collapse:collapse;font-size:13px;display:table!important}
.ra-table select{width:auto;max-width:150px;font-size:12px;padding:5px 6px}.ra-table .nw{white-space:nowrap}.ra-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:6px 8px;border-bottom:1px solid var(--line)}
.ra-table td{padding:8px;border-bottom:1px solid var(--line);vertical-align:middle}.ra-table tr:last-child td{border-bottom:0}
.ra-table td.act{text-align:right;white-space:nowrap}.ra-table .sub{color:var(--muted);font-size:12px}
.ra-dot{width:9px;height:9px;border-radius:50%;display:inline-block;background:var(--line);margin-right:6px}.ra-dot.on{background:var(--green)}
.ra-access{display:grid;gap:6px}.ra-access label{display:flex;gap:8px;align-items:flex-start;border:1px solid var(--line);border-radius:8px;padding:8px 10px;cursor:pointer;color:var(--text);font-size:13px}
.ra-access label:has(input:checked){border-color:var(--indigo);background:var(--sel)}.ra-access input{width:auto;margin-top:3px}.ra-access small{display:block;color:var(--muted)}
.ra-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(560px,96vw)}
.ra-dlg::backdrop{background:#000a}.ra-dlg form{padding:18px;display:grid;gap:12px}.ra-dlg h3{margin:0}
.ra-qr{display:grid;justify-items:center;gap:10px}.ra-qr canvas{background:#fff;border-radius:8px;padding:8px;max-width:100%;height:auto}
.ra-conf{max-height:180px;overflow:auto;white-space:pre;background:var(--well);border:1px solid var(--line);border-radius:8px;padding:10px;font-size:12px;width:100%;box-sizing:border-box;margin:0}
@media(max-width:600px){.ra-form .two{grid-template-columns:1fr}.ra-table .hide-sm{display:none}.ra-kv{grid-template-columns:1fr}.ra-kv dt{margin-top:4px}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const ACCESS = [
    ["server", "This server only", "The Procyon page and the apps on this server.", "Server only"],
    ["lan", "Server and home network", "Also the router, printers and other devices at home.", "Server + home"],
    ["full", "All traffic", "Everything the device does goes through home, like a privacy VPN on public Wi-Fi.", "All traffic"],
  ];
  const accessLabel = (a) => (ACCESS.find((x) => x[0] === a) || [a, a])[1];
  const ago = (t) => {
    if (!t) return "never";
    const s = Math.max(0, Math.round((Date.now() - new Date(t)) / 1000));
    if (s < 60) return s + " s ago";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    if (s < 86400) return Math.round(s / 3600) + " h ago";
    return Math.round(s / 86400) + " d ago";
  };
  const procyonURL = (host) => `${location.protocol}//${host}${location.port ? ":" + location.port : ""}/`;

  let qrLoaded;
  const loadQR = () => (qrLoaded ||= new Promise((resolve, reject) => {
    if (window.qrcode) return resolve();
    const s = Object.assign(document.createElement("script"), { src: "vendor/qrcode/qrcode.js", onload: resolve, onerror: () => reject(new Error("QR code library didn't load")) });
    document.body.append(s);
  }));
  function drawQR(canvas, text, size) {
    const qr = window.qrcode(0, "L");
    qr.addData(text); qr.make();
    const n = qr.getModuleCount(), scale = Math.max(2, Math.floor(size / n));
    canvas.width = canvas.height = n * scale;
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "#fff"; ctx.fillRect(0, 0, canvas.width, canvas.height); ctx.fillStyle = "#000";
    for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (qr.isDark(r, c)) ctx.fillRect(c * scale, r * scale, scale, scale);
  }

  function dialog(title, kids, buttons = []) {
    const { h } = P;
    const err = h("p", { class: "err", style: "margin:0" });
    const dlg = h("dialog", { class: "ra-dlg", onclose: () => dlg.remove() });
    const foot = h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, buttons.length ? "Cancel" : "Close"));
    for (const b of buttons) {
      const btn = h("button", { class: "btn" + (b.primary ? " primary" : ""), type: "button", onclick: async () => {
        err.textContent = ""; btn.disabled = true;
        try { if ((await b.run()) !== false) dlg.close(); } catch (e) { err.textContent = e.message; } finally { btn.disabled = false; }
      } }, b.label);
      foot.append(btn);
    }
    dlg.append(h("form", { method: "dialog", onsubmit: (e) => e.preventDefault() }, h("h3", {}, title), ...kids, err, foot));
    document.body.append(dlg);
    dlg.showModal();
    return dlg;
  }

  // Runs a long action on a button, with its output in a modal on failure.
  async function busy(btn, text, fn) {
    const old = btn.textContent;
    btn.disabled = true; btn.textContent = text;
    try { return await fn(); } catch (e) {
      if (e.output) P.modal(e.message, e.output); else P.toast(e.message, true);
    } finally { btn.disabled = false; btn.textContent = old; }
  }

  // ---------- Tailscale ----------
  function tsSettingsForm(s, lan) {
    const { h } = P;
    const routes = (s.routes || []).join(", ");
    return h("div", { class: "ra-form" },
      h("label", {}, "Name on your tailnet", h("input", { value: s.hostname || "", placeholder: "Blank: the server's own name", autocomplete: "off",
        oninput: (e) => { s.hostname = e.target.value.trim(); } })),
      h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!s.advertiseLan, onchange: (e) => { s.advertiseLan = e.target.checked; } }),
        h("span", {}, `Share the home network${lan ? " (" + lan.subnet + ")" : ""}`,
          h("small", {}, "Devices on your tailnet can reach the router, printers and everything else at home through this server (a subnet router)."))),
      h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!s.exitNode, onchange: (e) => { s.exitNode = e.target.checked; } }),
        h("span", {}, "Offer this server as an exit node", h("small", {}, "Phones and laptops can send all their traffic through home, e.g. on public Wi-Fi."))),
      h("details", {}, h("summary", { class: "hint", style: "cursor:pointer" }, "More options"),
        h("div", { class: "ra-form", style: "margin-top:10px" },
          h("label", {}, "Other subnets to share", h("input", { value: routes, placeholder: "e.g. 192.168.20.0/24, 10.0.5.0/24",
            oninput: (e) => { s.routes = e.target.value.split(/[\s,]+/).filter(Boolean); } })),
          h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!s.acceptDns, onchange: (e) => { s.acceptDns = e.target.checked; } }),
            h("span", {}, "Use the tailnet's DNS on this server", h("small", {}, "Off is usual for servers, so containers keep resolving names the way they do now."))))));
  }

  function tsCard(data, redraw) {
    const { h, api } = P;
    const ts = data.tailscale;
    const card = h("div", { class: "ra-card" });
    const state = ts.backendState;
    const running = state === "Running";
    const pill = !ts.installed ? ["Not installed", ""] : running ? ["Connected", "running"] : ts.connecting || ts.authUrl ? ["Waiting for login", "missing"]
      : state === "Stopped" ? ["Disconnected", "exited"] : !ts.daemon ? ["Not running", "exited"] : ["Not logged in", "missing"];
    card.append(h("h3", {}, "Tailscale", h("span", { class: "pill " + pill[1] }, pill[0])),
      h("div", { class: "ra-sub" }, "Nothing to open on your router. Install the Tailscale app on your phone or laptop, log in with the same account, and this server is reachable from anywhere."));

    if (!ts.installed) {
      const btn = h("button", { class: "btn primary", onclick: () => busy(btn, "Installing… (about a minute)", async () => {
        await api("POST", "/remote/tailscale/install"); P.toast("Tailscale installed"); redraw();
      }) }, "Install Tailscale");
      card.append(h("div", { class: "hint" }, "Procyon adds Tailscale's own package repository (pkgs.tailscale.com) and installs it with apt."), h("div", {}, btn));
      return card;
    }
    if (ts.error) card.append(h("div", { class: "ra-banner err" }, ts.error));
    if ((ts.health || []).length) card.append(h("div", { class: "ra-banner warn" }, ts.health.map((x) => h("div", {}, x))));

    const s = structuredClone(ts.settings);
    if (running) {
      const approved = new Set(ts.approvedRoutes || []);
      const pending = (ts.advertisedRoutes || []).filter((r) => !approved.has(r));
      card.append(h("dl", { class: "ra-kv" },
        h("dt", {}, "Name"), h("dd", {}, ts.dnsName || ts.name || "?"),
        h("dt", {}, "Addresses"), h("dd", { class: "mono" }, (ts.ips || []).join("  ")),
        ts.tailnet ? [h("dt", {}, "Tailnet"), h("dd", {}, ts.tailnet)] : null,
        h("dt", {}, "Open Procyon"), h("dd", {}, [ts.dnsName, (ts.ips || [])[0]].filter(Boolean).map((x, i) =>
          [i ? " or " : "", h("a", { href: procyonURL(x), target: "_blank", rel: "noopener noreferrer" }, procyonURL(x))]).flat()),
        (ts.advertisedRoutes || []).length ? [h("dt", {}, "Shared subnets"), h("dd", {}, ts.advertisedRoutes.map((r) =>
          h("span", { class: "pill " + (approved.has(r) ? "running" : "missing"), style: "margin-right:6px" }, r + (approved.has(r) ? " ✓" : " · needs approval"))))] : null,
        ts.keyExpiry ? [h("dt", {}, "Key expires"), h("dd", {}, new Date(ts.keyExpiry).toLocaleDateString())] : null));
      if (pending.length || s.exitNode) card.append(h("div", { class: "ra-banner info" },
        h("div", {}, (pending.length ? "Shared subnets " : "") + (pending.length && s.exitNode ? "and the exit node " : s.exitNode ? "The exit node " : "") +
          "must be approved once in the Tailscale admin console: open the server there, then Edit route settings."),
        h("a", { href: ADMIN, target: "_blank", rel: "noopener noreferrer" }, "Open the admin console")));
      if (ts.keyExpiry) card.append(h("div", { class: "hint" }, "Tip: turn off key expiry for this server in the admin console, so it doesn't drop off the tailnet in a few months."));
    } else if (ts.authUrl) {
      const canvas = h("canvas", { "aria-label": "QR code of the login link" });
      card.append(h("div", { class: "ra-banner info" },
        h("b", {}, "Log this server in to Tailscale"),
        h("div", { class: "ra-login" }, canvas,
          h("div", { style: "display:grid;gap:8px" },
            h("div", {}, "Open the link (or scan it with your phone), log in, and approve the server. This page updates by itself."),
            h("a", { class: "btn primary", style: "justify-self:start", href: ts.authUrl, target: "_blank", rel: "noopener noreferrer" }, "Open the login link")))));
      loadQR().then(() => drawQR(canvas, ts.authUrl, 140)).catch(() => canvas.remove());
    }

    card.append(tsSettingsForm(s, data.lan));
    const keyIn = h("input", { type: "password", placeholder: "tskey-auth-…", autocomplete: "off" });
    const foot = h("div", { class: "foot", style: "justify-content:flex-start;flex-wrap:wrap;gap:8px" });
    if (running) {
      const save = h("button", { class: "btn primary", onclick: () => busy(save, "Saving…", async () => {
        await api("PUT", "/remote/tailscale", s); P.toast("Tailscale settings applied"); redraw();
      }) }, "Save");
      const down = h("button", { class: "btn", onclick: () => busy(down, "Disconnecting…", async () => { await api("POST", "/remote/tailscale/down"); redraw(); }) }, "Disconnect");
      const out = h("button", { class: "btn danger", onclick: () => {
        dialog("Log out of Tailscale?", [h("p", { class: "muted" }, "The server leaves your tailnet. Devices can't reach it through Tailscale until you log in again.")],
          [{ label: "Log out", primary: true, run: async () => { await api("POST", "/remote/tailscale/logout"); redraw(); } }]);
      } }, "Log out");
      foot.append(save, down, out);
    } else {
      const go = h("button", { class: "btn primary", onclick: () => busy(go, "Connecting…", async () => {
        const res = await api("POST", "/remote/tailscale/up", { settings: s, authKey: keyIn.value.trim() });
        keyIn.value = "";
        if (res.tailscale.backendState === "Running") P.toast("Connected to Tailscale");
        redraw();
      }) }, state === "Stopped" ? "Connect" : ts.authUrl ? "Get a new login link" : "Log in and connect");
      foot.append(go);
      if (state !== "Stopped") card.append(h("details", {}, h("summary", { class: "hint", style: "cursor:pointer" }, "Use an auth key instead of a login link"),
        h("div", { class: "ra-form", style: "margin-top:10px" }, h("label", {}, "Auth key", keyIn),
          h("div", { class: "hint" }, "Create one in the admin console under Settings → Keys. It's used once and not stored."))));
      if (state === "Stopped") {
        const out = h("button", { class: "btn danger", onclick: () => busy(out, "Logging out…", async () => { await api("POST", "/remote/tailscale/logout"); redraw(); }) }, "Log out");
        foot.append(out);
      }
    }
    card.append(foot);

    if (running) {
      const peers = ts.peers || [];
      card.append(h("div", {}, h("h4", { style: "margin:4px 0 8px" }, `Devices on your tailnet (${peers.filter((p) => p.online).length} online)`),
        peers.length ? h("table", { class: "ra-table" },
          h("thead", {}, h("tr", {}, h("th", {}, "Device"), h("th", { class: "hide-sm" }, "Address"), h("th", {}, "Status"))),
          h("tbody", {}, peers.map((p) => h("tr", {},
            h("td", {}, h("span", { class: "ra-dot" + (p.online ? " on" : "") }), p.name, h("div", { class: "sub" }, [p.os, p.exitNode ? "exit node" : ""].filter(Boolean).join(" · "))),
            h("td", { class: "hide-sm mono" }, (p.ips || [])[0] || ""),
            h("td", {}, p.online ? (p.direct ? "Direct" : p.relay ? "Relayed (" + p.relay + ")" : "Online") : "Last seen " + ago(p.lastSeen))))))
          : h("div", { class: "hint" }, "No other devices yet. Install Tailscale on your phone and log in with the same account.")));
    }
    return card;
  }

  // ---------- WireGuard ----------
  function peerQR(name) {
    const { h, api } = P;
    return Promise.all([api("GET", "/remote/wireguard/peers/" + encodeURIComponent(name) + "/config"), loadQR().catch(() => null)]).then(([c]) => {
      const canvas = h("canvas", { "aria-label": "QR code with the WireGuard config for " + name });
      const download = () => {
        const a = h("a", { href: URL.createObjectURL(new Blob([c.config], { type: "text/plain" })), download: c.filename });
        document.body.append(a); a.click(); a.remove(); setTimeout(() => URL.revokeObjectURL(a.href), 1000);
      };
      dialog("Connect " + name, [
        h("div", { class: "ra-qr" }, window.qrcode ? canvas : null,
          h("div", { class: "hint", style: "text-align:center" }, "In the WireGuard app: + → Scan from QR code. On a computer, import the file instead.")),
        h("details", {}, h("summary", { class: "hint", style: "cursor:pointer" }, "Show the config"), h("pre", { class: "ra-conf mono" }, c.config)),
        h("div", { class: "ra-banner warn" }, "This holds the device's private key: anyone who scans it can connect as this device. Remove the peer if it leaks."),
        h("div", {}, h("button", { class: "btn", type: "button", onclick: download }, "Download " + c.filename)),
      ]);
      if (window.qrcode) drawQR(canvas, c.config, Math.min(320, window.innerWidth - 80));
    }).catch((e) => P.toast(e.message, true));
  }

  function addPeer(redraw) {
    const { h, api } = P;
    const p = { name: "", access: "lan", publicKey: "" };
    dialog("Add a device", [
      h("label", { class: "hint", style: "display:grid;gap:4px" }, "Name", h("input", { placeholder: "phone, work-laptop", maxlength: 32, autocomplete: "off", oninput: (e) => { p.name = e.target.value.trim(); } })),
      h("div", { class: "hint" }, "It can reach"),
      h("div", { class: "ra-access" }, ACCESS.map(([v, l, d]) => h("label", {},
        h("input", { type: "radio", name: "ra-access", checked: v === p.access, onchange: () => { p.access = v; } }), h("span", {}, l, h("small", {}, d))))),
      h("details", {}, h("summary", { class: "hint", style: "cursor:pointer" }, "Use the device's own key (advanced)"),
        h("label", { class: "hint", style: "display:grid;gap:4px;margin-top:8px" }, "Public key", h("input", { class: "mono", placeholder: "44 characters, ends with =", autocomplete: "off",
          oninput: (e) => { p.publicKey = e.target.value.trim(); } }),
        h("div", { class: "hint" }, "Procyon then can't show a QR code; enter the server's details in the device yourself."))),
    ], [{ label: "Add", primary: true, run: async () => {
      const res = await api("POST", "/remote/wireguard/peers", p);
      redraw();
      if (res.hasConfig) peerQR(res.name);
      else P.toast("Added " + res.name);
    } }]);
  }

  function wgCard(data, redraw) {
    const { h, api } = P;
    const wg = data.wireguard;
    const s = structuredClone(wg.settings);
    const card = h("div", { class: "ra-card" });
    const pill = !wg.installed ? ["Not installed", ""] : !s.enabled ? ["Off", ""] : wg.up && !wg.error ? ["Running", "running"] : ["Problem", "exited"];
    card.append(h("h3", {}, "WireGuard server", h("span", { class: "pill " + pill[1] }, pill[0])),
      h("div", { class: "ra-sub" }, "Your own VPN, with no outside account. Needs one UDP port forwarded on your router. Devices use the WireGuard app."));
    if (!wg.installed) {
      const btn = h("button", { class: "btn primary", onclick: () => busy(btn, "Installing…", async () => {
        await api("POST", "/remote/wireguard/install"); P.toast("WireGuard installed"); redraw();
      }) }, "Install WireGuard");
      card.append(h("div", { class: "hint" }, "Installs wireguard-tools from your distribution. WireGuard itself is part of the Linux kernel."), h("div", {}, btn));
      return card;
    }
    if (wg.error) card.append(h("div", { class: "ra-banner err" }, wg.error));
    if (s.enabled && data.lan) card.append(h("div", { class: "ra-banner info" },
      h("div", {}, "On your router, forward ", h("b", {}, `UDP port ${s.listenPort}`), " to ", h("b", {}, data.lan.address), " (this server)."),
      h("div", { class: "hint" }, "Look for Port forwarding, Virtual server or NAT in the router's settings. Nothing else needs to be open.")));

    const endpoint = h("input", { value: s.endpoint || "", placeholder: "home.example.com or your public IP", autocomplete: "off", oninput: (e) => { s.endpoint = e.target.value.trim(); } });
    const detect = h("button", { class: "btn sm", type: "button", onclick: () => busy(detect, "…", async () => {
      const r = await api("GET", "/remote/public-ip"); endpoint.value = s.endpoint = r.ip;
    }) }, "Detect");
    const form = h("div", { class: "ra-form" },
      h("label", { class: "check" }, h("input", { type: "checkbox", checked: s.enabled, onchange: (e) => { s.enabled = e.target.checked; } }),
        h("span", {}, "Run the WireGuard server")),
      h("label", {}, "Public address", h("div", { class: "ra-inline" }, endpoint, detect),
        h("span", { class: "hint" }, "Where devices find your home. If your public IP changes, use a dynamic DNS name. Detect asks api.ipify.org.")),
      h("div", { class: "two" },
        h("label", {}, "UDP port", h("input", { type: "number", min: 1, max: 65535, value: s.listenPort, oninput: (e) => { s.listenPort = parseInt(e.target.value || "0", 10); } })),
        h("label", {}, "DNS for devices (optional)", h("input", { value: s.dns || "", placeholder: data.lan ? "e.g. your router or Pi-hole" : "", oninput: (e) => { s.dns = e.target.value; } }))),
      h("details", {}, h("summary", { class: "hint", style: "cursor:pointer" }, "Advanced"),
        h("div", { class: "two", style: "margin-top:10px" },
          h("label", {}, "Tunnel address and range", h("input", { value: s.address, class: "mono", oninput: (e) => { s.address = e.target.value.trim(); } })),
          h("label", {}, "Home network interface", h("input", { value: s.lanInterface || "", placeholder: data.lan ? data.lan.interface + " (detected)" : "", oninput: (e) => { s.lanInterface = e.target.value.trim(); } })))));
    const save = h("button", { class: "btn primary", onclick: () => busy(save, "Applying…", async () => {
      await api("PUT", "/remote/wireguard", s); P.toast("WireGuard settings saved"); redraw();
    }) }, "Save");
    card.append(form, h("div", { class: "foot", style: "justify-content:flex-start" }, save));

    if (!wg.settings.publicKey) return card;
    const peers = wg.peers || [];
    const add = h("button", { class: "btn sm", onclick: () => addPeer(redraw) }, "+ Add device");
    card.append(h("div", {},
      h("div", { style: "display:flex;justify-content:space-between;align-items:center;margin:4px 0 8px" }, h("h4", { style: "margin:0" }, `Devices (${peers.length})`), add),
      peers.length ? h("table", { class: "ra-table" },
        h("thead", {}, h("tr", {}, h("th", {}, "Device"), h("th", { class: "hide-sm" }, "Can reach"), h("th", {}, "Last handshake"), h("th"))),
        h("tbody", {}, peers.map((p) => {
          const recent = p.lastHandshake && Date.now() - new Date(p.lastHandshake) < 180000;
          return h("tr", {},
            h("td", { class: "nw" }, h("span", { class: "ra-dot" + (recent ? " on" : "") }), p.name, h("div", { class: "sub mono" }, p.address.replace("/32", ""))),
            h("td", { class: "hide-sm" }, h("select", { "aria-label": "What " + p.name + " can reach", onchange: async (e) => {
              try { await api("PUT", "/remote/wireguard/peers/" + encodeURIComponent(p.name), { access: e.target.value }); P.toast(p.name + ": " + accessLabel(e.target.value) + ". Re-import its config if it can reach more or less now."); redraw(); }
              catch (ex) { P.toast(ex.message, true); redraw(); }
            } }, ACCESS.map(([v, , , short]) => h("option", { value: v, selected: v === p.access }, short)))),
            h("td", {}, ago(p.lastHandshake), p.lastHandshake ? h("div", { class: "sub nw" }, `↓ ${P.fmtBytes(p.tx)} ↑ ${P.fmtBytes(p.rx)}`) : null),
            h("td", { class: "act" },
              p.hasConfig ? h("button", { class: "btn sm", onclick: () => peerQR(p.name) }, "QR code") : null, " ",
              h("button", { class: "btn sm danger", "aria-label": "Remove " + p.name, onclick: () => dialog("Remove " + p.name + "?",
                [h("p", { class: "muted" }, "The device can no longer connect. Its config stops working.")],
                [{ label: "Remove", primary: true, run: async () => { await api("DELETE", "/remote/wireguard/peers/" + encodeURIComponent(p.name)); redraw(); } }]) }, "✕")));
        })))
        : h("div", { class: "hint" }, s.enabled ? "Add a device to get a QR code for the WireGuard app." : "Turn the server on, then add devices.")));
    return card;
  }

  // ---------- page ----------
  let timer = null;
  const stop = () => { clearTimeout(timer); timer = null; };
  window.addEventListener("hashchange", () => { if (!location.hash.startsWith("#/remote")) stop(); });

  P.pages.remote = async (view) => {
    const { h, api } = P;
    stop();
    const grid = h("div", { class: "ra-grid" });
    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Remote access")),
      h("p", { class: "ra-intro" }, "Reach this server and its apps from anywhere, without putting Procyon on the internet. Pick one or use both: Tailscale is the easiest; WireGuard needs no outside account."),
      grid);
    let last = "";
    const draw = async (force) => {
      const data = await api("GET", "/remote");
      // Redraw only when something changed and nobody is typing in a form.
      const sig = JSON.stringify(data, (k, v) => (k === "lastSeen" ? undefined : v));
      const typing = grid.contains(document.activeElement) && /INPUT|SELECT|TEXTAREA/.test(document.activeElement.tagName);
      if (!force && (sig === last || typing || document.querySelector(".ra-dlg"))) return data;
      last = sig;
      const open = [...grid.querySelectorAll("details")].map((d) => d.open);
      grid.replaceChildren(tsCard(data, () => draw(true)), wgCard(data, () => draw(true)));
      grid.querySelectorAll("details").forEach((d, i) => { if (open[i]) d.open = true; });
      return data;
    };
    let data;
    try { data = await draw(true); } catch (e) { grid.replaceChildren(h("div", { class: "err" }, e.message)); return; }
    const tick = async () => {
      if (!location.hash.startsWith("#/remote")) return;
      try { if (!document.hidden) data = await draw(false); } catch (e) { console.error(e); }
      const waiting = data && (data.tailscale.connecting || data.tailscale.authUrl);
      timer = setTimeout(tick, waiting ? 3000 : 10000);
    };
    timer = setTimeout(tick, 3000);
  };
})();
