"use strict";
// backups module: scheduled, encrypted backups with restic. Backup jobs
// (folders, schedule, retention, apps to stop), repositories (local disk,
// SMB, rclone cloud remotes, SFTP, S3, B2, REST), snapshots, browse and
// restore. Backend: internal/backups. Text goes through h()/textContent.
(() => {
  const P = window.Procyon;

  const css = `
.bk-bar{display:flex;gap:10px;align-items:center;flex-wrap:wrap;margin-bottom:14px}.bk-bar .tabs{margin:0}
.bk-search{max-width:280px;margin-left:auto}
.bk-banner{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--amber);border-radius:10px;padding:10px 14px;margin-bottom:16px}
.bk-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden}
.bk-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.bk-table td{padding:11px 12px;border-bottom:1px solid var(--line);vertical-align:middle}
.bk-table tr:last-child td{border-bottom:0}.bk-table td.act{text-align:right;white-space:nowrap;position:relative}
.bk-table .sub{font-size:12px;color:var(--muted);margin-top:2px}.bk-table .mono{font-family:ui-monospace,monospace;font-size:12px;overflow-wrap:anywhere}
.bk-dot{width:10px;height:10px;border-radius:50%;display:inline-block;background:var(--line)}
.bk-dot.ok{background:var(--green)}.bk-dot.warning{background:var(--amber)}.bk-dot.failed,.bk-dot.canceled{background:var(--red)}
.bk-dot.running{background:var(--indigo);box-shadow:0 0 0 0 #6366f1aa;animation:bk-pulse 1.4s infinite}
@keyframes bk-pulse{70%{box-shadow:0 0 0 7px #6366f100}100%{box-shadow:0 0 0 0 #6366f100}}
.bk-prog{height:5px;background:var(--panel2);border-radius:3px;overflow:hidden;margin-top:6px;max-width:220px}.bk-prog i{display:block;height:100%;background:var(--grad);transition:width .4s}
.bk-pw{display:inline-flex;gap:4px;align-items:center;font-family:ui-monospace,monospace;font-size:12px}
.bk-icon{background:none;border:0;color:var(--muted);cursor:pointer;padding:3px 5px;border-radius:6px;font:inherit}.bk-icon:hover{color:var(--text);background:var(--panel2)}
.bk-menu{position:absolute;right:12px;top:calc(100% - 6px);z-index:5;background:var(--panel2);border:1px solid var(--line);border-radius:10px;padding:5px;display:grid;min-width:190px;box-shadow:0 10px 30px #0008;text-align:left}
.bk-menu button{background:none;border:0;color:var(--text);text-align:left;padding:8px 10px;border-radius:6px;cursor:pointer;font:inherit}
.bk-menu button:hover{background:var(--sel)}.bk-menu button.danger{color:var(--red)}.bk-menu hr{border:0;border-top:1px solid var(--line);margin:4px 0}
.bk-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(720px,95vw)}
.bk-dlg.wide{width:min(980px,96vw)}
.bk-dlg::backdrop{background:#000a}.bk-dlg form{padding:18px;display:grid;gap:14px}.bk-dlg h3{margin:0}
.bk-dlg fieldset{border:1px solid var(--line);border-radius:10px;padding:12px;display:grid;gap:10px;margin:0}
.bk-dlg legend{color:var(--muted);font-size:12px;text-transform:uppercase;letter-spacing:.06em;padding:0 6px}
.bk-row{display:flex;gap:6px;align-items:center}.bk-row input,.bk-row select{flex:1}
.bk-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(110px,1fr));gap:8px}
.bk-chips{display:flex;flex-wrap:wrap;gap:6px}.bk-chips label{border:1px solid var(--line);border-radius:99px;padding:4px 10px;cursor:pointer;display:flex;gap:6px;align-items:center;font-size:13px}
.bk-chips input{width:auto;margin:0}.bk-chips label:has(input:checked){border-color:var(--indigo);background:var(--sel)}
.bk-files{max-height:50vh;overflow:auto;border:1px solid var(--line);border-radius:10px}
.bk-files .bk-table{border:0;border-radius:0}.bk-files td{padding:7px 10px}
.bk-crumbs{display:flex;flex-wrap:wrap;gap:4px;align-items:center;font-size:13px}.bk-crumbs a{cursor:pointer}
.bk-link{background:none;border:0;color:var(--mint);cursor:pointer;padding:0;font:inherit;text-align:left}
.bk-chk{display:flex;gap:8px;align-items:center}.bk-chk input{width:auto}
@media(max-width:860px){.bk-table .hide-sm{display:none}.bk-search{max-width:none;margin-left:0}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const enc = encodeURIComponent;
  const STATUS = { ok: "Succeeded", warning: "Finished with warnings", failed: "Failed", canceled: "Canceled" };
  const WEEKDAYS = ["Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"];
  const DEFAULT_KEEP = { daily: 7, weekly: 4, monthly: 6 };
  let tab = "jobs", query = "", poll = null;

  const ago = (t) => {
    const s = Math.round((Date.now() - new Date(t)) / 1000);
    if (s < 60) return "just now";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    if (s < 86400) return Math.round(s / 3600) + " h ago";
    return Math.round(s / 86400) + " d ago";
  };
  const when = (t) => new Date(t).toLocaleString([], { dateStyle: "medium", timeStyle: "short" });
  const dur = (a, b) => { const s = Math.max(0, Math.round((new Date(b) - new Date(a)) / 1000)); return s < 60 ? s + "s" : s < 3600 ? Math.round(s / 60) + " min" : (s / 3600).toFixed(1) + " h"; };

  function dialog(title, build, onSubmit, submitLabel = "Save", wide = false) {
    const h = P.h;
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn primary", type: "submit" }, submitLabel);
    const dlg = h("dialog", { class: "bk-dlg" + (wide ? " wide" : ""), onclose: () => dlg.remove() });
    const form = h("form", { method: "dialog", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = ""; btn.disabled = true;
      try { if ((await onSubmit()) !== false) dlg.close(); } catch (ex) { err.textContent = ex.message; }
      btn.disabled = false;
    } });
    const body = h("div", { style: "display:grid;gap:14px" });
    body.append(...[].concat(build(dlg)).filter(Boolean));
    form.append(h("h3", {}, title), body, err,
      h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, onSubmit ? "Cancel" : "Close"), onSubmit ? btn : null));
    dlg.append(form);
    document.body.append(dlg);
    dlg.showModal();
    return { dlg, body, err };
  }
  const field = (label, input, hint) => P.h("label", { class: "hint", style: "display:grid;gap:4px" }, label, input, hint ? P.h("div", { class: "hint" }, hint) : null);

  // Password cell: dots, show/hide, copy. Fetched only when asked.
  function passwordCell(repoId) {
    const h = P.h;
    let shown = null;
    const text = h("span", {}, "••••••••");
    const get = async () => (await P.api("GET", `/backups/repos/${enc(repoId)}/password`)).password;
    return h("span", { class: "bk-pw" }, text,
      h("button", { class: "bk-icon", type: "button", title: "Show or hide the encryption password", onclick: async () => {
        try { shown = shown === null ? await get() : null; text.textContent = shown === null ? "••••••••" : shown; } catch (ex) { P.toast(ex.message, true); }
      } }, "👁"),
      h("button", { class: "bk-icon", type: "button", title: "Copy the encryption password", onclick: async () => {
        try { await navigator.clipboard.writeText(await get()); P.toast("Password copied. Keep it somewhere safe."); } catch (ex) { P.toast(ex.message || "Couldn't copy", true); }
      } }, "⧉"));
  }

  function menu(anchorCell, items) {
    const h = P.h;
    document.querySelectorAll(".bk-menu").forEach((m) => m.remove());
    const m = h("div", { class: "bk-menu", role: "menu" }, items.filter(Boolean).map((it) => it === "-" ? h("hr") :
      h("button", { type: "button", class: it.danger ? "danger" : "", disabled: it.disabled, onclick: () => { m.remove(); it.run(); } }, it.label)));
    anchorCell.append(m);
    setTimeout(() => document.addEventListener("click", function close(e) {
      if (!m.contains(e.target)) { m.remove(); document.removeEventListener("click", close); }
    }), 0);
  }

  // ---------- schedule builder ----------
  function parseCron(expr) {
    const f = (expr || "").trim().split(/\s+/);
    const s = { mode: "manual", time: "03:00", minute: 0, dow: 0, dom: 1, cron: expr || "" };
    if (!expr) return s;
    const num = (v) => /^\d+$/.test(v);
    if (f.length === 5 && num(f[0])) {
      const hhmm = num(f[1]) ? String(f[1]).padStart(2, "0") + ":" + String(f[0]).padStart(2, "0") : null;
      if (f[1] === "*" && f[2] === "*" && f[3] === "*" && f[4] === "*") return { ...s, mode: "hourly", minute: +f[0] };
      if (hhmm && f[2] === "*" && f[3] === "*" && f[4] === "*") return { ...s, mode: "daily", time: hhmm };
      if (hhmm && f[2] === "*" && f[3] === "*" && num(f[4])) return { ...s, mode: "weekly", time: hhmm, dow: +f[4] % 7 };
      if (hhmm && num(f[2]) && f[3] === "*" && f[4] === "*") return { ...s, mode: "monthly", time: hhmm, dom: +f[2] };
    }
    return { ...s, mode: "custom" };
  }
  function toCron(s) {
    const [hh, mm] = (s.time || "03:00").split(":").map((x) => +x);
    switch (s.mode) {
      case "hourly": return `${+s.minute || 0} * * * *`;
      case "daily": return `${mm} ${hh} * * *`;
      case "weekly": return `${mm} ${hh} * * ${s.dow}`;
      case "monthly": return `${mm} ${hh} ${s.dom} * *`;
      case "custom": return s.cron.trim();
    }
    return "";
  }
  function scheduleEditor(job) {
    const h = P.h;
    const s = parseCron(job.schedule);
    const box = h("div", { style: "display:grid;gap:8px" });
    const draw = () => {
      job.schedule = toCron(s);
      const time = () => h("input", { type: "time", value: s.time, required: true, onchange: (e) => { s.time = e.target.value; job.schedule = toCron(s); } });
      const extra = {
        manual: [h("div", { class: "hint" }, "Runs only when you press Run now.")],
        hourly: [field("At minute", h("input", { type: "number", min: 0, max: 59, value: s.minute, onchange: (e) => { s.minute = e.target.value; job.schedule = toCron(s); } }))],
        daily: [field("At", time())],
        weekly: [h("div", { class: "bk-row" }, field("On", h("select", { onchange: (e) => { s.dow = +e.target.value; job.schedule = toCron(s); } },
          WEEKDAYS.map((d, i) => { const o = h("option", { value: i }, d); o.selected = i === s.dow; return o; }))), field("At", time()))],
        monthly: [h("div", { class: "bk-row" }, field("On day", h("input", { type: "number", min: 1, max: 28, value: s.dom, onchange: (e) => { s.dom = +e.target.value; job.schedule = toCron(s); } })), field("At", time()))],
        custom: [field("Cron expression", h("input", { value: s.cron, placeholder: "0 3 * * *", class: "mono", oninput: (e) => { s.cron = e.target.value; job.schedule = toCron(s); } }),
          "minute hour day month weekday, in the server's time zone. Example: 30 2 * * 1-5 = weekdays at 02:30.")],
      }[s.mode];
      box.replaceChildren(
        h("div", { class: "bk-chips" }, [["manual", "Manual"], ["hourly", "Hourly"], ["daily", "Daily"], ["weekly", "Weekly"], ["monthly", "Monthly"], ["custom", "Custom"]].map(([v, l]) =>
          h("label", {}, h("input", { type: "radio", name: "bk-sched", checked: s.mode === v, onchange: () => { if (s.mode !== "custom" && v === "custom") s.cron = toCron(s); s.mode = v; draw(); } }), l))),
        ...extra);
    };
    draw();
    return box;
  }

  // ---------- job dialog ----------
  async function jobDialog(ov, existing, reload) {
    const h = P.h;
    if (!ov.repositories.length) { P.toast("Add a repository first: that's where backups are stored."); repoDialog(ov, null, reload); return; }
    let appList = [];
    try { appList = await P.api("GET", "/apps"); } catch { /* Docker down: no apps to pick */ }
    const j = existing ? structuredClone(existing) : { name: "", repository: ov.repositories[0].id, sources: [""], excludes: [], apps: [], schedule: "0 3 * * *", retention: { ...DEFAULT_KEEP } };
    j.sources = j.sources && j.sources.length ? [...j.sources] : [""];
    j.apps ||= []; j.retention ||= {};
    const srcBox = h("div", { style: "display:grid;gap:6px" });
    const drawSources = () => srcBox.replaceChildren(...j.sources.map((s, i) => h("div", { class: "bk-row" },
      h("input", { value: s, placeholder: "/srv/appdata", class: "mono", oninput: (e) => (j.sources[i] = e.target.value) }),
      h("button", { type: "button", class: "bk-icon", title: "Remove", onclick: () => { j.sources.splice(i, 1); if (!j.sources.length) j.sources.push(""); drawSources(); } }, "✕"))));
    drawSources();
    const appsBox = h("div", { class: "bk-chips" });
    const drawApps = () => appsBox.replaceChildren(...(appList.length ? appList.map((a) => h("label", { title: a.state },
      h("input", { type: "checkbox", checked: j.apps.includes(a.name), onchange: (e) => { j.apps = e.target.checked ? [...j.apps, a.name] : j.apps.filter((x) => x !== a.name); } }), a.title || a.name))
      : [h("span", { class: "hint" }, "No apps installed.")]));
    drawApps();
    const addApp = h("select", { onchange: (e) => {
      const a = appList.find((x) => x.name === e.target.value); e.target.value = "";
      if (!a) return;
      const paths = (a.volumes || []).map((v) => v.host).filter((p) => p && p.startsWith("/") && !p.startsWith("/dev") && !p.startsWith("/var/run") && !p.startsWith("/run"));
      j.sources = [...new Set([...j.sources.filter((s) => s.trim()), ...paths])];
      if (!j.sources.length) j.sources = [""];
      if (!j.apps.includes(a.name)) j.apps.push(a.name);
      if (!j.name) { j.name = (a.title || a.name); nameInput.value = j.name; }
      drawSources(); drawApps();
      P.toast(paths.length ? `Added ${paths.length} folder(s) of ${a.title || a.name}` : `${a.title || a.name} has no host folders to add (stack apps: add them by hand)`);
    } }, h("option", { value: "" }, "+ Add an app's data…"), appList.map((a) => h("option", { value: a.name }, a.title || a.name)));
    const nameInput = h("input", { required: true, value: j.name, maxlength: 64, placeholder: "App data", oninput: (e) => (j.name = e.target.value) });
    const keep = (k, label) => field(label, h("input", { type: "number", min: 0, value: j.retention[k] || "", placeholder: "0", oninput: (e) => (j.retention[k] = +e.target.value || 0) }));
    dialog(existing ? "Edit backup " + existing.name : "New backup", () => [
      field("Name", nameInput),
      field("Repository", h("select", { onchange: (e) => (j.repository = e.target.value) }, ov.repositories.map((r) => {
        const o = h("option", { value: r.id }, `${r.name}  (${r.location})`); o.selected = r.id === j.repository; return o;
      })), "Where the backup is stored. Manage these on the Repositories tab."),
      h("fieldset", {}, h("legend", {}, "Folders to back up"), srcBox,
        h("div", { class: "bk-row" }, h("button", { type: "button", class: "btn sm", onclick: () => { j.sources.push(""); drawSources(); } }, "+ Add folder"), appList.length ? addApp : null)),
      h("fieldset", {}, h("legend", {}, "Stop these apps while backing up"), appsBox,
        h("div", { class: "hint" }, "Databases are only safe to copy while stopped. Apps that were running are started again right after, even if the backup fails.")),
      h("fieldset", {}, h("legend", {}, "Schedule"), scheduleEditor(j)),
      h("fieldset", {}, h("legend", {}, "Keep"),
        h("div", { class: "bk-grid" }, keep("last", "Last"), keep("daily", "Daily"), keep("weekly", "Weekly"), keep("monthly", "Monthly"), keep("yearly", "Yearly")),
        h("div", { class: "hint" }, "Old snapshots beyond these are removed after each backup. All zero keeps everything. Default: 7 daily, 4 weekly, 6 monthly.")),
      h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Exclude files"),
        field("", h("textarea", { rows: 4, class: "mono", placeholder: "*.tmp\n/srv/appdata/plex/Library/Application Support/Plex Media Server/Cache", oninput: (e) => (j.excludes = e.target.value.split("\n")) }, (j.excludes || []).join("\n")),
          "One restic pattern per line. Folders with a CACHEDIR.TAG file are always skipped.")),
    ], async () => {
      const body = { ...j, sources: j.sources.map((s) => s.trim()).filter(Boolean) };
      await P.api(existing ? "PUT" : "POST", existing ? "/backups/jobs/" + enc(existing.id) : "/backups/jobs", body);
      P.toast(existing ? `Backup ${j.name} saved` : `Backup ${j.name} created`); reload();
    }, existing ? "Save" : "Create backup");
  }

  // ---------- repository dialog ----------
  function repoDialog(ov, existing, reload) {
    const h = P.h;
    const r = existing ? structuredClone(existing) : { name: "", type: "local", path: "", password: "", env: {} };
    r.env ||= {};
    let pwVisible = !existing;
    const typeBox = h("div", { style: "display:grid;gap:10px" });
    const pwInput = h("input", { type: pwVisible ? "text" : "password", class: "mono", autocomplete: "new-password", minlength: existing ? null : 8,
      placeholder: existing ? "Unchanged" : "", oninput: (e) => (r.password = e.target.value) });
    const gen = async () => { r.password = (await P.api("GET", "/backups/password")).password; pwInput.value = r.password; pwInput.type = "text"; };
    if (!existing) gen();
    const drawType = () => {
      const t = ov.types.find((x) => x.type === r.type) || ov.types[0];
      const remotes = r.type === "rclone" ? (ov.tools.rcloneRemotes || []) : [];
      typeBox.replaceChildren(...[
        field("Location", h("input", { required: true, class: "mono", value: r.path, placeholder: t.placeholder, list: "bk-remotes", oninput: (e) => (r.path = e.target.value) }), t.hint),
        r.type === "rclone" ? h("div", { class: "hint" }, remotes.length ? "Your rclone remotes: " + remotes.join(" ") : "No rclone remotes yet. ",
          h("a", { href: "#/terminal" }, "Open the Terminal"), " and run ", h("code", {}, "rclone config"), " to connect Dropbox, Google Drive, OneDrive and others.") : null,
        h("datalist", { id: "bk-remotes" }, remotes.map((x) => h("option", { value: x }))),
        ...(t.env || []).map((k) => field(k.label + (k.optional ? " (optional)" : ""),
          h("input", { type: k.secret ? "password" : "text", value: r.env[k.key] || "", required: !k.optional, autocomplete: "off", oninput: (e) => (r.env[k.key] = e.target.value) })))].filter(Boolean));
    };
    drawType();
    dialog(existing ? "Edit repository " + existing.name : "Add repository", () => [
      field("Name", h("input", { required: true, value: r.name, maxlength: 64, placeholder: "USB disk", oninput: (e) => (r.name = e.target.value) })),
      field("Type", h("select", { disabled: !!existing, onchange: (e) => { r.type = e.target.value; r.env = {}; drawType(); } }, ov.types.map((t) => {
        const o = h("option", { value: t.type }, t.label); o.selected = t.type === r.type; return o;
      }))),
      typeBox,
      field("Encryption password", h("div", { class: "bk-row" }, pwInput,
        h("button", { type: "button", class: "btn sm", onclick: () => (pwInput.type = pwInput.type === "password" ? "text" : "password") }, "Show"),
        existing ? null : h("button", { type: "button", class: "btn sm", onclick: gen }, "Generate")),
        existing ? "Leave blank to keep it. Changing it here doesn't re-encrypt the repository: only enter the password it already has."
          : "Everything is encrypted with this. Save it somewhere safe (a password manager): without it, nobody can restore these backups. To use an existing restic repository, enter its password."),
    ], async () => {
      const res = await P.api(existing ? "PUT" : "POST", existing ? "/backups/repos/" + enc(existing.id) : "/backups/repos", r);
      P.toast(res.initialized ? `Repository ${r.name} created` : `Repository ${r.name} connected`); reload();
    }, existing ? "Save" : "Add repository");
  }

  // ---------- snapshots, browse and restore ----------
  async function snapshotsDialog(ov, { repo, job }) {
    const h = P.h;
    const title = job ? `Restore from ${job.name}` : `Snapshots in ${repo.name}`;
    const { dlg, body } = dialog(title, () => [h("p", { class: "muted" }, "Loading snapshots…")], null, "", true);
    const repoId = job ? job.repository : repo.id;
    let snaps;
    try { snaps = await P.api("GET", job ? `/backups/jobs/${enc(job.id)}/snapshots` : `/backups/repos/${enc(repo.id)}/snapshots`); }
    catch (ex) { body.replaceChildren(h("p", { class: "err" }, ex.message)); return; }
    const list = () => body.replaceChildren(
      snaps.length ? h("div", { class: "bk-files" }, h("table", { class: "bk-table" },
        h("thead", {}, h("tr", {}, h("th", {}, "Time"), h("th", {}, "ID"), job ? null : h("th", {}, "Backup"), h("th", { class: "hide-sm" }, "Folders"), h("th", { class: "act" }, ""))),
        h("tbody", {}, snaps.map((s) => h("tr", {},
          h("td", {}, when(s.time), h("div", { class: "sub" }, ago(s.time))),
          h("td", { class: "mono" }, s.short_id),
          job ? null : h("td", {}, s.job || h("span", { class: "muted" }, "Other")),
          h("td", { class: "hide-sm mono" }, s.paths.join(", ")),
          h("td", { class: "act" }, h("button", { class: "btn sm", type: "button", onclick: () => browse(s, s.paths.length === 1 ? s.paths[0] : "/") }, "Browse"), " ",
            h("button", { class: "btn sm primary", type: "button", onclick: () => restoreForm(s, []) }, "Restore all")))))))
        : h("div", { class: "empty" }, job ? "No snapshots yet. Run the backup to make the first one." : "This repository has no snapshots yet."));

    let sel = new Set();
    async function browse(s, path) {
      body.replaceChildren(h("p", { class: "muted" }, "Loading " + path + "…"));
      let entries;
      try { entries = await P.api("GET", `/backups/repos/${enc(repoId)}/snapshots/${enc(s.id)}/ls?path=${enc(path)}`); }
      catch (ex) { body.replaceChildren(h("p", { class: "err" }, ex.message), h("button", { class: "btn", type: "button", onclick: list }, "Back")); return; }
      const parts = path.split("/").filter(Boolean);
      const count = h("span", { class: "muted" });
      const restoreSel = h("button", { class: "btn primary", type: "button", onclick: () => restoreForm(s, [...sel]) });
      const upd = () => { count.textContent = sel.size ? `${sel.size} selected` : ""; restoreSel.textContent = sel.size ? "Restore selected" : "Restore this folder"; };
      restoreSel.onclick = () => restoreForm(s, sel.size ? [...sel] : path === "/" ? [] : [path]);
      upd();
      body.replaceChildren(
        h("div", { class: "bk-row", style: "justify-content:space-between" },
          h("div", { class: "bk-crumbs" }, h("button", { class: "bk-link", type: "button", onclick: () => { sel = new Set(); list(); } }, "Snapshots"), " › ",
            h("span", { class: "mono" }, s.short_id), " ",
            h("button", { class: "bk-link mono", type: "button", onclick: () => browse(s, "/") }, "/"),
            parts.flatMap((p, i) => [h("button", { class: "bk-link mono", type: "button", onclick: () => browse(s, "/" + parts.slice(0, i + 1).join("/")) }, p), i < parts.length - 1 ? h("span", { class: "muted" }, "/") : null])),
          count),
        h("div", { class: "bk-files" }, entries.length ? h("table", { class: "bk-table" }, h("tbody", {},
          path !== "/" ? h("tr", {}, h("td", {}), h("td", {}, h("button", { class: "bk-link", type: "button", onclick: () => browse(s, "/" + parts.slice(0, -1).join("/")) }, "↰ ..")), h("td", {}), h("td", { class: "hide-sm" })) : null,
          entries.map((e) => h("tr", {},
            h("td", { style: "width:28px" }, h("input", { type: "checkbox", style: "width:auto", checked: sel.has(e.path), onchange: (ev) => { ev.target.checked ? sel.add(e.path) : sel.delete(e.path); upd(); } })),
            h("td", {}, e.type === "dir" ? h("button", { class: "bk-link", type: "button", onclick: () => browse(s, e.path) }, "📁 " + e.name) : h("span", {}, "📄 " + e.name)),
            h("td", { class: "muted" }, e.type === "dir" ? "" : P.fmtBytes(e.size)),
            h("td", { class: "hide-sm muted" }, e.mtime ? when(e.mtime) : "")))))
          : h("div", { class: "empty" }, "Empty folder")),
        h("div", { class: "foot" }, restoreSel));
    }

    function restoreForm(s, paths) {
      const stamp = new Date(s.time).toISOString().slice(0, 16).replace(/[:T]/g, "-");
      const base = ((job && job.name) || s.job || "restore").toLowerCase().replace(/[^a-z0-9_.-]+/g, "-");
      const req = { snapshot: s.id, paths, target: `/srv/restore/${base}-${stamp}`, job: job ? job.id : s.jobId || "" };
      let inPlace = false;
      const target = h("input", { class: "mono", value: req.target, oninput: (e) => (req.target = e.target.value) });
      const appsNote = job && job.apps && job.apps.length ? ` ${job.apps.join(", ")} will be stopped meanwhile and started again after.` : "";
      body.replaceChildren(
        h("p", {}, "Restore ", paths.length ? h("b", {}, paths.length === 1 ? paths[0] : `${paths.length} items`) : h("b", {}, "the whole snapshot"), ` from ${when(s.time)} (${s.short_id}).`),
        h("label", { class: "bk-chk" }, h("input", { type: "radio", name: "bk-target", checked: true, onchange: () => { inPlace = false; target.disabled = false; } }),
          h("span", {}, "Into a new folder (safe, nothing is overwritten)")),
        h("div", { style: "padding-left:26px;display:grid;gap:4px" }, target, h("div", { class: "hint" }, "The original folder structure is recreated inside it, e.g. ", h("code", {}, (req.target + (paths[0] || s.paths[0] || "")).replace(/\/+/g, "/")))),
        h("label", { class: "bk-chk" }, h("input", { type: "radio", name: "bk-target", onchange: () => { inPlace = true; target.disabled = true; } }),
          h("span", {}, "Back to the original location (overwrites changed files)." + appsNote)),
        h("div", { class: "hint" }, "Restoring never deletes files that aren't in the snapshot."),
        h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: list }, "Back"),
          h("button", { class: "btn primary", type: "button", onclick: async (e) => {
            const body2 = { ...req, target: inPlace ? "/" : req.target.trim() };
            if (inPlace && !confirm("Overwrite the current files with the versions from " + when(s.time) + "?")) return;
            e.target.disabled = true;
            try {
              await P.api("POST", `/backups/repos/${enc(repoId)}/restore`, body2);
              P.toast("Restore started"); dlg.close(); P.route();
            } catch (ex) { P.toast(ex.message, true); e.target.disabled = false; }
          } }, "Start restore")));
    }
    list();
  }

  // ---------- page ----------
  function progressCell(p) {
    const h = P.h;
    const pct = Math.round((p.percent || 0) * 100);
    const detail = p.totalBytes ? ` · ${P.fmtBytes(p.bytesDone)} of ${P.fmtBytes(p.totalBytes)}` : "";
    return h("div", {}, h("div", { class: "sub" }, `${p.kind === "restore" ? "Restoring" : "Running"}: ${p.phase}${p.phase === "backing up" || p.phase === "restoring" ? ` ${pct}%` : ""}${detail}`),
      h("div", { class: "bk-prog" }, h("i", { style: `width:${pct}%` })));
  }

  function lastRunText(j) {
    if (!j.last) return "Never run";
    const l = j.last;
    const what = l.kind === "restore" ? "Restore" : "Last backup";
    let s = `${what} ${ago(l.end)}: ${STATUS[l.status] || l.status}`;
    if (l.kind === "backup" && l.status !== "failed" && l.status !== "canceled") s += ` · ${P.fmtBytes(l.dataAdded)} added in ${dur(l.start, l.end)}`;
    return s;
  }

  async function page(view) {
    const h = P.h;
    clearTimeout(poll);
    const reload = () => page(view);
    let ov;
    try { ov = await P.api("GET", "/backups"); } catch (ex) { view.replaceChildren(h("p", { class: "err" }, ex.message)); return; }
    const banners = [];
    if (!ov.tools.restic) banners.push(["restic isn't installed, so backups can't run. Install it with: sudo apt install restic (re-running the Procyon installer does this too)."]);
    else if (!ov.tools.rclone && ov.repositories.some((r) => r.type === "rclone" || r.type === "smb")) banners.push(["rclone isn't installed, but a repository needs it. Install it with: sudo apt install rclone"]);

    const draw = () => {
      const q = query.toLowerCase();
      const jobs = ov.jobs.filter((j) => !q || [j.name, j.repositoryName, j.location, ...j.sources].join(" ").toLowerCase().includes(q));
      const repos = ov.repositories.filter((r) => !q || [r.name, r.type, r.location].join(" ").toLowerCase().includes(q));
      const act = async (fn, okMsg) => { try { await fn(); if (okMsg) P.toast(okMsg); } catch (ex) { P.toast(ex.message, true); } reload(); };

      const jobRow = (j) => {
        const state = j.running ? "running" : j.last ? j.last.status : "";
        const actCell = h("td", { class: "act" });
        actCell.append(
          j.running ? h("button", { class: "btn sm", onclick: () => act(() => P.api("POST", `/backups/jobs/${enc(j.id)}/cancel`), "Canceling…") }, "Cancel")
            : h("button", { class: "btn sm", disabled: !ov.tools.restic, onclick: () => act(() => P.api("POST", `/backups/jobs/${enc(j.id)}/run`), `Backup ${j.name} started`) }, "Run now"),
          " ",
          h("button", { class: "bk-icon", title: "More", "aria-haspopup": "menu", onclick: (e) => { e.stopPropagation(); menu(actCell, [
            { label: "Edit", run: () => jobDialog(ov, j, reload) },
            { label: "Snapshots and restore", run: () => snapshotsDialog(ov, { job: j }) },
            { label: "View log", run: async () => P.modal(`Log: ${j.name}`, await P.api("GET", `/backups/jobs/${enc(j.id)}/log`)) },
            j.schedule ? { label: j.paused ? "Resume schedule" : "Pause schedule", run: () => act(() => P.api("POST", `/backups/jobs/${enc(j.id)}/pause`, { paused: !j.paused }), j.paused ? "Schedule resumed" : "Schedule paused") } : null,
            "-",
            { label: "Delete", danger: true, disabled: !!j.running, run: () => { if (confirm(`Delete backup ${j.name}? Its snapshots stay in ${j.repositoryName} and can still be restored from the Repositories tab.`)) act(() => P.api("DELETE", "/backups/jobs/" + enc(j.id)), `Backup ${j.name} deleted`); } },
          ]); } }, "⋯"));
        return h("tr", {},
          h("td", { style: "width:20px" }, h("span", { class: "bk-dot " + state, title: j.running ? "Running" : STATUS[state] || "Never run" })),
          h("td", {}, h("div", {}, j.name), j.running ? progressCell(j.running) : h("div", { class: "sub", title: j.last && j.last.error ? j.last.error : "" }, lastRunText(j)),
            !j.running && j.last && j.last.error ? h("div", { class: "sub", style: "color:var(--red)" }, j.last.error.split("\n")[0]) : null),
          h("td", { class: "hide-sm" }, j.sources.map((s) => h("div", { class: "mono" }, s)), j.apps && j.apps.length ? h("div", { class: "sub" }, "Stops: " + j.apps.join(", ")) : null),
          h("td", { class: "hide-sm" }, h("div", {}, j.repositoryName), h("div", { class: "sub mono" }, j.location)),
          h("td", {}, h("div", {}, j.paused ? h("span", { class: "pill missing" }, "Paused") : null, j.paused ? " " : null, j.scheduleText),
            j.next && !j.paused && j.schedule ? h("div", { class: "sub" }, "Next: " + when(j.next)) : null),
          h("td", { class: "hide-sm" }, passwordCell(j.repository)),
          actCell);
      };

      const repoRow = (r) => {
        const actCell = h("td", { class: "act" });
        actCell.append(
          r.running ? h("button", { class: "btn sm", onclick: () => act(() => P.api("POST", `/backups/repos/${enc(r.id)}/cancel`), "Canceling…") }, "Cancel restore")
            : h("button", { class: "btn sm", disabled: !ov.tools.restic, onclick: () => snapshotsDialog(ov, { repo: r }) }, "Snapshots"), " ",
          h("button", { class: "bk-icon", title: "More", onclick: (e) => { e.stopPropagation(); menu(actCell, [
            { label: "Edit", run: () => repoDialog(ov, r, reload) },
            "-",
            { label: "Remove from Procyon", danger: true, run: () => { if (confirm(`Remove repository ${r.name} from Procyon? The backups stored in it are not deleted, and you can add it again later with the same password.`)) act(() => P.api("DELETE", "/backups/repos/" + enc(r.id)), `Repository ${r.name} removed`); } },
          ]); } }, "⋯"));
        const t = ov.types.find((x) => x.type === r.type);
        return h("tr", {},
          h("td", {}, h("div", {}, r.name), r.running ? progressCell(r.running) : h("div", { class: "sub" }, r.jobs === 1 ? "1 backup" : `${r.jobs} backups`)),
          h("td", { class: "hide-sm" }, t ? t.label.split(" (")[0] : r.type),
          h("td", { class: "mono" }, r.location),
          h("td", { class: "hide-sm" }, passwordCell(r.id)),
          actCell);
      };

      const table = (cols, rows, empty) => rows.length
        ? h("table", { class: "bk-table" }, h("thead", {}, h("tr", {}, cols.map(([c, cls]) => h("th", { class: cls || "" }, c)))), h("tbody", {}, rows))
        : h("div", { class: "empty" }, empty);

      const search = h("input", { type: "search", class: "bk-search", placeholder: "Search…", value: query, oninput: (e) => { query = e.target.value; draw(); } });
      view.replaceChildren(
        h("div", { class: "head" }, h("h2", {}, "Backups"),
          h("div", {}, h("button", { class: "btn", onclick: reload }, "Refresh"), " ",
            tab === "jobs" ? h("button", { class: "btn primary", onclick: () => jobDialog(ov, null, reload) }, "New backup")
              : h("button", { class: "btn primary", onclick: () => repoDialog(ov, null, reload) }, "Add repository"))),
        ...banners.map((b) => h("div", { class: "bk-banner" }, b)),
        h("div", { class: "bk-bar" },
          h("div", { class: "tabs" }, [["jobs", `Backups (${ov.jobs.length})`], ["repos", `Repositories (${ov.repositories.length})`]].map(([k, l]) =>
            h("button", { class: "btn sm" + (tab === k ? " on" : ""), onclick: () => { tab = k; draw(); } }, l))),
          search),
        tab === "jobs"
          ? table([[""], ["Name"], ["Folders", "hide-sm"], ["Repository", "hide-sm"], ["Schedule"], ["Password", "hide-sm"], ["", "act"]], jobs.map(jobRow),
            q ? "No backups match." : ov.repositories.length ? "No backups yet. Create one to save folders or app data on a schedule." : "No backups yet. Start by adding a repository (a USB disk, a NAS share or a cloud remote), then create a backup.")
          : table([["Name"], ["Type", "hide-sm"], ["Location"], ["Password", "hide-sm"], ["", "act"]], repos.map(repoRow),
            q ? "No repositories match." : "No repositories yet. A repository is where backups are stored: a local disk, an SMB share, a cloud remote, SFTP or S3."),
        h("p", { class: "hint", style: "margin-top:14px" }, "Backups are encrypted and deduplicated with restic. Keep each repository's password somewhere safe: without it the backups can't be restored."));
      if (search.value) { search.focus(); search.setSelectionRange(search.value.length, search.value.length); }

    };
    draw();

    // Refresh while something runs and this page is still shown. Wait while
    // a dialog or menu is open so it isn't redrawn under the user.
    if (ov.jobs.some((j) => j.running) || ov.repositories.some((r) => r.running)) {
      const tick = () => {
        if (!view.isConnected || !location.hash.startsWith("#/backups")) return;
        if (document.querySelector(".bk-dlg[open],.bk-menu")) { poll = setTimeout(tick, 3000); return; }
        reload();
      };
      poll = setTimeout(tick, 2500);
    }
  }

  P.pages.backups = page;
  P.nav.push({ page: "backups", label: "Backups", order: 35 });
})();
