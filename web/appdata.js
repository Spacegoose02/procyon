"use strict";
// appdata module: Settings → App data (internal/appdata). Shows where app
// data lives, gathers it into one folder (Tidy up: preview, then a live
// run that stops, moves, repoints, starts and health-checks each app and
// puts things back on failure), fixes folders an app can't write to, and
// sets the users who can open all app data. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;
  const h = (...a) => P.h(...a);

  const css = `
.ad-roots{display:grid;gap:6px;margin:8px 0}
.ad-root{display:flex;gap:10px;align-items:flex-start;justify-content:space-between;background:var(--panel2);border:1px solid var(--line);border-radius:10px;padding:10px 12px}
.ad-root .p{font-family:var(--mono,monospace);overflow-wrap:anywhere}.ad-root .a{font-size:12px;color:var(--muted);overflow-wrap:anywhere;margin-top:2px}
.ad-root .pill{flex:none;white-space:nowrap}
.ad-note{border-radius:10px;padding:10px 14px;border:1px solid var(--warn-line);background:color-mix(in srgb,var(--amber) 10%,transparent);display:grid;gap:8px;margin:8px 0}
.ad-note.ok{border-color:var(--mint-line,var(--ok-line));background:color-mix(in srgb,var(--green) 10%,transparent)}
.ad-sub{margin:16px 0 6px;font-size:14px}
.ad-list{display:grid;gap:6px}.ad-item{display:flex;gap:10px;align-items:center;justify-content:space-between;flex-wrap:wrap;border:1px solid var(--line);border-radius:10px;padding:8px 12px}
.ad-item>div{min-width:0;overflow-wrap:anywhere;flex:1 1 220px}.ad-item .d{font-size:12px;color:var(--muted)}
.ad-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(640px,95vw);max-height:90vh}
.ad-dlg::backdrop{background:#000a}.ad-dlg .in{padding:18px;display:grid;gap:12px}.ad-dlg h3{margin:0;font-size:17px}
.ad-dlg .note{font-size:13px;color:var(--muted);margin:0}
.ad-steps{list-style:none;margin:0;padding:0;display:grid;max-height:50vh;overflow:auto;border:1px solid var(--line);border-radius:10px}
.ad-steps li{display:grid;grid-template-columns:auto 1fr;gap:10px;align-items:start;padding:9px 12px;border-bottom:1px solid var(--line)}
.ad-steps li:last-child{border-bottom:0}.ad-steps .t{min-width:0}.ad-steps .n{font-weight:600;overflow-wrap:anywhere}
.ad-steps .f{font-size:12px;color:var(--muted);font-family:var(--mono,monospace);overflow-wrap:anywhere}
.ad-steps .d{font-size:12px;color:var(--muted);overflow-wrap:anywhere;margin-top:2px}
.ad-steps li.failed .d{color:var(--red)}.ad-steps li.skipped .n{color:var(--muted)}
.ad-ic{width:18px;height:18px;margin-top:1px;border-radius:50%;border:2px solid var(--line);display:grid;place-items:center;font-size:11px;font-weight:700}
li.working .ad-ic{border-color:var(--indigo);border-right-color:transparent;animation:ad-spin .8s linear infinite}
li.done .ad-ic{border-color:var(--green);color:var(--green)}li.failed .ad-ic{border-color:var(--red);color:var(--red)}li.skipped .ad-ic{border-style:dashed;color:var(--muted)}
@keyframes ad-spin{to{transform:rotate(360deg)}}
@media (prefers-reduced-motion:reduce){li.working .ad-ic{animation:none}}
.ad-dlg .foot{display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap}.ad-dlg .foot .btns{display:flex;gap:8px;margin-left:auto;flex-wrap:wrap}
.ad-dlg .warn{color:var(--amber);font-size:13px;margin:0}
.ad-pick{display:flex;gap:8px;flex-wrap:wrap;align-items:center}.ad-pick select,.ad-pick input{flex:1 1 200px;min-width:0}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const ICON = { done: "✓", failed: "✕", skipped: "–", pending: "", working: "" };
  const size = (n) => { if (!n) return "0 B"; const u = ["B", "KB", "MB", "GB", "TB"]; let i = 0; while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; } return `${n.toFixed(i ? 1 : 0)} ${u[i]}`; };
  const appNames = (st) => st.apps.map((a) => a.title || a.name).join(", ");
  const when = (t) => t ? new Date(t).toLocaleString() : "";

  // ---- Tidy up dialog ----
  async function tidyDialog(ov, opts = {}) {
    const head = h("h3", {}, "Gather app data in one folder");
    const note = h("p", { class: "note" });
    const pick = h("div", { class: "ad-pick" });
    const warn = h("div");
    const list = h("ul", { class: "ad-steps" });
    const hint = h("span", { class: "muted", style: "font-size:12px" });
    const btns = h("span", { class: "btns" });
    let timer = null, changed = false;
    const dlg = h("dialog", { class: "ad-dlg", "aria-live": "polite", onclose: () => { clearTimeout(timer); dlg.remove(); if (changed) P.route(); } },
      h("div", { class: "in" }, head, note, pick, warn, list, h("div", { class: "foot" }, hint, btns)));
    document.body.append(dlg);
    dlg.showModal();
    const close = (label = "Close", primary = false) => h("button", { class: "btn" + (primary ? " primary" : ""), type: "button", onclick: () => dlg.close() }, label);

    const stepRow = (st, showMode) => h("li", { class: st.state },
      h("span", { class: "ad-ic", "aria-hidden": "true" }, ICON[st.state] || ""),
      h("div", { class: "t" }, h("div", { class: "n" }, appNames(st)),
        ...st.folders.map((f) => h("div", { class: "f" }, `${f.from} → ${f.to}` + (showMode && f.mode === "copy" ? `  (copy, ${size(f.bytes)})` : ""))),
        st.detail ? h("div", { class: "d" }, st.detail) : null));

    const render = (j) => {
      list.replaceChildren(...j.steps.map((s) => stepRow(s, false)));
      if (!j.done) { head.textContent = "Moving app data…"; return; }
      changed = true;
      const c = {}; for (const s of j.steps) c[s.state] = (c[s.state] || 0) + 1;
      head.textContent = "App data tidy-up finished";
      note.textContent = `${c.done || 0} moved` + (c.failed ? `, ${c.failed} failed and put back as they were` : "") + (c.skipped ? `, ${c.skipped} skipped` : "") + `. New apps now keep their data in ${j.target}.`;
      hint.textContent = c.failed ? "Failures are in Monitoring → Events too." : "";
      btns.replaceChildren(close("Close", true));
    };
    const tick = async () => {
      if (!dlg.open) return;
      try { const r = await P.api("GET", "/appdata/tidy"); if (r.job) { render(r.job); if (r.job.done) return; } }
      catch (e) { hint.textContent = "Lost touch with the server, retrying… " + e.message; }
      timer = setTimeout(tick, 1000);
    };
    const follow = (j) => {
      pick.replaceChildren(); warn.replaceChildren();
      note.textContent = "Each app stops, its folders move, it starts again and is checked. Anything that fails is put back as it was.";
      hint.textContent = "You can close this; it keeps going.";
      btns.replaceChildren(close());
      render(j);
      if (!j.done) timer = setTimeout(tick, 800);
    };
    if (opts.watch) { const r = await P.api("GET", "/appdata/tidy"); if (r.job) return follow(r.job); }

    // Choose the folder, then preview.
    const roots = ov.roots.map((r) => r.path);
    const sel = h("select", { "aria-label": "Folder to keep app data in" },
      ...roots.map((r) => h("option", { value: r, selected: r === ov.current }, r + (r === ov.current ? " (current)" : ""))),
      h("option", { value: "" }, "Another folder…"));
    const other = h("input", { placeholder: "/mnt/pool/appdata", class: "mono", hidden: true });
    const target = () => sel.value || other.value.trim();
    sel.onchange = () => { other.hidden = !!sel.value; if (sel.value) preview(); };
    other.onchange = () => preview();
    pick.replaceChildren(h("label", { class: "muted", style: "font-size:13px" }, "Keep app data in"), sel, other);

    let plan = null;
    const preview = async () => {
      if (!target()) return;
      list.replaceChildren(h("li", {}, h("span"), h("div", { class: "muted" }, "Working out what moves…")));
      warn.replaceChildren(); btns.replaceChildren(close("Cancel"));
      try { plan = await P.api("GET", "/appdata/plan?target=" + encodeURIComponent(target())); }
      catch (e) { list.replaceChildren(h("li", {}, h("span"), h("div", { class: "err" }, e.message))); return; }
      const todo = plan.steps.filter((s) => s.state === "pending");
      note.textContent = todo.length
        ? `${todo.length} app${todo.length === 1 ? "" : "s"} (or group${todo.length === 1 ? "" : "s"} sharing a folder) will move. Each one stops for a moment and is checked after it starts again; anything that fails is put back. Nothing is deleted.`
        : "Nothing needs to move: every app already keeps its data here.";
      list.replaceChildren(...plan.steps.map((s) => stepRow(s, true)));
      const w = [];
      if (plan.copyBytes) w.push(h("p", { class: "warn" }, `${size(plan.copyBytes)} is on another disk and will be copied (${size(plan.free)} free). The originals stay until you remove them here.`));
      if (plan.refs.length) w.push(h("p", { class: "warn" }, "These settings name a folder that moves; update them afterwards: " + plan.refs.join("; ")));
      warn.replaceChildren(...w);
      btns.replaceChildren(close("Cancel"), todo.length ? h("button", { class: "btn primary", type: "button", onclick: start }, `Move ${todo.length}`) : null);
    };
    const start = async () => {
      btns.replaceChildren(close());
      try { const r = await P.api("POST", "/appdata/tidy", { target: target() }); changed = true; follow(r.job); }
      catch (e) {
        if (e.data && e.data.job && !e.data.job.done) return follow(e.data.job);
        P.toast(e.message, true); preview();
      }
    };
    head.textContent = "Gather app data in one folder";
    preview();
  }

  // ---- Settings section ----
  async function fill(box) {
    const r = await P.api("GET", "/appdata");
    const ov = r.overview, job = r.job;
    const kids = [h("h3", {}, "App data"),
      h("p", { class: "hint" }, "New apps keep their data in ", h("b", { class: "mono" }, ov.current), ". Change it under General, or gather every app's data there with Tidy up.")];

    kids.push(h("div", { class: "ad-roots" }, ...ov.roots.map((x) => h("div", { class: "ad-root" },
      h("div", {}, h("div", { class: "p" }, x.path), h("div", { class: "a" }, x.apps.length ? `${x.apps.length} app${x.apps.length === 1 ? "" : "s"}: ${x.apps.join(", ")}` : x.exists ? "No app uses it" : "Doesn't exist yet")),
      h("span", { class: "pill" + (x.current ? " running" : "") }, x.current ? "New apps" : x.apps.length ? "In use" : "Unused")))));

    const running = job && !job.done;
    const tidyBtn = h("button", { class: "btn" + (ov.split ? " primary" : ""), type: "button", onclick: () => tidyDialog(ov, { watch: running }) }, running ? "Moving… show progress" : "Tidy up");
    kids.push(ov.split
      ? h("div", { class: "ad-note" }, h("div", {}, h("b", {}, "Your app data is in more than one folder. "), "Tidy up moves each app's folders into one place, one app at a time, with a preview first."), h("div", {}, tidyBtn))
      : h("div", { class: "foot" }, tidyBtn));

    if (ov.leftovers.length) {
      kids.push(h("h4", { class: "ad-sub" }, "Originals kept after copying"),
        h("p", { class: "hint" }, "These folders were copied to another disk and the apps use the copy now. Remove an original once you've checked the app."),
        h("div", { class: "ad-list" }, ...ov.leftovers.map((l) => h("div", { class: "ad-item" },
          h("div", {}, h("div", { class: "mono" }, l.path), h("div", { class: "d" }, `${l.app} now uses ${l.moved}` + (l.bytes ? ` · ${size(l.bytes)}` : "") + ` · ${when(l.time)}`)),
          h("button", { class: "btn sm", type: "button", onclick: async () => {
            if (!confirm(`Delete ${l.path} and everything in it? ${l.app} uses ${l.moved} now.`)) return;
            try { await P.api("POST", "/appdata/leftovers/remove", { path: l.path }); P.toast("Removed"); refresh(box); } catch (e) { P.toast(e.message, true); }
          } }, "Remove original")))));
    }

    // Folder owners
    const owners = h("div", { class: "ad-list" }, h("p", { class: "muted" }, "Checking which folders each app can write to…"));
    kids.push(h("h4", { class: "ad-sub" }, "Folder owners"), owners);

    // Access
    const a = ov.access;
    const users = h("input", { value: a.users.join(", "), placeholder: "e.g. alex", "aria-label": "Users" });
    const mode = h("select", { "aria-label": "Access" }, h("option", { value: "r", selected: !a.write }, "Read only"), h("option", { value: "rw", selected: a.write }, "Read and write"));
    const status = h("p", { class: "hint" });
    const showStatus = (s) => {
      status.textContent = !s.available ? "setfacl isn't installed. Run: sudo apt install acl" :
        s.lastError ? "Last applied with problems: " + s.lastError :
        s.lastApplied && s.users.length ? `Applied ${when(s.lastApplied)}. Reapplied daily so newly created files are covered.` : "";
    };
    showStatus(a);
    kids.push(h("h4", { class: "ad-sub" }, "Access for server users"),
      h("p", { class: "hint" }, "Login accounts on this server (not Procyon users) that can open all app data, including folders apps create later, for example over SFTP or SSH. Private files such as keys and database folders stay private."),
      h("div", { class: "multi" },
        h("div", { class: "row" }, h("label", {}, "Users"), users),
        h("div", { class: "row" }, h("label", {}, "Access"), mode)),
      status,
      h("div", { class: "foot" }, h("button", { class: "btn primary", type: "button", onclick: async (e) => {
        const b = e.target; b.disabled = true; b.textContent = "Applying…";
        try {
          const s = await P.api("PUT", "/appdata/access", { users: users.value.split(/[,\s]+/).filter(Boolean), write: mode.value === "rw" });
          showStatus(s); P.toast(s.lastError ? "Saved, with problems" : "Access saved", !!s.lastError);
        } catch (err) { P.toast(err.message, true); }
        b.disabled = false; b.textContent = "Save access";
      } }, "Save access")));

    box.replaceChildren(...kids);

    try {
      const { problems } = await P.api("GET", "/appdata/owners");
      owners.replaceChildren(...(problems.length ? problems.map((p) => h("div", { class: "ad-item" },
        h("div", {}, h("div", {}, h("b", {}, p.app), " can't write to ", h("span", { class: "mono" }, p.path)),
          h("div", { class: "d" }, `Owned by ${p.owner === "0:0" ? "root" : p.owner}; the app runs as ${p.want}.`)),
        h("button", { class: "btn sm primary", type: "button", onclick: async (e) => {
          if (!confirm(`Give ${p.path} and everything in it to ${p.want}, then restart ${p.app}?`)) return;
          e.target.disabled = true;
          try { const r = await P.api("POST", "/appdata/owners/fix", { path: p.path }); P.toast(r.message); refresh(box); } catch (err) { P.toast(err.message, true); e.target.disabled = false; }
        } }, "Fix owner"))) : [h("p", { class: "muted" }, "Every app can write to its folders. New installs give the folders they create to the user the app runs as.")]));
    } catch (e) { owners.replaceChildren(h("p", { class: "muted" }, "Couldn't check: " + e.message)); }
  }
  function refresh(box) { fill(box).catch((e) => box.append(h("p", { class: "err" }, e.message))); }

  P.settingsSections.push(() => {
    const box = h("div", { class: "section", id: "appdata" }, h("h3", {}, "App data"), h("p", { class: "muted" }, "Loading…"));
    refresh(box);
    return box;
  });
})();
