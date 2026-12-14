"use strict";
// bulk module: Start all, Stop all, Check for updates and Update all in the
// dashboard's Apps header. Start and stop run on the server (internal/bulk) one app at a time
// in dependency order; Update all reuses App Updates (POST /api/updates/update-all)
// and each app's update dialog. A dialog follows every run live, and the run
// keeps going if it is closed. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;

  const css = `
.bk-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(560px,95vw);max-height:90vh}
.bk-dlg::backdrop{background:#000a}.bk-dlg .in{padding:18px;display:grid;gap:14px}.bk-dlg h3{margin:0;font-size:17px}
.bk-dlg .note{font-size:13px;color:var(--muted);margin:0}
.bk-list{list-style:none;margin:0;padding:0;display:grid;gap:2px;max-height:52vh;overflow:auto;border:1px solid var(--line);border-radius:10px}
.bk-list li{display:grid;grid-template-columns:auto 28px 1fr auto;gap:10px;align-items:center;padding:8px 12px;border-bottom:1px solid var(--line)}
.bk-list li:last-child{border-bottom:0}.bk-list .icon{width:28px;height:28px}
.bk-list .t{min-width:0}.bk-list .t div{overflow-wrap:anywhere}.bk-list .d{font-size:12px;color:var(--muted);overflow-wrap:anywhere;margin-top:2px}
.bk-list li.failed .d{color:var(--red)}.bk-list li.pending .t>div:first-child,.bk-list li.skipped .t>div:first-child{color:var(--muted)}
.bk-list label{display:contents;cursor:pointer}.bk-list input{width:18px;height:18px;margin:0}
.bk-ic{width:18px;height:18px;border-radius:50%;border:2px solid var(--line);display:grid;place-items:center;font-size:11px;font-weight:700}
li.working .bk-ic{border-color:var(--indigo);border-right-color:transparent;animation:bk-spin .8s linear infinite}
li.done .bk-ic{border-color:var(--green);color:var(--green)}li.pick .bk-ic{border-color:var(--mint);color:var(--mint)}li.warn .bk-ic{border-color:var(--amber);color:var(--amber)}li.warn .d{color:var(--amber)}li.failed .bk-ic{border-color:var(--red);color:var(--red)}li.skipped .bk-ic{border-style:dashed;color:var(--muted)}
@keyframes bk-spin{to{transform:rotate(360deg)}}
@media (prefers-reduced-motion:reduce){li.working .bk-ic{animation:none;border-right-color:var(--indigo)}}
.bk-res{border-radius:10px;padding:10px 14px;border:1px solid var(--line);display:grid;gap:4px}.bk-res[hidden]{display:none}
.bk-res.ok{border-color:var(--mint-line);background:color-mix(in srgb,var(--green) 10%,transparent)}
.bk-res.warn{border-color:var(--warn-line);background:color-mix(in srgb,var(--amber) 10%,transparent)}
.bk-dlg .foot{display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap}.bk-dlg .foot .hint{font-size:12px;color:var(--muted)}
.bk-dlg .foot .btns{display:flex;gap:8px;flex-wrap:wrap;margin-left:auto}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const h = (...a) => P.h(...a);
  const ICON = { done: "✓", failed: "✕", warn: "↺", skipped: "–", pending: "", working: "" };
  const VERB = { start: ["Start", "Starting", "started"], stop: ["Stop", "Stopping", "stopped"] };
  // The same rules as bulk.Eligible on the server.
  const eligible = { start: (s) => s !== "running" && s !== "restarting", stop: (s) => ["running", "partial", "restarting", "paused"].includes(s) };
  // Apps unticked in the last Stop all stay unticked next time.
  const KEEP = "procyon.stopAll.keep";
  const keepSet = () => { try { return new Set(JSON.parse(localStorage.getItem(KEEP) || "[]")); } catch { return new Set(); } };
  const saveKeep = (s) => { try { localStorage.setItem(KEEP, JSON.stringify([...s])); } catch { /* private mode */ } };

  let job = null;   // the last GET /api/bulk, for the header buttons
  let upd = null;   // the last GET /api/updates, for the Update all count
  P.dashboardSections.push(async () => {
    const [b, u] = await Promise.allSettled([P.api("GET", "/bulk"), P.pages.updates ? P.api("GET", "/updates") : Promise.reject()]);
    job = b.status === "fulfilled" ? b.value.job : null;
    upd = u.status === "fulfilled" ? u.value : null;
    return null;
  });

  P.appsTools.push((list) => {
    const running = job && !job.done ? job.action : "";
    const n = { start: list.filter((a) => eligible.start(a.state)).length, stop: list.filter((a) => eligible.stop(a.state)).length };
    const btn = (action) => h("button", {
      class: "btn", type: "button", disabled: !running && !n[action],
      title: running === action ? "Show the progress" : n[action] ? `${VERB[action][0]} ${n[action]} app${n[action] === 1 ? "" : "s"}` : action === "start" ? "Every app is running" : "No app is running",
      onclick: () => running === action ? runDialog(action, { watch: true }) : running ? P.toast("Wait for the current run to finish", true) : runDialog(action),
    }, running === action ? `${VERB[action][1]}…` : `${VERB[action][0]} all`);
    const avail = upd ? upd.apps.filter((a) => a.available && !a.busy).length : 0;
    return [btn("start"), btn("stop"),
      P.pages.updates ? h("button", { class: "btn", type: "button", disabled: !!(upd && upd.checking), title: "Ask the registries whether any app has a newer version",
        onclick: () => checkDialog() }, upd && upd.checking ? "Checking…" : "Check for updates") : null,
      P.pages.updates ? h("button", { class: "btn", type: "button", title: upd && upd.batch ? "Show the progress" : avail ? `${avail} app${avail === 1 ? " has an update" : "s have updates"}` : "Look for updates, then update",
        onclick: () => updateDialog() }, upd && upd.batch ? "Updating…" : avail ? `Update all (${avail})` : "Update all") : null];
  });

  // ---- shared dialog ----
  function shell(title) {
    const head = h("h3", {}, title);
    const note = h("p", { class: "note" });
    const res = h("div", { class: "bk-res", hidden: true });
    const list = h("ul", { class: "bk-list" });
    const hint = h("span", { class: "hint" });
    const btns = h("span", { class: "btns" });
    let onclose = () => {};
    const dlg = h("dialog", { class: "bk-dlg", "aria-live": "polite", onclose: () => { onclose(); dlg.remove(); } },
      h("div", { class: "in" }, head, note, res, list, h("div", { class: "foot" }, hint, btns)));
    document.body.append(dlg);
    dlg.showModal();
    const closeBtn = (label = "Close", primary = false) => h("button", { class: "btn" + (primary ? " primary" : ""), type: "button", onclick: () => dlg.close() }, label);
    return { dlg, head, note, res, list, hint, btns, closeBtn, set onclose(f) { onclose = f; } };
  }
  // One app: a state icon (or a checkbox), its icon, name and detail, and an optional button.
  const row = (it, lead, extra) => h("li", { class: it.state || "pending" },
    lead || h("span", { class: "bk-ic", "aria-hidden": "true" }, ICON[it.state] || ""),
    P.icon(it.icon), h("div", { class: "t" }, h("div", {}, it.title || it.name), it.detail ? h("div", { class: "d" }, it.detail) : null),
    extra || h("span"));
  const result = (d, kind, title, text) => {
    d.res.className = "bk-res " + kind; d.res.hidden = false;
    d.res.replaceChildren(h("b", {}, title), ...(text ? [h("div", { class: "muted", style: "font-size:13px" }, text)] : []));
  };

  // ---- Start all / Stop all ----
  // Start all begins right away. Stop all lists the running apps first, all
  // ticked except the ones kept running last time, and asks to confirm.
  async function runDialog(action, opts = {}) {
    const [V, Ving, Ved] = VERB[action];
    const d = shell(`${V} all apps`);
    let timer = null, changed = false;
    d.onclose = () => { clearTimeout(timer); if (changed) P.route(); };

    const after = (it, names) => (it.after || []).filter((n) => names.has(n));
    const render = (j) => {
      const titles = new Map(j.items.map((it) => [it.name, it.title || it.name]));
      d.list.replaceChildren(...j.items.map((it) => {
        let detail = it.detail;
        if (!detail && it.state === "pending" && (it.after || []).length)
          detail = "After " + it.after.map((n) => titles.get(n) || n).join(", ");
        return row({ ...it, detail });
      }));
      if (!j.done) { d.head.textContent = `${Ving} apps…`; return; }
      changed = true;
      const c = { done: 0, failed: 0, skipped: 0 };
      for (const it of j.items) c[it.state] = (c[it.state] || 0) + 1;
      d.head.textContent = `${V} all apps`;
      const text = [c.failed ? `${c.failed} failed` : "", c.skipped ? `${c.skipped} skipped because an update was running` : ""].filter(Boolean).join(", ");
      result(d, c.failed ? "warn" : "ok", `${c.done} app${c.done === 1 ? "" : "s"} ${Ved}`, text ? text + "." : "");
      d.hint.textContent = c.failed ? "Failures are in Monitoring → Events too." : "";
      d.btns.replaceChildren(d.closeBtn("Close", true));
    };
    const tick = async () => {
      if (!d.dlg.open) return;
      try { const r = await P.api("GET", "/bulk"); if (r.job) { render(r.job); if (r.job.done) return; } }
      catch (e) { d.hint.textContent = "Lost touch with the server, retrying… " + e.message; }
      timer = setTimeout(tick, 1000);
    };
    const follow = (j) => {
      render(j);
      d.note.textContent = action === "start" ? "Apps start one at a time, each after the apps it depends on." : "Apps stop one at a time, each before the apps it depends on.";
      d.hint.textContent = "You can close this; it keeps going.";
      d.btns.replaceChildren(d.closeBtn());
      if (!j.done) timer = setTimeout(tick, 800);
    };
    const begin = async (apps) => {
      d.btns.replaceChildren(d.closeBtn());
      try { const r = await P.api("POST", `/bulk/${action}`, apps ? { apps } : {}); changed = true; follow(r.job); }
      catch (e) {
        if (e.data && e.data.job && !e.data.job.done) { follow(e.data.job); d.hint.textContent = "Another run was already going; showing that one."; return; }
        result(d, "warn", `Couldn't ${action} the apps`, e.message); d.btns.replaceChildren(d.closeBtn("Close", true));
      }
    };

    if (opts.watch) {
      d.list.replaceChildren(h("li", {}, h("span"), h("span"), h("div", { class: "muted" }, "Loading…"), h("span")));
      try { const r = await P.api("GET", "/bulk"); if (r.job) return follow(r.job); } catch (e) { d.hint.textContent = e.message; }
      return;
    }
    if (action === "start") return begin();

    // Stop all: choose, then confirm.
    let plan;
    try { plan = (await P.api("GET", "/bulk/plan/stop")).items; }
    catch (e) { result(d, "warn", "Couldn't list the apps", e.message); d.btns.replaceChildren(d.closeBtn("Close", true)); return; }
    if (!plan.length) { result(d, "ok", "No app is running", ""); d.list.remove(); d.btns.replaceChildren(d.closeBtn("Close", true)); return; }
    const keep = keepSet();
    const picked = new Set(plan.filter((it) => !keep.has(it.name) && it.state !== "skipped").map((it) => it.name));
    const go = h("button", { class: "btn primary", type: "button", onclick: () => {
      const all = new Set(plan.map((it) => it.name));
      for (const n of all) { if (picked.has(n)) keep.delete(n); else keep.add(n); }
      saveKeep(keep);
      begin(plan.filter((it) => picked.has(it.name)).map((it) => it.name));
    } });
    const sync = () => { go.textContent = picked.size ? `Stop ${picked.size} app${picked.size === 1 ? "" : "s"}` : "Stop apps"; go.disabled = !picked.size; };
    const names = new Set(plan.map((it) => it.name));
    d.list.replaceChildren(...plan.map((it) => {
      const busy = it.state === "skipped";
      const cb = h("input", { type: "checkbox", checked: picked.has(it.name), disabled: busy, "aria-label": `Stop ${it.title || it.name}`,
        onchange: (e) => { if (e.target.checked) picked.add(it.name); else picked.delete(it.name); sync(); } });
      const deps = after(it, names);
      // The whole row toggles the box (the label is display:contents, so the li's grid still applies).
      const li = row({ ...it, state: busy ? "skipped" : "pick",
        detail: busy ? "Updating; it is left alone" : deps.length ? "Stops after " + deps.map((n) => (plan.find((p) => p.name === n) || {}).title || n).join(", ") + ", which use" + (deps.length === 1 ? "s" : "") + " it" : "" }, cb);
      li.replaceChildren(h("label", {}, ...li.childNodes));
      return li;
    }));
    d.note.textContent = "Untick apps to keep them running. Stopped apps keep their data. Procyon itself, its reverse proxy and plugin services are not apps, so they keep running.";
    sync();
    d.btns.replaceChildren(d.closeBtn("Cancel"), go);
    go.focus();
  }

  // ---- Update all ----
  // Uses App Updates: checks first when nothing is known to have an update,
  // lists the apps, then runs POST /updates/update-all and follows each app
  // through GET /updates. "Show progress" opens that app's update dialog.
  async function updateDialog() {
    const d = shell("Update all apps");
    let timer = null, changed = false;
    d.onclose = () => { clearTimeout(timer); if (changed) P.route(); };
    const image = (a) => a.images.map((i) => i.image).join(", ");
    const OUT = { updated: ["done", "Updated"], current: ["done", "Already up to date"], "rolled-back": ["warn", "Rolled back"], failed: ["failed", "Failed"] };

    let o;
    try { o = await P.api("GET", "/updates"); } catch (e) { result(d, "warn", "Couldn't load updates", e.message); d.btns.replaceChildren(d.closeBtn("Close", true)); return; }

    const follow = (names, before) => {
      d.note.textContent = "Apps update one at a time. Each one gets a health check, and goes back to its previous version if the new one doesn't come up.";
      d.hint.textContent = "You can close this; the updates keep going.";
      d.btns.replaceChildren(h("a", { class: "btn", href: "#/updates", onclick: () => d.dlg.close() }, "App Updates"), d.closeBtn());
      const render = (ov) => {
        const states = names.map((n) => {
          const a = ov.apps.find((x) => x.name === n) || { name: n, images: [] };
          const fresh = a.last && a.last.time !== before[n];
          if (a.busy === "updating") return { a, state: "working", detail: "Updating…" };
          if (fresh) { const [st, label] = OUT[a.last.outcome] || ["failed", a.last.outcome]; return { a, state: st, detail: a.last.text || label, outcome: a.last.outcome }; }
          if (!ov.batch) return { a, state: "skipped", detail: "Not updated" };
          return { a, state: "pending", detail: "" };
        });
        d.list.replaceChildren(...states.map((s) => row({ ...s.a, state: s.state, detail: s.detail }, null,
          s.state === "working" ? h("button", { class: "btn sm", type: "button", onclick: () => P.updateDialog({ ...s.a, image: image(s.a) }, { watch: true }) }, "Show progress") : null)));
        if (ov.batch) { d.head.textContent = "Updating apps…"; return false; }
        changed = true;
        const ok = states.filter((s) => s.outcome === "updated" || s.outcome === "current").length;
        const back = states.filter((s) => s.outcome === "rolled-back").length;
        const bad = states.length - ok - back;
        d.head.textContent = "Update all apps";
        result(d, back || bad ? "warn" : "ok", `${ok} of ${states.length} app${states.length === 1 ? "" : "s"} updated`,
          [back ? `${back} rolled back to the previous version` : "", bad ? `${bad} failed or didn't run` : ""].filter(Boolean).join(", "));
        d.hint.textContent = "";
        d.btns.replaceChildren(h("a", { class: "btn", href: "#/updates", onclick: () => d.dlg.close() }, "App Updates"), d.closeBtn("Close", true));
        return true;
      };
      const tick = async () => {
        if (!d.dlg.open) return;
        try { if (render(await P.api("GET", "/updates"))) return; }
        catch (e) { d.hint.textContent = "Lost touch with the server, retrying… " + e.message; }
        timer = setTimeout(tick, 1500);
      };
      tick();
    };
    const lastTimes = (ov) => Object.fromEntries(ov.apps.map((a) => [a.name, a.last ? a.last.time : null]));

    // Already running (another tab, or the App Updates page): follow it.
    if (o.batch) {
      const names = o.apps.filter((a) => a.available || a.busy).map((a) => a.name);
      return follow(names, lastTimes(o));
    }
    let avail = o.apps.filter((a) => a.available && !a.busy);
    if (!avail.length) {
      d.note.textContent = "Looking for updates…";
      d.btns.replaceChildren(d.closeBtn("Cancel"));
      try { o = await P.api("POST", "/updates/check"); } catch (e) { result(d, "warn", "Couldn't look for updates", e.message); d.note.textContent = ""; d.btns.replaceChildren(d.closeBtn("Close", true)); return; }
      if (!d.dlg.open) return;
      avail = o.apps.filter((a) => a.available && !a.busy);
      changed = true;
      if (!avail.length) { d.note.textContent = ""; d.list.remove(); result(d, "ok", "Every app is up to date", "Checked just now."); d.btns.replaceChildren(d.closeBtn("Close", true)); return; }
    }
    d.note.textContent = `${avail.length === 1 ? "This app has" : "These apps have"} a newer version. Each one is updated, health checked, and rolled back if it fails.`;
    d.list.replaceChildren(...avail.map((a) => row({ ...a, state: "pending", detail: image(a) })));
    const go = h("button", { class: "btn primary", type: "button", onclick: async () => {
      go.disabled = true;
      const before = lastTimes(o);
      try {
        const r = await P.api("POST", "/updates/update-all");
        changed = true;
        follow(r.apps && r.apps.length ? r.apps : avail.map((a) => a.name), before);
      } catch (e) {
        if (/already running/.test(e.message)) return follow(avail.map((a) => a.name), before);
        go.disabled = false; result(d, "warn", "The updates did not start", e.message);
      }
    } }, `Update ${avail.length} app${avail.length === 1 ? "" : "s"}`);
    d.btns.replaceChildren(d.closeBtn("Cancel"), go);
    go.focus();
  }

  // ---- Check for updates ----
  // Runs App Updates' check for every app (POST /updates/check) and lists
  // the apps with a newer version first, each with its version change and an
  // Update button, then the rest. Update all hands over to updateDialog.
  async function checkDialog() {
    const d = shell("Check for updates");
    let changed = false;
    d.onclose = () => { if (changed) P.route(); };
    d.note.textContent = "Asking each app's registry for its latest version…";
    d.list.replaceChildren(h("li", { class: "working" }, h("span", { class: "bk-ic", "aria-hidden": "true" }), h("span"), h("div", { class: "muted" }, "Checking…"), h("span")));
    d.btns.replaceChildren(d.closeBtn());
    let o;
    try { o = await P.api("POST", "/updates/check"); }
    catch (e) { d.note.textContent = ""; d.list.remove(); result(d, "warn", "Couldn't look for updates", e.message); d.btns.replaceChildren(d.closeBtn("Close", true)); return; }
    if (!d.dlg.open) return;
    changed = true;
    upd = o;
    const sum = (a) => P.updateSummary ? P.updateSummary(a, { bare: true }) : { kind: a.available ? "avail" : "ok", title: a.available ? "Update available" : "Up to date", lines: [] };
    const rank = { avail: 0, warn: 1, ok: 2 };
    const apps = o.apps.map((a) => ({ a, s: sum(a) })).sort((x, y) => rank[x.s.kind] - rank[y.s.kind]);
    const avail = apps.filter((x) => x.a.available && !x.a.busy);
    const bad = apps.filter((x) => x.s.kind === "warn");
    const skipped = bad.filter((x) => x.a.skipped).length;
    const image = (a) => a.images.map((i) => i.image).join(", ");
    d.note.textContent = "";
    if (!apps.length) { d.list.remove(); result(d, "ok", "No apps to check", ""); d.btns.replaceChildren(d.closeBtn("Close", true)); return; }
    d.list.replaceChildren(...apps.map(({ a, s }) => row({ ...a,
      state: s.kind === "avail" ? "pick" : s.kind === "warn" ? "warn" : "done",
      detail: s.kind === "avail" && !a.busy ? s.lines.join(" · ") : s.kind === "ok" || (s.lines.length === 1 && !a.skipped) ? s.lines.join(" · ") || s.title : [s.title, ...s.lines].join(" · ") }, null,
      a.available && !a.busy ? h("button", { class: "btn sm primary", type: "button", onclick: () => { changed = false; d.dlg.close(); P.updateDialog({ ...a, image: image(a) }); } }, "Update")
        : a.busy === "updating" ? h("button", { class: "btn sm", type: "button", onclick: () => { changed = false; d.dlg.close(); P.updateDialog({ ...a, image: image(a) }, { watch: true }); } }, "Show progress") : null)));
    // Apps with an update show an arrow instead of a tick.
    for (const li of d.list.querySelectorAll("li.pick .bk-ic")) li.textContent = "↑";
    const up = apps.length - avail.length - bad.length;
    result(d, avail.length ? "ok" : bad.length ? "warn" : "ok",
      avail.length ? `${avail.length} app${avail.length === 1 ? " has an update" : "s have updates"}` : "Every app is up to date",
      [`${up} up to date`, bad.length - skipped ? `${bad.length - skipped} couldn't be checked` : "", skipped ? `${skipped} skipped a version that failed before` : ""].filter(Boolean).join(", ") + ".");
    d.hint.textContent = "Checked just now.";
    const all = avail.length ? h("button", { class: "btn primary", type: "button", onclick: () => { changed = false; d.dlg.close(); updateDialog(); } },
      `Update all (${avail.length})`) : null;
    d.btns.replaceChildren(h("a", { class: "btn", href: "#/updates", onclick: () => d.dlg.close() }, "App Updates"), d.closeBtn("Close", !all), ...(all ? [all] : []));
    (all || d.btns.lastChild).focus();
  }

  // For other modules and the assistant's UI actions.
  P.bulk = { start: () => runDialog("start"), stop: () => runDialog("stop"), update: updateDialog, check: checkDialog };
})();
