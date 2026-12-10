"use strict";
// widgets module: live dashboard tiles. Apps (or any server) serve a small
// JSON document (docs/WIDGETS.md); the backend proxies and cleans it, and this
// file draws it. Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;

  const css = `
.wg-section{margin-bottom:24px}
.wg-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(300px,1fr));gap:12px;align-items:start}
.wg{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:12px 14px;display:flex;flex-direction:column;gap:10px;min-height:110px}
.wg.wide{grid-column:span 2}@media(max-width:760px){.wg.wide{grid-column:auto}}
.wg-head{display:flex;align-items:center;gap:8px}.wg-head .icon{width:22px;height:22px;padding:2px;border-radius:6px}
.wg-head h3{font-size:14px;margin:0;flex:1;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.wg-head h3 a{color:var(--text);text-decoration:none}.wg-head h3 a:hover{color:var(--mint)}
.wg-tools{display:flex;gap:2px;opacity:.35;transition:opacity .15s}.wg:hover .wg-tools{opacity:1}
.wg-tools button{background:none;border:0;color:var(--muted);cursor:pointer;font-size:14px;padding:2px 5px;border-radius:6px}
.wg-tools button:hover{color:var(--text);background:var(--panel2)}
.wg-foot{font-size:11px;color:var(--muted);margin-top:auto}
.wg-msg{color:var(--muted);font-size:13px}.wg-msg.bad{color:var(--red)}
.wg a.wg-it{color:inherit;text-decoration:none;border-radius:8px}.wg a.wg-it:hover{background:var(--panel2)}
.wg img.wg-ic{width:22px;height:22px;object-fit:contain;flex:none}
.wg-list{display:grid;gap:2px}.wg-row{display:flex;align-items:center;gap:10px;padding:5px 6px}
.wg-row .t{flex:1;min-width:0}.wg-row .l{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.wg-row .s{font-size:12px;color:var(--muted);white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
.wg-row .v{font-variant-numeric:tabular-nums;white-space:nowrap;color:var(--text)}
.wg .st-ok{color:var(--green)}.wg .st-warn{color:var(--amber)}.wg .st-error{color:var(--red)}.wg .st-info{color:var(--mint)}.wg .st-live{color:var(--red)}
.wg-dot{display:inline-block;width:7px;height:7px;border-radius:50%;background:var(--red);margin-right:5px;vertical-align:1px;animation:wgpulse 1.4s infinite}
@keyframes wgpulse{50%{opacity:.25}}
.wg-stats{display:grid;grid-template-columns:repeat(auto-fill,minmax(110px,1fr));gap:8px}
.wg-stat{background:var(--panel2);border-radius:10px;padding:10px 12px;display:grid;gap:2px}
.wg-stat .k{font-size:11px;color:var(--muted);text-transform:uppercase;letter-spacing:.06em;display:flex;gap:6px;align-items:center}
.wg-stat .k img{width:16px;height:16px}.wg-stat .v{font-size:22px;font-variant-numeric:tabular-nums}.wg-stat .s{font-size:12px;color:var(--muted)}
.wg-games{display:grid;gap:6px}
.wg-game{display:grid;grid-template-columns:1fr auto;gap:10px;align-items:center;background:var(--panel2);border-radius:10px;padding:8px 10px}
.wg-team{display:flex;align-items:center;gap:8px;line-height:1.6}.wg-team img{width:20px;height:20px;object-fit:contain}
.wg-team .n{flex:1}.wg-team .sc{font-variant-numeric:tabular-nums;min-width:2ch;text-align:right}.wg-team.win{font-weight:700}
.wg-game .meta{text-align:right;font-size:12px;color:var(--muted);border-left:1px solid var(--line);padding-left:10px;min-width:64px}
.wg-fc{display:flex;gap:6px;overflow-x:auto}
.wg-day{flex:1;min-width:58px;display:grid;justify-items:center;gap:3px;padding:8px 4px;background:var(--panel2);border-radius:10px;font-size:12px}
.wg-day img{width:32px;height:32px;object-fit:contain}.wg-day .v{font-size:15px}.wg-day .s{color:var(--muted)}
.wg-media{display:grid;grid-template-columns:repeat(auto-fill,minmax(84px,1fr));gap:8px}
.wg-poster{display:grid;gap:4px;font-size:12px}.wg-poster .img{aspect-ratio:2/3;border-radius:8px;background:var(--panel2);overflow:hidden}
.wg-poster img{width:100%;height:100%;object-fit:cover;display:block}
.wg-poster .l{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}.wg-poster .s{color:var(--muted);font-size:11px}
.wg iframe{width:100%;border:0;border-radius:8px;background:#fff}
.wg-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(560px,94vw)}
.wg-dlg::backdrop{background:#000a}.wg-dlg form{padding:18px;display:grid;gap:12px}.wg-dlg h3{margin:0}
.wg-dlg .prev{border:1px dashed var(--line);border-radius:10px;padding:10px;max-height:340px;overflow:auto}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const timers = new Set();
  const STATUS = new Set(["ok", "warn", "error", "live", "info"]);

  // Item wrapper: a link opens in a new tab, otherwise a plain div.
  function wrap(it, cls, ...kids) {
    const h = P.h;
    return it.link ? h("a", { class: cls + " wg-it", href: it.link, target: "_blank", rel: "noopener noreferrer" }, ...kids)
      : h("div", { class: cls }, ...kids);
  }
  const img = (src, cls, alt = "") => src ? P.h("img", { class: cls, src, alt, loading: "lazy", referrerpolicy: "no-referrer", onerror: (e) => e.target.remove() }) : null;
  const stCls = (s) => (STATUS.has(s) ? "st-" + s : "");
  const dot = (s) => (s === "live" ? P.h("span", { class: "wg-dot", title: "Live" }) : null);

  function row(it) {
    const h = P.h;
    return wrap(it, "wg-row", img(it.icon, "wg-ic"),
      h("div", { class: "t" }, h("div", { class: "l" }, it.label || ""), it.sub ? h("div", { class: "s" }, it.sub) : null),
      it.value || it.status === "live" ? h("span", { class: "v " + stCls(it.status) }, dot(it.status), it.value || "") : null);
  }

  const render = {
    list: (items) => P.h("div", { class: "wg-list" }, items.map(row)),
    stat: (items) => P.h("div", { class: "wg-stats" }, items.map((it) => wrap(it, "wg-stat",
      P.h("div", { class: "k" }, img(it.icon, ""), it.label || ""),
      P.h("div", { class: "v " + stCls(it.status) }, dot(it.status), it.value || "–"),
      it.sub ? P.h("div", { class: "s" }, it.sub) : null))),
    scoreboard: (items) => P.h("div", { class: "wg-games" }, items.map((it) => {
      if (!it.home && !it.away) return row(it);
      const a = it.away || {}, b = it.home || {};
      const na = parseFloat(a.score), nb = parseFloat(b.score), both = !isNaN(na) && !isNaN(nb);
      const team = (t, win) => P.h("div", { class: "wg-team" + (win ? " win" : "") }, img(t.logo, ""), P.h("span", { class: "n" }, t.name || ""), P.h("span", { class: "sc" }, t.score ?? ""));
      return wrap(it, "wg-game",
        P.h("div", {}, team(a, both && na > nb), team(b, both && nb > na)),
        P.h("div", { class: "meta" }, it.label ? P.h("div", {}, it.label) : null,
          P.h("div", { class: stCls(it.status) }, dot(it.status), it.sub || (it.status === "live" ? "Live" : ""))));
    })),
    forecast: (items) => P.h("div", { class: "wg-fc" }, items.map((it) => wrap(it, "wg-day",
      P.h("div", {}, it.label || ""), img(it.icon, "", it.sub || ""),
      P.h("div", { class: "v " + stCls(it.status) }, it.value || ""), it.sub ? P.h("div", { class: "s" }, it.sub) : null))),
    media: (items) => P.h("div", { class: "wg-media" }, items.map((it) => wrap(it, "wg-poster",
      P.h("div", { class: "img" }, img(it.image || it.icon, "", it.label || "")),
      P.h("div", { class: "l", title: it.label || "" }, it.label || ""), it.sub ? P.h("div", { class: "s" }, it.sub) : null))),
  };

  function ago(t) {
    const s = Math.round((Date.now() - t) / 1000);
    return s < 60 ? "just now" : s < 3600 ? Math.round(s / 60) + " min ago" : Math.round(s / 3600) + " h ago";
  }

  function tileEl(t, reload) {
    const h = P.h;
    const title = h("h3", { title: t.title }, t.title);
    const body = h("div", {}, h("div", { class: "wg-msg" }, "Loading…"));
    const foot = h("div", { class: "wg-foot" });
    const tools = h("div", { class: "wg-tools" });
    const el = h("div", { class: "wg" }, h("div", { class: "wg-head" }, t.icon ? P.icon(t.icon) : null, title, tools), body, foot);
    let timer = null, loadedAt = 0;

    const load = async () => {
      if (!el.isConnected && loadedAt) { clearInterval(timer); timers.delete(timer); return; }
      if (t.source === "app" && t.state && t.state !== "running") {
        body.replaceChildren(h("div", { class: "wg-msg" }, `${t.app} is ${t.state === "missing" ? "not created" : "stopped"}.`));
        loadedAt = Date.now(); return;
      }
      try {
        const d = await P.api("GET", "/widgets/" + encodeURIComponent(t.id));
        loadedAt = Date.now();
        if (d.title) title.replaceChildren(d.link ? h("a", { href: d.link, target: "_blank", rel: "noopener noreferrer" }, d.title) : d.title);
        el.classList.toggle("wide", d.type === "media" && d.items.length > 6);
        body.replaceChildren(d.items.length ? (render[d.type] || render.list)(d.items) : h("div", { class: "wg-msg" }, "Nothing to show right now."));
        foot.textContent = d.updated ? "Updated " + d.updated : "Updated " + ago(loadedAt);
      } catch (e) {
        loadedAt = Date.now();
        body.replaceChildren(h("div", { class: "wg-msg bad" }, e.message));
        foot.textContent = "";
      }
    };

    if (t.kind === "iframe") {
      body.replaceChildren(h("iframe", { src: t.url, height: String(t.height || 300), loading: "lazy", referrerpolicy: "no-referrer",
        sandbox: "allow-scripts allow-same-origin allow-popups allow-forms", title: t.title }));
      title.replaceChildren(h("a", { href: t.url, target: "_blank", rel: "noopener noreferrer" }, t.title));
    } else {
      tools.append(h("button", { title: "Refresh", onclick: load }, "↻"));
      load();
      timer = setInterval(() => { if (!document.hidden) load(); }, (t.refresh || 60) * 1000);
      timers.add(timer);
    }
    if (t.source === "custom") {
      tools.append(h("button", { title: "Edit", onclick: () => editDialog(t, reload) }, "✎"),
        h("button", { title: "Remove", onclick: async () => {
          if (!confirm(`Remove the "${t.title}" widget?`)) return;
          try { await P.api("DELETE", "/widgets/custom/" + encodeURIComponent(t.id)); P.toast("Widget removed"); reload(); } catch (e) { P.toast(e.message, true); }
        } }, "×"));
    }
    return el;
  }

  function editDialog(existing, done) {
    const h = P.h;
    const w = existing ? { ...existing } : { title: "", kind: "json", url: "", refresh: 0, height: 300 };
    const err = h("p", { class: "err" });
    const prev = h("div", { class: "prev hidden" });
    const heightRow = h("label", { class: "hint" }, "Height (pixels)", h("input", { type: "number", min: 100, max: 1200, value: w.height || 300, oninput: (e) => (w.height = +e.target.value) }));
    const refreshRow = h("label", { class: "hint" }, "Refresh every (seconds, blank = widget's own)", h("input", { type: "number", min: 0, value: w.refresh || "", oninput: (e) => (w.refresh = +e.target.value || 0) }));
    const sync = () => { heightRow.classList.toggle("hidden", w.kind !== "iframe"); refreshRow.classList.toggle("hidden", w.kind === "iframe"); prevBtn.classList.toggle("hidden", w.kind === "iframe"); };
    const prevBtn = h("button", { class: "btn", type: "button", onclick: async () => {
      err.textContent = ""; prev.classList.remove("hidden"); prev.replaceChildren(h("div", { class: "wg-msg" }, "Fetching…"));
      try {
        const d = await P.api("POST", "/widgets/preview", { url: w.url });
        prev.replaceChildren(h("div", { class: "hint" }, `type: ${d.type} · ${d.items.length} items · refresh ${d.refresh}s`),
          h("div", { class: "wg", style: "margin-top:8px;border:0;padding:0" }, d.items.length ? (render[d.type] || render.list)(d.items) : h("div", { class: "wg-msg" }, "No items.")));
      } catch (e) { prev.replaceChildren(h("div", { class: "wg-msg bad" }, e.message)); }
    } }, "Preview");
    const dlg = h("dialog", { class: "wg-dlg", onclose: () => dlg.remove() });
    dlg.append(h("form", { method: "dialog", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = "";
        try {
          if (existing) await P.api("PUT", "/widgets/custom/" + encodeURIComponent(existing.id), w);
          else await P.api("POST", "/widgets/custom", w);
          dlg.close(); P.toast(existing ? "Widget saved" : "Widget added"); done();
        } catch (ex) { err.textContent = ex.message; }
      } },
      h("h3", {}, existing ? "Edit widget" : "Add widget"),
      h("label", { class: "hint" }, "Title", h("input", { required: true, maxlength: 80, value: w.title, placeholder: "Weather", oninput: (e) => (w.title = e.target.value) })),
      h("label", { class: "hint" }, "Kind", h("select", { onchange: (e) => { w.kind = e.target.value; sync(); } },
        h("option", { value: "json", selected: w.kind === "json" }, "Widget JSON (see docs/WIDGETS.md)"),
        h("option", { value: "iframe", selected: w.kind === "iframe" }, "Web page (embedded as-is)"))),
      h("label", { class: "hint" }, "URL", h("input", { required: true, type: "url", value: w.url, placeholder: "http://192.168.1.20:3000/procyon-widget.json", oninput: (e) => (w.url = e.target.value) })),
      refreshRow, heightRow, prev, err,
      h("div", { class: "foot" }, prevBtn, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"),
        h("button", { class: "btn primary", type: "submit" }, existing ? "Save" : "Add"))));
    sync();
    document.body.append(dlg);
    dlg.showModal();
  }

  P.dashboardSections.push(Object.assign(async () => {
    const h = P.h;
    for (const t of timers) clearInterval(t);
    timers.clear();
    const section = h("div", { class: "wg-section" });
    const draw = async () => {
      for (const t of timers) clearInterval(t);
      timers.clear();
      const tiles = await P.api("GET", "/widgets");
      const head = h("div", { class: "head" }, h("h2", {}, "Widgets"), h("button", { class: "btn", onclick: () => editDialog(null, draw) }, "Add widget"));
      section.replaceChildren(head, tiles.length ? h("div", { class: "wg-grid" }, tiles.map((t) => tileEl(t, draw)))
        : h("div", { class: "empty", style: "padding:20px" }, "No widgets yet. Add one for any server that serves widget JSON, or embed a web page. Apps can also provide their own."));
    };
    await draw();
    return section;
  }, { id: "widgets", title: "Widgets", w: 12, order: 30 }));
})();
