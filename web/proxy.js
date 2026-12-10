"use strict";
// proxy module: the Proxy page (/#/proxy), the Web address section of the
// app install/edit form, and hostname links on app cards. Talks to
// /api/proxy/*. See docs/PROXY.md.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "proxy", label: "Proxy", order: 45 });
  document.head.append(Object.assign(document.createElement("style"), { textContent:
    ".px-table{width:100%;border-collapse:collapse;font-size:13px}.px-table th{text-align:left;color:var(--muted);font-weight:500;padding:6px 8px;border-bottom:1px solid var(--line)}" +
    ".px-table td{padding:8px;border-bottom:1px solid var(--line);vertical-align:top}.px-table td.act{text-align:right;white-space:nowrap}" +
    ".px-ports{display:flex;gap:10px;flex-wrap:wrap;margin:0 0 14px}.px-port{border:1px solid var(--line);border-radius:10px;padding:8px 12px;background:var(--panel);font-size:13px;min-width:200px;flex:1}" +
    ".px-port b{display:block;margin-bottom:2px}.px-port.ok{border-color:var(--ok-line)}.px-port.bad{border-color:var(--bad-line)}.px-port .err{min-height:0}" +
    ".px-inline{display:flex;gap:6px;align-items:center;flex-wrap:wrap}.px-inline>*{flex:1;min-width:120px}.px-inline>.btn,.px-inline>label{flex:0 0 auto;min-width:0}" +
    ".px-small{font-size:12px}.px-mono{font-family:ui-monospace,monospace;font-size:12px;word-break:break-all}.px-help{margin:6px 0 0;padding-left:18px;line-height:1.6}" +
    ".px-cert.ok{color:var(--green)}.px-cert.warn{color:var(--amber)}.px-cert.bad{color:var(--red)}" +
    "@media(max-width:760px){.px-table{display:block;overflow-x:auto}}" }));

  const MODES = [["", "Automatic"], ["acme", "Let's Encrypt"], ["local", "Local certificate"], ["off", "HTTP only"]];
  const lanName = (h) => !h.includes(".") || /\.(local|lan|home|internal|home\.arpa|localdomain|test|localhost|intranet|corp|private)$/.test(h);
  const modeLabel = (m) => ({ acme: "Let's Encrypt", local: "Local CA", off: "HTTP only" }[m] || m);
  const days = (t) => Math.round((new Date(t) - Date.now()) / 86400000);

  let cache = null; // last /proxy result, shared by the page, the form and the cards
  let loading = null;
  const load = () => (loading ||= P.api("GET", "/proxy").then((r) => (cache = r)).finally(() => setTimeout(() => (loading = null), 2000)));
  const routesFor = (name) => ((cache && cache.routes) || []).filter((r) => r.app === name);

  // ---------------- Proxy page ----------------
  P.pages.proxy = async (view, arg) => {
    const { h, api, toast } = P;
    loading = null;
    const [st, apps] = await Promise.all([load(), api("GET", "/apps").catch(() => [])]);
    const s = st.settings;
    const field = (label, node, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, node, hint ? h("div", { class: "hint" }, hint) : null));
    const check = (on, label, onchange) => h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: on, onchange }), " " + label);

    // Ports
    const port = (name, label) => {
      const l = st.listeners[name];
      if (!l) return h("div", { class: "px-port" }, h("b", {}, label), h("span", { class: "muted" }, name === "https" ? "Off. Turn on HTTPS below." : "Not needed yet."));
      return h("div", { class: "px-port " + (l.ok ? "ok" : "bad") }, h("b", {}, `${label} · port ${l.addr.split(":").pop()}`),
        l.ok ? h("span", { class: "muted" }, l.procyon ? "Open (Procyon's web UI listens here)" : "Open") : h("div", { class: "err" }, l.error));
    };

    // Settings form (edits a copy, saved with the button)
    const f = { ...s };
    delete f.cloudflareTokenSet;
    const token = h("input", { type: "password", autocomplete: "off", placeholder: s.cloudflareTokenSet ? "Saved. Type to replace" : "Cloudflare API token", oninput: (e) => (f.cloudflareToken = e.target.value) });
    const tokenRow = field("Cloudflare token", token, "Create it at dash.cloudflare.com → My Profile → API Tokens with the Edit zone DNS template, for the domain's zone.");
    const chHint = h("div", { class: "hint" });
    const drawChallenge = () => {
      tokenRow.classList.toggle("hidden", f.challenge !== "cloudflare");
      chHint.textContent = {
        http: `Let's Encrypt connects to each name on port 80. Point the name at your public IP and forward port 80 on your router to this server (port ${f.httpPort}).`,
        tls: `Let's Encrypt connects to each name on port 443. Point the name at your public IP and forward port 443 on your router to this server (port ${f.httpsPort}). Use this when your ISP blocks port 80.`,
        cloudflare: "Procyon proves you own the domain by adding a DNS record. Nothing has to be open to the internet, so this also works for names that only resolve on your LAN.",
      }[f.challenge] || "";
    };
    const sel = (opts, val, on) => h("select", { onchange: (e) => on(e.target.value) }, opts.map(([v, l]) => h("option", { value: v, selected: (val || "") === v }, l)));
    const num = (k) => h("input", { type: "number", min: 1, max: 65535, value: f[k], oninput: (e) => (f[k] = +e.target.value) });
    const saveErr = h("p", { class: "err" });
    const save = h("button", { class: "btn primary", onclick: async () => {
      saveErr.textContent = ""; save.disabled = true;
      try { cache = await api("PUT", "/proxy/settings", f); toast("Proxy settings saved"); P.route(); }
      catch (e) { saveErr.textContent = e.message; save.disabled = false; }
    } }, "Save");
    drawChallenge();

    const procyon = st.procyon;
    const settings = h("div", { class: "section" }, h("h3", {}, "HTTPS"),
      h("div", { class: "multi" },
        field("HTTPS", check(f.https, "Serve HTTPS on port " + f.httpsPort + " for Procyon and every hostname below", (e) => (f.https = e.target.checked))),
        field("Redirect", check(f.redirectHttp, "Send http:// visits to https:// once a name has its certificate", (e) => (f.redirectHttp = e.target.checked))),
        field("Procyon's hostname", h("div", { class: "px-inline" },
          h("input", { value: f.hostname || "", placeholder: `e.g. procyon.example.com or ${st.serverName || "procyon"}.lan`, oninput: (e) => (f.hostname = e.target.value.trim()) }),
          sel(MODES, f.hostnameTls, (v) => (f.hostnameTls = v))),
          procyon ? h("div", { class: "hint" }, "Open Procyon at ", h("a", { href: procyon.address }, procyon.address), certText(procyon, true)) :
            "Optional. Procyon is always reachable on its IP address too, over HTTP and HTTPS."),
        field("Let's Encrypt", h("div", { class: "px-inline" },
          sel([["http", "HTTP challenge (port 80)"], ["tls", "TLS challenge (port 443)"], ["cloudflare", "DNS challenge (Cloudflare)"]], f.challenge, (v) => { f.challenge = v; drawChallenge(); }),
          h("input", { type: "email", value: f.email || "", placeholder: "Email (optional)", oninput: (e) => (f.email = e.target.value.trim()) })), chHint),
        tokenRow,
        h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Advanced"),
          h("div", { class: "multi", style: "margin-top:10px" },
            field("HTTP port", num("httpPort"), `Procyon's own web UI is on ${st.mainAddr}. If that isn't port 80, the proxy opens port 80 too once nothing else uses it.`),
            field("HTTPS port", num("httpsPort")),
            field("Staging", check(f.staging, "Use Let's Encrypt's staging server (test certificates browsers don't trust; for trying out the setup)", (e) => (f.staging = e.target.checked))),
            field("ACME directory", h("input", { value: f.directory || "", placeholder: "https://acme-v02.api.letsencrypt.org/directory", oninput: (e) => (f.directory = e.target.value.trim()) }), "Another ACME certificate authority. Leave empty for Let's Encrypt."))),
        saveErr, h("div", { class: "foot" }, save)));

    // Routes
    const routes = h("div", { class: "section" }, h("h3", {}, "Hostnames",
      h("button", { class: "btn sm", onclick: () => editor(null) }, "+ Add hostname")));
    const editorBox = h("div");
    const table = st.routes.length ? h("table", { class: "px-table" },
      h("tr", {}, h("th", {}, "Hostname"), h("th", {}, "Goes to"), h("th", {}, "Certificate"), h("th", {})),
      st.routes.map((r) => h("tr", {},
        h("td", {}, h("a", { href: r.address, target: "_blank", rel: "noopener" }, r.hostname)),
        h("td", {}, r.app ? h("span", {}, h("b", {}, r.app), ` port ${r.port}`) : h("span", { class: "px-mono" }, r.url),
          r.upstreamError ? h("div", { class: "err px-small" }, r.upstreamError) : h("div", { class: "muted px-small", style: "font-family:ui-monospace,monospace" }, r.upstream)),
        h("td", {}, certText(r, s.https)),
        h("td", { class: "act" },
          r.effectiveTls === "acme" && s.https ? h("button", { class: "btn sm", onclick: (e) => renew(e.target, r.hostname) }, "Renew") : null, " ",
          h("button", { class: "btn sm", onclick: () => editor(r) }, "Edit"), " ",
          h("button", { class: "btn sm danger", onclick: async (e) => {
            if (!confirm(`Remove ${r.hostname}? The app keeps running on its port.`)) return;
            e.target.disabled = true;
            try { await api("DELETE", "/proxy/routes/" + encodeURIComponent(r.hostname)); toast(`${r.hostname} removed`); P.route(); }
            catch (err) { toast(err.message, true); e.target.disabled = false; }
          } }, "Remove"))))) :
      h("p", { class: "muted" }, "No hostnames yet. Give an app a name like jellyfin.example.com (a domain you own) or jellyfin.lan (LAN only).");
    routes.append(editorBox, table,
      h("ul", { class: "hint px-help" },
        h("li", {}, "Each name must point at this server in DNS: a public record for Let's Encrypt names, or an entry in your router's DNS (or Pi-hole/AdGuard) for LAN names. This server's addresses: " + (st.ips.join(", ") || "unknown") + "."),
        h("li", {}, "Automatic uses Let's Encrypt for real domains and the local certificate for .lan, .local, .home.arpa and similar names.")));

    async function renew(btn, host) {
      btn.disabled = true; btn.textContent = "Requesting…";
      try {
        const r = await api("POST", "/proxy/renew/" + encodeURIComponent(host));
        if (r.state === "pending") { toast(`Asked Let's Encrypt for ${host}. This can take a minute.`); setTimeout(() => P.route(), 15000); }
        else toast(`Certificate issued for ${host}`);
      } catch (e) { toast(e.message, true); }
      P.route();
    }

    function editor(r, presetApp) {
      const cur = r ? { ...r } : { hostname: "", app: presetApp || (apps[0] && apps[0].name) || "", port: 0, url: "", tls: "", upstreamTls: false };
      const isUrl = () => !cur.app;
      const appOf = () => apps.find((a) => a.name === cur.app);
      const portSel = h("select"), portIn = h("input", { type: "number", min: 1, max: 65535, placeholder: "Port" });
      const urlIn = h("input", { value: cur.url || "", placeholder: "http://192.168.1.20:8123", oninput: (e) => (cur.url = e.target.value.trim()) });
      const hostIn = h("input", { value: cur.hostname, placeholder: "jellyfin.example.com or jellyfin.lan", required: true, oninput: (e) => { cur.hostname = e.target.value.trim().toLowerCase(); hint(); } });
      const modeHint = h("div", { class: "hint" });
      const hint = () => {
        const n = cur.hostname, m = cur.tls || (n && lanName(n) ? "local" : "acme");
        modeHint.textContent = !n ? "" : m === "acme" ? (lanName(n) ? "Let's Encrypt can't issue for this name. Use a domain you own or the local certificate." : "Let's Encrypt certificate (needs HTTPS on and the challenge above to work).")
          : m === "local" ? "Signed by Procyon's local CA. Trust the CA once on each device (below) and the warning goes away." : "Plain HTTP only.";
      };
      const fillPorts = () => {
        const a = appOf();
        const ports = a ? (a.ports || []).filter((p) => p.host && p.protocol !== "udp") : [];
        const opts = ports.map((p) => [p.host, `${p.host}${p.label ? " · " + p.label : ""} → ${p.container}`]);
        if (a && a.webuiPort && !ports.some((p) => p.host === a.webuiPort)) opts.unshift([a.webuiPort, `${a.webuiPort} · Web UI`]);
        if (!cur.port) cur.port = (a && a.webuiPort) || (opts[0] && opts[0][0]) || 0;
        portSel.replaceChildren(...opts.map(([v, l]) => h("option", { value: v, selected: +v === +cur.port }, l)),
          h("option", { value: "other", selected: !opts.some(([v]) => +v === +cur.port) }, "Other port…"));
        portIn.value = cur.port || "";
        portIn.classList.toggle("hidden", opts.some(([v]) => +v === +cur.port));
      };
      portSel.onchange = () => { if (portSel.value === "other") { portIn.classList.remove("hidden"); portIn.focus(); } else { cur.port = +portSel.value; portIn.classList.add("hidden"); } };
      portIn.oninput = () => (cur.port = +portIn.value);
      const targetSel = h("select", { onchange: (e) => { cur.app = e.target.value; cur.port = 0; draw(); } },
        apps.map((a) => h("option", { value: a.name, selected: cur.app === a.name }, a.title || a.name)),
        h("option", { value: "", selected: isUrl() }, "Another address (URL)…"));
      const targetRow = h("div", { class: "px-inline" });
      const draw = () => {
        if (isUrl()) targetRow.replaceChildren(targetSel, urlIn);
        else { fillPorts(); targetRow.replaceChildren(targetSel, portSel, portIn); }
      };
      draw(); hint();
      const err = h("p", { class: "err" });
      const ok = h("button", { class: "btn primary", type: "submit" }, r ? "Save" : "Add");
      editorBox.replaceChildren(h("form", { class: "form", style: "margin-bottom:14px", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = ""; ok.disabled = true;
        const body = { hostname: cur.hostname, tls: cur.tls || "", upstreamTls: !!cur.upstreamTls };
        if (isUrl()) body.url = cur.url; else { body.app = cur.app; body.port = +cur.port; }
        try {
          await api(r ? "PUT" : "POST", "/proxy/routes" + (r ? "/" + encodeURIComponent(r.hostname) : ""), body);
          toast(`${body.hostname} saved`); P.route();
        } catch (ex) { err.textContent = ex.message; ok.disabled = false; }
      } },
        h("div", { class: "multi" },
          field("Hostname", hostIn),
          field("Goes to", targetRow),
          field("Certificate", sel(MODES, cur.tls, (v) => { cur.tls = v; hint(); }), modeHint),
          field("App speaks HTTPS", check(cur.upstreamTls, "The app only serves HTTPS on that port (its own certificate isn't checked)", (e) => (cur.upstreamTls = e.target.checked)))),
        err, h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => editorBox.replaceChildren() }, "Cancel"), ok)));
      hostIn.focus();
    }

    // Local CA
    const ca = h("div", { class: "section" }, h("h3", {}, "Local certificate authority"),
      h("p", { class: "hint" }, "LAN names, and Procyon on its IP address, use certificates from this server's own certificate authority. Browsers warn about them until you trust it once on each device."),
      h("div", { class: "px-inline", style: "margin:8px 0" }, h("a", { class: "btn", href: "/api/proxy/ca.crt", download: "procyon-local-ca.crt" }, "Download CA certificate"),
        h("span", { class: "px-mono muted" }, "SHA-256 " + (st.caFingerprint || "?"))),
      h("ul", { class: "hint px-help" },
        h("li", {}, "Windows: open the file → Install Certificate → Local Machine → Trusted Root Certification Authorities."),
        h("li", {}, "macOS: open it in Keychain Access (System keychain), then set it to Always Trust."),
        h("li", {}, "iPhone/iPad: open the download, install it in Settings → Profile Downloaded, then turn it on in General → About → Certificate Trust Settings."),
        h("li", {}, "Android: Settings → Security → Encryption & credentials → Install a certificate → CA certificate."),
        h("li", {}, "Linux: copy it to /usr/local/share/ca-certificates/ and run sudo update-ca-certificates. Firefox has its own list under Settings → Certificates.")));

    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Reverse proxy"), h("button", { class: "btn", onclick: () => P.route() }, "Refresh")),
      h("div", { class: "px-ports" }, port("http", "HTTP"), port("https", "HTTPS")),
      h("div", { class: "form" }, settings, routes, ca));
    if (arg) { const ex = st.routes.find((r) => r.app === arg); editor(ex || null, arg); }
  };

  function certText(r, httpsOn) {
    const { h } = P;
    if (!httpsOn) return h("span", { class: "muted px-small" }, r.effectiveTls === "off" ? " · HTTP only" : " · HTTPS is off");
    if (r.effectiveTls === "off") return h("span", { class: "muted px-small" }, " HTTP only");
    const st = r.certStatus, c = r.cert, out = [];
    const isLE = r.effectiveTls === "acme" && c && !/^Procyon/.test(c.issuer);
    if (st && st.state === "pending") out.push(h("div", { class: "px-cert warn px-small" }, "Requesting from Let's Encrypt…"));
    if (c && (r.effectiveTls === "local" || isLE)) {
      const d = days(c.notAfter);
      out.push(h("div", { class: "px-cert px-small " + (d > 20 ? "ok" : "warn") }, `${modeLabel(r.effectiveTls)} · ${c.issuer} · ${d} days left`));
    } else if (r.effectiveTls === "acme" && !(st && st.state === "pending"))
      out.push(h("div", { class: "px-cert warn px-small" }, "Let's Encrypt: not issued yet (a local certificate is used meanwhile)"));
    if (st && st.state === "error") out.push(h("div", { class: "err px-small" }, st.error + (st.nextTry ? ` Retrying ${new Date(st.nextTry).toLocaleTimeString()}.` : "")));
    return h("span", {}, out);
  }

  // ---------------- install/edit form ----------------
  // Keeps the app's first hostname in app.__proxy and saves it after the app
  // itself is saved (routes live in the proxy's config, not app.json).
  P.appFormSections.push((app) => {
    const { h } = P;
    const box = h("div", { class: "multi" });
    const section = h("div", { class: "section" }, h("h3", {}, "Web address"), box);
    load().then(() => {
      const ex = routesFor(app.name)[0];
      app.__proxy = { old: ex ? ex.hostname : "", hostname: ex ? ex.hostname : "", port: ex ? ex.port : 0, tls: ex ? ex.tls : "", upstreamTls: ex ? ex.upstreamTls : false, url: ex && ex.url };
      const pr = app.__proxy;
      const field = (label, node, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, node, hint ? h("div", { class: "hint" }, hint) : null));
      const hint = h("div", { class: "hint" });
      const s = cache.settings;
      const drawHint = () => {
        const n = pr.hostname;
        hint.textContent = !n ? "Optional. Reach this app at its own name instead of a port, e.g. jellyfin.example.com or jellyfin.lan. Point the name at this server in DNS."
          : `Opens at ${s.https && pr.tls !== "off" ? "https" : "http"}://${n}/` + (s.https ? "" : ". Turn on HTTPS on the Proxy page for a certificate.");
      };
      const port = h("input", { type: "number", min: 1, max: 65535, value: pr.port || "", placeholder: "Port (default: Web UI port)", oninput: (e) => (pr.port = +e.target.value) });
      box.replaceChildren(
        field("Hostname", h("div", { class: "px-inline" },
          h("input", { value: pr.hostname, placeholder: "jellyfin.example.com", oninput: (e) => { pr.hostname = e.target.value.trim().toLowerCase(); drawHint(); } }),
          port,
          h("select", { onchange: (e) => { pr.tls = e.target.value; drawHint(); } }, MODES.map(([v, l]) => h("option", { value: v, selected: (pr.tls || "") === v }, l)))), hint));
      drawHint();
    }).catch(() => section.remove());
    return section;
  });

  P.appSaved.push(async (app) => {
    const pr = app.__proxy;
    if (!pr) return;
    const enc = encodeURIComponent;
    if (!pr.hostname) {
      if (pr.old) await P.api("DELETE", "/proxy/routes/" + enc(pr.old));
      return;
    }
    const port = pr.port || app.webuiPort || ((app.ports || []).find((p) => p.host) || {}).host;
    if (!port) throw new Error(`Hostname ${pr.hostname} not saved: set the Web UI port so the proxy knows where ${app.name} listens.`);
    const body = { hostname: pr.hostname, app: app.name, port, tls: pr.tls || "", upstreamTls: !!pr.upstreamTls };
    const same = pr.old === pr.hostname;
    const r = routesFor(app.name).find((x) => x.hostname === pr.old);
    if (same && r && r.port === port && (r.tls || "") === body.tls) return;
    await P.api(pr.old ? "PUT" : "POST", "/proxy/routes" + (pr.old ? "/" + enc(pr.old) : ""), body);
    loading = null;
  });

  // ---------------- app cards ----------------
  P.appActions.push((a) => {
    const { h } = P;
    const slot = h("span", { style: "display:contents" });
    const fill = () => slot.replaceChildren(...routesFor(a.name).map((r) =>
      h("a", { class: "btn sm", href: r.address, target: "_blank", rel: "noopener", title: "Open through the reverse proxy" }, r.hostname + " ↗")));
    if (cache) fill();
    load().then(fill).catch(() => {});
    return slot;
  });
})();
