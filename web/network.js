"use strict";
// network module: the Networks page (/#/network) and the Network section of
// the app install/edit form. Talks to /api/network/*. See docs/NETWORKING.md.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "network", label: "Networks", order: 40 });
  document.head.append(Object.assign(document.createElement("style"), { textContent:
    ".net-table{width:100%;border-collapse:collapse;font-size:13px}.net-table th{text-align:left;color:var(--muted);font-weight:500;padding:6px 8px;border-bottom:1px solid var(--line)}" +
    ".net-table td{padding:8px;border-bottom:1px solid var(--line);vertical-align:top}.net-help{margin:0 0 10px;padding-left:18px;line-height:1.6}" +
    ".net-table input[type=checkbox]{width:auto}.net-facts{display:flex;gap:28px;flex-wrap:wrap;margin:4px 0 10px}" +
    ".net-pending{border:1px solid var(--amber,#d29922);border-radius:10px;padding:12px 16px;margin:8px 0 14px;background:rgba(210,153,34,.08)}.net-pending p{margin:0 0 8px}" +
    ".net-inline{display:flex;gap:6px;align-items:center}.net-inline input{flex:1}.net-inline select{flex:1}.section h3 a.btn{text-transform:none;letter-spacing:0}.net-port{max-width:760px}.net-port .err:empty{display:none}@media(max-width:760px){.net-table{display:block;overflow-x:auto}}" }));

  const TYPES = {
    bridge: { label: "Bridge", blurb: "A private network on this server. Apps on the same bridge reach each other by name (http://appname:port). Publish ports to reach them from your LAN." },
    macvlan: { label: "Macvlan (own LAN IP)", blurb: "Each app gets its own IP and MAC address on your LAN, like Unraid's br0. Good for Pi-hole, Home Assistant and anything that needs ports 53, 80 or 443 or device discovery." },
    ipvlan: { label: "Ipvlan (own LAN IP, shared MAC)", blurb: "Like macvlan, but every app shares the server's MAC address. Use this on Wi-Fi or when your router or switch limits MAC addresses per port." },
  };
  const BUILTIN_MODES = [["", "Bridge (default)"], ["host", "Host"], ["none", "None (no network)"]];

  let cache = null; // last /network/networks result, shared by page and form
  const load = async () => (cache = await P.api("GET", "/network/networks"));

  const describe = (n) => {
    if (n.driver === "macvlan" || n.driver === "ipvlan") return `${n.driver}${n.mode ? " " + n.mode : ""} on ${n.parent || "?"}`;
    if (n.internal) return n.driver + " (internal)";
    return n.driver;
  };

  // ---------------- Networks page ----------------
  P.pages.network = async (view) => {
    const { h, api, toast } = P;
    const [nets, ifaces, host] = await Promise.all([load(), api("GET", "/network/interfaces").catch(() => []),
      api("GET", "/network/host").catch((e) => ({ error: e.message }))]);
    host.webPort = await api("GET", "/network/webport").catch(() => null);

    const builtin = nets.filter((n) => n.builtin);
    const custom = nets.filter((n) => !n.builtin && !n.appDefault);
    const perApp = nets.filter((n) => n.appDefault);
    const broken = custom.filter((n) => n.hostAccess && !n.hostAccessUp);

    const removeBtn = (n) => h("button", { class: "btn sm danger", onclick: async (e) => {
      if (!confirm(`Remove network ${n.name}? Apps are not touched.`)) return;
      e.target.disabled = true;
      try { await api("DELETE", "/network/networks/" + encodeURIComponent(n.name)); toast(`Network ${n.name} removed`); P.route(); }
      catch (err) { toast(err.message, true); e.target.disabled = false; }
    } }, "Remove");

    const attached = (n) => {
      const items = n.containers.map((c) => h("div", {}, c.name, c.ipv4 ? h("span", { class: "muted" }, " " + c.ipv4) : null));
      const stopped = n.apps.filter((a) => !n.containers.some((c) => c.name === a));
      if (stopped.length) items.push(h("div", { class: "muted" }, stopped.join(", ") + " (not running)"));
      return items.length ? items : h("span", { class: "muted" }, "none");
    };

    const row = (n, actions = true) => h("tr", {},
      h("td", {}, h("b", {}, n.name), n.managed ? h("div", { class: "muted", style: "font-size:12px" }, "created by Procyon") : null),
      h("td", {}, describe(n)),
      h("td", {}, n.subnet ? [h("div", {}, n.subnet), h("div", { class: "muted", style: "font-size:12px" },
        [n.gateway && "gw " + n.gateway, n.ipRange && "apps " + n.ipRange].filter(Boolean).join(" · "))] : h("span", { class: "muted" }, "–")),
      h("td", {}, n.hostAccess ? h("span", { class: "pill " + (n.hostAccessUp ? "running" : "exited") }, (n.hostAccessUp ? "on " : "down ") + n.hostAccess)
        : h("span", { class: "muted" }, n.driver === "macvlan" ? "off" : "–")),
      h("td", {}, attached(n)),
      h("td", {}, actions && !n.builtin && !n.appDefault ? removeBtn(n) : null));

    const table = (list, actions) => h("table", { class: "net-table" },
      h("thead", {}, h("tr", {}, ["Name", "Type", "Addresses", "Host access", "Apps", ""].map((t) => h("th", {}, t)))),
      h("tbody", {}, list.map((n) => row(n, actions))));

    const formBox = h("div", { class: "hidden" }, createForm(ifaces, nets, () => P.route()));
    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Networks")),
      hostSection(host),
      h("div", { class: "head", style: "margin-top:28px" }, h("h2", { style: "font-size:18px" }, "Docker networks"),
        h("div", { class: "actions" },
          broken.length ? h("button", { class: "btn", onclick: async (e) => {
            e.target.disabled = true;
            try { await api("POST", "/network/restore"); toast("Host access restored"); } catch (err) { toast(err.message, true); }
            P.route();
          } }, "Repair host access") : null,
          h("button", { class: "btn primary", onclick: () => formBox.classList.toggle("hidden") }, "Create network"))),
      h("p", { class: "muted" }, "Pick a network per app in its install or edit form. Apps on the same custom network can reach each other by name. ",
        "Macvlan and ipvlan networks put apps directly on your LAN with their own IP address."),
      formBox,
      h("div", { class: "section", style: "margin-top:24px" }, h("h3", {}, "Custom networks"),
        custom.length ? table(custom, true) : h("p", { class: "muted" }, "None yet. Create a bridge so apps can talk to each other, or a macvlan network to give apps their own LAN IP.")),
      h("div", { class: "section", style: "margin-top:24px" }, h("h3", {}, "Built-in"),
        h("ul", { class: "muted net-help" },
          h("li", {}, h("b", {}, "Bridge (default): "), "each app gets its own private network; reach it through its published ports."),
          h("li", {}, h("b", {}, "Host: "), "the app uses the server's network directly. Port mappings are ignored, so the app's own ports must be free."),
          h("li", {}, h("b", {}, "None: "), "no network at all.")),
        table(builtin, false)),
      perApp.length ? h("details", { class: "section" }, h("summary", { class: "muted", style: "cursor:pointer" }, `App bridge networks (${perApp.length})`),
        h("p", { class: "muted" }, "Created and removed with each app that uses the default bridge."), table(perApp, false)) : "");
  };

  // ---------------- server (host) network ----------------
  const DNS_PRESETS = [["Cloudflare", "1.1.1.1, 1.0.0.1"], ["Quad9", "9.9.9.9, 149.112.112.112"], ["Google", "8.8.8.8, 8.8.4.4"]];
  let tick = null;

  function hostSection(host) {
    const { h, api, toast } = P;
    const box = h("div", { class: "section" }, h("h3", {}, "Server network"));
    if (host.error) { box.append(h("p", { class: "err" }, "Couldn't read the server's network settings: " + host.error)); return box; }
    const st = host.state;
    clearInterval(tick);

    if (st.pending) box.append(pendingBanner(st.pending));
    if (host.lastRevert) box.append(h("p", { class: "err" }, "Note: " + host.lastRevert + "."));

    box.append(h("div", { class: "net-facts" },
      h("div", {}, h("span", { class: "muted" }, "Hostname "), h("b", {}, st.hostname)),
      h("div", {}, h("span", { class: "muted" }, "DNS servers "), h("b", {}, st.dns.length ? st.dns.join(", ") : "none"),
        h("span", { class: "muted" }, st.dnsSource === "systemd-resolved" ? " (via systemd-resolved)" : "")),
      webPortFact(host.webPort, box)));
    if (host.webPort && host.webPort.fallback) box.append(h("p", { class: "err" }, host.webPort.fallback));

    const rows = st.interfaces.map((i) => {
      const edit = h("div", { class: "hidden" });
      return [h("tr", {},
        h("td", {}, h("b", {}, i.name), i.current ? h("div", { class: "pill running", style: "display:inline-block;margin-left:6px" }, "this connection") : null,
          h("div", { class: "muted", style: "font-size:12px" }, i.mac || "")),
        h("td", {}, h("span", { class: "pill " + (i.state === "up" ? "running" : "exited") }, i.state), i.speedMbps ? h("span", { class: "muted" }, " " + (i.speedMbps >= 1000 ? i.speedMbps / 1000 + " Gb/s" : i.speedMbps + " Mb/s")) : null),
        h("td", {}, i.ipv4.length ? i.ipv4.map((a) => h("div", {}, a)) : h("span", { class: "muted" }, "no IPv4"),
          i.ipv6.length ? h("div", { class: "muted", style: "font-size:12px" }, i.ipv6.join(", ")) : null),
        h("td", {}, i.method ? i.method.toUpperCase() : h("span", { class: "muted" }, "–"), i.gateway ? h("div", { class: "muted", style: "font-size:12px" }, "gw " + i.gateway) : null),
        h("td", {}, i.backend ? h("span", {}, { networkmanager: "NetworkManager", netplan: "netplan", ifupdown: "/etc/network/interfaces" }[i.backend])
          : h("span", { class: "muted", title: i.backendReason }, "read-only")),
        h("td", {}, i.backend && !st.pending ? h("button", { class: "btn sm", onclick: () => { edit.classList.toggle("hidden"); if (!edit.firstChild) edit.append(hostForm(i, st)); } }, "Edit") : null)),
        h("tr", {}, h("td", { colspan: 6, style: "padding:0;border:0" }, edit))];
    });
    box.append(h("table", { class: "net-table" },
      h("thead", {}, h("tr", {}, ["Interface", "Link", "Addresses", "IPv4", "Managed by", ""].map((t) => h("th", {}, t)))),
      h("tbody", {}, rows.flat())));
    return box;
  }

  // ---------------- Procyon's own web UI port ----------------
  function webPortFact(wp, box) {
    const { h } = P;
    if (!wp || !wp.port) return null;
    const saved = wp.saved && wp.saved !== wp.port && !wp.fallback ? h("span", { class: "muted" }, ` (port ${wp.saved} after the next restart)`) : null;
    let form = null;
    const btn = wp.canChange ? h("button", { class: "btn sm", style: "margin-left:8px", onclick: () => {
      if (form) { form.remove(); form = null; return; }
      form = webPortForm(wp, box);
      box.querySelector(".net-facts").after(form);
    } }, "Change") : null;
    return h("div", {}, h("span", { class: "muted" }, "Web UI port "), h("b", {}, String(wp.port)), saved, btn,
      wp.canChange ? null : h("div", { class: "muted", style: "font-size:12px" }, wp.reason));
  }

  // The address Procyon answers at after moving to port: the browser follows
  // only when it came in on Procyon's own port (not through HTTPS or a name
  // on the proxy, which stay the same).
  function webPortURL(oldPort, port) {
    const here = location.port || (location.protocol === "https:" ? "443" : "80");
    if (location.protocol !== "http:" || here !== String(oldPort)) return location.origin;
    const host = location.hostname.includes(":") ? `[${location.hostname}]` : location.hostname;
    return `http://${host}${port === 80 ? "" : ":" + port}`;
  }

  function webPortForm(wp, box) {
    const { h, api } = P;
    const inp = h("input", { type: "number", min: 1, max: 65535, value: wp.port === 80 ? "" : "80", placeholder: "80", style: "max-width:140px" });
    const err = h("p", { class: "err" });
    const save = h("button", { class: "btn primary", type: "submit" }, "Move Procyon");
    return h("form", { class: "form net-port", style: "margin:4px 0 14px", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = "";
      const port = Number(inp.value);
      if (!Number.isInteger(port) || port < 1 || port > 65535) { err.textContent = "Enter a port from 1 to 65535."; return; }
      const url = webPortURL(wp.port, port);
      if (!confirm(`Move Procyon's web UI to port ${port}?\n\nProcyon restarts, which takes a few seconds. Apps keep running.` +
        (url !== location.origin ? `\n\nThis page then opens ${url}` : ""))) return;
      save.disabled = true; save.textContent = "Moving…";
      try { await api("PUT", "/network/webport", { port }); } catch (ex) { err.textContent = ex.message; save.disabled = false; save.textContent = "Move Procyon"; return; }
      box.replaceChildren(h("h3", {}, "Server network"), h("div", { class: "net-pending" },
        h("p", {}, "Procyon is restarting on port ", h("b", {}, String(port)), "…"),
        h("p", { class: "muted" }, "This page opens ", h("a", { href: url + "/#/network" }, url), " when it answers.")));
      webPortWait(url);
    } },
    h("div", { class: "row" }, h("label", {}, "New port"), h("div", {},
      h("div", { class: "net-inline" }, inp, h("button", { class: "btn sm", type: "button", onclick: () => { inp.value = "80"; } }, "80 (standard)")),
      h("div", { class: "hint" }, "Port 80 means you open Procyon at http://" + location.hostname + " with no port number. Stop CasaOS or any other web server on that port first. " +
        "Saved in " + wp.envFile + ", so reinstalling and updating keep it. HTTPS (443) is set on the Proxy page."))),
    err, h("div", { class: "foot" }, save));
  }

  // Wait for Procyon to come back (the old process exits a second after
  // saving, systemd starts it again two seconds later), then open it.
  function webPortWait(url) {
    let tries = 0;
    const poll = async () => {
      tries++;
      try {
        await fetch(url + "/api/status", { mode: "no-cors", cache: "no-store" });
        location.href = url + "/#/network";
        if (url === location.origin) location.reload();
        return;
      } catch { /* not up yet */ }
      if (tries < 40) setTimeout(poll, 1500);
    };
    setTimeout(poll, 4000);
  }

  function pendingBanner(p) {
    const { h, api, toast } = P;
    const left = h("b", {}, String(p.secondsLeft));
    let secs = p.secondsLeft;
    tick = setInterval(() => { secs = Math.max(0, secs - 1); left.textContent = String(secs); if (!secs) { clearInterval(tick); setTimeout(() => P.route(), 4000); } }, 1000);
    const newHost = p.newAddress ? p.newAddress.split("/")[0] : "";
    const here = newHost && newHost === location.hostname;
    const keep = h("button", { class: "btn primary", onclick: async () => {
      try { await api("POST", "/network/host/confirm", { token: p.token }); toast("New network settings kept"); P.route(); } catch (e) { toast(e.message, true); }
    } }, "Keep new settings");
    const undo = h("button", { class: "btn", onclick: async () => {
      try { await api("POST", "/network/host/revert"); toast("Previous settings restored"); P.route(); } catch (e) { toast(e.message, true); }
    } }, "Undo now");
    return h("div", { class: "net-pending" },
      h("p", {}, `The new settings for ${p.interface} are undone in `, left, " seconds unless you keep them."),
      p.error ? h("p", { class: "err" }, p.error) : null,
      newHost && !here ? h("p", {}, "The server should now answer at ", h("b", {}, newHost), ". Open it to check it works, then keep the change from there: ",
        h("a", { class: "btn sm primary", href: p.confirmUrl, target: "_blank", rel: "noopener" }, "Open " + newHost)) :
      !newHost ? h("p", { class: "muted" }, "The server asked DHCP for an address. Find it in your router's client list, open http://<that address>, log in and click Keep on this page.") : null,
      h("div", { class: "actions" }, keep, undo));
  }

  function hostForm(i, st) {
    const { h, api, toast } = P;
    const cur4 = i.ipv4[0] || "";
    const s = { method: i.method || "dhcp", address: cur4, gateway: i.gateway || "", dnsMode: "keep", dns: st.dns.filter((d) => !d.startsWith("127.")).join(", ") };
    const field = (label, node, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, node, hint ? h("div", { class: "hint" }, hint) : null));
    const inp = (k, ph) => h("input", { value: s[k], placeholder: ph, oninput: (e) => (s[k] = e.target.value.trim()) });
    const staticRows = h("div", { class: "multi" },
      field("Address", inp("address", "192.168.1.10/24"), "IP and prefix. /24 means 255.255.255.0. Pick an address outside your router's DHCP pool, or reserve it in the router."),
      field("Gateway", inp("gateway", "192.168.1.1"), "Your router."));
    const dnsInput = inp("dns", "1.1.1.1, 9.9.9.9");
    const dnsRow = h("div", { class: "multi" }, field("DNS servers", h("div", {}, dnsInput,
      h("div", { class: "actions", style: "margin-top:6px" }, DNS_PRESETS.map(([n, v]) => h("button", { class: "btn sm", type: "button", onclick: () => { dnsInput.value = s.dns = v; } }, n)))), "Up to 3, comma separated."));
    const radio = (name, key, val, label, onchange) => h("label", {}, h("input", { type: "radio", name, checked: s[key] === val, onchange: () => { s[key] = val; onchange(); } }), label);
    const uid = "n" + Math.random().toString(36).slice(2);
    const sync = () => { staticRows.classList.toggle("hidden", s.method !== "static"); dnsRow.classList.toggle("hidden", s.dnsMode !== "custom"); };
    const err = h("p", { class: "err" });
    const save = h("button", { class: "btn primary", type: "submit" }, "Apply");
    const form = h("form", { class: "form", style: "margin:8px 0 16px", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = "";
        const body = { interface: i.name };
        const ipChanged = s.method !== (i.method || "") || (s.method === "static" && (s.address !== cur4 || s.gateway !== (i.gateway || "")));
        if (ipChanged) body.ipv4 = s.method === "static" ? { method: "static", address: s.address, gateway: s.gateway } : { method: "dhcp" };
        if (s.dnsMode === "auto") body.dns = [];
        if (s.dnsMode === "custom") body.dns = s.dns.split(/[\s,]+/).filter(Boolean);
        if (!body.ipv4 && !body.dns) { err.textContent = "Nothing changed."; return; }
        if (body.ipv4 && !confirm(`Change ${i.name} to ${s.method === "static" ? s.address : "DHCP"}?\n\n` +
          (i.current ? "You are connected through this interface, so this page may stop responding. " : "") +
          "If you don't confirm the change within 3 minutes, Procyon puts the old settings back automatically.")) return;
        save.disabled = true; save.textContent = "Applying…";
        try {
          const r = await api("PUT", "/network/host", body);
          toast(r.pending ? "Applying… confirm within 3 minutes" : "DNS servers updated"); P.route();
        } catch (ex) { err.textContent = ex.message; save.disabled = false; save.textContent = "Apply"; }
      } },
      h("div", { class: "multi" },
        field("IPv4", h("div", { class: "gpu-opts" }, radio(uid + "m", "method", "dhcp", "DHCP (automatic)", sync), radio(uid + "m", "method", "static", "Static", sync)),
          i.backend === "netplan" ? "Saved in /etc/netplan; the previous file is restored if you don't confirm." : i.backend === "ifupdown" ? "Saved in /etc/network/interfaces." : "Saved in the NetworkManager connection.")),
      staticRows,
      h("div", { class: "multi" }, field("DNS", h("div", { class: "gpu-opts" }, radio(uid + "d", "dnsMode", "keep", "Don't change", sync),
        radio(uid + "d", "dnsMode", "auto", "From DHCP", sync), radio(uid + "d", "dnsMode", "custom", "Custom", sync)))),
      dnsRow, err, h("div", { class: "foot" }, save));
    sync();
    return form;
  }

  function createForm(ifaces, nets, done) {
    const { h, api, toast } = P;
    const s = { name: "", driver: "macvlan", parent: "", subnet: "", gateway: "", ipRange: "", mode: "l2", internal: false, hostAccess: true };
    const el = {};
    const input = (key, attrs = {}) => (el[key] = h("input", { value: s[key], oninput: (e) => (s[key] = e.target.value.trim()), ...attrs }));
    const field = (label, node, hint, key) => {
      const r = h("div", { class: "row" }, h("label", {}, label), h("div", {}, node, hint ? h("div", { class: "hint" }, hint) : null));
      if (key) el["row_" + key] = r;
      return r;
    };
    const fill = () => { // suggestions from the chosen parent interface
      const it = ifaces.find((i) => i.name === s.parent.split(".")[0]);
      if (!it || s.parent.includes(".")) return; // VLANs live on other subnets
      for (const k of ["subnet", "gateway", "ipRange"]) { s[k] = it[k] || ""; el[k].value = s[k]; }
    };
    const blurb = h("div", { class: "hint" });
    const sync = () => {
      const lan = s.driver !== "bridge";
      el.row_parent.classList.toggle("hidden", !lan);
      el.row_mode.classList.toggle("hidden", s.driver !== "ipvlan");
      el.row_hostAccess.classList.toggle("hidden", s.driver !== "macvlan");
      el.subnet.placeholder = lan ? "192.168.1.0/24 (your LAN)" : "optional, e.g. 172.30.0.0/24 (needed for static IPs)";
      el.gateway.placeholder = lan ? "192.168.1.1 (your router)" : "optional";
      blurb.textContent = TYPES[s.driver].blurb;
    };
    const parentSel = h("select", { onchange: (e) => { s.parent = e.target.value; fill(); } },
      ifaces.map((i) => h("option", { value: i.name }, `${i.name}${i.addrs.length ? " (" + i.addrs.join(", ") + ")" : ""}${i.default ? " · default route" : ""}`)));
    if (ifaces.length) s.parent = ifaces[0].name;
    const vlan = h("input", { type: "number", min: 1, max: 4094, placeholder: "none", style: "max-width:110px", oninput: (e) => {
      const base = parentSel.value; s.parent = e.target.value ? `${base}.${e.target.value}` : base;
      if (!e.target.value) fill(); else for (const k of ["subnet", "gateway", "ipRange"]) { s[k] = ""; el[k].value = ""; }
    } });
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn primary", type: "submit" }, "Create");
    const used = new Set(nets.map((n) => n.name));
    const form = h("form", { class: "form section", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = "";
        if (used.has(s.name)) { err.textContent = `A network named ${s.name} already exists.`; return; }
        btn.disabled = true; btn.textContent = "Creating…";
        const body = { ...s, hostAccess: s.driver === "macvlan" && s.hostAccess, mode: s.driver === "ipvlan" ? s.mode : "", parent: s.driver === "bridge" ? "" : s.parent };
        try {
          const r = await api("POST", "/network/networks", body);
          if (r.warning) toast(r.warning, true); else toast(`Network ${s.name} created`);
          done();
        } catch (ex) { err.textContent = ex.message; btn.disabled = false; btn.textContent = "Create"; }
      } },
      h("h3", {}, "Create network"),
      h("div", { class: "multi" },
        field("Name", input("name", { required: true, placeholder: "br0", pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]*" }), "Unraid templates that use br0 will pick this up by name."),
        field("Type", h("select", { onchange: (e) => { s.driver = e.target.value; if (s.driver === "bridge") for (const k of ["subnet", "gateway", "ipRange"]) { s[k] = ""; el[k].value = ""; } else fill(); sync(); } },
          Object.entries(TYPES).map(([v, t]) => h("option", { value: v, selected: v === s.driver }, t.label))), blurb),
        field("Parent interface", h("div", { class: "net-inline" }, parentSel, h("span", { class: "muted" }, "VLAN"), vlan),
          "The server's network card that connects to your LAN. Set a VLAN ID to put apps on a tagged VLAN.", "parent"),
        field("Ipvlan mode", h("select", { onchange: (e) => (s.mode = e.target.value) },
          [["l2", "L2 (same subnet as the LAN)"], ["l3", "L3 (routed; needs a route on your router)"]].map(([v, l]) => h("option", { value: v }, l))), null, "mode"),
        field("Subnet", input("subnet")),
        field("Gateway", input("gateway")),
        field("App IP range", input("ipRange", { placeholder: "192.168.1.192/27" }),
          "Addresses Docker may hand out. Keep it outside your router's DHCP pool so nothing on the LAN collides with an app."),
        field("Host access", h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", checked: s.hostAccess, onchange: (e) => (s.hostAccess = e.target.checked) }),
          " Let this server and its bridge apps reach apps on this network"),
          "Linux normally blocks traffic between the server and its own macvlan apps. Procyon reserves the last address of the IP range for the server and adds a shim interface, and rebuilds it at boot.", "hostAccess"),
        field("Internal", h("label", { class: "hint" }, h("input", { type: "checkbox", style: "width:auto", onchange: (e) => (s.internal = e.target.checked) }),
          " No internet access for apps on this network"))),
      err, h("div", { class: "foot" }, btn));
    fill(); sync();
    return form;
  }

  // ---------------- app form section ----------------
  const randomMAC = () => "02:" + Array.from(crypto.getRandomValues(new Uint8Array(5)), (b) => b.toString(16).padStart(2, "0")).join(":");

  function networkSection(app) {
    const { h } = P;
    app.extraNetworks ||= [];
    if (app.network === "bridge") app.network = "";
    const box = h("div", { class: "multi" }, h("p", { class: "muted" }, "Loading networks…"));
    const section = h("div", { class: "section" }, h("h3", {}, "Network", h("a", { class: "btn sm", href: "#/network" }, "Manage networks")), box);

    load().then((nets) => draw(nets.filter((n) => !n.builtin && !n.appDefault)))
      .catch((e) => box.replaceChildren(h("p", { class: "err" }, "Couldn't load networks: " + e.message)));

    function draw(custom) {
      const field = (label, node, hint) => h("div", { class: "row" }, h("label", {}, label), h("div", {}, node, hint || null));
      const cur = () => custom.find((n) => n.name === app.network);
      const known = BUILTIN_MODES.some(([v]) => v === (app.network || "")) || cur();
      const sel = h("select", { onchange: (e) => { app.network = e.target.value; if (!cur()) app.ipv4 = ""; app.extraNetworks = app.extraNetworks.filter((x) => x !== app.network); redraw(); } },
        h("optgroup", { label: "Built-in" }, BUILTIN_MODES.map(([v, l]) => h("option", { value: v, selected: (app.network || "") === v }, l))),
        custom.length ? h("optgroup", { label: "Custom" }, custom.map((n) => h("option", { value: n.name, selected: app.network === n.name },
          `${n.name} · ${describe(n)}${n.subnet ? " · " + n.subnet : ""}`))) : null,
        known ? null : h("option", { value: app.network, selected: true }, `${app.network} (missing, create it on the Networks page)`));

      const modeHint = h("div", { class: "hint" });
      const ip = h("input", { value: app.ipv4 || "", placeholder: "Docker picks one", oninput: (e) => { app.ipv4 = e.target.value.trim(); check(); } });
      const ipWarn = h("div", { class: "hint" });
      const nextBtn = h("button", { class: "btn sm", type: "button", onclick: () => { const n = cur(); if (n && n.nextIP) { ip.value = app.ipv4 = n.nextIP; check(); } } }, "Next free");
      const ipRow = field("Static IP", h("div", {}, h("div", { class: "net-inline" }, ip, nextBtn), ipWarn));
      const mac = h("input", { value: app.mac || "", placeholder: "random", oninput: (e) => (app.mac = e.target.value.trim()) });
      const macRow = field("MAC address", h("div", { class: "net-inline" }, mac,
        h("button", { class: "btn sm", type: "button", onclick: () => { mac.value = app.mac = randomMAC(); } }, "Generate")),
        h("div", { class: "hint" }, "Optional. A fixed MAC lets your router keep a DHCP reservation or firewall rule for this app."));
      const extras = h("div", { class: "gpu-opts" });
      const extraRow = field("Also connect to", extras, h("div", { class: "hint" }, "Extra networks, e.g. a shared proxy network so a reverse proxy can reach this app by name."));

      function check() {
        const n = cur(); ipWarn.textContent = ""; ipWarn.className = "hint";
        if (!n || !app.ipv4) return;
        const hit = (n.used || []).find((u) => u.ip === app.ipv4 && u.by !== app.name);
        if (hit) { ipWarn.textContent = `${app.ipv4} is already used by ${hit.by}.`; ipWarn.className = "err"; }
        else if (n.ipRange && !inCIDR(app.ipv4, n.ipRange) && inCIDR(app.ipv4, n.subnet || "0.0.0.0/32"))
          ipWarn.textContent = `Outside the app range ${n.ipRange}. Fine if nothing else on your LAN uses it.`;
        else if (n.subnet && !inCIDR(app.ipv4, n.subnet)) { ipWarn.textContent = `Not in ${n.subnet}.`; ipWarn.className = "err"; }
      }

      function redraw() {
        const n = cur(), shared = app.network === "host" || app.network === "none";
        const lan = n && (n.driver === "macvlan" || n.driver === "ipvlan");
        ipRow.classList.toggle("hidden", !n);
        ip.placeholder = n && n.nextIP ? `e.g. ${n.nextIP} (empty = Docker picks)` : "Docker picks one";
        nextBtn.classList.toggle("hidden", !(n && n.nextIP));
        macRow.classList.toggle("hidden", shared || (n && n.driver === "ipvlan"));
        const others = custom.filter((c) => c.name !== app.network);
        extraRow.classList.toggle("hidden", shared || !others.length);
        extras.replaceChildren(...others.map((c) => h("label", {}, h("input", { type: "checkbox", checked: app.extraNetworks.includes(c.name),
          onchange: (e) => { app.extraNetworks = e.target.checked ? [...app.extraNetworks, c.name] : app.extraNetworks.filter((x) => x !== c.name); } }), c.name)));
        modeHint.textContent =
          app.network === "host" ? "Shares the server's network. Port mappings are ignored, so set Web UI port to the app's own port." :
          app.network === "none" ? "No network access at all." :
          lan ? `The app gets its own address on your LAN${n.hostAccess ? "" : " (the server itself can't reach it unless the network has host access)"}. Port mappings are ignored: set Web UI port to the app's own port and use a static IP so the Open button and bookmarks keep working.` :
          n ? "Apps on this network reach each other by name. Publish ports below to reach the app from your LAN." :
          "The app gets its own private network. Publish ports below to reach it from your LAN.";
        check();
      }
      box.replaceChildren(field("Network", h("div", {}, sel, modeHint)), ipRow, macRow, extraRow);
      redraw();
    }
    return section;
  }

  function inCIDR(ip, cidr) {
    const toN = (s) => s.split(".").reduce((a, o) => a * 256 + (+o), 0);
    const [base, bits] = cidr.split("/");
    if (!/^\d+\.\d+\.\d+\.\d+$/.test(ip) || !base) return false;
    const size = 2 ** (32 - +bits);
    return Math.floor(toN(ip) / size) === Math.floor(toN(base) / size);
  }

  // Registered with the app form (single-container mode). The hook arrives
  // with the editPage rewrite; until then the built-in Network select is used.
  (P.appFormSections ||= []).push((app) => networkSection(app));
})();
