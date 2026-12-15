"use strict";
// updates module: "update available" badges on app cards, the App updates
// page (check, update, roll back, history) and the automatic update settings.
// Backend: internal/updates. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;

  const css = `
.up-banner{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;border:1px solid var(--sel-line);background:var(--sel);border-radius:10px;padding:10px 14px;margin-bottom:16px}
.pill.up-avail,.pill.up-skip{cursor:pointer;text-decoration:none}.pill.up-avail{color:var(--mint);border-color:var(--mint-line)}
.pill.up-busy{color:var(--indigo);border-color:var(--sel-line)}.pill.up-skip{color:var(--amber);border-color:var(--warn-line)}
.up-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.up-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.up-table td{padding:11px 12px;border-bottom:1px solid var(--line);vertical-align:middle}
.up-table tr:last-child td{border-bottom:0}.up-table td.act{text-align:right;white-space:nowrap}
.up-table .sub{font-size:12px;color:var(--muted);margin-top:2px;overflow-wrap:anywhere}
.up-app{display:flex;gap:10px;align-items:center;min-width:0}.up-app .icon{width:32px;height:32px;flex:none}
.up-cards{display:grid;grid-template-columns:repeat(auto-fit,minmax(280px,1fr));gap:14px;margin:18px 0}
.up-card{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px;display:grid;gap:10px;align-content:start}
.up-card h3{margin:0;font-size:15px}.up-card label{display:grid;gap:4px}
.up-hist{display:grid;gap:6px}.up-hist div{font-size:13px;overflow-wrap:anywhere}
.up-hist b.updated,.up-hist b.current,.up-hist b.rollback{color:var(--green)}.up-hist b.rolled-back{color:var(--amber)}.up-hist b.failed{color:var(--red)}
.up-card label.up-switch,.up-table label.up-switch{display:flex;align-items:center;gap:8px}.up-switch input{width:auto;margin:0}
.up-table .show-sm{display:none}
.up-table th.st,.up-table td.st{width:150px;min-width:130px}
.up-table .pill{display:inline-block;white-space:nowrap;line-height:16px;padding:2px 10px;vertical-align:middle}
.up-table .sub .pill{margin-right:6px}
.up-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(620px,95vw);max-height:90vh}
.up-dlg::backdrop{background:#000a}.up-dlg .in{padding:18px;display:grid;gap:14px}
.up-dlg .top{display:flex;gap:12px;align-items:center}.up-dlg .top .icon{width:40px;height:40px;flex:none}.up-dlg h3{margin:0;font-size:17px}
.up-dlg .top .sub{font-size:12px;color:var(--muted);overflow-wrap:anywhere}
.up-res{border-radius:10px;padding:10px 14px;border:1px solid var(--line);display:grid;gap:4px}.up-res b{font-size:15px}
.up-res.ok{border-color:var(--mint-line);background:color-mix(in srgb,var(--green) 10%,transparent)}
.up-res.warn{border-color:var(--warn-line);background:color-mix(in srgb,var(--amber) 10%,transparent)}
.up-res.bad{border-color:var(--red);background:color-mix(in srgb,var(--red) 10%,transparent)}
.up-ver{font-size:13px;overflow-wrap:anywhere}.up-ver code{font-size:12px}
.up-steps{list-style:none;margin:0;padding:0;display:grid;gap:10px}
.up-steps li{display:grid;grid-template-columns:22px 1fr;gap:8px;align-items:start}
.up-steps .ic{width:18px;height:18px;border-radius:50%;border:2px solid var(--line);display:grid;place-items:center;font-size:11px;font-weight:700;margin-top:1px}
.up-steps li.active .ic{border-color:var(--indigo);border-right-color:transparent;animation:up-spin .8s linear infinite}
.up-steps li.done .ic{border-color:var(--green);color:var(--green)}.up-steps li.failed .ic{border-color:var(--red);color:var(--red)}
.up-steps li.skipped,.up-steps li.pending{color:var(--muted)}.up-steps li.skipped .ic{border-style:dashed}
.up-steps .d{font-size:12px;color:var(--muted);overflow-wrap:anywhere;margin-top:2px}
@keyframes up-spin{to{transform:rotate(360deg)}}
@media (prefers-reduced-motion:reduce){.up-steps li.active .ic{animation:none;border-right-color:var(--indigo)}}
.up-res[hidden],.up-dlg details[hidden]{display:none}
.up-pull{display:grid;gap:8px;margin-top:8px}.up-pull .n{font-size:12px;display:flex;flex-wrap:wrap;justify-content:space-between;gap:2px 8px;margin-bottom:4px}.up-pull .n span:first-child{overflow-wrap:anywhere;min-width:0}
.up-bar{height:6px;border-radius:3px;background:var(--panel2);overflow:hidden}.up-bar i{display:block;height:100%;background:var(--indigo);transition:width .4s}
.up-bar.done i{background:var(--green)}.up-bar.err i{background:var(--red)}
.up-dlg details pre{margin:6px 0 0;max-height:180px;overflow:auto;font-size:11px;line-height:1.5;white-space:pre-wrap;background:var(--panel2);border-radius:8px;padding:8px 10px}
.up-dlg .foot{display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap}.up-dlg .foot .hint{font-size:12px;color:var(--muted)}
.up-dlg .foot .btns{display:flex;gap:8px;flex-wrap:wrap;margin-left:auto}
.up-badge-btn{cursor:pointer;background:transparent;font-family:inherit;line-height:inherit}
@media(max-width:760px){.up-table .hide-sm{display:none}.up-table .show-sm{display:block}.up-table td{padding:10px 8px}.up-table td.act{white-space:normal}.up-table td.act .btn{margin:2px 0}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const enc = encodeURIComponent;
  let cache = null; // the last GET /api/updates, for badges
  let poll = null;
  const OUTCOME = { updated: "Updated", current: "Already up to date", "rolled-back": "Rolled back", rollback: "Went back", failed: "Failed" };
  const TRIGGER = { manual: "by hand", schedule: "on schedule", assistant: "by the assistant" };
  const ago = (t) => {
    const s = Math.round((Date.now() - new Date(t)) / 1000);
    if (s < 60) return "just now";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    if (s < 86400) return Math.round(s / 3600) + " h ago";
    return Math.round(s / 86400) + " d ago";
  };
  const when = (t) => new Date(t).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  const zero = (t) => !t || t.startsWith("0001-");
  const byName = (n) => cache && cache.apps.find((a) => a.name === n);

  async function load() { cache = await P.api("GET", "/updates"); return cache; }

  // ---- dashboard: banner and badges ----
  P.dashboardSections.push(async () => {
    try { await load(); } catch { cache = null; return null; }
    const n = cache.apps.filter((a) => a.available).length;
    if (!n) return null;
    return P.h("div", { class: "up-banner" },
      P.h("span", {}, n === 1 ? "1 app has an update available." : `${n} apps have updates available.`),
      P.h("a", { class: "btn sm primary", href: "#/updates" }, "Review updates"));
  });

  P.appBadges.push((app) => {
    const u = byName(app.name);
    if (!u) return null;
    if (u.busy === "updating") return P.h("button", { class: "pill up-busy up-badge-btn", title: "Show the update's progress", onclick: () => P.updateDialog(app, { watch: true }) }, "updating…");
    if (u.busy) return P.h("span", { class: "pill up-busy" }, u.busy + "…");
    if (u.available) return P.h("a", { class: "pill up-avail", href: "#/updates", title: u.images.filter((i) => i.latest).map((i) => `${i.version} → ${i.latest}`).join(", ") || "A newer image is available" }, "update available");
    if (u.last && u.last.outcome === "rolled-back" && u.skipped) return P.h("a", { class: "pill up-skip", href: "#/updates", title: u.last.text }, "update rolled back");
    return null;
  });


  // ---- check for updates ----
  // What one app's last check found: a kind for the result box (ok, warn,
  // avail), a title, and one line per image ("image: 1.4.2 → 1.5.0").
  // Also used by bulk.js's Check for updates.
  // opts.bare leaves the image name out when the app has only one image.
  P.updateSummary = (a, opts = {}) => {
    const imgs = a.images || [];
    const bare = opts.bare && imgs.length === 1;
    const line = (i) => {
      // Words get a capital in bare lines; versions and registry errors don't.
      const t = (x, word = true) => bare ? (word ? x[0].toUpperCase() + x.slice(1) : x) : `${i.image}: ${x}`;
      if (i.status === "available" || i.status === "skipped") return t(`${i.version || "?"} → ${i.latest || "newer"}`, false);
      if (i.status === "current") return i.version ? t(`on ${i.version}`) : bare ? "Up to date" : i.image;
      if (i.status === "pinned") return t("pinned to a digest, so it never changes");
      if (i.status === "missing") return t("not downloaded yet");
      return i.error ? t(i.error, false) : t("couldn't check");
    };
    const lines = imgs.map(line);
    if (a.busy) return { kind: "avail", title: a.busy === "updating" ? "Updating now" : `${a.busy[0].toUpperCase()}${a.busy.slice(1)} now`, lines };
    if (a.available) return { kind: "avail", title: "Update available", lines };
    if (a.skipped) return { kind: "warn", title: "The newer version failed its health check before", lines };
    if (!imgs.length) return { kind: "warn", title: "Nothing to check", lines: ["This app has no images."] };
    if (imgs.some((i) => i.status === "error" || i.status === "missing")) return { kind: "warn", title: "Couldn't check every image", lines };
    if (imgs.every((i) => i.status === "pinned")) return { kind: "ok", title: "Pinned", lines };
    return { kind: "ok", title: "Up to date", lines };
  };

  // One app: asks its registries now and shows what they have, with an
  // Update button when there is a newer version.
  P.checkUpdates = async (app) => {
    const h = P.h, name = app.name, label = app.title || app.name;
    let changed = false;
    const head = h("h3", {}, `Checking ${label}…`);
    const res = h("div", { class: "up-res", hidden: true });
    const steps = h("ul", { class: "up-steps" }, h("li", { class: "active" }, h("span", { class: "ic" }), h("div", {}, "Asking the registry for the latest version…")));
    const hint = h("span", { class: "hint" });
    const btns = h("span", { class: "btns" });
    const close = (primary) => h("button", { class: "btn" + (primary ? " primary" : ""), type: "button", onclick: () => dlg.close() }, "Close");
    const dlg = h("dialog", { class: "up-dlg", "aria-live": "polite", onclose: () => { dlg.remove(); if (changed) P.route(); } },
      h("div", { class: "in" },
        h("div", { class: "top" }, P.icon(app.icon), h("div", { style: "min-width:0" }, head, h("div", { class: "sub" }, app.image || ""))),
        res, steps, h("div", { class: "foot" }, hint, btns)));
    document.body.append(dlg);
    dlg.showModal();
    btns.replaceChildren(close());

    let v;
    try { v = await P.api("POST", `/updates/apps/${enc(name)}/check`); }
    catch (e) {
      steps.remove(); head.textContent = label;
      res.className = "up-res bad"; res.hidden = false;
      res.replaceChildren(h("b", {}, "Couldn't check for updates"), h("div", { class: "muted", style: "font-size:13px" }, e.message));
      btns.replaceChildren(close(true)); return;
    }
    if (!dlg.open) return;
    changed = true;
    const s = P.updateSummary(v, { bare: true });
    steps.remove();
    head.textContent = label;
    res.className = "up-res " + (s.kind === "avail" ? "ok" : s.kind); res.hidden = false;
    res.replaceChildren(h("b", {}, s.title), ...s.lines.map((l) => h("div", { class: "up-ver" }, l)));
    hint.textContent = "Checked just now.";
    const image = v.images.map((i) => i.image).join(", ");
    const upd = (text) => h("button", { class: "btn primary", type: "button", onclick: () => { changed = false; dlg.close(); P.updateDialog({ ...app, image: image || app.image }, { watch: v.busy === "updating" }); } }, text);
    if (v.busy === "updating") btns.replaceChildren(close(), upd("Show progress"));
    else if (v.available) btns.replaceChildren(close(), upd("Update"));
    else if (v.skipped) btns.replaceChildren(close(), upd("Try again"));
    else btns.replaceChildren(close(true));
    btns.lastChild.focus();
  };

  // ---- update dialog ----
  // Opens when Update is clicked (app cards and this page). It starts the
  // update in the background (POST .../start) and polls .../progress, so
  // closing the dialog or reloading the page doesn't stop the update.
  // opts.watch follows an update that is already running.
  const STEP_ICON = { done: "✓", failed: "✕", skipped: "–", pending: "", active: "" };
  P.updateDialog = async (app, opts = {}) => {
    const h = P.h, name = app.name, label = app.title || app.name;
    let timer = null, done = false;
    const head = h("h3", {}, `Updating ${label}`);
    const res = h("div", { class: "up-res", hidden: true });
    const steps = h("ul", { class: "up-steps" });
    const logPre = h("pre", {});
    const log = h("details", { hidden: true }, h("summary", { class: "muted", style: "font-size:12px;cursor:pointer" }, "Details"), logPre);
    const hint = h("span", { class: "hint" }, "You can close this; the update keeps going.");
    const close = h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Close");
    const dlg = h("dialog", { class: "up-dlg", "aria-live": "polite", onclose: () => { clearTimeout(timer); dlg.remove(); if (done) P.route(); } },
      h("div", { class: "in" },
        h("div", { class: "top" }, P.icon(app.icon), h("div", { style: "min-width:0" }, head, h("div", { class: "sub" }, app.image || ""))),
        res, steps, log,
        h("div", { class: "foot" }, hint, h("span", {}, h("a", { class: "btn", href: "#/updates", onclick: () => dlg.close() }, "App Updates"), " ", close))));
    document.body.append(dlg);
    dlg.showModal();
    steps.append(h("li", { class: "active" }, h("span", { class: "ic" }), h("div", {}, "Starting the update…")));

    const pct = (i) => Math.max(0, Math.min(100, i.percent || 0));
    const pullView = (imgs) => h("div", { class: "up-pull" }, imgs.map((i) => {
      const err = i.status === "Error", fin = i.percent >= 100 && !err;
      const facts = [err ? "failed" : fin ? "done" : pct(i) + "%",
        !fin && i.total ? `${P.fmtBytes(i.current)} of ${P.fmtBytes(i.total)}` : null,
        i.layers ? `${i.layersDone}/${i.layers} layers` : null].filter(Boolean).join(" · ");
      return h("div", {},
        h("div", { class: "n" }, h("span", {}, i.image), h("span", { class: "muted" }, facts)),
        h("div", { class: "up-bar" + (fin ? " done" : err ? " err" : "") }, h("i", { style: `width:${fin ? 100 : pct(i)}%` })),
        err && i.detail ? h("div", { class: "d", style: "font-size:12px;color:var(--red);overflow-wrap:anywhere" }, i.detail) : null);
    }));
    const verList = (vs, key) => vs.map((v) => h("div", { class: "up-ver" }, h("code", {}, v.image), ": ",
      key === "both" ? [h("b", {}, v.from), " → ", h("b", {}, v.to)] : h("b", {}, v[key])));

    function render(p) {
      steps.replaceChildren(...p.steps.map((s) => h("li", { class: s.state },
        h("span", { class: "ic", "aria-hidden": "true" }, STEP_ICON[s.state] || ""),
        h("div", {}, h("div", {}, s.label), s.detail ? h("div", { class: "d" }, s.detail) : null,
          s.id === "pull" && (p.images || []).length && (s.state === "active" || s.state === "failed") ? pullView(p.images) : null))));
      if ((p.log || []).length) { log.hidden = false; logPre.textContent = p.log.join("\n"); }
      if (!p.done || !p.result) return;
      done = true;
      const r = p.result, vs = p.versions || [];
      const changed = vs.filter((v) => v.from !== v.to);
      const kind = { updated: "ok", current: "ok", "rolled-back": "warn", rollback: "ok" }[r.outcome] || "bad";
      head.textContent = { updated: `${label} updated`, current: `${label} is up to date`, "rolled-back": `${label}: update rolled back` }[r.outcome] || `${label}: update failed`;
      res.className = "up-res " + kind; res.hidden = false;
      res.replaceChildren(
        h("b", {}, { updated: "Update finished", current: "Already on the latest version", "rolled-back": "The new version failed, so Procyon went back" }[r.outcome] || "The update failed"),
        ...(r.outcome === "updated" ? verList(changed.length ? changed : vs, "both")
          : r.outcome === "current" ? verList(vs, "from")
          : r.outcome === "rolled-back" ? vs.map((v) => h("div", { class: "up-ver" }, h("code", {}, v.image), ": back on ", h("b", {}, v.from),
            v.to !== v.from ? ` (${v.to} failed)` : "")) : []),
        h("div", { class: "muted", style: "font-size:13px" }, r.text));
      hint.textContent = r.outcome === "rolled-back" ? "Automatic updates skip the version that failed." : "";
      close.classList.add("primary"); close.focus();
    }

    async function tick() {
      if (!dlg.open) return;
      try { const p = await P.api("GET", `/updates/apps/${enc(name)}/progress`); render(p); if (p.done) return; }
      catch (e) { if (!dlg.open) return; hint.textContent = "Lost touch with the server, retrying… " + e.message; }
      timer = setTimeout(tick, 1000);
    }

    if (opts.watch) return tick();
    try { render(await P.api("POST", `/updates/apps/${enc(name)}/start`)); }
    catch (e) {
      // Already updating (from another tab or a schedule): follow that one.
      if (e.data && e.data.progress && !e.data.progress.done) { render(e.data.progress); }
      else {
        done = true; head.textContent = `${label}: update failed`;
        res.className = "up-res bad"; res.hidden = false; res.replaceChildren(h("b", {}, "The update did not start"), h("div", { class: "muted", style: "font-size:13px" }, e.message));
        steps.replaceChildren(); hint.textContent = ""; return;
      }
    }
    timer = setTimeout(tick, 700);
  };

  // ---- page ----
  P.nav.push({ page: "updates", label: "App Updates", order: 15 });
  P.pages.updates = async (view) => {
    clearTimeout(poll);
    const o = await load();
    const h = P.h;
    const busy = o.batch || o.apps.some((a) => a.busy);
    if (busy || o.checking || o.cleaning) poll = setTimeout(() => { if (location.hash.startsWith("#/updates")) P.route(); }, 3000);
    const avail = o.apps.filter((a) => a.available);

    const run = async (btn, label, fn) => {
      btn.disabled = true; const t = btn.textContent; btn.textContent = label;
      try { await fn(); } catch (e) { P.toast(e.message, true); if (e.output) P.modal("Output", e.output); }
      btn.textContent = t; btn.disabled = false; P.route();
    };
    const head = h("div", { class: "head" }, h("h2", {}, "App Updates"),
      h("div", { style: "display:flex;gap:8px;flex-wrap:wrap" },
        h("button", { class: "btn", disabled: o.checking, onclick: (e) => run(e.target, "Checking…", () => P.api("POST", "/updates/check")) }, o.checking ? "Checking…" : "Check now"),
        h("button", { class: "btn primary", disabled: !avail.length || o.batch, onclick: (e) => run(e.target, "Starting…", async () => {
          await P.api("POST", "/updates/update-all"); P.toast("Updating apps one at a time…"); }) },
          o.batch ? "Updating…" : avail.length ? `Update all (${avail.length})` : "Update all")));

    const info = h("p", { class: "muted" },
      zero(o.lastCheck) ? "Not checked yet. " : `Last checked ${ago(o.lastCheck)}. `,
      o.settings.autoSchedule ? `Next automatic update ${zero(o.nextAuto) ? "never" : when(o.nextAuto)}. ` : "Automatic updates are off. ",
      "If an updated app doesn't come up healthy, Procyon goes back to the previous version.");

    const status = (a) => {
      if (a.busy) return h("span", { class: "pill up-busy" }, a.busy + "…");
      if (a.available) return h("span", { class: "pill up-avail" }, "update available");
      if (a.skipped) return h("span", { class: "pill up-skip", title: "This version failed its health check, so automatic updates skip it" }, "skipped");
      if (zero(a.checked)) return h("span", { class: "pill" }, "not checked");
      const err = a.images.find((i) => i.status === "error" || i.status === "missing");
      if (err) return h("span", { class: "pill missing", title: err.error || "" }, err.status === "missing" ? "not pulled" : "can't check");
      if (a.images.length && a.images.every((i) => i.status === "pinned")) return h("span", { class: "pill" }, "pinned");
      return h("span", { class: "pill running" }, "up to date");
    };
    const lastText = (a) => a.last ? `${OUTCOME[a.last.outcome] || a.last.outcome} ${ago(a.last.time)}` : "";

    const autoSet = new Set(o.settings.autoApps || []);
    const saveSettings = async (s) => { await P.api("PUT", "/updates/settings", s); P.toast("Update settings saved"); };
    const toggleAuto = async (name, on) => {
      const s = { ...o.settings, autoApps: [...autoSet] };
      if (on) s.autoApps.push(name); else s.autoApps = s.autoApps.filter((n) => n !== name);
      try { await saveSettings(s); } catch (e) { P.toast(e.message, true); }
      P.route();
    };

    const rows = o.apps.map((a) => h("tr", {},
      h("td", {}, h("div", { class: "up-app" }, P.icon(a.icon), h("div", { style: "min-width:0" },
        h("div", {}, a.title || a.name),
        h("div", { class: "sub" }, a.images.map((i) => i.image).join(", ") || "—"),
        h("div", { class: "sub show-sm" }, status(a), " ", lastText(a))))),
      h("td", { class: "hide-sm st" }, status(a), a.available ? h("div", { class: "sub" }, a.images.filter((i) => i.latest).map((i) => `${i.version} → ${i.latest}`).join(", ")) : null,
        a.last && a.last.outcome !== "current" ? h("div", { class: "sub", title: a.last.text }, lastText(a)) : null),
      h("td", { class: "hide-sm" }, h("label", { class: "up-switch", title: o.settings.autoAll ? "Every app updates automatically (see settings below)" : "" },
        h("input", { type: "checkbox", checked: a.auto, disabled: o.settings.autoAll, onchange: (e) => toggleAuto(a.name, e.target.checked) }), "Auto")),
      h("td", { class: "act" },
        h("button", { class: "btn sm", disabled: !!a.busy, title: "Check this app for updates now", onclick: () => P.checkUpdates({ ...a, image: a.images.map((i) => i.image).join(", ") }) }, "Check"), " ",
        h("button", { class: "btn sm" + (a.available ? " primary" : ""), disabled: !!a.busy && a.busy !== "updating",
          onclick: () => P.updateDialog({ ...a, image: a.images.map((i) => i.image).join(", ") }, { watch: a.busy === "updating" }) },
          a.busy === "updating" ? "Show progress" : a.skipped ? "Try again" : "Update"), " ",
        a.canRollback ? h("button", { class: "btn sm", disabled: !!a.busy, onclick: (e) => {
          if (!confirm(`Go back to the version ${a.title || a.name} had before its last update?`)) return;
          run(e.target, "Going back…", async () => { const r = await P.api("POST", `/updates/apps/${enc(a.name)}/rollback`); P.toast(r.result.text); });
        } }, "Roll back") : null)));
    const table = o.apps.length
      ? h("table", { class: "up-table" }, h("thead", {}, h("tr", {}, h("th", {}, "App"), h("th", { class: "hide-sm st" }, "Status"), h("th", { class: "hide-sm" }, "Automatic"), h("th", {}))), h("tbody", {}, rows))
      : h("div", { class: "empty" }, "No apps yet.");

    view.replaceChildren(head, info, table, h("div", { class: "up-cards" }, settingsCard(o.settings, saveSettings), cleanupCard(o, saveSettings, run), await historyCard()));
  };

  // Automatic update settings. Presets cover the usual choices; anything
  // else is a cron expression.
  function settingsCard(s, save) {
    const h = P.h;
    const m = /^(\d{1,2}) (\d{1,2}) \* \* (\*|[0-6])$/.exec(s.autoSchedule || "");
    let mode = !s.autoSchedule ? "off" : m ? (m[3] === "*" ? "daily" : "weekly") : "custom";
    const hour = h("input", { type: "time", value: m ? `${m[2].padStart(2, "0")}:${m[1].padStart(2, "0")}` : "04:00", style: "max-width:140px" });
    const day = h("select", { style: "max-width:160px" }, ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"].map((d, i) =>
      h("option", { value: String(i), selected: m && m[3] === String(i) }, d)));
    const cron = h("input", { value: mode === "custom" ? s.autoSchedule : "", placeholder: "0 4 * * 0" });
    const modeSel = h("select", { onchange: (e) => { mode = e.target.value; sync(); } },
      [["off", "Off"], ["daily", "Every day"], ["weekly", "Every week"], ["custom", "Custom (cron)"]].map(([v, l]) => h("option", { value: v, selected: v === mode }, l)));
    const dayL = h("label", { class: "hint" }, "Day", day), hourL = h("label", { class: "hint" }, "Time", hour), cronL = h("label", { class: "hint" }, "Cron expression", cron);
    const allL = h("label", { class: "up-switch hint" }, h("input", { type: "checkbox", checked: s.autoAll }), "Update every app, not only the ones ticked above");
    const when2 = h("div", { style: "display:flex;gap:10px;flex-wrap:wrap" }, dayL, hourL);
    const sync = () => { when2.classList.toggle("hidden", !["daily", "weekly"].includes(mode)); dayL.classList.toggle("hidden", mode !== "weekly"); hourL.classList.toggle("hidden", !["daily", "weekly"].includes(mode)); cronL.classList.toggle("hidden", mode !== "custom"); allL.classList.toggle("hidden", mode === "off"); };
    sync();
    const check = h("select", {}, [[0, "Only when I click Check now"], [6, "Every 6 hours"], [12, "Every 12 hours"], [24, "Every day"], [168, "Every week"]].map(([v, l]) =>
      h("option", { value: v, selected: v === s.checkHours }, l)));
    if (![0, 6, 12, 24, 168].includes(s.checkHours)) check.append(h("option", { value: s.checkHours, selected: true }, `Every ${s.checkHours} hours`));
    const health = h("input", { type: "number", min: 10, max: 900, value: s.healthSeconds, style: "max-width:120px" });
    const err = h("p", { class: "err" });
    return h("div", { class: "up-card" }, h("h3", {}, "Settings"),
      h("label", { class: "hint" }, "Look for updates", check),
      h("label", { class: "hint" }, "Automatic updates", modeSel),
      when2, cronL, allL,
      h("label", { class: "hint" }, "Health check time (seconds)", health,
        h("div", { class: "hint" }, "How long an updated app has to start and pass its health check before Procyon goes back to the previous version.")),
      err,
      h("div", {}, h("button", { class: "btn primary", onclick: async (e) => {
        err.textContent = "";
        const [hh, mm] = (hour.value || "04:00").split(":").map(Number);
        const sched = { off: "", daily: `${mm} ${hh} * * *`, weekly: `${mm} ${hh} * * ${day.value}`, custom: cron.value.trim() }[mode];
        e.target.disabled = true;
        try { await save({ ...s, checkHours: Number(check.value), autoSchedule: sched, autoAll: allL.querySelector("input").checked, healthSeconds: Number(health.value) }); P.route(); }
        catch (ex) { err.textContent = ex.message; }
        e.target.disabled = false;
      } }, "Save")));
  }

  // Schedule presets shared by the cleanup card: off, daily or weekly at a
  // time, or a cron expression.
  function schedulePicker(expr, offLabel) {
    const h = P.h;
    const m = /^(\d{1,2}) (\d{1,2}) \* \* (\*|[0-6])$/.exec(expr || "");
    let mode = !expr ? "off" : m ? (m[3] === "*" ? "daily" : "weekly") : "custom";
    const hour = h("input", { type: "time", value: m ? `${m[2].padStart(2, "0")}:${m[1].padStart(2, "0")}` : "03:30", style: "max-width:140px" });
    const day = h("select", { style: "max-width:160px" }, ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"].map((d, i) =>
      h("option", { value: String(i), selected: m ? m[3] === String(i) : i === 0 }, d)));
    const cron = h("input", { value: mode === "custom" ? expr : "", placeholder: "30 3 * * 0" });
    const dayL = h("label", { class: "hint" }, "Day", day), hourL = h("label", { class: "hint" }, "Time", hour), cronL = h("label", { class: "hint" }, "Cron expression", cron);
    const row = h("div", { style: "display:flex;gap:10px;flex-wrap:wrap" }, dayL, hourL);
    const sync = () => { row.classList.toggle("hidden", !["daily", "weekly"].includes(mode)); dayL.classList.toggle("hidden", mode !== "weekly"); cronL.classList.toggle("hidden", mode !== "custom"); };
    const sel = h("select", { onchange: (e) => { mode = e.target.value; sync(); } },
      [["off", offLabel], ["daily", "Every day"], ["weekly", "Every week"], ["custom", "Custom (cron)"]].map(([v, l]) => h("option", { value: v, selected: v === mode }, l)));
    sync();
    const value = () => {
      const [hh, mm] = (hour.value || "03:30").split(":").map(Number);
      return { off: "", daily: `${mm} ${hh} * * *`, weekly: `${mm} ${hh} * * ${day.value}`, custom: cron.value.trim() }[mode];
    };
    return { sel, row, cronL, value };
  }

  const size = (n) => {
    const u = ["B", "KB", "MB", "GB", "TB"]; let i = 0;
    while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
    return i ? `${n.toFixed(1)} ${u[i]}` : `${n} B`;
  };
  const CLEAN_TRIGGER = { manual: "by hand", schedule: "on schedule", update: "after an update", assistant: "by the assistant" };

  // Image cleanup: removes images no container uses, weekly and after
  // updates, keeping the ones saved for a rollback.
  function cleanupCard(o, save, run) {
    const h = P.h, s = o.settings, c = o.cleanup;
    const pick = schedulePicker(s.cleanupSchedule, "Never");
    const after = h("input", { type: "checkbox", checked: s.cleanupAfterUpdate });
    const err = h("p", { class: "err" });
    const last = c
      ? h("div", { class: "up-hist" }, h("div", {},
          h("b", { class: c.error || (c.failed || []).length ? "failed" : "updated" }, c.error ? "Failed" : c.count ? `Freed ${c.freed >= 0 ? size(c.freed) : "space"}` : "Nothing to remove"),
          " · ", h("span", { class: "muted" }, `${when(c.time)}, ${CLEAN_TRIGGER[c.trigger] || c.trigger}`),
          c.removed && c.removed.length ? [" · ", h("a", { href: "#", onclick: (e) => { e.preventDefault(); P.modal(`Removed ${when(c.time)}`, c.removed.join("\n") + (c.count > c.removed.length ? `\n… and ${c.count - c.removed.length} more` : "")); } }, "images")] : null,
          h("div", { class: "muted" }, c.text)))
      : h("p", { class: "muted" }, "Not run yet.");
    return h("div", { class: "up-card", id: "image-cleanup" }, h("h3", {}, "Image cleanup"),
      h("p", { class: "hint", style: "margin:0" }, "Updates leave the old images behind. Procyon removes images that no container uses, but keeps the ones saved for rolling back an update. Volumes and app data are never touched."),
      h("label", { class: "up-switch hint" }, after, "Remove unused images after an update succeeds"),
      h("label", { class: "hint" }, "Scheduled cleanup", pick.sel), pick.row, pick.cronL,
      h("div", { class: "hint" }, s.cleanupSchedule && !zero(o.nextCleanup) ? `Next cleanup ${when(o.nextCleanup)}.` : "No scheduled cleanup."),
      h("div", {}, h("div", { class: "hint", style: "margin-bottom:4px" }, "Last cleanup"), last),
      err,
      h("div", { style: "display:flex;gap:8px;flex-wrap:wrap" },
        h("button", { class: "btn primary", onclick: async (e) => {
          err.textContent = ""; e.target.disabled = true;
          try { await save({ ...s, cleanupSchedule: pick.value(), cleanupAfterUpdate: after.checked }); P.route(); }
          catch (ex) { err.textContent = ex.message; }
          e.target.disabled = false;
        } }, "Save"),
        h("button", { class: "btn", disabled: o.cleaning || o.batch, onclick: (e) => {
          if (!confirm("Remove every image that no container uses? Images kept for rolling back an update stay. Apps and their data are not touched.")) return;
          run(e.target, "Cleaning up…", async () => { const r = await P.api("POST", "/updates/cleanup"); P.toast(r.text); });
        } }, o.cleaning ? "Cleaning up…" : "Clean up now")));
  }

  async function historyCard() {
    const h = P.h;
    let list = [];
    try { list = await P.api("GET", "/updates/history"); } catch { /* shown empty */ }
    const show = (r) => h("div", {}, h("b", { class: r.outcome }, OUTCOME[r.outcome] || r.outcome), " · ", r.app, " · ",
      h("span", { class: "muted" }, `${when(r.time)}, ${TRIGGER[r.trigger] || r.trigger}`),
      r.output ? [" · ", h("a", { href: "#", onclick: (e) => { e.preventDefault(); P.modal(`${r.app} · ${when(r.time)}`, r.output); } }, "output")] : null,
      h("div", { class: "muted" }, r.text));
    return h("div", { class: "up-card" }, h("h3", {}, "History"),
      list.length ? h("div", { class: "up-hist" }, list.slice(0, 15).map(show)) : h("p", { class: "muted" }, "No updates yet."));
  }
})();
