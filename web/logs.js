"use strict";
// Logs module: server logs (journal, kernel, Procyon, services) and container
// logs, with search, level filter, live tail and download. Backend: internal/logs.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "logs", label: "Logs", order: 60 });
  // Other modules (e.g. the AI assistant) can add toolbar buttons:
  //   P.logsActions.push((source, getText) => h("button", ...))
  P.logsActions = P.logsActions || [];

  const css = `
.lg{display:grid;grid-template-columns:230px 1fr;gap:14px;align-items:start}
.lg-src{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:10px;display:grid;gap:2px;max-height:calc(100vh - 140px);overflow:auto;position:sticky;top:12px}
.lg-src h4{margin:10px 8px 4px;font-size:11px;text-transform:uppercase;letter-spacing:.08em;color:var(--muted);font-weight:600}
.lg-src h4:first-child{margin-top:2px}
.lg-src button{display:flex;align-items:center;gap:8px;background:none;border:0;color:var(--muted);text-align:left;padding:6px 8px;border-radius:6px;cursor:pointer;font:inherit;font-size:13px;width:100%}
.lg-src button:hover{color:var(--text);background:var(--panel2)}.lg-src button.on{color:var(--text);background:var(--panel2);box-shadow:inset 3px 0 0 var(--indigo)}
.lg-src button span.n{margin-left:auto;font-size:11px;border-radius:99px;padding:0 7px;background:var(--bad-bg);color:var(--red)}
.lg-src .dot{width:8px;height:8px;border-radius:50%;background:var(--muted);flex:none}.lg-src .dot.running{background:var(--green)}
.lg-src .dot.exited,.lg-src .dot.dead,.lg-src .dot.failed{background:var(--red)}.lg-src .dot.restarting,.lg-src .dot.paused{background:var(--amber)}
.lg-src input{margin:4px 0;padding:5px 8px;font-size:12px}
.lg-src .units{display:grid;gap:1px;max-height:260px;overflow:auto}
.lg-main{min-width:0;display:grid;gap:10px}
.lg-bar{display:flex;flex-wrap:wrap;gap:8px;align-items:center}
.lg-bar input{flex:1 1 220px;width:auto}.lg-bar select{width:auto}
.lg-bar .btn.on{border-color:var(--green);color:var(--green)}
.lg-view{background:var(--well);border:1px solid var(--line);border-radius:12px;height:calc(100vh - 230px);min-height:320px;overflow:auto;font:12px/1.55 ui-monospace,SFMono-Regular,Menlo,Consolas,monospace;padding:8px 0}
.lg-view.nowrap .t{white-space:pre}.lg-l{display:grid;grid-template-columns:auto auto 1fr;gap:10px;padding:0 12px}
.lg-l:hover{background:var(--hover)}.lg-l .ts{color:var(--muted)}.lg-l .s{font-weight:600;max-width:160px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.lg-l .t{white-space:pre-wrap;word-break:break-word}.lg-l.err{background:var(--bad-bg)}.lg-l.err .t{color:var(--bad-text)}.lg-l.warn .t{color:var(--warn-text)}
.lg-l mark{background:color-mix(in srgb,var(--indigo) 60%,transparent);color:inherit;border-radius:2px}
.lg-stat{display:flex;justify-content:space-between;color:var(--muted);font-size:12px;gap:12px}
.lg-empty{color:var(--muted);padding:24px;text-align:center;font-family:system-ui,sans-serif}
.lg-pb{display:grid;gap:12px}.lg-pb .card .lg-view{height:auto;max-height:260px;min-height:0}
.lg-pb .ok{border:1px solid var(--ok-line);color:var(--green);border-radius:12px;padding:18px}
@media(max-width:900px){.lg{grid-template-columns:1fr}.lg-src{position:static;max-height:none}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const SOURCE_LABELS = { problems: "Problems", system: "System journal", kernel: "Kernel", procyon: "Procyon", containers: "All containers" };
  const label = (s) => SOURCE_LABELS[s] || s.replace(/^(unit|container):/, "");
  const MAX_DOM = 5000;
  let live = null; // current EventSource

  // replaceChildren() would print null as "null"; drop empty slots first.
  const put = (el, ...kids) => el.replaceChildren(...kids.flat().filter((k) => k !== null && k !== undefined && k !== false));
  function stopLive() { if (live) { live.close(); live = null; } }
  window.addEventListener("hashchange", () => { if (!location.hash.startsWith("#/logs")) stopLive(); });

  const qs = (o) => new URLSearchParams(Object.entries(o).filter(([, v]) => v !== "" && v !== undefined && v !== null)).toString();
  const hue = (s) => { let x = 0; for (const c of s) x = (x * 31 + c.charCodeAt(0)) >>> 0; return x % 360; };
  const pad = (n) => String(n).padStart(2, "0");
  const fmtTime = (iso) => {
    const d = new Date(iso); if (isNaN(d) || d.getFullYear() < 2000) return "";
    const today = new Date().toDateString() === d.toDateString();
    return (today ? "" : `${d.getMonth() + 1}/${d.getDate()} `) + `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  };

  // Highlight search matches without innerHTML.
  function highlight(text, q) {
    if (!q) return [text];
    const out = [], lo = text.toLowerCase(), ql = q.toLowerCase();
    let i = 0, j;
    while ((j = lo.indexOf(ql, i)) >= 0) { out.push(text.slice(i, j), P.h("mark", {}, text.slice(j, j + q.length))); i = j + q.length; }
    out.push(text.slice(i));
    return out;
  }

  function lineEl(l, multi, q) {
    const { h } = P;
    return h("div", { class: "lg-l " + (l.level || "") },
      h("span", { class: "ts", title: l.time ? new Date(l.time).toLocaleString() : "" }, fmtTime(l.time)),
      multi && l.source ? h("span", { class: "s", style: `color:hsl(${hue(l.source)} 70% 70%)`, title: l.source }, l.source) : h("span"),
      h("span", { class: "t" }, highlight(l.text, q)));
  }

  P.pages.logs = async (view, arg) => {
    const { h, api, toast } = P;
    stopLive();
    const st = { source: arg || "system", q: "", level: "", since: "", lines: "1000", wrap: true, live: false };
    let srcData = { containers: [], units: [] }, problemCount = 0;

    const srcBox = h("div", { class: "lg-src" });
    const main = h("div", { class: "lg-main" });
    put(view, h("div", { class: "head" }, h("h2", {}, "Logs"),
      h("span", { class: "muted", style: "font-size:13px" }, "Server and container logs, live")), h("div", { class: "lg" }, srcBox, main));

    // ----- source list -----
    let unitFilter = "";
    function drawSources() {
      const btn = (src, text, extra) => h("button", { class: st.source === src ? "on" : "", title: src, onclick: () => select(src) }, ...[].concat(extra?.pre || []), text, extra?.post || null);
      const units = [...srcData.units].sort((a, b) => (a.active === "failed") === (b.active === "failed") ? a.name.localeCompare(b.name) : a.active === "failed" ? -1 : 1)
        .filter((u) => !unitFilter || u.name.toLowerCase().includes(unitFilter));
      const unitList = h("div", { class: "units" }, units.slice(0, 300).map((u) =>
        btn("unit:" + u.name, u.name.replace(/\.service$/, ""), { pre: h("i", { class: "dot " + (u.active === "failed" ? "failed" : u.sub) }) })));
      const unitSearch = h("input", { placeholder: "Filter services…", value: unitFilter, oninput: (e) => { unitFilter = e.target.value.toLowerCase(); const f = document.activeElement === e.target; drawSources(); if (f) { const n = srcBox.querySelector("input"); n.focus(); n.setSelectionRange(n.value.length, n.value.length); } } });
      put(srcBox, 
        h("h4", {}, "Overview"),
        btn("problems", "Problems", { post: problemCount ? h("span", { class: "n" }, problemCount) : null }),
        h("h4", {}, "Server"),
        btn("system", "System journal"), btn("kernel", "Kernel"), btn("procyon", "Procyon"),
        srcData.units.length ? h("details", { open: st.source.startsWith("unit:") || unitFilter ? true : null },
          h("summary", { class: "muted", style: "cursor:pointer;padding:6px 8px;font-size:13px" }, `Services (${srcData.units.length})`),
          unitSearch, unitList) : (srcData.unitsError ? h("div", { class: "hint", style: "padding:4px 8px" }, "Services unavailable: " + srcData.unitsError) : null),
        h("h4", {}, "Containers"),
        btn("containers", "All containers"),
        ...srcData.containers.map((c) => btn("container:" + c.name, c.name, { pre: h("i", { class: "dot " + c.state, title: c.status }) })),
        srcData.dockerError ? h("div", { class: "hint", style: "padding:4px 8px" }, srcData.dockerError) : null,
        !srcData.dockerError && !srcData.containers.length ? h("div", { class: "hint", style: "padding:4px 8px" }, "No containers") : null);
    }
    async function loadSources() {
      try { srcData = await api("GET", "/logs/sources"); } catch (e) { srcData = { containers: [], units: [], dockerError: e.message }; }
      drawSources();
    }

    function select(src) {
      if (src !== st.source) st.q = ""; // a search rarely makes sense across logs
      st.source = src;
      history.replaceState(null, "", "#/logs/" + encodeURIComponent(src));
      drawSources();
      src === "problems" ? drawProblems() : drawViewer();
    }

    // ----- log viewer -----
    let box, stat, liveBtn, count = 0, multi = false;
    function drawViewer() {
      stopLive();
      multi = st.source === "containers" || st.source === "system";
      const search = h("input", { type: "search", placeholder: "Search this log…", value: st.q });
      let t; search.oninput = () => { clearTimeout(t); t = setTimeout(() => { st.q = search.value.trim(); load(); }, 350); };
      const sel = (key, opts) => h("select", { onchange: (e) => { st[key] = e.target.value; load(); } }, opts.map(([v, l]) => h("option", { value: v, selected: st[key] === v }, l)));
      liveBtn = h("button", { class: "btn" + (st.live ? " on" : ""), title: "Follow new lines as they arrive", onclick: () => { st.live = !st.live; liveBtn.classList.toggle("on", st.live); liveBtn.textContent = st.live ? "● Live" : "Live"; st.live ? startLive() : (stopLive(), setStat()); } }, st.live ? "● Live" : "Live");
      const dl = h("a", { class: "btn", title: "Download as a text file (up to 50,000 lines)" }, "Download");
      dl.onmouseenter = dl.onfocus = () => { dl.href = "/api/logs/download?" + qs({ source: st.source, q: st.q, level: st.level, since: st.since, lines: 50000 }); };
      const wrap = h("button", { class: "btn", title: "Wrap long lines", onclick: () => { st.wrap = !st.wrap; box.classList.toggle("nowrap", !st.wrap); wrap.textContent = st.wrap ? "Wrap: on" : "Wrap: off"; } }, st.wrap ? "Wrap: on" : "Wrap: off");
      box = h("div", { class: "lg-view" + (st.wrap ? "" : " nowrap") });
      stat = h("div", { class: "lg-stat" });
      const extra = (P.logsActions || []).map((fn) => { try { return fn(st.source, () => box.innerText); } catch (e) { console.error(e); return null; } });
      put(main, 
        h("div", { class: "lg-bar" },
          h("b", { style: "margin-right:4px" }, label(st.source)),
          search,
          sel("level", [["", "All levels"], ["warn", "Warnings + errors"], ["err", "Errors only"]]),
          sel("since", [["", "Any time"], ["15m", "Last 15 min"], ["1h", "Last hour"], ["6h", "Last 6 hours"], ["24h", "Last 24 hours"], ["7d", "Last 7 days"]]),
          sel("lines", [["200", "200 lines"], ["1000", "1,000 lines"], ["5000", "5,000 lines"]]),
          liveBtn, wrap, dl, h("button", { class: "btn", title: "Reload", onclick: () => load() }, "↻"), ...extra),
        box, stat);
      load();
    }

    function setStat(extra) {
      put(stat, h("span", {}, `${count.toLocaleString()} line${count === 1 ? "" : "s"}` + (st.q ? ` matching “${st.q}”` : "") + (live ? " · following live" : "")),
        h("span", {}, extra || ""));
    }
    const atBottom = () => box.scrollHeight - box.scrollTop - box.clientHeight < 40;

    async function load() {
      stopLive();
      put(box, h("div", { class: "lg-empty" }, "Loading…")); count = 0; setStat();
      const want = st.source;
      try {
        const r = await api("GET", "/logs/read?" + qs({ source: st.source, q: st.q, level: st.level, since: st.since, lines: st.lines }));
        if (want !== st.source) return;
        multi = st.source === "containers" || st.source === "system";
        count = r.lines.length;
        put(box, ...(count ? r.lines.map((l) => lineEl(l, multi, st.q)) : [h("div", { class: "lg-empty" }, st.q || st.level || st.since ? "No matching lines." : "This log is empty.")]));
        box.scrollTop = box.scrollHeight;
        setStat();
      } catch (e) {
        put(box, h("div", { class: "lg-empty err" }, e.message)); setStat();
      }
      if (st.live) startLive();
    }

    function startLive() {
      stopLive();
      const es = new EventSource("/api/logs/stream?" + qs({ source: st.source, q: st.q, level: st.level }));
      live = es;
      let pending = [], raf = 0;
      const flush = () => {
        raf = 0; if (!pending.length) return;
        const stick = atBottom();
        box.querySelector(".lg-empty")?.remove();
        box.append(...pending.map((l) => lineEl(l, multi, st.q)));
        count += pending.length; pending = [];
        while (box.childElementCount > MAX_DOM) box.firstElementChild.remove();
        if (stick) box.scrollTop = box.scrollHeight;
        setStat();
      };
      es.onmessage = (ev) => { pending.push(JSON.parse(ev.data)); if (!raf) raf = requestAnimationFrame(flush); };
      es.addEventListener("end", () => { flush(); stopLive(); setStat("Stream ended (the source stopped)."); });
      es.addEventListener("error", (ev) => {
        if (ev.data) { stopLive(); setStat(JSON.parse(ev.data).error); toast(JSON.parse(ev.data).error, true); }
        else if (es.readyState === EventSource.CLOSED) { stopLive(); setStat("Disconnected."); }
      });
      es.onopen = () => setStat();
    }

    // ----- problems overview -----
    async function drawProblems() {
      stopLive();
      put(main, h("p", { class: "muted" }, "Checking services, the journal and containers…"));
      let since = "1h";
      const render = async () => {
        let p;
        try { p = await api("GET", "/logs/problems?since=" + since); } catch (e) { put(main, h("p", { class: "err" }, e.message)); return; }
        problemCount = p.failedUnits.length + p.containers.length; drawSources();
        const mini = (lines, isMulti) => h("div", { class: "lg-view" }, lines.length ? lines.slice(-20).map((l) => lineEl(l, isMulti, "")) : h("div", { class: "lg-empty" }, "No warning or error lines."));
        const open = (src) => h("button", { class: "btn sm", onclick: () => select(src) }, "Open log");
        const sections = [];
        if (p.failedUnits.length) sections.push(h("div", { class: "card" }, h("h3", {}, `Failed services (${p.failedUnits.length})`),
          ...p.failedUnits.map((u) => h("div", { class: "actions", style: "align-items:center" }, h("span", { class: "pill exited" }, "failed"), h("b", {}, u.name), h("span", { class: "muted" }, u.description), open("unit:" + u.name)))));
        for (const c of p.containers) sections.push(h("div", { class: "card" },
          h("div", { class: "actions", style: "align-items:center;margin:0" }, h("h3", {}, c.name), h("span", { class: "pill " + c.state }, c.state), h("span", { class: "muted", style: "font-size:12px" }, c.status), h("span", { style: "margin-left:auto" }, open("container:" + c.name))),
          mini(c.lines, false)));
        if (p.dockerError) sections.push(h("div", { class: "card" }, h("h3", {}, "Docker"), h("p", { class: "err" }, p.dockerError)));
        sections.push(h("div", { class: "card" },
          h("div", { class: "actions", style: "align-items:center;margin:0" }, h("h3", {}, "System journal: warnings and errors"), h("span", { style: "margin-left:auto" }, open("system"))),
          p.systemError ? h("p", { class: "err" }, p.systemError) : mini(p.system, true)));
        if (!p.failedUnits.length && !p.containers.length && !p.system.length && !p.systemError && !p.dockerError)
          sections.unshift(h("div", { class: "ok" }, `Nothing looks wrong in the last ${since}.`));
        const extra = (P.logsActions || []).map((fn) => { try { return fn("problems", () => JSON.stringify(p)); } catch (e) { console.error(e); return null; } });
        put(main, h("div", { class: "lg-bar" }, h("b", {}, "Problems"),
          h("select", { onchange: (e) => { since = e.target.value; render(); } }, [["15m", "Last 15 min"], ["1h", "Last hour"], ["6h", "Last 6 hours"], ["24h", "Last 24 hours"], ["7d", "Last 7 days"]].map(([v, l]) => h("option", { value: v, selected: since === v }, l))),
          h("button", { class: "btn", onclick: () => render() }, "↻"), ...extra),
          h("div", { class: "lg-pb" }, sections));
        main.querySelectorAll(".lg-view").forEach((v) => (v.scrollTop = v.scrollHeight));
      };
      await render();
    }

    drawSources();
    loadSources();
    st.source === "problems" ? drawProblems() : drawViewer();
  };
})();
