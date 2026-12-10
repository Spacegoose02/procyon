"use strict";
// scripts module: User Scripts. Bash scripts written in the browser that run
// as root by hand, on a cron schedule, at server start or when the storage
// pool starts, with live output and the last runs' logs.
// Backend: internal/scripts. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;

  const css = `
.us-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.us-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.us-table td{padding:11px 12px;border-bottom:1px solid var(--line);vertical-align:middle}
.us-table tr:last-child td{border-bottom:0}.us-table td.act{text-align:right;white-space:nowrap;position:relative}
.us-table .sub{font-size:12px;color:var(--muted);margin-top:2px}
.us-dot{width:10px;height:10px;border-radius:50%;display:inline-block;background:var(--line)}
.us-dot.ok{background:var(--green)}.us-dot.failed,.us-dot.timeout,.us-dot.canceled{background:var(--red)}
.us-dot.running{background:var(--indigo);animation:us-pulse 1.4s infinite}
@keyframes us-pulse{50%{opacity:.35}}
.us-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(900px,96vw)}
.us-dlg::backdrop{background:#000a}.us-dlg form{padding:18px;display:grid;gap:14px}.us-dlg h3{margin:0}
.us-chips{display:flex;flex-wrap:wrap;gap:6px}.us-chips label{border:1px solid var(--line);border-radius:99px;padding:4px 10px;cursor:pointer;display:flex;gap:6px;align-items:center;font-size:13px}
.us-chips input{width:auto;margin:0}.us-chips label:has(input:checked){border-color:var(--indigo);background:var(--sel)}
.us-row{display:flex;gap:8px;align-items:end;flex-wrap:wrap}.us-row>*{flex:1;min-width:140px}
.us-editor{min-height:340px;tab-size:4;white-space:pre;resize:vertical}
.us-out{background:var(--well);border:1px solid var(--line);border-radius:10px;padding:12px;min-height:260px;max-height:60vh;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;margin:0}
.us-menu{position:absolute;right:12px;top:calc(100% - 6px);z-index:5;background:var(--panel2);border:1px solid var(--line);border-radius:10px;padding:5px;display:grid;min-width:170px;box-shadow:0 10px 30px #0008;text-align:left}
.us-menu button{background:none;border:0;color:var(--text);text-align:left;padding:8px 10px;border-radius:6px;cursor:pointer;font:inherit}
.us-menu button:hover{background:var(--sel)}.us-menu button.danger{color:var(--red)}
.us-icon{background:none;border:0;color:var(--muted);cursor:pointer;padding:3px 6px;border-radius:6px;font:inherit}.us-icon:hover{color:var(--text);background:var(--panel2)}
.us-table .show-sm{display:none}
@media(max-width:760px){.us-table .hide-sm{display:none}.us-table .show-sm{display:block}.us-table td{padding:10px 8px}.us-head{flex-wrap:wrap}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const enc = encodeURIComponent;
  const STATUS = { ok: "Succeeded", failed: "Failed", canceled: "Stopped", timeout: "Timed out" };
  const TRIGGER = { manual: "by hand", schedule: "on schedule", boot: "at server start", pool: "at pool start", assistant: "by the assistant" };
  const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
  let poll = null;

  const ago = (t) => {
    const s = Math.round((Date.now() - new Date(t)) / 1000);
    if (s < 60) return "just now";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    if (s < 86400) return Math.round(s / 3600) + " h ago";
    return Math.round(s / 86400) + " d ago";
  };
  const when = (t) => new Date(t).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  const dur = (a, b) => { const s = Math.max(0, Math.round((new Date(b) - new Date(a)) / 1000)); return s < 60 ? s + "s" : s < 3600 ? Math.round(s / 60) + " min" : (s / 3600).toFixed(1) + " h"; };
  const field = (label, input, hint) => P.h("label", { class: "hint", style: "display:grid;gap:4px" }, label, input, hint ? P.h("div", { class: "hint" }, hint) : null);

  function dialog(title, build, buttons) {
    const h = P.h;
    const err = h("p", { class: "err" });
    const dlg = h("dialog", { class: "us-dlg", onclose: () => { dlg.remove(); if (dlg.onDone) dlg.onDone(); } });
    const form = h("form", { method: "dialog", onsubmit: (e) => e.preventDefault() });
    const foot = h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Close"));
    for (const b of buttons || []) {
      const btn = h("button", { class: "btn" + (b.primary ? " primary" : ""), type: "button", onclick: async () => {
        err.textContent = ""; btn.disabled = true;
        try { if ((await b.run()) !== false) dlg.close(); } catch (ex) { err.textContent = ex.message; }
        btn.disabled = false;
      } }, b.label);
      foot.append(btn);
    }
    form.append(h("h3", {}, title), ...[].concat(build(dlg)).filter(Boolean), err, foot);
    dlg.append(form);
    document.body.append(dlg);
    dlg.showModal();
    return dlg;
  }

  function menu(cell, items) {
    const h = P.h;
    document.querySelectorAll(".us-menu").forEach((m) => m.remove());
    const m = h("div", { class: "us-menu", role: "menu" }, items.map((it) =>
      h("button", { type: "button", class: it.danger ? "danger" : "", onclick: () => { m.remove(); it.run(); } }, it.label)));
    cell.append(m);
    setTimeout(() => document.addEventListener("click", function close(e) {
      if (!m.contains(e.target)) { m.remove(); document.removeEventListener("click", close); }
    }), 0);
  }

  // ---------- schedule picker ----------
  function parseSchedule(expr) {
    const s = { mode: "manual", time: "03:00", minute: 0, dow: 0, dom: 1, cron: expr || "" };
    if (!expr) return s;
    if (expr === "@boot") return { ...s, mode: "boot" };
    if (expr === "@pool") return { ...s, mode: "pool" };
    const f = expr.trim().split(/\s+/), num = (v) => /^\d+$/.test(v);
    if (f.length === 5 && num(f[0])) {
      const hhmm = num(f[1]) ? String(f[1]).padStart(2, "0") + ":" + String(f[0]).padStart(2, "0") : null;
      if (f[1] === "*" && f[2] === "*" && f[3] === "*" && f[4] === "*") return { ...s, mode: "hourly", minute: +f[0] };
      if (hhmm && f[2] === "*" && f[3] === "*" && f[4] === "*") return { ...s, mode: "daily", time: hhmm };
      if (hhmm && f[2] === "*" && f[3] === "*" && num(f[4])) return { ...s, mode: "weekly", time: hhmm, dow: +f[4] % 7 };
      if (hhmm && num(f[2]) && f[3] === "*" && f[4] === "*") return { ...s, mode: "monthly", time: hhmm, dom: +f[2] };
    }
    return { ...s, mode: "custom" };
  }
  function toSchedule(s) {
    const [hh, mm] = (s.time || "03:00").split(":").map((x) => +x);
    switch (s.mode) {
      case "boot": return "@boot";
      case "pool": return "@pool";
      case "hourly": return `${+s.minute || 0} * * * *`;
      case "daily": return `${mm} ${hh} * * *`;
      case "weekly": return `${mm} ${hh} * * ${s.dow}`;
      case "monthly": return `${mm} ${hh} ${s.dom} * *`;
      case "custom": return s.cron.trim();
    }
    return "";
  }
  function schedulePicker(sc, poolPath) {
    const h = P.h;
    const s = parseSchedule(sc.schedule);
    const box = h("div", { style: "display:grid;gap:8px" });
    const set = () => (sc.schedule = toSchedule(s));
    const draw = () => {
      set();
      const time = () => h("input", { type: "time", value: s.time, required: true, onchange: (e) => { s.time = e.target.value; set(); } });
      const extra = {
        manual: h("div", { class: "hint" }, "Runs only when you press Run."),
        boot: h("div", { class: "hint" }, "Runs once each time the server starts. Restarting or upgrading Procyon doesn't run it again."),
        pool: h("div", { class: "hint" }, `Runs when the storage pool (${poolPath || "/mnt/user"}) is mounted: at boot, and again whenever it is mounted after being stopped.`),
        hourly: field("At minute", h("input", { type: "number", min: 0, max: 59, value: s.minute, onchange: (e) => { s.minute = e.target.value; set(); } })),
        daily: field("At", time()),
        weekly: h("div", { class: "us-row" }, field("On", h("select", { onchange: (e) => { s.dow = +e.target.value; set(); } },
          WEEKDAYS.map((d, i) => { const o = h("option", { value: i }, d); o.selected = i === s.dow; return o; }))), field("At", time())),
        monthly: h("div", { class: "us-row" }, field("On day", h("input", { type: "number", min: 1, max: 28, value: s.dom, onchange: (e) => { s.dom = +e.target.value; set(); } })), field("At", time())),
        custom: field("Cron expression", h("input", { value: s.cron, placeholder: "*/15 * * * *", class: "mono", oninput: (e) => { s.cron = e.target.value; set(); } }),
          "minute hour day month weekday, in the server's time zone. Example: */15 * * * * = every 15 minutes."),
      }[s.mode];
      box.replaceChildren(h("div", { class: "us-chips" }, [["manual", "Manual"], ["hourly", "Hourly"], ["daily", "Daily"], ["weekly", "Weekly"], ["monthly", "Monthly"],
        ["custom", "Custom"], ["boot", "At server start"], ["pool", "At pool start"]].map(([v, l]) =>
        h("label", {}, h("input", { type: "radio", name: "us-sched", checked: s.mode === v, onchange: () => { if (v === "custom" && s.mode !== "custom") s.cron = toSchedule(s).startsWith("@") ? "" : toSchedule(s); s.mode = v; draw(); } }), l))), extra);
    };
    draw();
    return box;
  }

  // ---------- editor ----------
  async function editDialog(ov, ref, reload) {
    const h = P.h;
    const sc = ref ? await P.api("GET", "/scripts/" + enc(ref)) : { name: "", description: "", schedule: "", timeout: 0, body: ov.defaultBody };
    const editor = h("textarea", { class: "mono us-editor", spellcheck: "false", value: sc.body, autocapitalize: "off",
      onkeydown: (e) => { // Tab indents; Esc then Tab still leaves the box
        if (e.key === "Escape") { editor.dataset.esc = "1"; return; }
        if (e.key !== "Tab" || e.shiftKey || editor.dataset.esc) { delete editor.dataset.esc; return; }
        e.preventDefault(); editor.setRangeText("\t", editor.selectionStart, editor.selectionEnd, "end");
      } });
    const save = async () => {
      const body = { name: sc.name, description: sc.description, schedule: sc.schedule, paused: !!sc.paused, timeout: +sc.timeout || 0, body: editor.value };
      const r = await P.api(ref ? "PUT" : "POST", ref ? "/scripts/" + enc(ref) : "/scripts", body);
      P.toast(`Saved ${r.name}`); ref = r.id; return r;
    };
    const dlg = dialog(ref ? "Edit " + sc.name : "New script", () => [
      h("div", { class: "us-row" },
        field("Name", h("input", { required: true, maxlength: 64, value: sc.name, placeholder: "Clean up downloads", oninput: (e) => (sc.name = e.target.value) })),
        field("Description", h("input", { maxlength: 500, value: sc.description || "", placeholder: "Optional", oninput: (e) => (sc.description = e.target.value) }))),
      field("When to run", schedulePicker(sc, ov.poolPath)),
      h("div", { class: "us-row" }, field("Stop after (minutes)", h("input", { type: "number", min: 0, max: 10080, value: sc.timeout || "", placeholder: "No limit", oninput: (e) => (sc.timeout = e.target.value) }))),
      field("Script", editor, "Runs as root with bash unless the first line is a #! line (for example #!/usr/bin/env python3). PROCYON_SCRIPT_NAME and PROCYON_TRIGGER are set."),
    ], [
      { label: "Save and run", run: async () => { const r = await save(); await P.api("POST", `/scripts/${enc(r.id)}/run`); outputDialog(r.id, reload); } },
      { label: "Save", primary: true, run: save },
    ]);
    dlg.onDone = reload;
  }

  // ---------- output ----------
  async function outputDialog(id, reload, runID) {
    const h = P.h;
    const sc = await P.api("GET", "/scripts/" + enc(id));
    const out = h("pre", { class: "us-out mono" });
    const status = h("div", { class: "hint" });
    const stop = h("button", { class: "btn sm danger hidden", type: "button", onclick: async () => {
      try { await P.api("POST", `/scripts/${enc(id)}/cancel`); } catch (ex) { P.toast(ex.message, true); }
    } }, "Stop");
    const runs = h("select", { style: "max-width:340px", onchange: (e) => show(e.target.value) });
    let timer = null, gen = 0;
    const fillRuns = (list, current) => {
      runs.replaceChildren(...(sc.running ? [h("option", { value: sc.running.id }, "Running now")] : []),
        ...list.map((r) => h("option", { value: r.id }, `${when(r.start)} · ${STATUS[r.status] || r.status}`)));
      if (current) runs.value = current;
    };
    const describe = (o) => {
      if (o.running) return "Running…";
      const r = o.result;
      if (!r) return "This script hasn't run yet.";
      return `${STATUS[r.status] || r.status}${r.status === "failed" || r.exitCode ? " (exit code " + r.exitCode + ")" : ""} · started ${TRIGGER[r.trigger] || r.trigger} ${ago(r.start)} · took ${dur(r.start, r.end)}${r.error ? " · " + r.error : ""}`;
    };
    async function show(run) {
      clearTimeout(timer);
      const my = ++gen;
      out.textContent = "";
      let o = await P.api("GET", `/scripts/${enc(id)}/output` + (run ? "?run=" + enc(run) : ""));
      if (my !== gen) return;
      out.textContent = o.text || (o.run ? "" : "(no output yet)");
      const follow = async () => {
        status.textContent = describe(o); stop.classList.toggle("hidden", !o.running);
        if (!o.running || !dlg.isConnected) { if (o.result && !runs.querySelector(`option[value="${CSS.escape(o.run)}"]`)) {
          const fresh = await P.api("GET", "/scripts/" + enc(id)); sc.running = fresh.running; fillRuns(fresh.runs || [], o.run); } return; }
        timer = setTimeout(async () => {
          try {
            const n = await P.api("GET", `/scripts/${enc(id)}/output?run=${enc(o.run)}&offset=${o.offset}`);
            if (my !== gen) return;
            const atEnd = out.scrollTop + out.clientHeight >= out.scrollHeight - 30;
            out.append(n.text); o = n;
            if (atEnd) out.scrollTop = out.scrollHeight;
          } catch (ex) { status.textContent = ex.message; return; }
          follow();
        }, 1000);
      };
      out.scrollTop = out.scrollHeight;
      follow();
    }
    const dlg = dialog("Output · " + sc.name, () => [
      h("div", { class: "us-row", style: "align-items:center" }, runs, h("div", { style: "flex:0" }, stop)),
      status, out,
    ], [{ label: "Run again", run: async () => {
      await P.api("POST", `/scripts/${enc(id)}/run`);
      const fresh = await P.api("GET", "/scripts/" + enc(id)); sc.running = fresh.running; fillRuns(fresh.runs || [], fresh.running && fresh.running.id);
      show(fresh.running && fresh.running.id); return false;
    } }]);
    dlg.onDone = () => { gen++; clearTimeout(timer); reload(); };
    fillRuns(sc.runs || [], runID || (sc.running && sc.running.id));
    show(runID || "");
  }

  // ---------- page ----------
  async function page(view) {
    const h = P.h;
    clearTimeout(poll);
    const reload = () => { if (view.isConnected && location.hash.startsWith("#/scripts")) page(view); };
    const ov = await P.api("GET", "/scripts");
    const row = (s) => {
      const last = (s.runs || [])[0];
      const state = s.running ? "running" : last ? last.status : "";
      const act = h("td", { class: "act" });
      const run = async () => {
        try { await P.api("POST", `/scripts/${enc(s.id)}/run`); outputDialog(s.id, reload); } catch (ex) { P.toast(ex.message, true); }
      };
      act.append(
        s.running ? h("button", { class: "btn sm", onclick: () => outputDialog(s.id, reload) }, "Show output")
          : h("button", { class: "btn sm primary", onclick: run }, "Run"), " ",
        h("button", { class: "btn sm", onclick: () => editDialog(ov, s.id, reload) }, "Edit"), " ",
        h("button", { class: "us-icon", title: "More", "aria-label": "More actions for " + s.name, onclick: (e) => { e.stopPropagation(); menu(act, [
          { label: "Output and past runs", run: () => outputDialog(s.id, reload) },
          ...(s.running ? [{ label: "Stop", run: async () => { await P.api("POST", `/scripts/${enc(s.id)}/cancel`).catch((ex) => P.toast(ex.message, true)); reload(); } }] : []),
          ...(s.schedule ? [{ label: s.paused ? "Resume schedule" : "Pause schedule", run: async () => { await P.api("POST", `/scripts/${enc(s.id)}/pause`, { paused: !s.paused }).catch((ex) => P.toast(ex.message, true)); reload(); } }] : []),
          { label: "Delete", danger: true, run: async () => {
            if (!confirm(`Delete the script ${s.name} and its run logs?`)) return;
            try { await P.api("DELETE", "/scripts/" + enc(s.id)); P.toast(`Deleted ${s.name}`); } catch (ex) { P.toast(ex.message, true); }
            reload();
          } },
        ]); } }, "⋯"));
      return h("tr", {},
        h("td", { style: "width:18px" }, h("span", { class: "us-dot " + state, title: s.running ? "Running" : last ? STATUS[last.status] : "Never run" })),
        h("td", {}, h("div", {}, s.name), s.description ? h("div", { class: "sub" }, s.description) : null,
          h("div", { class: "sub show-sm" }, s.scheduleText + (s.paused ? " (paused)" : ""))),
        h("td", { class: "hide-sm" }, h("div", {}, s.scheduleText, s.paused ? h("span", { class: "pill", style: "margin-left:6px" }, "Paused") : null),
          s.next ? h("div", { class: "sub" }, "Next: " + when(s.next)) : null),
        h("td", { class: "hide-sm" }, s.running ? h("div", {}, "Running since " + when(s.running.start))
          : last ? [h("div", {}, `${STATUS[last.status] || last.status}${last.status === "failed" ? " (exit " + last.exitCode + ")" : ""}`),
            h("div", { class: "sub" }, `${ago(last.start)} · ${TRIGGER[last.trigger] || last.trigger} · ${dur(last.start, last.end)}`)]
          : h("span", { class: "muted" }, "Never run")),
        act);
    };
    view.replaceChildren(
      h("div", { class: "head us-head" }, h("h2", {}, "User Scripts"),
        h("div", {}, h("button", { class: "btn", onclick: reload }, "Refresh"), " ",
          h("button", { class: "btn primary", onclick: () => editDialog(ov, null, reload) }, "New script"))),
      ov.scripts.length
        ? h("table", { class: "us-table" }, h("thead", {}, h("tr", {}, h("th", {}), h("th", {}, "Script"), h("th", { class: "hide-sm" }, "When"), h("th", { class: "hide-sm" }, "Last run"), h("th", { class: "act" }))),
          h("tbody", {}, ov.scripts.map(row)))
        : h("div", { class: "empty" }, "No scripts yet. Scripts run as root on a schedule, at server start, when the storage pool starts, or when you press Run."),
      h("p", { class: "hint", style: "margin-top:14px" }, "Scripts run as root on the server, like Unraid's User Scripts. Each script keeps the output of its last 10 runs."));
    if (ov.scripts.some((s) => s.running)) {
      const tick = () => {
        if (!view.isConnected || !location.hash.startsWith("#/scripts")) return;
        if (document.querySelector(".us-dlg[open],.us-menu")) { poll = setTimeout(tick, 3000); return; }
        reload();
      };
      poll = setTimeout(tick, 3000);
    }
  }

  P.pages.scripts = page;
  P.nav.push({ page: "scripts", label: "User Scripts", order: 67 });
})();
