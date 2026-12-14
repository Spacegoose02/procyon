"use strict";
// Files module: a web file manager for the server. Talks to /api/files/*.
// All text goes through h() (textContent), never innerHTML.
(() => {
  // Procyon.h flattens one level; flatten fully and drop empty kids here.
  const h = (tag, attrs, ...kids) => Procyon.h(tag, attrs, ...kids.flat(Infinity).filter((k) => k !== null && k !== undefined && k !== false));
  const api = (...a) => Procyon.api(...a);
  const toast = (...a) => Procyon.toast(...a);
  const fmtBytes = (n) => Procyon.fmtBytes(n);
  const enc = encodeURIComponent;
  const join = (dir, name) => (dir === "/" ? "" : dir) + "/" + name;
  const parent = (p) => p.replace(/\/[^/]*$/, "") || "/";
  const base = (p) => p.split("/").pop() || "/";
  const go = (p) => { location.hash = "#/files/" + enc(p); };
  const dl = (p) => "/api/files/download?path=" + enc(p);

  const st = {
    path: "/", data: null, sel: new Set(), places: null,
    hidden: localStorage.getItem("procyon.files.hidden") === "1",
    sort: "name", desc: false, filter: "",
    clip: null, // { mode: "copy" | "cut", paths: [] }
  };

  // ---------- styles (scoped to .fm, injected once) ----------
  const css = `
.fm{display:grid;grid-template-columns:190px 1fr;gap:16px;align-items:start}
.fm-side{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:8px;display:grid;gap:2px;position:sticky;top:12px}
.fm-side .k{font-size:11px;text-transform:uppercase;letter-spacing:.08em;color:var(--muted);padding:8px 8px 4px}
.fm-side a{color:var(--muted);text-decoration:none;padding:6px 8px;border-radius:6px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font-size:13px}
.fm-side a:hover,.fm-side a.on{color:var(--text);background:var(--panel2)}
.fm-main{min-width:0;display:grid;gap:10px}
.fm-bar{display:flex;flex-wrap:wrap;gap:6px;align-items:center}
.fm-bar .sp{flex:1}.fm-bar input[type=search]{max-width:200px;padding:5px 10px}
.fm-crumbs{display:flex;flex-wrap:wrap;align-items:center;gap:2px;font-size:15px}
.fm-crumbs a{color:var(--text);text-decoration:none;padding:2px 6px;border-radius:6px}.fm-crumbs a:hover{background:var(--panel2)}
.fm-crumbs .s{color:var(--muted)}.fm-crumbs .edit{margin-left:6px}
.fm-table{min-height:140px;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden;position:relative}
.fm-table table{width:100%;border-collapse:collapse;font-size:13px}
.fm-table th{text-align:left;font-weight:500;color:var(--muted);padding:8px 10px;border-bottom:1px solid var(--line);cursor:pointer;user-select:none;white-space:nowrap}
.fm-table td{padding:6px 10px;border-bottom:1px solid var(--line-soft);white-space:nowrap}
.fm-table tr:last-child td{border-bottom:0}
.fm-table tbody tr{cursor:default}.fm-table tbody tr:hover{background:var(--hover)}.fm-table tbody tr.sel{background:var(--sel)}
.fm-table td.name{width:100%;max-width:0;overflow:hidden;text-overflow:ellipsis}
.fm-table td.name a{color:var(--text);text-decoration:none}.fm-table td.name a:hover{color:var(--mint)}
.fm-table .ic{display:inline-block;width:20px;text-align:center;margin-right:6px}
.fm-table .tgt{color:var(--muted);margin-left:6px}.fm-table .mono{font-family:ui-monospace,Menlo,Consolas,monospace;font-size:12px;color:var(--muted)}
.fm-table input[type=checkbox]{width:auto;margin:0}
.fm-drop{position:absolute;inset:0;border:2px dashed var(--mint);border-radius:12px;background:var(--veil);display:grid;place-items:center;font-size:16px;z-index:2}
.fm-clip{background:var(--sel);border:1px solid var(--indigo);border-radius:8px;padding:6px 10px;display:flex;gap:8px;align-items:center;flex-wrap:wrap}
.fm-up{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:10px 14px;display:grid;gap:6px;font-size:12px}
.fm-up .r{display:grid;grid-template-columns:1fr 160px 70px;gap:10px;align-items:center}
.fm-up .r span:first-child{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.fm-dlg{background:var(--panel);color:var(--text);border:1px solid var(--line);border-radius:12px;padding:0;width:min(520px,94vw)}
.fm-dlg::backdrop{background:#000a}.fm-dlg form{display:grid;gap:12px;padding:18px}
.fm-dlg h3{margin:0}.fm-dlg .foot{margin-top:4px}
.fm-dlg.wide{width:min(1100px,96vw);height:min(88vh,900px)}.fm-dlg.wide form{height:100%;grid-template-rows:auto 1fr auto;box-sizing:border-box}
.fm-ed{font-family:ui-monospace,Menlo,Consolas,monospace;font-size:13px;line-height:1.5;resize:none;height:100%;white-space:pre;tab-size:4}
.fm-perm{display:grid;grid-template-columns:80px repeat(3,60px);gap:6px 10px;align-items:center}
.fm-perm input{width:auto}.fm-perm .hd{color:var(--muted);font-size:12px}
.fm-2{display:grid;grid-template-columns:1fr 1fr;gap:10px}
.fm-img{max-width:100%;max-height:70vh;display:block;margin:auto;border-radius:8px}
@media(max-width:760px){.fm{grid-template-columns:1fr}.fm-side{position:static}.fm-table .opt{display:none}}`;
  function injectCSS() {
    if (document.getElementById("fm-css")) return;
    const s = document.createElement("style"); s.id = "fm-css"; s.textContent = css; document.head.append(s);
  }

  // ---------- dialogs ----------
  // dialog(title, body, buttons) resolves to the clicked button's value, or null on cancel.
  function dialog(title, body, buttons = [["Cancel", null], ["OK", true, "primary"]], wide = false) {
    return new Promise((resolve) => {
      let result = null;
      const d = h("dialog", { class: "fm-dlg" + (wide ? " wide" : "") });
      const form = h("form", { method: "dialog", onsubmit: (e) => { e.preventDefault(); const b = e.submitter; result = b ? b._v : buttons.at(-1)[1]; if (b && b._check && !b._check()) return; d.close(); } },
        h("h3", {}, title), h("div", { style: wide ? "min-height:0" : "" }, body),
        h("div", { class: "foot" }, buttons.map(([label, v, cls, check]) => {
          const b = h("button", { class: "btn " + (cls || ""), type: v === null ? "button" : "submit" }, label);
          b._v = v; b._check = check; if (v === null) b.onclick = () => d.close();
          return b;
        })));
      d.append(form);
      d.addEventListener("close", () => { d.remove(); resolve(result); });
      d.addEventListener("cancel", (e) => { if (d._guard && !d._guard()) e.preventDefault(); });
      document.body.append(d);
      d.showModal();
      const first = d.querySelector("input:not([type=checkbox]),textarea");
      if (first) { first.focus(); if (first._selectTo) first.setSelectionRange(0, first._selectTo); }
    });
  }
  async function ask(title, label, value = "", selectTo) {
    const inp = h("input", { value, spellcheck: "false" });
    inp._selectTo = selectTo ?? value.length;
    const ok = await dialog(title, h("label", { class: "hint" }, label, inp));
    return ok ? inp.value.trim() : null;
  }
  const confirmDlg = (title, text, label = "OK", cls = "primary") => dialog(title, h("p", {}, text), [["Cancel", null], [label, true, cls]]);

  // ---------- page ----------
  async function filesPage(view, arg) {
    injectCSS();
    if (arg && arg.startsWith("/")) st.path = arg;
    else if (!st.visited) { const ad = (await places()).find((p) => p.kind === "appdata"); if (ad) st.path = ad.path; }
    st.visited = true;
    let data;
    try { data = await api("GET", "/files/list?path=" + enc(st.path)); }
    catch (e) {
      const up = parent(st.path);
      view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Files")), h("p", { class: "err" }, e.message),
        h("p", {}, h("a", { href: "#/files/" + enc(up) }, "Go to " + up)));
      return;
    }
    if (data.path !== st.path) history.replaceState(null, "", "#/files/" + enc(data.path));
    st.path = data.path; st.data = data; st.sel = new Set(data.select ? [data.select] : []);
    st.filter = "";
    view.replaceChildren(h("div", { class: "head" }, h("h2", {}, "Files")),
      h("div", { class: "fm" }, await sidebar(), h("div", { class: "fm-main", id: "fm-main" })));
    draw();
  }

  async function places() {
    if (!st.places) st.places = await api("GET", "/files/places");
    return st.places;
  }
  async function sidebar() {
    const ps = await places();
    const link = (p) => h("a", { href: "#/files/" + enc(p.path), title: p.path, class: st.path === p.path ? "on" : "" }, p.label);
    const disks = ps.filter((p) => p.kind === "disk");
    return h("nav", { class: "fm-side" },
      h("div", { class: "k" }, "Places"), ps.filter((p) => p.kind !== "disk").map(link),
      disks.length ? [h("div", { class: "k" }, "Disks"), disks.map(link)] : null);
  }

  function visible() {
    const f = st.filter.toLowerCase();
    const list = st.data.entries.filter((e) => (st.hidden || !e.name.startsWith(".")) && (!f || e.name.toLowerCase().includes(f)));
    const isDir = (e) => e.type === "dir" || !!e.linkDir;
    const key = { name: (e) => e.name.toLowerCase(), size: (e) => (isDir(e) ? -1 : e.size), modified: (e) => e.modTime, perms: (e) => e.perm, owner: (e) => e.owner }[st.sort];
    return list.sort((a, b) => (isDir(b) - isDir(a)) || ((key(a) > key(b)) - (key(a) < key(b))) * (st.desc ? -1 : 1));
  }
  const selected = () => st.data.entries.filter((e) => st.sel.has(e.name));
  const isDir = (e) => e.type === "dir" || !!e.linkDir;
  const icon = (e) => e.type === "link" ? (e.linkDir ? "📂" : "🔗") : e.type === "dir" ? "📁" : e.type === "other" ? "⚙️" : fileIcon(e.name);
  function fileIcon(n) {
    const x = (n.split(".").pop() || "").toLowerCase();
    if (/^(png|jpe?g|gif|webp|avif|bmp|svg|ico)$/.test(x)) return "🖼️";
    if (/^(mp4|mkv|avi|mov|webm|m4v|ts)$/.test(x)) return "🎞️";
    if (/^(mp3|flac|wav|ogg|m4a|aac|opus)$/.test(x)) return "🎵";
    if (/^(zip|tar|gz|tgz|xz|bz2|7z|rar|zst)$/.test(x)) return "📦";
    return "📄";
  }

  function draw() {
    const main = document.getElementById("fm-main");
    if (!main) return;
    const d = st.data, sel = selected(), one = sel.length === 1 ? sel[0] : null, w = d.writable;
    const b = (label, fn, on = true, cls = "", title) => h("button", { class: "btn sm " + cls, disabled: !on, onclick: fn, title }, label);

    // breadcrumbs
    const parts = d.path.split("/").filter(Boolean);
    const crumbs = h("div", { class: "fm-crumbs" }, h("a", { href: "#/files/" + enc("/") }, "/"),
      parts.map((p, i) => [i ? h("span", { class: "s" }, "/") : null, h("a", { href: "#/files/" + enc("/" + parts.slice(0, i + 1).join("/")) }, p)]),
      h("button", { class: "link edit", title: "Type a path", onclick: async () => { const p = await ask("Go to folder", "Path", d.path); if (p) go(p); } }, "✎"),
      d.real && d.real !== d.path ? h("span", { class: "hint", style: "margin-left:8px" }, "→ " + d.real) : null);

    const bar = h("div", { class: "fm-bar" },
      b("↑ Up", () => go(parent(d.path)), d.path !== "/"), b("Refresh", refresh),
      b("New folder", newFolder, w), b("New file", newFile, w),
      b("Upload", () => pick(false), w, "primary"), b("Upload folder", () => pick(true), w),
      h("span", { class: "sp" }),
      h("label", { class: "hint", style: "display:flex;gap:6px;align-items:center" },
        h("input", { type: "checkbox", style: "width:auto", checked: st.hidden, onchange: (e) => { st.hidden = e.target.checked; localStorage.setItem("procyon.files.hidden", st.hidden ? "1" : "0"); draw(); } }), "Hidden"),
      h("input", { type: "search", placeholder: "Filter…", value: st.filter, oninput: (e) => { st.filter = e.target.value; drawTable(); } }));

    const selBar = h("div", { class: "fm-bar" },
      h("span", { class: "hint" }, sel.length ? `${sel.length} selected` : "Nothing selected"),
      b(one && !isDir(one) ? "Edit" : "Open", () => open(one), !!one),
      one ? h("a", { class: "btn sm", href: dl(join(d.path, one.name)), download: "" }, isDir(one) ? "Download zip" : "Download") : b("Download", null, false),
      b("Rename", () => rename(one), !!one && w), b("Copy", () => clip("copy"), sel.length > 0), b("Cut", () => clip("cut"), sel.length > 0 && w),
      b("Permissions", () => perms(sel), sel.length > 0 && w), b("Delete", () => remove(sel), sel.length > 0 && w, "danger"));

    const clipBar = st.clip ? h("div", { class: "fm-clip" },
      h("span", {}, `${st.clip.paths.length} item${st.clip.paths.length > 1 ? "s" : ""} to ${st.clip.mode === "cut" ? "move" : "copy"}: `,
        h("span", { class: "hint" }, st.clip.paths.map(base).join(", ").slice(0, 120))),
      h("span", { class: "sp", style: "flex:1" }),
      b(st.clip.mode === "cut" ? "Move here" : "Paste here", paste, w, "primary"), b("Cancel", () => { st.clip = null; draw(); })) : null;

    main.replaceChildren(...[crumbs, bar, clipBar, selBar,
      h("div", { class: "fm-table", id: "fm-table", ondragenter: dragIn, ondragover: dragIn, ondragleave: dragOut, ondrop: drop }),
      h("div", { id: "fm-up" }),
      !w ? h("p", { class: "hint" }, "This folder is read-only here (system or Procyon-managed path).") : null].filter(Boolean));
    drawTable();
  }

  function drawTable() {
    const t = document.getElementById("fm-table");
    if (!t) return;
    const rows = visible(), d = st.data;
    const th = (key, label, cls = "") => h("th", { class: cls, onclick: () => { st.desc = st.sort === key ? !st.desc : false; st.sort = key; drawTable(); } },
      label + (st.sort === key ? (st.desc ? " ▾" : " ▴") : ""));
    const all = rows.length > 0 && rows.every((e) => st.sel.has(e.name));
    const tbody = h("tbody", {}, rows.map((e) => {
      const p = join(d.path, e.name);
      const tr = h("tr", { class: st.sel.has(e.name) ? "sel" : "", onclick: (ev) => { if (ev.target.closest("a,input")) return; toggle(e.name, !ev.ctrlKey && !ev.metaKey); }, ondblclick: () => open(e) },
        h("td", {}, h("input", { type: "checkbox", checked: st.sel.has(e.name), onchange: (ev) => { ev.target.checked ? st.sel.add(e.name) : st.sel.delete(e.name); draw(); } })),
        h("td", { class: "name", title: e.name },
          h("span", { class: "ic" }, icon(e)),
          h("a", { href: isDir(e) ? "#/files/" + enc(p) : "javascript:void 0", onclick: (ev) => { if (!isDir(e)) { ev.preventDefault(); open(e); } } }, e.name),
          e.target ? h("span", { class: "tgt" }, "→ " + e.target) : null),
        h("td", { class: "mono" }, isDir(e) ? "" : fmtBytes(e.size)),
        h("td", { class: "mono opt" }, new Date(e.modTime).toLocaleString([], { dateStyle: "short", timeStyle: "short" })),
        h("td", { class: "mono opt", title: e.perm }, e.mode),
        h("td", { class: "mono opt" }, `${e.owner}:${e.group}`));
      return tr;
    }));
    t.replaceChildren(h("table", {},
      h("thead", {}, h("tr", {},
        h("th", { style: "width:28px" }, h("input", { type: "checkbox", checked: all, onchange: (ev) => { rows.forEach((e) => ev.target.checked ? st.sel.add(e.name) : st.sel.delete(e.name)); draw(); } })),
        th("name", "Name"), th("size", "Size"), th("modified", "Modified", "opt"), th("perms", "Permissions", "opt"), th("owner", "Owner", "opt"))),
      rows.length ? tbody : h("tbody", {}, h("tr", {}, h("td", { colspan: 6, class: "hint", style: "text-align:center;padding:30px" },
        st.data.entries.length ? "No matches (hidden files are off)." : "Empty folder. Drop files here to upload.")))));
    if (st.sel.size === 1) { const r = t.querySelector("tr.sel"); if (r) r.scrollIntoView({ block: "nearest" }); }
  }

  function toggle(name, only) {
    if (only) { const was = st.sel.has(name) && st.sel.size === 1; st.sel = new Set(was ? [] : [name]); }
    else st.sel.has(name) ? st.sel.delete(name) : st.sel.add(name);
    draw();
  }

  async function refresh() {
    st.places = null;
    const keep = st.sel;
    st.data = await api("GET", "/files/list?path=" + enc(st.path));
    st.sel = new Set([...keep].filter((n) => st.data.entries.some((e) => e.name === n)));
    draw();
  }
  const run = async (fn, okMsg) => { try { await fn(); if (okMsg) toast(okMsg); } catch (e) { toast(e.message, true); } await refresh().catch(() => {}); };

  // ---------- actions ----------
  async function open(e) {
    if (!e) return;
    const p = join(st.path, e.name);
    if (isDir(e)) return go(p);
    if (/\.(png|jpe?g|gif|webp|avif|bmp|ico)$/i.test(e.name)) {
      return dialog(e.name, h("img", { class: "fm-img", src: dl(p) + "&inline=1", alt: e.name }),
        [["Close", null], ["Download", "dl"]], false).then((v) => { if (v === "dl") location.href = dl(p); });
    }
    let r;
    try { r = await api("GET", "/files/read?path=" + enc(p)); }
    catch (err) {
      const v = await dialog(e.name, h("p", {}, err.message), [["Close", null], ["Download", "dl", "primary"]]);
      if (v === "dl") location.href = dl(p);
      return;
    }
    editor(p, r);
  }

  function editor(p, r) {
    let saved = r.content, mod = r.modTime;
    const status = h("span", { class: "hint" }, r.writable ? "" : "Read-only (protected path)");
    const ta = h("textarea", { class: "fm-ed", spellcheck: "false", readonly: !r.writable, value: r.content,
      oninput: () => { status.textContent = ta.value !== saved ? "Unsaved changes" : ""; },
      onkeydown: (ev) => {
        if ((ev.ctrlKey || ev.metaKey) && ev.key === "s") { ev.preventDefault(); save(); }
        else if (ev.key === "Tab" && !ev.shiftKey && r.writable) { ev.preventDefault(); ta.setRangeText("\t", ta.selectionStart, ta.selectionEnd, "end"); ta.oninput(); }
      } });
    const save = async (force = false) => {
      if (!r.writable) return false;
      status.textContent = "Saving…";
      const q = `/api/files/write?path=${enc(p)}&overwrite=1` + (force ? "" : "&modTime=" + enc(mod));
      const res = await fetch(q, { method: "PUT", headers: { "X-Procyon": "1", "Content-Type": "text/plain" }, body: ta.value });
      const out = await res.json().catch(() => ({}));
      if (res.status === 409 && !force) {
        if (await confirmDlg("File changed on disk", "Someone else changed this file since you opened it. Overwrite their changes?", "Overwrite", "danger")) return save(true);
        status.textContent = "Not saved"; return false;
      }
      if (!res.ok) { status.textContent = ""; toast(out.error || res.statusText, true); return false; }
      saved = ta.value; mod = out.modTime; status.textContent = "Saved"; return true;
    };
    const dirty = () => ta.value !== saved;
    const leave = () => !dirty() || window.confirm("Discard unsaved changes?");
    const head = h("div", { style: "display:flex;gap:10px;align-items:center" }, h("span", { class: "mono", style: "color:var(--muted)" }, p), status);
    const p1 = dialog(base(p), h("div", { style: "display:grid;grid-template-rows:auto 1fr;gap:8px;height:100%" }, head, ta),
      [["Close", null, "", null], ...(r.writable ? [["Save", "save", "primary"]] : [])], true);
    const d = ta.closest("dialog");
    d._guard = leave;
    // Close button: guard unsaved changes. Save button: save and stay open.
    const [closeBtn, saveBtn] = d.querySelectorAll(".foot button");
    closeBtn.onclick = () => { if (leave()) d.close(); };
    if (saveBtn) saveBtn.onclick = (ev) => { ev.preventDefault(); save(); };
    p1.then(refresh);
  }

  async function newFolder() {
    const n = await ask("New folder", "Name", "");
    if (n) run(() => api("POST", "/files/mkdir", { path: join(st.path, n) }), `Created ${n}`);
  }
  async function newFile() {
    const n = await ask("New file", "Name", "");
    if (!n) return;
    try {
      await upload(join(st.path, n), new Blob([]), false);
      await refresh();
      const e = st.data.entries.find((x) => x.name === n);
      if (e) open(e);
    } catch (e) { toast(e.message, true); }
  }
  async function rename(e) {
    const dot = e.name.lastIndexOf(".");
    const n = await ask("Rename", "New name", e.name, !isDir(e) && dot > 0 ? dot : e.name.length);
    if (!n || n === e.name) return;
    st.sel = new Set([n]);
    run(() => api("POST", "/files/move", { from: join(st.path, e.name), to: join(st.path, n) }));
  }
  function clip(mode) {
    st.clip = { mode, paths: selected().map((e) => join(st.path, e.name)) };
    toast(`${st.clip.paths.length} item(s) ready. Open the destination folder and click ${mode === "cut" ? "Move here" : "Paste here"}.`);
    draw();
  }
  function freeName(name) {
    const names = new Set(st.data.entries.map((e) => e.name));
    if (!names.has(name)) return name;
    const m = name.match(/^(.+?)(\.[^.]*)?$/);
    for (let i = 2; ; i++) { const n = `${m[1]} (${i})${m[2] || ""}`; if (!names.has(n)) return n; }
  }
  async function paste() {
    const { mode, paths } = st.clip;
    const errs = [];
    for (const from of paths) {
      if (mode === "cut" && parent(from) === st.path) continue;
      const to = join(st.path, mode === "copy" ? freeName(base(from)) : base(from));
      try { await api("POST", mode === "cut" ? "/files/move" : "/files/copy", { from, to }); await refresh(); }
      catch (e) { errs.push(`${base(from)}: ${e.message}`); }
    }
    if (mode === "cut") st.clip = null;
    errs.length ? toast(errs.join("\n"), true) : toast(mode === "cut" ? "Moved" : "Copied");
    await refresh();
  }
  async function remove(sel) {
    const names = sel.map((e) => e.name);
    const dirs = sel.filter((e) => e.type === "dir").length;
    const ok = await confirmDlg("Delete " + (sel.length === 1 ? names[0] : sel.length + " items") + "?",
      (dirs ? "Folders are deleted with everything inside them. " : "") + "This can't be undone." + (sel.length > 1 ? "\n\n" + names.slice(0, 12).join(", ") + (names.length > 12 ? ", …" : "") : ""),
      "Delete", "danger");
    if (!ok) return;
    st.sel.clear();
    run(() => api("POST", "/files/delete", { paths: sel.map((e) => join(st.path, e.name)) }), `Deleted ${sel.length === 1 ? names[0] : sel.length + " items"}`);
  }

  function perms(sel) {
    const first = sel[0];
    const mode = h("input", { value: first.perm.replace(/^0(?=\d{3}$)/, ""), style: "width:90px", maxlength: 4, spellcheck: "false" });
    const bits = [];
    const grid = h("div", { class: "fm-perm" }, h("span"), ["Read", "Write", "Exec"].map((x) => h("span", { class: "hd" }, x)),
      ["Owner", "Group", "Others"].map((who, i) => [h("span", { class: "hd" }, who), [4, 2, 1].map((bit) => {
        const c = h("input", { type: "checkbox", onchange: () => { const v = parseInt(mode.value || "0", 8) || 0; const m = bit << (3 * (2 - i)); mode.value = ((c.checked ? v | m : v & ~m)).toString(8).padStart(3, "0"); } });
        c._m = bit << (3 * (2 - i)); bits.push(c); return c;
      })]));
    const sync = () => { const v = parseInt(mode.value || "0", 8) || 0; bits.forEach((c) => (c.checked = !!(v & c._m))); };
    mode.oninput = sync; sync();
    const owner = h("input", { value: first.owner, placeholder: "user or uid", spellcheck: "false" });
    const group = h("input", { value: first.group, placeholder: "group or gid", spellcheck: "false" });
    const rec = h("input", { type: "checkbox", style: "width:auto" });
    const anyDir = sel.some((e) => e.type === "dir");
    const fixOwner = h("input", { value: "1000", spellcheck: "false" }), fixGroup = h("input", { value: "1000", spellcheck: "false" });
    const paths = sel.map((e) => join(st.path, e.name));
    const label = sel.length === 1 ? first.name : sel.length + " items";

    const body = h("div", { style: "display:grid;gap:14px" },
      h("div", { style: "display:flex;gap:18px;align-items:center;flex-wrap:wrap" }, grid, h("label", { class: "hint" }, "Octal", mode)),
      h("div", { class: "fm-2" }, h("label", { class: "hint" }, "Owner", owner), h("label", { class: "hint" }, "Group", group)),
      anyDir ? h("label", { class: "hint", style: "display:flex;gap:6px;align-items:center" }, rec, "Apply to everything inside (recursive)") : null,
      anyDir ? h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Fix permissions (for app data)"),
        h("div", { style: "display:grid;gap:10px;margin-top:10px" },
          h("p", { class: "hint", style: "margin:0" }, "Sets the owner on everything inside, folders to 775 and files to 664 (775 if executable). Use the PUID and PGID your containers run as. Most images use 1000:1000."),
          h("div", { class: "fm-2" }, h("label", { class: "hint" }, "Owner (PUID)", fixOwner), h("label", { class: "hint" }, "Group (PGID)", fixGroup)),
          h("div", {}, h("button", { class: "btn sm", type: "button", onclick: async (ev) => {
            ev.target.disabled = true; ev.target.textContent = "Fixing…";
            try { await api("POST", "/files/fixperms", { paths, owner: fixOwner.value.trim(), group: fixGroup.value.trim() }); toast("Permissions fixed on " + label); ev.target.closest("dialog").close(); }
            catch (e) { toast(e.message, true); ev.target.disabled = false; ev.target.textContent = "Fix permissions"; }
          } }, "Fix permissions")))) : null);

    dialog("Permissions · " + label, body, [["Cancel", null], ["Apply", true, "primary"]]).then((ok) => {
      if (!ok) return refresh();
      const req = { paths, recursive: rec.checked };
      if (mode.value.trim() !== first.perm.replace(/^0(?=\d{3}$)/, "") || sel.length > 1 || rec.checked) req.mode = mode.value.trim();
      if (owner.value.trim() !== first.owner || sel.length > 1 || rec.checked) req.owner = owner.value.trim();
      if (group.value.trim() !== first.group || sel.length > 1 || rec.checked) req.group = group.value.trim();
      run(() => api("POST", "/files/perms", req), "Permissions updated");
    });
  }

  // ---------- uploads ----------
  function upload(path, blob, overwrite, onprogress) {
    return new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open("PUT", `/api/files/write?path=${enc(path)}${overwrite ? "&overwrite=1" : ""}`);
      x.setRequestHeader("X-Procyon", "1");
      if (onprogress) x.upload.onprogress = (e) => e.lengthComputable && onprogress(e.loaded / e.total);
      x.onload = () => {
        if (x.status < 300) return resolve();
        let msg = x.statusText; try { msg = JSON.parse(x.responseText).error || msg; } catch {}
        const err = new Error(msg); err.status = x.status; reject(err);
      };
      x.onerror = () => reject(new Error("network error"));
      x.send(blob);
    });
  }

  function pick(folder) {
    const inp = h("input", { type: "file", multiple: true, style: "display:none" });
    if (folder) inp.webkitdirectory = true;
    inp.onchange = () => { const files = [...inp.files].map((f) => ({ file: f, rel: f.webkitRelativePath || f.name })); inp.remove(); startUploads(files); };
    document.body.append(inp); inp.click();
  }

  // [{file, rel}] where rel is "a.txt" or "folder/sub/a.txt", relative to the current folder.
  async function startUploads(items) {
    if (!items.length) return;
    const dir = st.path;
    const existing = new Set(st.data.entries.map((e) => e.name));
    const clash = [...new Set(items.map((i) => i.rel.split("/")[0]))].filter((n) => existing.has(n));
    let overwrite = false;
    if (clash.length) {
      const v = await dialog("Some items already exist", h("p", {}, clash.slice(0, 10).join(", ") + (clash.length > 10 ? ", …" : "")),
        [["Cancel", null], ["Skip existing files", "skip"], ["Replace", "replace", "danger"]]);
      if (!v) return;
      overwrite = v === "replace";
    }
    const box = document.getElementById("fm-up");
    const rows = items.map((it) => {
      const bar = h("i", { style: "width:0%" }), stt = h("span", { class: "hint" }, "waiting");
      const row = h("div", { class: "r" }, h("span", { title: it.rel }, it.rel), h("div", { class: "bar", style: "margin:0" }, bar), stt);
      return { it, bar, stt, row };
    });
    const total = h("b", {}, `Uploading ${items.length} file${items.length > 1 ? "s" : ""}`);
    if (box) box.replaceChildren(h("div", { class: "fm-up" }, total, rows.slice(0, 200).map((r) => r.row)));
    let ok = 0, skipped = 0, failed = 0;
    for (const r of rows) {
      r.stt.textContent = "…";
      try {
        await upload(join(dir, r.it.rel), r.it.file, overwrite, (f) => { r.bar.style.width = (f * 100).toFixed(0) + "%"; });
        r.bar.style.width = "100%"; r.stt.textContent = "done"; ok++;
      } catch (e) {
        if (e.status === 409) { r.stt.textContent = "skipped"; skipped++; }
        else { r.stt.textContent = "failed"; r.stt.title = e.message; r.stt.style.color = "var(--red)"; failed++; }
      }
    }
    total.textContent = `Uploaded ${ok}` + (skipped ? `, skipped ${skipped} existing` : "") + (failed ? `, ${failed} failed (hover for why)` : "");
    if (!failed) setTimeout(() => { if (box && box.isConnected && box.contains(total)) box.replaceChildren(); }, 4000);
    if (st.path === dir) refresh().catch(() => {});
  }

  // Drag and drop, including folders (via webkitGetAsEntry).
  const dragIn = (e) => {
    if (!st.data.writable || ![...(e.dataTransfer?.types || [])].includes("Files")) return;
    e.preventDefault();
    const t = document.getElementById("fm-table");
    if (t && !t.querySelector(".fm-drop")) t.append(h("div", { class: "fm-drop" }, "Drop to upload to " + st.path));
  };
  const dragOut = (e) => { const t = document.getElementById("fm-table"); if (t && !t.contains(e.relatedTarget)) t.querySelector(".fm-drop")?.remove(); };
  async function drop(e) {
    e.preventDefault();
    document.querySelector("#fm-table .fm-drop")?.remove();
    if (!st.data.writable) return;
    const entries = [...e.dataTransfer.items].map((i) => i.webkitGetAsEntry && i.webkitGetAsEntry()).filter(Boolean);
    const out = [];
    const walk = async (ent, prefix) => {
      if (ent.isFile) out.push({ file: await new Promise((res, rej) => ent.file(res, rej)), rel: prefix + ent.name });
      else if (ent.isDirectory) {
        const reader = ent.createReader();
        for (;;) {
          const batch = await new Promise((res, rej) => reader.readEntries(res, rej));
          if (!batch.length) break;
          for (const c of batch) await walk(c, prefix + ent.name + "/");
        }
      }
    };
    if (entries.length) { for (const en of entries) await walk(en, ""); }
    else out.push(...[...e.dataTransfer.files].map((f) => ({ file: f, rel: f.name })));
    startUploads(out);
  }

  // Keyboard: Delete, F2, Backspace (up), Ctrl+A.
  document.addEventListener("keydown", (e) => {
    if (!document.getElementById("fm-main") || document.querySelector("dialog[open]") || e.target.closest("input,textarea,select")) return;
    const sel = selected();
    if (e.key === "Delete" && sel.length && st.data.writable) remove(sel);
    else if (e.key === "F2" && sel.length === 1 && st.data.writable) rename(sel[0]);
    else if (e.key === "Backspace" && st.path !== "/") go(parent(st.path));
    else if (e.key === "Enter" && sel.length === 1) open(sel[0]);
    else if ((e.ctrlKey || e.metaKey) && e.key === "a") { e.preventDefault(); visible().forEach((x) => st.sel.add(x.name)); draw(); }
    else return;
  });

  // ---------- folder picker (shared with other pages) ----------
  // Procyon.pickFolder(start) opens a dialog to browse disks, mounts and
  // folders, and resolves to the chosen folder path, or null on cancel.
  // Pages that take a folder path keep their text box and add a Browse button.
  const pickCSS = `
.fp-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(560px,94vw)}
.fp-dlg::backdrop{background:#000a}.fp-dlg form{padding:16px;display:grid;gap:10px}.fp-dlg h3{margin:0}
.fp-places{display:flex;flex-wrap:wrap;gap:6px}
.fp-places button{background:var(--panel2);border:1px solid var(--line);border-radius:999px;color:var(--muted);padding:4px 10px;font:inherit;font-size:12px;cursor:pointer;max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.fp-places button.disk{color:var(--mint);border-color:var(--mint-line)}.fp-places button.on{color:var(--text);border-color:var(--indigo)}
.fp-path{display:flex;gap:6px;align-items:center}.fp-path input{flex:1;min-width:0;font-family:ui-monospace,monospace}
.fp-list{border:1px solid var(--line);border-radius:8px;height:min(320px,45vh);overflow:auto;display:grid;align-content:start}
.fp-list button{background:none;border:0;border-bottom:1px solid var(--line);color:var(--text);text-align:left;padding:8px 10px;font:inherit;cursor:pointer;display:flex;gap:8px;align-items:center;min-width:0}
.fp-list button:hover{background:var(--panel2)}.fp-list button span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.fp-list .hint{padding:10px}
`;
  async function pickFolder(start) {
    if (!document.getElementById("fp-css")) {
      const s = document.createElement("style"); s.id = "fp-css"; s.textContent = pickCSS; document.head.append(s);
    }
    let ps = [];
    try { ps = await places(); } catch { /* the list still works without shortcuts */ }
    return new Promise((resolve) => {
      let result = null;
      const pathIn = h("input", { spellcheck: "false", autocapitalize: "off", "aria-label": "Folder path",
        onkeydown: (e) => { if (e.key === "Enter") { e.preventDefault(); load(pathIn.value.trim() || "/"); } } });
      const list = h("div", { class: "fp-list" });
      const chips = h("div", { class: "fp-places" });
      const err = h("p", { class: "err" });
      let cur = "/";
      const drawChips = () => chips.replaceChildren(...ps.map((p) => h("button", { type: "button", title: p.path,
        class: (p.kind === "disk" ? "disk" : "") + (cur === p.path ? " on" : ""), onclick: () => load(p.path) },
      p.kind === "disk" ? "💽 " + p.label : p.label)));
      async function load(p) {
        err.textContent = "";
        let data;
        try { data = await api("GET", "/files/list?path=" + enc(p)); }
        catch (e) { err.textContent = e.message; return; }
        cur = pathIn.value = data.path;
        const dirs = data.entries.filter((e) => (e.type === "dir" || e.linkDir) && !e.name.startsWith("."))
          .sort((a, b) => a.name.localeCompare(b.name, undefined, { numeric: true, sensitivity: "base" }));
        list.replaceChildren(...[
          cur !== "/" ? h("button", { type: "button", onclick: () => load(parent(cur)) }, "⬆️", h("span", {}, "Up to " + parent(cur))) : null,
          ...dirs.map((e) => h("button", { type: "button", title: join(cur, e.name), onclick: () => load(join(cur, e.name)) }, "📁", h("span", {}, e.name))),
          dirs.length ? null : h("div", { class: "hint" }, "No folders in here."),
        ].filter(Boolean));
        list.scrollTop = 0;
        drawChips();
      }
      const d = h("dialog", { class: "fp-dlg" });
      d.append(h("form", { method: "dialog", onsubmit: (e) => { e.preventDefault(); result = cur; d.close(); } },
        h("h3", {}, "Choose a folder"), chips,
        h("div", { class: "fp-path" }, pathIn, h("button", { class: "btn sm", type: "button", onclick: () => load(pathIn.value.trim() || "/") }, "Go")),
        list, err,
        h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => d.close() }, "Cancel"),
          h("button", { class: "btn primary", type: "submit" }, "Use this folder"))));
      d.addEventListener("close", () => { d.remove(); resolve(result); });
      document.body.append(d);
      d.showModal();
      // Start where the text box points, or its nearest existing parent, or the first disk.
      const first = (ps.find((p) => p.kind === "disk") || ps.find((p) => p.kind === "appdata") || { path: "/" }).path;
      (async () => {
        let p = (start || "").trim();
        if (!p.startsWith("/")) p = first;
        for (;;) {
          try { await api("GET", "/files/list?path=" + enc(p)); break; } catch { if (p === "/") break; p = parent(p); }
        }
        load(p);
      })();
    });
  }
  Procyon.pickFolder = pickFolder;

  // ---------- registration ----------
  Procyon.pages.files = filesPage;
  Procyon.nav.push({ page: "files", label: "Files", order: 20 });

  // "Files" button on app cards: opens the app's data folder(s).
  const sys = /^\/(dev|proc|sys|run|var\/run)(\/|$)|^\/etc\/localtime$/;
  Procyon.appActions.push((app) => {
    const dirs = [...new Set((app.volumes || []).map((v) => v.host).filter((p) => p && p.startsWith("/") && !sys.test(p)))];
    if (!dirs.length) return null;
    return h("button", { class: "btn sm", title: "Open the app's data folders", onclick: async () => {
      if (dirs.length === 1) return go(dirs[0]);
      const v = await dialog((app.title || app.name) + " folders", h("div", { style: "display:grid;gap:6px" },
        (app.volumes || []).filter((x) => dirs.includes(x.host)).map((x) => h("button", { class: "btn", type: "submit", style: "text-align:left", onclick: (e) => { e.target.closest("button")._v = x.host; } },
          h("div", {}, x.label || x.container), h("div", { class: "hint mono" }, x.host)))), [["Cancel", null]]);
      if (v) go(v);
    } }, "Files");
  });
})();
