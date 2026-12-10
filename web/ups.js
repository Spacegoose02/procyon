"use strict";
// UPS module: status of a USB or network UPS (NUT, apcupsd), battery and
// load history, and the rules for shutting the server down on battery.
// Backend: internal/ups. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "ups", label: "UPS", order: 67 });

  const C1 = "#6366f1", C2 = "#11ad9d"; // same series colors as Monitoring
  const css = `
.ups-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,420px),1fr));gap:12px;margin-bottom:16px}
.ups-card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px;min-width:0;display:grid;gap:12px;align-content:start}
.ups-card h3{margin:0;font-size:14px}.ups-card .sub{color:var(--muted);font-size:12px;margin-top:-8px}
.ups-form{display:grid;gap:10px}.ups-form .two{display:grid;grid-template-columns:1fr 1fr;gap:10px}
.ups-form label{display:grid;gap:4px;font-size:12px;color:var(--muted)}
.ups-form label.check{display:flex;gap:8px;align-items:center;color:var(--text);font-size:13px}.ups-form label.check input{width:auto}
.ups-form .u{position:relative}.ups-form .u span{position:absolute;right:10px;top:9px;color:var(--muted);font-size:12px;pointer-events:none}
.ups-banner{border-radius:10px;padding:10px 14px;margin-bottom:12px;display:flex;gap:10px;align-items:center}
.ups-banner.warn{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--warn-text)}.ups-banner.err{border:1px solid var(--bad-line);background:var(--bad-bg);color:var(--bad-text)}
.ups-state{font-weight:600}.ups-state.ok{color:var(--green)}.ups-state.warn{color:var(--amber)}.ups-state.err{color:var(--red)}
.ups-dev{display:flex;gap:8px;align-items:center;padding:8px 10px;border:1px solid var(--line);border-radius:8px;cursor:pointer;font-size:13px}
.ups-dev.on{border-color:var(--indigo);background:var(--sel)}.ups-dev input{width:auto}
.ups-steps{margin:0;padding-left:18px;color:var(--muted);font-size:13px;line-height:1.6}
@media(max-width:600px){.ups-form .two{grid-template-columns:1fr}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const MODES = [["", "No UPS"], ["usb", "USB, plugged into this server"], ["nut", "NUT server on the network"], ["apcupsd", "apcupsd on the network"]];
  const dur = (s) => s < 0 ? "?" : s < 60 ? `${s} s` : s < 3600 ? `${Math.round(s / 60)} min` : `${Math.floor(s / 3600)} h ${Math.round((s % 3600) / 60)} min`;
  const pct = (v) => (v < 0 ? "?" : v.toFixed(0) + "%");

  function stateOf(st) {
    if (!st) return ["Unknown", "warn"];
    const f = st.flags || [];
    if (f.includes("FSD")) return ["Forced shutdown", "err"];
    if (st.onBattery) return [st.lowBattery ? "On battery, low" : "On battery", st.lowBattery ? "err" : "warn"];
    if (f.includes("BYPASS")) return ["On bypass", "warn"];
    if (f.includes("OL")) return ["Online", "ok"];
    return [f.join(" ") || "Unknown", "warn"];
  }

  function stat(k, v, p, cls) {
    const { h } = P;
    return h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v" + (cls ? " ups-state " + cls : "") }, v),
      p === undefined ? null : h("div", { class: "bar" }, h("i", { style: `width:${Math.min(100, Math.max(0, p)).toFixed(1)}%` })));
  }

  function tiles(data) {
    const { h } = P;
    const st = data.status;
    if (!st) return h("div", { class: "stats" }, stat("Status", data.error ? "Not reachable" : "Connecting…", undefined, data.error ? "err" : ""));
    const [label, cls] = stateOf(st);
    const warn = [(st.flags || []).includes("RB") && "Replace battery", (st.flags || []).includes("OVER") && "Overloaded"].filter(Boolean);
    return h("div", { class: "stats" },
      stat("Status", label + (warn.length ? " · " + warn.join(" · ") : ""), undefined, warn.length && cls === "ok" ? "warn" : cls),
      stat("Battery", pct(st.charge) + (st.batteryVoltage ? ` · ${st.batteryVoltage.toFixed(1)} V` : ""), st.charge >= 0 ? st.charge : undefined),
      stat("Runtime left", dur(st.runtime)),
      stat("Load", pct(st.load) + (st.power ? ` · ${Math.round(st.power)} W` : ""), st.load >= 0 ? st.load : undefined),
      st.inputVoltage || st.onBattery ? stat("Input", `${(st.inputVoltage || 0).toFixed(0)} V` + (st.outputVoltage ? ` · out ${st.outputVoltage.toFixed(0)} V` : "")) : null);
  }

  // "APC Back-UPS Pro 1500 · 865 W · NUT server 192.168.1.5:3493"
  function subtitle(data) {
    const st = data.status, set = data.settings;
    const maker = st && st.maker === "American Power Conversion" ? "APC" : st && st.maker;
    const where = set.mode === "usb" ? "USB on this server" : `${set.mode === "nut" ? "NUT" : "apcupsd"} server ${set.host}${set.port ? ":" + set.port : ""}`;
    return [st && [maker, st.model].filter(Boolean).join(" "), st && st.nominalPower ? `${Math.round(st.nominalPower)} W` : "", where].filter(Boolean).join(" · ");
  }

  // The last UPS events from the Monitoring event log.
  async function eventsCard() {
    const { h } = P;
    let list = [];
    try { list = (await P.api("GET", "/monitor/events?limit=500")).filter((e) => e.kind === "ups").slice(0, 8); } catch { /* no monitoring */ }
    return h("div", { class: "mon-card" }, h("h3", {}, "Power events"),
      h("div", { class: "sub" }, list.length ? "Newest first. All events are under Monitoring → Events." : ""),
      list.length ? list.map((e) => h("div", { class: "mon-ev", style: "grid-template-columns:150px 1fr" },
        h("span", { class: "ts" }, new Date(e.t).toLocaleString([], { dateStyle: "short", timeStyle: "short" })),
        h("span", { class: "txt" }, h("span", { class: "pill " + e.level, style: "margin-right:8px" }, { info: "Info", warn: "Warning", err: "Error" }[e.level] || e.level), e.text)))
        : h("div", { class: "mon-empty" }, "No power events yet. Outages, low battery and lost contact show up here."));
  }

  function chartCard(points, range, title = "Battery and load") {
    const { h } = P;
    const sub = points.length ? `Lowest charge ${Math.min(...points.map((p) => p.charge)).toFixed(0)}% · peak load ${Math.max(...points.map((p) => p.load)).toFixed(0)}%` : "";
    const chart = P.monitorChart ? P.monitorChart(points, { range, max: 100, fmt: (v) => v.toFixed(0) + "%", series: [
      { name: "Battery", color: C1, get: (x) => x.charge, tip: (x) => `${x.charge.toFixed(0)}%${x.onBattery > 0 ? " (on battery)" : ""}` },
      { name: "Load", color: C2, get: (x) => x.load }] }) : h("div", { class: "hint" }, "Charts need the Monitoring module.");
    return h("div", { class: "mon-card" }, h("h3", {}, title), sub ? h("div", { class: "sub" }, sub) : null, chart);
  }

  function banners(data) {
    const { h } = P;
    if (data.shutdown) return h("div", { class: "ups-banner err", role: "alert" }, h("b", {}, "⏻"),
      h("div", {}, `Shutting down because ${data.shutdown.reason}. ${data.shutdown.step}…`));
    if (data.onBatterySince) return h("div", { class: "ups-banner warn", role: "status" }, h("b", {}, "⚡"),
      h("div", {}, `Power lost ${new Date(data.onBatterySince).toLocaleTimeString()}. Running on battery: ${data.summary || ""}`));
    if (data.error) return h("div", { class: "ups-banner warn", role: "status" }, h("b", {}, "!"), h("div", {}, data.error));
    return null;
  }

  // ---------- settings form ----------
  function settingsCard(data, usb, onSaved) {
    const { h, api, toast } = P;
    const s = structuredClone(data.settings);
    const r = s.shutdown;
    const body = h("div", { class: "ups-form" });
    const result = h("div", { class: "hint" });
    const num = (obj, key, unit, attrs = {}) => h("div", { class: "u" },
      h("input", { type: "number", min: 0, value: obj[key], ...attrs, oninput: (e) => { obj[key] = parseInt(e.target.value || "0", 10); } }), h("span", {}, unit));
    const text = (key, attrs = {}) => h("input", { value: s[key] || "", ...attrs, oninput: (e) => { s[key] = e.target.value.trim(); } });

    const draw = () => {
      const kids = [h("label", {}, "Connection", h("select", { onchange: (e) => { s.mode = e.target.value; result.textContent = ""; draw(); } },
        MODES.map(([v, l]) => h("option", { value: v, selected: s.mode === v }, l))))];
      if (s.mode === "usb") {
        kids.push(h("div", { class: "hint" }, usb.length ? "UPS-like USB devices on this server. Procyon installs and configures NUT for the one you pick."
          : "No UPS-like USB device found. Plug the UPS's USB cable into the server, then reload. You can still save to try the driver."));
        const pick = (d) => { s.vendorId = d ? d.vendorId : ""; s.productId = d ? d.productId : ""; if (d) s.driver = d.driver; draw(); };
        kids.push(...usb.map((d) => {
          const on = s.vendorId === d.vendorId && s.productId === d.productId;
          return h("label", { class: "ups-dev" + (on ? " on" : "") }, h("input", { type: "radio", name: "ups-dev", checked: on, onchange: () => pick(d) }),
            h("span", {}, `${d.maker || "Unknown maker"} ${d.product || ""}`.trim(), h("span", { class: "hint" }, `  ${d.vendorId}:${d.productId} · ${d.driver}`)));
        }));
        if (usb.length > 1 || s.vendorId) kids.push(h("label", { class: "ups-dev" + (!s.vendorId ? " on" : "") },
          h("input", { type: "radio", name: "ups-dev", checked: !s.vendorId, onchange: () => pick(null) }), h("span", {}, "Any (the first UPS NUT finds)")));
        kids.push(h("label", {}, "Driver", h("select", { onchange: (e) => { s.driver = e.target.value; } },
          data.drivers.map((d) => h("option", { value: d, selected: (s.driver || "usbhid-ups") === d }, d))),
          h("span", { class: "hint" }, "usbhid-ups fits APC, CyberPower, Eaton and most others. Cheap Megatec-style units need nutdrv_qx.")));
        kids.push(h("label", { class: "check" }, h("input", { type: "checkbox", checked: !!s.share, onchange: (e) => { s.share = e.target.checked; if (s.share && !s.shareUser) s.shareUser = "monuser"; draw(); } }),
          "Share this UPS with other machines (NUT server on port 3493)"));
        if (s.share) kids.push(h("div", { class: "two" },
          h("label", {}, "User name for other machines", text("shareUser", { placeholder: "monuser" })),
          h("label", {}, "Password", text("sharePassword", { type: "password", autocomplete: "new-password" }))),
          h("div", { class: "hint" }, "Synology and many NAS boxes expect user monuser, password secret and UPS name ups."));
      } else if (s.mode === "nut" || s.mode === "apcupsd") {
        kids.push(h("div", { class: "two" },
          h("label", {}, "Server address", text("host", { placeholder: "192.168.1.10" })),
          h("label", {}, "Port", h("input", { type: "number", min: 1, max: 65535, value: s.port || "", placeholder: s.mode === "nut" ? "3493" : "3551", oninput: (e) => { s.port = parseInt(e.target.value || "0", 10); } }))));
        if (s.mode === "nut") kids.push(h("label", {}, "UPS name", text("name", { placeholder: "Blank = the first UPS on the server (usually ups)" })),
          h("div", { class: "two" },
            h("label", {}, "User (optional)", text("user", { autocomplete: "off" })),
            h("label", {}, "Password (optional)", text("password", { type: "password", autocomplete: "new-password" }))));
        else kids.push(h("div", { class: "hint" }, "apcupsd's network server (NIS) must listen on the network: NISIP 0.0.0.0 in apcupsd.conf."));
      }
      if (s.mode) kids.push(h("div", { class: "foot", style: "justify-content:flex-start;align-items:center" },
        h("button", { class: "btn", type: "button", onclick: async (e) => {
          e.target.disabled = true; result.textContent = "Testing…";
          try {
            const t = await api("POST", "/ups/test", s);
            const names = t.names ? Object.keys(t.names) : [];
            result.textContent = `✓ ${t.summary}` + (t.status.model ? ` (${t.status.model})` : "") + (names.length > 1 ? `. UPSes on this server: ${names.join(", ")}` : "");
          } catch (ex) { result.textContent = "✗ " + ex.message; }
          e.target.disabled = false;
        } }, s.mode === "usb" ? "Test (after saving)" : "Test connection"), result));
      body.replaceChildren(...kids);
    };
    draw();

    const rules = h("div", { class: "ups-form" });
    const drawRules = () => rules.replaceChildren(
      h("label", { class: "check" }, h("input", { type: "checkbox", checked: r.enabled, onchange: (e) => { r.enabled = e.target.checked; drawRules(); } }),
        "Shut the server down automatically on battery"),
      r.enabled ? h("div", { class: "ups-form" },
        h("div", { class: "hint" }, "While on battery, shut down when any of these is reached (0 = off). The UPS's own low-battery signal always counts."),
        h("div", { class: "two" },
          h("label", {}, "Battery charge below", num(r, "batteryBelow", "%", { max: 95 })),
          h("label", {}, "Runtime left below", num(r, "runtimeBelow", "min", { max: 240 }))),
        h("div", { class: "two" },
          h("label", {}, "Time on battery", num(r, "onBatteryFor", "min", { max: 1440 })),
          h("span")),
        h("div", { class: "hint" }, "Before powering off, Procyon:"),
        h("ol", { class: "ups-steps" },
          h("li", {}, "shuts down running VMs, forcing them off after ", h("b", {}, String(r.vmTimeout)), " s"),
          h("li", {}, "stops every container, waiting up to ", h("b", {}, String(r.containerTimeout)), " s each"),
          h("li", {}, "stops file sharing and unmounts the storage pool"),
          h("li", {}, "powers the server off")),
        h("div", { class: "two" },
          h("label", {}, "VM shutdown timeout", num(r, "vmTimeout", "s", { max: 600 })),
          h("label", {}, "Container stop timeout", num(r, "containerTimeout", "s", { max: 600 })))) : null);
    drawRules();

    const save = h("button", { class: "btn primary", onclick: async () => {
      save.disabled = true; save.textContent = s.mode === "usb" ? "Setting up NUT…" : "Saving…";
      try { await api("PUT", "/ups", s); toast("UPS settings saved"); onSaved(); }
      catch (ex) { toast(ex.message, true); }
      finally { save.disabled = false; save.textContent = "Save"; }
    } }, "Save");
    return h("div", { class: "ups-grid" },
      h("div", { class: "ups-card" }, h("h3", {}, "Connection"), body),
      h("div", { class: "ups-card" }, h("h3", {}, "Shutdown"), rules, h("div", { class: "foot" }, save)));
  }

  // ---------- page ----------
  let timer = null;
  const stop = () => { clearTimeout(timer); timer = null; };
  window.addEventListener("hashchange", () => { if (!location.hash.startsWith("#/ups")) stop(); });

  P.pages.ups = async (view) => {
    const { h, api } = P;
    stop();
    const st = { range: "hour" };
    const live = h("div"), form = h("div");
    const rangeTabs = h("div", { class: "tabs", style: "margin:0" }, [["hour", "Last hour"], ["day", "24 hours"], ["month", "30 days"]].map(([k, l]) =>
      h("button", { class: "btn sm" + (k === st.range ? " on" : ""), onclick: (e) => {
        st.range = k; rangeTabs.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.target)); drawLive();
      } }, l)));
    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "UPS")), live, form);

    async function drawLive() {
      const data = await api("GET", "/ups");
      if (!data.settings.mode) { live.replaceChildren(h("div", { class: "hint", style: "margin-bottom:14px" },
        "No UPS is set up. Pick how it's connected below. Procyon then shows its battery and load here, on the dashboard and in Monitoring, and shuts the server down safely before the battery runs out.")); return data; }
      const hist = await api("GET", "/ups/history?range=" + st.range);
      const ev = await eventsCard();
      live.replaceChildren(banners(data) || "", tiles(data),
        h("div", { class: "mon-bar" }, h("span", { class: "hint" }, subtitle(data)), rangeTabs),
        h("div", { class: "ups-grid" }, chartCard(hist.points || [], st.range), ev));
      return data;
    }
    const drawAll = async () => {
      try {
        const [data, usb] = await Promise.all([drawLive(), api("GET", "/ups/usb")]);
        form.replaceChildren(settingsCard(data, usb, drawAll));
      } catch (e) { form.replaceChildren(h("div", { class: "err" }, e.message)); }
    };
    await drawAll();
    const tick = async () => {
      if (!location.hash.startsWith("#/ups")) return;
      if (!document.hidden && !live.querySelector(".mon-tip:not(.hidden)")) { try { await drawLive(); } catch (e) { console.error(e); } }
      timer = setTimeout(tick, 5000);
    };
    timer = setTimeout(tick, 5000);
  };

  // Dashboard: one line with the UPS state when a UPS is set up.
  P.dashboardSections.push(Object.assign(async () => {
    const { h } = P;
    const data = await P.api("GET", "/ups");
    if (!data.settings.mode) return null;
    const st = data.status;
    const [label, cls] = data.error && !st ? ["Not reachable", "err"] : stateOf(st);
    return h("a", { href: "#/ups", class: "stats", style: "text-decoration:none;color:inherit;margin-bottom:16px" },
      stat("UPS", label, undefined, cls),
      st ? stat("UPS battery", `${pct(st.charge)} · ${dur(st.runtime)} left`, st.charge >= 0 ? st.charge : undefined) : null,
      st && st.load >= 0 ? stat("UPS load", pct(st.load) + (st.power ? ` · ${Math.round(st.power)} W` : ""), st.load) : null);
  }, { id: "ups", title: "UPS", w: 12, order: 20 }));

  // Monitoring → Resources: battery and load chart.
  (P.monitorCards = P.monitorCards || []).push(async (range) => {
    const data = await P.api("GET", "/ups");
    if (!data.settings.mode) return null;
    const hist = await P.api("GET", "/ups/history?range=" + range);
    return chartCard(hist.points || [], range, "UPS battery and load");
  });
})();
