"use strict";
// Doctor module: one page of health checks across the server, each problem
// with a Fix button (when Procyon can fix it) and a Diagnose button that hands
// it to the AI assistant. Backend: internal/doctor. Text goes through
// h()/textContent.
(() => {
  const P = window.Procyon;
  P.nav.push({ page: "doctor", label: "Doctor", order: 62 });

  const css = `
.doc-sum{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,150px),1fr));gap:12px;margin-bottom:16px}
.doc-sum .v.fail{color:var(--red)}.doc-sum .v.warn{color:var(--amber)}.doc-sum .v.ok{color:var(--green)}
.doc-bar{display:flex;flex-wrap:wrap;gap:10px;align-items:center;margin-bottom:14px}.doc-bar .hint{margin-right:auto}
.doc-list{display:grid;gap:10px;margin-bottom:22px}
.doc-item{background:var(--panel);border:1px solid var(--line);border-left:3px solid var(--line);border-radius:12px;padding:12px 14px;display:grid;gap:6px;min-width:0}
.doc-item.fail{border-left-color:var(--red)}.doc-item.warn{border-left-color:var(--amber)}.doc-item.info{border-left-color:var(--indigo)}
.doc-item .top{display:flex;gap:8px;align-items:center;flex-wrap:wrap}.doc-item .top b{font-size:14px;overflow-wrap:anywhere}
.doc-item .sum{font-size:13px;overflow-wrap:anywhere}.doc-item ul{margin:0;padding-left:18px;color:var(--muted);font-size:12px;line-height:1.5;overflow-wrap:anywhere}
.doc-item .actions{margin-top:4px}.doc-item pre{margin:0;white-space:pre-wrap;overflow-wrap:anywhere;font-size:12px;color:var(--muted);max-height:180px;overflow:auto}
.doc-group{margin-bottom:18px}.doc-group h3{font-size:13px;color:var(--muted);text-transform:uppercase;letter-spacing:.06em;margin:0 0 8px}
.doc-row{display:grid;grid-template-columns:18px minmax(0,180px) minmax(0,1fr);gap:10px;align-items:baseline;padding:8px 12px;border-bottom:1px solid var(--line-soft);font-size:13px}
.doc-row:last-child{border-bottom:0}.doc-row .t{overflow-wrap:anywhere}.doc-row .s{color:var(--muted);overflow-wrap:anywhere}
.doc-rows{background:var(--panel);border:1px solid var(--line);border-radius:12px}
.doc-dot{width:10px;height:10px;border-radius:50%;display:inline-block;background:var(--muted)}
.doc-dot.ok{background:var(--green)}.doc-dot.warn{background:var(--amber)}.doc-dot.fail{background:var(--red)}.doc-dot.info{background:var(--indigo)}.doc-dot.skip{background:#475569}
.pill.fail{color:var(--red);border-color:var(--bad-line)}.pill.ok{color:var(--green);border-color:var(--ok-line)}
.doc-dash{display:flex;gap:10px;align-items:center;border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--warn-text);border-radius:10px;padding:10px 14px;margin-bottom:12px;text-decoration:none}
.doc-dash.fail{border-color:var(--bad-line);background:var(--bad-bg);color:var(--bad-text)}.doc-dash span{margin-left:auto;white-space:nowrap}
@media(max-width:600px){.doc-row{grid-template-columns:18px minmax(0,1fr)}.doc-row .s{grid-column:2}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const LABEL = { ok: "OK", info: "Note", skip: "Skipped", warn: "Warning", fail: "Problem" };
  const PAGE = { "#/": "Apps", "#/storage": "Storage", "#/backups": "Backups", "#/network": "Networks", "#/proxy": "Proxy",
    "#/logs": "Logs", "#/monitor": "Monitoring", "#/files": "Files", "#/settings": "Settings", "#/ups": "UPS" };

  // The question the Diagnose button sends to the assistant.
  function diagnosePrompt(r) {
    const lines = [`Procyon Doctor reports a ${r.status === "fail" ? "problem" : "warning"}: "${r.title}" (check id ${r.id}).`, r.summary];
    if (r.details && r.details.length) lines.push("Details: " + r.details.join(" | "));
    lines.push("Use your tools (logs, monitoring, storage, apps and so on) to find the cause. Explain it in plain words and tell me how to fix it."
      + (r.fix ? ` Doctor offers a fix ("${r.fix.label}"); say whether it will help before suggesting it.` : ""));
    return lines.join("\n");
  }

  function when(t) {
    const d = (Date.now() - new Date(t).getTime()) / 1000;
    if (d < 60) return "just now";
    if (d < 3600) return `${Math.round(d / 60)} min ago`;
    return new Date(t).toLocaleString([], { dateStyle: "short", timeStyle: "short" });
  }

  function problemCard(r, onFixed) {
    const { h, api, toast } = P;
    const out = h("pre", { class: "hidden" });
    const actions = h("div", { class: "actions" });
    if (r.fix) {
      actions.append(h("button", { class: "btn sm primary", onclick: async (e) => {
        if (!confirm(r.fix.confirm)) return;
        const b = e.target; b.disabled = true; b.textContent = "Fixing…";
        try {
          const res = await api("POST", "/doctor/fix", { id: r.id, action: r.fix.action, target: r.fix.target || "" });
          toast(r.fix.label + ": done");
          if (res.output) { out.textContent = res.output; out.classList.remove("hidden"); }
          onFixed(res.report);
        } catch (ex) {
          toast(ex.message, true);
          b.disabled = false; b.textContent = r.fix.label;
        }
      } }, r.fix.label));
    }
    actions.append(h("button", { class: "btn sm", title: "Ask the assistant to find the cause", onclick: () => {
      location.hash = "#/assistant/" + encodeURIComponent(diagnosePrompt(r));
    } }, "Diagnose"));
    if (r.link && PAGE[r.link]) actions.append(h("a", { class: "btn sm", href: r.link }, "Open " + PAGE[r.link]));
    return h("div", { class: "doc-item " + r.status },
      h("div", { class: "top" }, h("span", { class: "pill " + r.status }, LABEL[r.status] || r.status), h("b", {}, r.title),
        h("span", { class: "hint" }, r.group)),
      h("div", { class: "sum" }, r.summary),
      r.details && r.details.length ? h("ul", {}, r.details.map((d) => h("li", {}, d))) : null,
      actions, out);
  }

  function render(view, rep, busy) {
    const { h } = P;
    const c = rep.counts || {};
    const problems = rep.results.filter((r) => r.status === "fail" || r.status === "warn")
      .sort((a, b) => (a.status === "fail" ? 0 : 1) - (b.status === "fail" ? 0 : 1));
    const notes = rep.results.filter((r) => r.status === "info" && r.fix);
    const stat = (k, v, cls) => h("div", { class: "stat" }, h("div", { class: "k" }, k), h("div", { class: "v " + cls }, String(v)));
    const groups = [...new Set(rep.results.map((r) => r.group))];
    const redraw = (next) => render(view, next);
    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Doctor"),
        h("button", { class: "btn primary", disabled: !!busy, onclick: () => run(view) }, busy ? "Checking…" : "Run checks")),
      h("div", { class: "doc-sum" },
        stat("Problems", c.fail || 0, c.fail ? "fail" : "ok"),
        stat("Warnings", c.warn || 0, c.warn ? "warn" : "ok"),
        stat("Passed", c.ok || 0, "ok"),
        stat("Notes", (c.info || 0) + (c.skip || 0), "")),
      h("div", { class: "doc-bar" }, h("span", { class: "hint" },
        `Checked ${when(rep.time)} in ${rep.duration.toFixed(1)} s. Doctor also checks every 6 hours and logs new problems under Monitoring → Events.`)),
      problems.length ? h("div", { class: "doc-list" }, problems.map((r) => problemCard(r, redraw)))
        : h("div", { class: "empty", style: "margin-bottom:22px;padding:24px" }, "✓ No problems found."),
      notes.length ? h("div", { class: "doc-group" }, h("h3", {}, "Notes"), h("div", { class: "doc-list" }, notes.map((r) => problemCard(r, redraw)))) : "",
      h("div", { class: "doc-group" }, h("h3", {}, "All checks"),
        groups.map((g) => h("div", { class: "doc-group" }, h("h3", { style: "text-transform:none;letter-spacing:0;font-size:12px" }, g),
          h("div", { class: "doc-rows" }, rep.results.filter((r) => r.group === g).map((r) =>
            h("div", { class: "doc-row", title: LABEL[r.status] || r.status }, h("span", { class: "doc-dot " + r.status, "aria-label": LABEL[r.status] }),
              h("span", { class: "t" }, r.title), h("span", { class: "s" }, r.summary))))))));
  }

  async function run(view) {
    const { h, api } = P;
    const cur = view._doc;
    if (cur) render(view, cur, true);
    else view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Doctor")), h("p", { class: "muted" }, "Running checks…"));
    try {
      const res = await api("POST", "/doctor/run");
      view._doc = res.report;
      render(view, res.report);
    } catch (e) {
      view.append(h("p", { class: "err" }, e.message));
    }
  }

  P.pages.doctor = async (view) => {
    const { h, api } = P;
    view._doc = null;
    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Doctor")), h("p", { class: "muted" }, "Running checks…"));
    const res = await api("GET", "/doctor");
    view._doc = res.report;
    render(view, res.report);
  };

  // Dashboard: a banner when the last background check found problems.
  P.dashboardSections.push(async () => {
    const { h } = P;
    const res = await P.api("GET", "/doctor?cached=1");
    const rep = res.report;
    if (!rep) return null;
    const fail = rep.counts.fail || 0, warn = rep.counts.warn || 0;
    if (!fail && !warn) return null;
    const first = rep.results.find((r) => r.status === (fail ? "fail" : "warn"));
    const n = [fail && `${fail} problem${fail > 1 ? "s" : ""}`, warn && `${warn} warning${warn > 1 ? "s" : ""}`].filter(Boolean).join(" and ");
    return h("a", { href: "#/doctor", class: "doc-dash" + (fail ? " fail" : "") }, h("b", {}, "!"),
      h("div", {}, `Doctor found ${n}. ${first ? first.summary : ""}`), h("span", {}, "Open Doctor →"));
  });

  P.doctorPrompt = diagnosePrompt; // for tests and plugins
})();
