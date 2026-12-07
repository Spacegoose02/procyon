"use strict";
// network module: the Networks page (/#/network) and the Network section of
// the app install/edit form. Talks to /api/network/*. See docs/NETWORKING.md.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "network", label: "Networks", order: 40 });
  document.head.append(Object.assign(document.createElement("style"), { textContent:
    ".net-table{width:100%;border-collapse:collapse;font-size:13px}.net-table th{text-align:left;color:var(--muted);font-weight:500;padding:6px 8px;border-bottom:1px solid var(--line)}" +
    ".net-table td{padding:8px;border-bottom:1px solid var(--line);vertical-align:top}.net-help{margin:0 0 10px;padding-left:18px;line-height:1.6}" +
    ".net-table input[type=checkbox]{width:auto}.net-inline{display:flex;gap:6px;align-items:center}.net-inline input{flex:1}.net-inline select{flex:1}.section h3 a.btn{text-transform:none;letter-spacing:0}@media(max-width:760px){.net-table{display:block;overflow-x:auto}}" }));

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
    const [nets, ifaces] = await Promise.all([load(), api("GET", "/network/interfaces").catch(() => [])]);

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
      h("div", { class: "head" }, h("h2", {}, "Networks"),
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
        h("p", { class: "muted" }, "Created and removed with each app that uses the default bridge."), table(perApp, false)) : null);
  };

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
