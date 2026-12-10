"use strict";
// Monitoring module: CPU, memory, network, disk and GPU history, per-container
// usage, events and threshold alerts. Backend: internal/monitor.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "monitor", label: "Monitoring", order: 65 });

  // Series colors, validated for CVD separation on the panel surface.
  const C1 = "#6366f1", C2 = "#11ad9d";
  const css = `
.mon-bar{display:flex;flex-wrap:wrap;gap:8px;align-items:center;justify-content:space-between;margin-bottom:14px}
.mon-bar .tabs{margin:0}.mon-bar .tabs a{border-radius:99px}.mon-bar .tabs .on{border-color:var(--indigo);background:var(--sel)}
.mon-charts{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,460px),1fr));gap:12px;margin-bottom:16px}
.mon-card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px;min-width:0}
.mon-card h3{margin:0 0 2px;font-size:14px}.mon-card .sub{color:var(--muted);font-size:12px}
.mon-chart{position:relative;margin-top:8px}.mon-chart svg{display:block;width:100%;height:auto;overflow:visible}
.mon-chart .grid line{stroke:var(--line);stroke-width:1}.mon-chart text{fill:var(--muted);font-size:11px}
.mon-chart .xh{stroke:var(--muted);stroke-width:1;stroke-dasharray:3 3}
.mon-tip{position:absolute;pointer-events:none;background:var(--panel2);border:1px solid var(--line);border-radius:8px;padding:6px 9px;font-size:12px;white-space:nowrap;z-index:2;box-shadow:0 4px 14px #0006}
.mon-tip .t{color:var(--muted);margin-bottom:2px}.mon-key{display:inline-block;width:10px;height:10px;border-radius:3px;margin-right:6px;vertical-align:-1px}
.mon-legend{display:flex;gap:14px;font-size:12px;color:var(--text);margin-top:4px}
.mon-empty{color:var(--muted);padding:40px 0;text-align:center;font-size:13px}
.mon-table{width:100%;border-collapse:collapse;font-size:13px}
.mon-table th{text-align:right;color:var(--muted);font-weight:600;font-size:12px;padding:8px 10px;border-bottom:1px solid var(--line);cursor:pointer;user-select:none;white-space:nowrap}
.mon-table th:first-child,.mon-table td:first-child{text-align:left}.mon-table th:hover{color:var(--text)}.mon-table th.on{color:var(--text)}
.mon-table td{text-align:right;padding:8px 10px;border-bottom:1px solid var(--line-soft);font-variant-numeric:tabular-nums}
.mon-table tr:last-child td{border-bottom:0}.mon-table tbody tr:hover{background:var(--hover)}
.mon-table .cbar{display:inline-block;height:4px;border-radius:2px;background:${C1};vertical-align:middle;margin-left:8px;opacity:.8}
.mon-disk{display:grid;gap:4px;padding:8px 0;border-bottom:1px solid var(--line-soft)}.mon-disk:last-child{border-bottom:0}
.mon-disk .r{display:flex;justify-content:space-between;gap:10px;font-size:13px}.mon-disk .bar{margin-top:2px}
.mon-disk .bar i.hot{background:var(--red)}
.mon-alert{display:flex;gap:10px;align-items:center;border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--warn-text);border-radius:10px;padding:10px 14px;margin-bottom:12px}
.mon-alert b{color:var(--amber)}.mon-alert a{margin-left:auto}
.mon-ev{display:grid;grid-template-columns:180px 70px 1fr;gap:10px;padding:8px 4px;border-bottom:1px solid var(--line-soft);font-size:13px;align-items:center}
.mon-ev .ts{color:var(--muted);font-variant-numeric:tabular-nums;white-space:nowrap}
.pill.info{color:var(--muted)}.pill.warn{color:var(--amber);border-color:var(--warn-line)}.pill.err{color:var(--red);border-color:var(--bad-line)}
.mon-rule{display:grid;grid-template-columns:28px 220px 110px 110px 1fr 32px;gap:8px;align-items:center;padding:6px 0}
.mon-rule input[type=checkbox]{width:auto}.mon-rule .u{position:relative}.mon-rule .u span{position:absolute;right:10px;top:9px;color:var(--muted);font-size:12px;pointer-events:none}
.mon-rule .x{background:none;border:0;color:var(--muted);cursor:pointer;font-size:18px}.mon-rule .x:hover{color:var(--red)}
.mon-rule.head{color:var(--muted);font-size:12px;padding-bottom:0}
@media(max-width:800px){.mon-rule{grid-template-columns:28px 1fr 1fr}.mon-rule.head{display:none}.mon-ev{grid-template-columns:1fr auto}.mon-ev .txt{grid-column:1/-1}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const SVG = "http://www.w3.org/2000/svg";
  function s(tag, attrs = {}, ...kids) {
    const el = document.createElementNS(SVG, tag);
    for (const [k, v] of Object.entries(attrs)) if (v !== undefined && v !== null) el.setAttribute(k, v);
    for (const k of kids.flat()) if (k) el.append(k instanceof Node ? k : document.createTextNode(String(k)));
    return el;
  }
  const bytes = (n) => P.fmtBytes(Math.max(0, Math.round(n || 0)));
  const rate = (n) => bytes(n) + "/s";
  const pct = (n) => (n || 0).toFixed(n >= 10 || !n ? 0 : 1) + "%";
  const pad = (n) => String(n).padStart(2, "0");
  const hm = (d) => `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const RANGES = { hour: { label: "Last hour", tick: (d) => hm(d), refresh: 10 }, day: { label: "24 hours", tick: (d) => hm(d), refresh: 60 },
    month: { label: "30 days", tick: (d) => `${d.getMonth() + 1}/${d.getDate()}`, refresh: 300 } };
  const tipTime = (t, range) => { const d = new Date(t * 1000); return (range === "hour" ? "" : d.toLocaleDateString() + " ") + d.toLocaleTimeString([], { hour: "2-digit", minute: "2-digit", second: range === "hour" ? "2-digit" : undefined }); };

  // Nice upper bound for a byte axis (1, 2, 5 x 1024^n).
  function niceMax(v) {
    if (v <= 0) return 1024;
    let unit = 1; while (v / unit >= 1024) unit *= 1024;
    for (const m of [1, 2, 4, 8, 20, 40, 80, 200, 400, 800, 1024]) if (m * unit >= v) return m * unit;
    return 1024 * unit;
  }

  // A line+area chart with one y-axis, a legend, and a hover crosshair.
  // series: [{ name, color, get(sample) }]. fmt formats axis and tooltip values.
  function chart(samples, { series, max, fmt, range }) {
    const box = P.h("div", { class: "mon-chart" });
    if (samples.length < 2) { box.append(P.h("div", { class: "mon-empty" }, "Collecting data… the first points appear within a minute.")); return box; }
    const W = 640, H = 210, L = 58, R = 10, T = 8, B = 24, pw = W - L - R, ph = H - T - B;
    const yMax = max ?? niceMax(Math.max(...samples.flatMap((x) => series.map((se) => se.get(x)))) * 1.1);
    const t0 = samples[0].t, t1 = samples[samples.length - 1].t;
    const X = (t) => L + ((t - t0) / Math.max(1, t1 - t0)) * pw;
    const Y = (v) => T + ph - (Math.min(v, yMax) / yMax) * ph;
    const grid = s("g", { class: "grid" });
    for (let i = 0; i <= 4; i++) {
      const v = (yMax * i) / 4, y = Y(v);
      grid.append(s("line", { x1: L, x2: W - R, y1: y, y2: y }), s("text", { x: L - 8, y: y + 4, "text-anchor": "end" }, fmt(v)));
    }
    for (let i = 0; i <= 4; i++) {
      const t = t0 + ((t1 - t0) * i) / 4, d = new Date(t * 1000);
      const label = t1 - t0 <= 600 ? `${hm(d)}:${pad(d.getSeconds())}` : RANGES[range].tick(d);
      grid.append(s("text", { x: X(t), y: H - 6, "text-anchor": i === 0 ? "start" : i === 4 ? "end" : "middle" }, label));
    }
    const svg = s("svg", { viewBox: `0 0 ${W} ${H}`, role: "img", "aria-label": series.map((x) => x.name).join(" and ") + " over time" }, grid);
    // A gap in the data (Procyon was off) breaks the line instead of bridging it.
    const step = Math.min(...samples.slice(1).map((x, i) => x.t - samples[i].t).filter((d) => d > 0));
    for (const se of series) {
      let line = "", area = "", start = null, prevT = null;
      const close = (lastX) => { if (start !== null) area += `L${lastX},${T + ph}L${start},${T + ph}Z`; };
      let lastX = null;
      for (const x of samples) {
        const px = X(x.t).toFixed(1), py = Y(se.get(x)).toFixed(1);
        if (prevT === null || x.t - prevT > step * 3) { close(lastX); line += `M${px},${py}`; area += `M${px},${T + ph}L${px},${py}`; start = px; }
        else { line += `L${px},${py}`; area += `L${px},${py}`; }
        prevT = x.t; lastX = px;
      }
      close(lastX);
      svg.append(s("path", { d: area, fill: se.color, "fill-opacity": series.length > 1 ? 0.12 : 0.18 }),
        s("path", { d: line, fill: "none", stroke: se.color, "stroke-width": 2, "stroke-linejoin": "round", "stroke-linecap": "round" }));
    }
    const xh = s("line", { class: "xh", y1: T, y2: T + ph, visibility: "hidden" });
    const dots = series.map((se) => s("circle", { r: 4, fill: se.color, stroke: "#141a23", "stroke-width": 2, visibility: "hidden" }));
    const hit = s("rect", { x: L, y: T, width: pw, height: ph, fill: "transparent" });
    svg.append(xh, ...dots, hit);
    const tip = P.h("div", { class: "mon-tip hidden" });
    hit.addEventListener("mousemove", (e) => {
      const r = svg.getBoundingClientRect(), vx = ((e.clientX - r.left) / r.width) * W;
      const t = t0 + ((vx - L) / pw) * (t1 - t0);
      let best = samples[0];
      for (const x of samples) if (Math.abs(x.t - t) < Math.abs(best.t - t)) best = x;
      const px = X(best.t);
      xh.setAttribute("x1", px); xh.setAttribute("x2", px); xh.setAttribute("visibility", "visible");
      dots.forEach((d, i) => { d.setAttribute("cx", px); d.setAttribute("cy", Y(series[i].get(best))); d.setAttribute("visibility", "visible"); });
      tip.replaceChildren(P.h("div", { class: "t" }, tipTime(best.t, range)),
        ...series.map((se) => P.h("div", {}, P.h("span", { class: "mon-key", style: `background:${se.color}` }), `${se.name}: `, P.h("b", {}, se.tip ? se.tip(best) : fmt(se.get(best))))));
      tip.classList.remove("hidden");
      const left = (px / W) * r.width;
      tip.style.left = left > r.width / 2 ? "" : left + 14 + "px";
      tip.style.right = left > r.width / 2 ? r.width - left + 14 + "px" : "";
      tip.style.top = "6px";
    });
    hit.addEventListener("mouseleave", () => { tip.classList.add("hidden"); xh.setAttribute("visibility", "hidden"); dots.forEach((d) => d.setAttribute("visibility", "hidden")); });
    box.append(svg, tip);
    if (series.length > 1) box.append(P.h("div", { class: "mon-legend" }, series.map((se) => P.h("span", {}, P.h("span", { class: "mon-key", style: `background:${se.color}` }), se.name))));
    return box;
  }

  // Other modules (ups.js) chart with the same look, and add cards to the
  // Resources tab: P.monitorCards.push(async (range) => Node | null).
  P.monitorChart = chart;
  P.monitorCards = P.monitorCards || [];

  const card = (title, sub, ...kids) => P.h("div", { class: "mon-card" }, P.h("h3", {}, title), sub ? P.h("div", { class: "sub" }, sub) : null, ...kids);
  const avg = (ss, f) => ss.reduce((a, x) => a + f(x), 0) / (ss.length || 1);
  const memPct = (x) => (x.memTotal ? (x.mem / x.memTotal) * 100 : 0);

  function statTile(k, v, p) {
    const { h } = P;
    return h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v" }, v),
      p === undefined ? null : h("div", { class: "bar" }, h("i", { style: `width:${Math.min(100, Math.max(0, p)).toFixed(1)}%` })));
  }

  // Sortable per-container table.
  function containerTable(rows, sortState, rerender) {
    const { h } = P;
    const cols = [
      ["name", "Container", (r) => r.name],
      ["cpu", "Avg CPU", (r) => pct(r.cpu)],
      ["cpuMax", "Peak CPU", (r) => pct(r.cpuMax)],
      ["mem", "Avg memory", (r) => bytes(r.mem)],
      ["sent", "Sent", (r) => bytes(r.sent)],
      ["recv", "Received", (r) => bytes(r.recv)],
    ];
    const { key, dir } = sortState;
    const sorted = [...rows].sort((a, b) => (key === "name" ? a.name.localeCompare(b.name) : a[key] - b[key]) * dir);
    const maxCpu = Math.max(1, ...rows.map((r) => r.cpu));
    if (!rows.length) return h("div", { class: "mon-empty" }, "No container data in this range.");
    return h("table", { class: "mon-table" },
      h("thead", {}, h("tr", {}, cols.map(([k, label]) => h("th", { class: k === key ? "on" : "", "aria-sort": k === key ? (dir > 0 ? "ascending" : "descending") : "none",
        onclick: () => { sortState.dir = sortState.key === k ? -sortState.dir : (k === "name" ? 1 : -1); sortState.key = k; rerender(); } },
        label, k === key ? (dir > 0 ? " ▲" : " ▼") : "")))),
      h("tbody", {}, sorted.map((r) => h("tr", {}, cols.map(([k, , f]) => h("td", {}, f(r),
        k === "cpu" ? h("span", { class: "cbar", style: `width:${Math.max(2, (r.cpu / maxCpu) * 40)}px` }) : null))))));
  }

  function disksCard(disks) {
    const { h } = P;
    return card("Storage", "Space used per filesystem",
      disks.length ? disks.map((d) => {
        const p = d.used + d.free ? (d.used / (d.used + d.free)) * 100 : 0; // like df
        return h("div", { class: "mon-disk" }, h("div", { class: "r" }, h("span", { class: "mono", title: d.device || "" }, d.path), h("span", {}, `${bytes(d.used)} / ${bytes(d.total)}`)),
          h("div", { class: "bar" }, h("i", { class: p >= 90 ? "hot" : "", style: `width:${p.toFixed(1)}%` })),
          h("div", { class: "hint" }, `${pct(p)} used · ${bytes(d.free)} free${d.fs ? " · " + d.fs : ""}`));
      }) : h("div", { class: "mon-empty" }, "No filesystems reported."));
  }

  function alertBanner(alerts) {
    const { h } = P;
    if (!alerts || !alerts.length) return null;
    return h("div", { class: "mon-alert", role: "status" }, h("b", {}, "⚠"),
      h("div", {}, alerts.length === 1 ? alerts[0].text : `${alerts.length} alerts: ${alerts.map((a) => a.text).slice(0, 3).join("; ")}${alerts.length > 3 ? "…" : ""}`),
      h("a", { href: "#/monitor/alerts" }, "View alerts"));
  }

  // ---------- Resources ----------
  async function resources(body, st) {
    const { h, api } = P;
    const [now, hist] = await Promise.all([api("GET", "/monitor/now"), api("GET", "/monitor/history?range=" + st.range)]);
    const ss = hist.samples || [], cur = now.sample;
    const tiles = h("div", { class: "stats" });
    if (cur) {
      tiles.append(statTile("CPU", pct(cur.cpu) + ` · load ${cur.load.toFixed(2)}`, cur.cpu),
        statTile("Memory", `${bytes(cur.mem)} / ${bytes(cur.memTotal)}`, memPct(cur)),
        statTile("Network", `↓ ${rate(cur.rx)} · ↑ ${rate(cur.tx)}`),
        statTile("Disk I/O", `R ${rate(cur.dr)} · W ${rate(cur.dw)}`),
        ...(cur.gpus || []).map((g) => statTile(g.name, `${pct(g.util)}${g.temp ? ` · ${g.temp.toFixed(0)}°C` : ""}${g.memTotal ? ` · ${bytes(g.mem)} VRAM` : ""}`, g.util)));
    } else tiles.append(statTile("Status", "Collecting the first sample…"));
    if (now.dockerError) tiles.append(h("div", { class: "stat", style: "grid-column:1/-1;border-color:var(--amber)" }, h("div", { class: "k" }, "Container stats unavailable"), h("div", { class: "hint" }, now.dockerError)));

    const sub = (f) => ss.length ? f() : "";
    const charts = h("div", { class: "mon-charts" },
      card("CPU and memory", sub(() => `Average CPU ${pct(avg(ss, (x) => x.cpu))} · memory ${pct(avg(ss, memPct))}`),
        chart(ss, { range: st.range, max: 100, fmt: (v) => v.toFixed(0) + "%", series: [
          { name: "CPU", color: C1, get: (x) => x.cpu },
          { name: "Memory", color: C2, get: memPct, tip: (x) => `${pct(memPct(x))} (${bytes(x.mem)})` }] })),
      card("Network", sub(() => `Average ↓ ${rate(avg(ss, (x) => x.rx))} · ↑ ${rate(avg(ss, (x) => x.tx))}`),
        chart(ss, { range: st.range, fmt: rate, series: [
          { name: "Received", color: C1, get: (x) => x.rx }, { name: "Sent", color: C2, get: (x) => x.tx }] })),
      card("Disk I/O", sub(() => `Average read ${rate(avg(ss, (x) => x.dr))} · write ${rate(avg(ss, (x) => x.dw))}`),
        chart(ss, { range: st.range, fmt: rate, series: [
          { name: "Read", color: C1, get: (x) => x.dr }, { name: "Write", color: C2, get: (x) => x.dw }] })));
    const gpuCount = Math.max(0, ...ss.map((x) => (x.gpus || []).length));
    for (let i = 0; i < gpuCount; i++) {
      const g = (x) => (x.gpus || [])[i] || { util: 0, mem: 0, memTotal: 0 };
      const name = ss[ss.length - 1].gpus?.[i]?.name || `GPU ${i}`;
      charts.append(card(name, "Utilization and video memory",
        chart(ss, { range: st.range, max: 100, fmt: (v) => v.toFixed(0) + "%", series: [
          { name: "Utilization", color: C1, get: (x) => g(x).util },
          { name: "VRAM", color: C2, get: (x) => (g(x).memTotal ? (g(x).mem / g(x).memTotal) * 100 : 0), tip: (x) => `${bytes(g(x).mem)} of ${bytes(g(x).memTotal)}` }] })));
    }
    for (const fn of P.monitorCards) { try { const n = await fn(st.range); if (n) charts.append(n); } catch (e) { console.error(e); } }
    charts.append(disksCard(now.disks || []));
    const tableBox = h("div");
    const drawTable = () => tableBox.replaceChildren(containerTable(hist.containers || [], st.sort, drawTable));
    drawTable();
    body.replaceChildren(alertBanner(now.alerts) || "", tiles, charts,
      card("Containers", `Averages over the ${RANGES[st.range].label.toLowerCase()}. CPU is percent of one core, like docker stats.`, tableBox));
  }

  // ---------- Events ----------
  async function events(body, st) {
    const { h, api } = P;
    const list = await api("GET", "/monitor/events?limit=500&level=" + st.level);
    const filters = h("div", { class: "tabs" }, [["", "All"], ["warn", "Warnings and errors"], ["err", "Errors"]].map(([v, l]) =>
      h("button", { class: "btn sm" + (st.level === v ? " on" : ""), onclick: () => { st.level = v; st.draw(); } }, l)));
    const fmt = (t) => { const d = new Date(t); return d.toLocaleDateString() + " " + d.toLocaleTimeString(); };
    body.replaceChildren(filters, h("div", { class: "mon-card" },
      list.length ? list.map((e) => h("div", { class: "mon-ev" }, h("span", { class: "ts" }, fmt(e.t)),
        h("span", {}, h("span", { class: "pill " + e.level }, { info: "Info", warn: "Warning", err: "Error" }[e.level] || e.level)),
        h("span", { class: "txt" }, e.text)))
        : h("div", { class: "mon-empty" }, "No events yet. Container starts, stops and crashes, and alerts, show up here.")));
  }

  // ---------- Alerts ----------
  const METRIC_LABELS = { cpu: "Server CPU", memory: "Server memory", disk: "Disk space", gpu: "GPU utilization", gpu_temp: "GPU temperature",
    container_cpu: "Container CPU", container_memory: "Container memory" };
  async function alerts(body) {
    const { h, api, toast } = P;
    const data = await api("GET", "/monitor/alerts");
    const rules = data.rules.map((r) => ({ ...r }));
    const list = h("div");
    const targetHint = (m) => m === "disk" ? "Mount path, blank = any" : m.startsWith("container_") ? "Container, blank = any" : "";
    const draw = () => list.replaceChildren(
      h("div", { class: "mon-rule head" }, h("span"), h("span", {}, "Metric"), h("span", {}, "Above"), h("span", {}, "For (minutes)"), h("span", {}, "Target"), h("span")),
      ...rules.map((r, i) => {
        const tgt = targetHint(r.metric);
        return h("div", { class: "mon-rule" },
          h("input", { type: "checkbox", checked: r.enabled, title: "Enabled", "aria-label": "Enabled", onchange: (e) => { r.enabled = e.target.checked; } }),
          h("select", { "aria-label": "Metric", onchange: (e) => { r.metric = e.target.value; if (!targetHint(r.metric)) r.target = ""; draw(); } },
            Object.keys(data.metrics).map((m) => h("option", { value: m, selected: m === r.metric }, METRIC_LABELS[m] || m))),
          h("div", { class: "u" }, h("input", { type: "number", min: 0, step: "any", value: r.above, "aria-label": "Threshold", oninput: (e) => { r.above = Number(e.target.value); } }), h("span", {}, data.metrics[r.metric])),
          h("input", { type: "number", min: 0, max: 1440, value: r.for, "aria-label": "Minutes", oninput: (e) => { r.for = parseInt(e.target.value || "0", 10); } }),
          tgt ? h("input", { value: r.target || "", placeholder: tgt, "aria-label": "Target", oninput: (e) => { r.target = e.target.value.trim(); } }) : h("span", { class: "hint" }, "Whole server"),
          h("button", { class: "x", title: "Remove", "aria-label": "Remove rule", onclick: () => { rules.splice(i, 1); draw(); } }, "×"));
      }));
    draw();
    const nextId = (m) => { let i = 1, id = m.replace(/_/g, "-"); while (rules.some((r) => r.id === id)) id = `${m.replace(/_/g, "-")}-${++i}`; return id; };
    const save = h("button", { class: "btn primary", onclick: async () => {
      save.disabled = true;
      try { await api("PUT", "/monitor/alerts", rules); toast("Alert rules saved"); P.route(); }
      catch (e) { toast(e.message, true); } finally { save.disabled = false; }
    } }, "Save rules");
    const active = data.active || [];
    body.replaceChildren(
      card("Firing now", active.length ? "" : "Nothing is over its threshold.",
        active.map((a) => h("div", { class: "mon-ev" }, h("span", { class: "ts" }, "since " + new Date(a.since).toLocaleTimeString()),
          h("span", {}, h("span", { class: "pill warn" }, "Alert")), h("span", { class: "txt" }, a.text)))),
      h("div", { style: "height:12px" }),
      card("Alert rules", "An alert fires when a value stays above its threshold for the given minutes, and resolves when it drops back. Both are logged under Events.",
        list, h("div", { class: "foot", style: "margin-top:10px" },
          h("button", { class: "btn", onclick: () => { rules.push({ id: nextId("cpu"), metric: "cpu", above: 90, for: 5, target: "", enabled: true }); draw(); } }, "Add rule"), save)));
  }

  let timer = null;
  const stop = () => { clearTimeout(timer); timer = null; };
  window.addEventListener("hashchange", () => { if (!location.hash.startsWith("#/monitor")) stop(); });

  P.pages.monitor = async (view, arg) => {
    const { h } = P;
    stop();
    const tab = ["events", "alerts"].includes(arg) ? arg : "resources";
    const st = P.monitorState = P.monitorState || { range: "hour", sort: { key: "cpu", dir: -1 }, level: "" };
    const body = h("div");
    const rangeTabs = h("div", { class: "tabs" }, Object.entries(RANGES).map(([k, r]) =>
      h("button", { class: "btn sm" + (st.range === k ? " on" : ""), onclick: (e) => {
        st.range = k; rangeTabs.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.target)); st.draw();
      } }, r.label)));
    const tabs = h("div", { class: "tabs" }, [["resources", "Resources"], ["events", "Events"], ["alerts", "Alerts"]].map(([k, l]) =>
      h("a", { class: "btn sm" + (tab === k ? " on" : ""), href: "#/monitor" + (k === "resources" ? "" : "/" + k) }, l)));
    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Monitoring")),
      h("div", { class: "mon-bar" }, tabs, tab === "resources" ? rangeTabs : h("span")), body);
    st.draw = async () => {
      try {
        if (tab === "resources") await resources(body, st);
        else if (tab === "events") await events(body, st);
        else await alerts(body);
      } catch (e) { body.replaceChildren(h("div", { class: "err" }, e.message)); }
    };
    body.append(h("div", { class: "mon-empty" }, "Loading…"));
    await st.draw();
    if (tab !== "alerts") {
      const tick = async () => {
        if (!location.hash.startsWith("#/monitor") || document.hidden) { timer = setTimeout(tick, 5000); return; }
        // Don't redraw under the pointer while a tooltip is open.
        if (!body.querySelector(".mon-tip:not(.hidden)")) await st.draw();
        timer = setTimeout(tick, (tab === "resources" ? RANGES[st.range].refresh : 15) * 1000);
      };
      timer = setTimeout(tick, (tab === "resources" ? RANGES[st.range].refresh : 15) * 1000);
    }
  };

  // Firing alerts show on the dashboard.
  P.dashboardSections.push(async () => {
    const now = await P.api("GET", "/monitor/now");
    return alertBanner(now.alerts);
  });
})();
