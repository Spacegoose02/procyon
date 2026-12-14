"use strict";
// netmounts module: SMB and NFS shares from other machines (a NAS, a Windows
// PC), mounted under /mnt/remotes. Shown as the "Network shares" tab on the
// Storage page. Backend: internal/netmounts.
// Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;
  const enc = encodeURIComponent;

  const css = `
.nm-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(600px,94vw)}
.nm-dlg::backdrop{background:#000a}.nm-dlg form{padding:18px;display:grid;gap:12px}.nm-dlg h3{margin:0}
.nm-row{display:flex;gap:6px}.nm-row input{flex:1;min-width:0}
.nm-seg{display:inline-flex;border:1px solid var(--line);border-radius:8px;overflow:hidden;justify-self:start}
.nm-seg button{background:none;border:0;color:var(--muted);padding:6px 12px;font:inherit;font-size:13px;cursor:pointer}
.nm-seg button+button{border-left:1px solid var(--line)}.nm-seg button.on{background:var(--sel);color:var(--text)}
.nm-pick{display:flex;flex-wrap:wrap;gap:6px}
.nm-pick button{background:var(--panel2);border:1px solid var(--line);border-radius:8px;color:var(--text);padding:6px 10px;font:inherit;font-size:13px;cursor:pointer;text-align:left;max-width:100%}
.nm-pick button:hover{border-color:var(--indigo)}.nm-pick button.on{border-color:var(--indigo);background:var(--sel)}
.nm-pick small{display:block;color:var(--muted);font-size:11px;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}
.nm-two{display:grid;grid-template-columns:1fr 1fr;gap:10px}
.nm-chk{display:flex;gap:6px;align-items:center}.nm-chk input{width:auto}
.nm-src{font-size:12px;color:var(--muted);font-family:ui-monospace,monospace;word-break:break-all}
.nm-acts{display:flex;gap:4px;justify-content:flex-end;flex-wrap:wrap}
@media(max-width:760px){.nm-two{grid-template-columns:1fr}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const field = (label, input, hint) => P.h("label", { class: "hint" }, label, input, hint ? P.h("div", { class: "hint", style: "margin-top:4px" }, hint) : null);
  const kids = (...a) => a.flat(Infinity).filter((k) => k !== null && k !== undefined && k !== false);

  function editDialog(ov, existing, reload) {
    const h = P.h;
    const r = existing ? { ...existing } : { name: "", type: "smb", host: "", share: "", username: "", domain: "", readOnly: false, atBoot: true };
    let password = null; // null keeps the saved password
    let nameTouched = !!existing;
    let serverName = ""; // the found server's name, for the folder name
    const err = h("p", { class: "err" });

    const hostIn = h("input", { required: true, value: r.host, placeholder: "nas.local or 192.168.1.20", spellcheck: "false", autocapitalize: "off", oninput: (e) => { r.host = e.target.value.trim(); serverName = ""; } });
    const servers = h("div", { class: "nm-pick" });
    const findBtn = h("button", { class: "btn", type: "button", onclick: async () => {
      findBtn.disabled = true; servers.replaceChildren(h("span", { class: "hint" }, "Searching your network (up to 20 seconds)…"));
      try {
        const list = await P.api("POST", "/netmounts/scan", {});
        servers.replaceChildren(...(list.length ? list.map((s) => h("button", { type: "button", title: s.host, onclick: (e) => {
          r.host = hostIn.value = s.host; serverName = s.name || "";
          if (!s.smb && s.nfs && r.type !== "nfs") setType("nfs");
          if (s.smb && !s.nfs && r.type !== "smb") setType("smb");
          servers.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.currentTarget));
        } }, s.name || s.host, h("small", {}, kids(s.name ? s.host + " · " : "", [s.smb ? "SMB" : null, s.nfs ? "NFS" : null].filter(Boolean).join(" + "))))) :
          [h("span", { class: "hint" }, "No SMB or NFS servers answered. Type the server's name or address instead.")]));
      } catch (ex) { servers.replaceChildren(h("span", { class: "err" }, ex.message)); }
      findBtn.disabled = false;
    } }, "Find servers");

    const userIn = h("input", { value: r.username || "", placeholder: "Blank to connect as a guest", autocomplete: "off", oninput: (e) => (r.username = e.target.value) });
    const passIn = h("input", { type: "password", autocomplete: "new-password", placeholder: existing && existing.hasPassword ? "Saved (type to change)" : "", oninput: (e) => (password = e.target.value) });
    const domainIn = h("input", { value: r.domain || "", placeholder: "Usually blank", oninput: (e) => (r.domain = e.target.value.trim()) });
    const login = h("div", { style: "display:grid;gap:10px" },
      h("div", { class: "nm-two" }, field("User name", userIn), field("Password", passIn)));

    const nameIn = h("input", { required: true, value: r.name, pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]*", maxlength: 64, placeholder: "nas-media",
      oninput: (e) => { r.name = e.target.value; nameTouched = true; drawWhere(); } });
    const where = h("div", { class: "hint", style: "margin-top:4px" });
    const drawWhere = () => (where.textContent = `Mounted at ${ov.mountRoot}/${r.name || "…"}. Apps and Files see it there, and you can share it again on the Shares page.`);
    drawWhere();
    const autoName = () => {
      if (nameTouched || !r.share) return;
      const slug = (x) => x.toLowerCase().replace(/[^a-z0-9_]+/g, "-").replace(/^-+|-+$/g, "");
      const host = slug((serverName || r.host).split(".")[0]);
      r.name = nameIn.value = [host, slug(r.share.split("/").filter(Boolean).pop() || "")].filter(Boolean).join("-").slice(0, 64);
      drawWhere();
    };
    const shareIn = h("input", { required: true, value: r.share, spellcheck: "false", autocapitalize: "off", oninput: (e) => { r.share = e.target.value.trim(); autoName(); } });
    const shareList = h("div", { class: "nm-pick" });
    const listBtn = h("button", { class: "btn", type: "button", onclick: async () => {
      if (!r.host) { shareList.replaceChildren(h("span", { class: "err" }, "Type or find a server first.")); return; }
      listBtn.disabled = true; shareList.replaceChildren(h("span", { class: "hint" }, "Asking the server…"));
      try {
        const list = await P.api("POST", "/netmounts/browse", { type: r.type, host: r.host, username: r.username, password: password || "", domain: r.domain, name: existing ? existing.name : "" });
        shareList.replaceChildren(...(list.length ? list.map((s) => h("button", { type: "button", class: s.name === r.share ? "on" : "", onclick: (e) => {
          r.share = shareIn.value = s.name; autoName();
          shareList.querySelectorAll("button").forEach((b) => b.classList.toggle("on", b === e.currentTarget));
        } }, s.name, s.comment ? h("small", {}, s.comment) : null)) : [h("span", { class: "hint" }, "The server didn't list any shares you can open.")]));
      } catch (ex) { shareList.replaceChildren(h("span", { class: "err" }, ex.message)); }
      listBtn.disabled = false;
    } }, "List shares");

    const shareLabel = h("span", {});
    const seg = h("div", { class: "nm-seg" });
    function setType(t) {
      r.type = t;
      seg.replaceChildren(...[["smb", "SMB (Windows, Samba, most NAS)"], ["nfs", "NFS"]].map(([v, label]) =>
        h("button", { type: "button", class: r.type === v ? "on" : "", onclick: () => setType(v) }, label)));
      login.style.display = t === "smb" ? "grid" : "none";
      shareLabel.textContent = t === "smb" ? "Share" : "Export";
      shareIn.placeholder = t === "smb" ? "Media" : "/volume1/media";
      shareList.replaceChildren();
    }
    setType(r.type);

    const btn = h("button", { class: "btn primary", type: "submit" }, existing ? "Save" : "Mount");
    const dlg = h("dialog", { class: "nm-dlg", onclose: () => dlg.remove() });
    dlg.append(h("form", { method: "dialog", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = ""; btn.disabled = true;
      try {
        const body = { ...r, username: r.type === "smb" ? r.username.trim() : "", password: r.type === "smb" ? password : null };
        const res = await P.api(existing ? "PUT" : "POST", existing ? "/netmounts/" + enc(existing.name) : "/netmounts", body);
        if (res.warning) P.toast(res.warning, true); else P.toast(`${r.name} is mounted at ${res.remote.path}`);
        dlg.close(); reload();
      } catch (ex) { err.textContent = ex.message; }
      btn.disabled = false;
    } }, ...kids(
      h("h3", {}, existing ? "Edit network share " + existing.name : "Add a network share"),
      h("p", { class: "hint", style: "margin:0" }, "Mount a shared folder from another computer or NAS on this server."),
      seg,
      field("Server", h("div", { class: "nm-row" }, hostIn, findBtn)), servers,
      login,
      h("label", { class: "hint" }, shareLabel, h("div", { class: "nm-row" }, shareIn, listBtn)), shareList,
      h("label", { class: "hint" }, "Folder name", nameIn, where),
      h("label", { class: "nm-chk hint" }, h("input", { type: "checkbox", checked: r.atBoot, onchange: (e) => (r.atBoot = e.target.checked) }), "Mount at boot (and retry every 5 minutes if the server is off)"),
      h("label", { class: "nm-chk hint" }, h("input", { type: "checkbox", checked: r.readOnly, onchange: (e) => (r.readOnly = e.target.checked) }), "Read-only"),
      h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Advanced"),
        h("div", { style: "display:grid;gap:10px;margin-top:10px" }, field("SMB domain or workgroup", domainIn, "Only for servers joined to a Windows domain."))),
      err,
      h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"), btn))));
    document.body.append(dlg);
    dlg.showModal();
  }

  async function tab(body, reload) {
    const h = P.h;
    const ov = await P.api("GET", "/netmounts");
    const t = ov.tools;
    const missing = [!t.cifs || !t.smbclient ? "SMB (cifs-utils, smbclient)" : null, !t.nfs || !t.showmount ? "NFS (nfs-common)" : null].filter(Boolean);
    const installBtn = h("button", { class: "btn sm", onclick: async () => {
      installBtn.disabled = true; installBtn.textContent = "Installing…";
      try { await P.api("POST", "/netmounts/tools/install", {}); P.toast("SMB and NFS tools installed"); reload(); }
      catch (ex) { P.toast(ex.message, true); installBtn.disabled = false; installBtn.textContent = "Install tools"; }
    } }, "Install tools");

    const act = (r, path, label, cls = "") => h("button", { class: "btn sm " + cls, onclick: async (e) => {
      e.target.disabled = true;
      try { await P.api("POST", `/netmounts/${enc(r.name)}/${path}`, {}); P.toast(`${r.name} ${path}ed`); } catch (ex) { P.toast(ex.message, true); }
      reload();
    } }, label);
    const rows = ov.remotes.map((r) => {
      const u = r.usage;
      const pct = u && u.size ? (u.used / u.size) * 100 : 0;
      return h("tr", {},
        h("td", {}, h("div", {}, r.name), h("div", { class: "nm-src" }, r.type === "smb" ? r.source.replaceAll("/", "\\") : r.source),
          h("div", { class: "st-chips", style: "margin-top:4px" }, ...kids(
            h("span", { class: "st-chip " + (r.mounted ? "good" : "warn") }, r.mounted ? "Mounted" : "Not mounted"),
            h("span", { class: "st-chip" }, r.type.toUpperCase()),
            r.atBoot ? h("span", { class: "st-chip good" }, "At boot") : null,
            r.readOnly ? h("span", { class: "st-chip warn" }, "Read-only") : null,
            r.type === "smb" && !r.username ? h("span", { class: "st-chip" }, "Guest") : null))),
        h("td", { class: "hide-sm", style: "min-width:180px" }, h("div", { class: "sub" }, r.path),
          u ? h("div", {}, h("div", { class: "hint" }, `${P.fmtBytes(u.used)} of ${P.fmtBytes(u.size)} · ${P.fmtBytes(u.avail)} free`),
            h("div", { class: "bar" }, h("i", { style: `width:${pct.toFixed(1)}%` }))) : null),
        h("td", { class: "act" }, h("div", { class: "nm-acts" }, ...kids(
          r.mounted ? h("a", { class: "btn sm", href: "#/files/" + enc(r.path) }, "Files") : null,
          r.mounted ? act(r, "unmount", "Unmount") : act(r, "mount", "Mount", "primary"),
          h("button", { class: "btn sm", onclick: () => editDialog(ov, r, reload) }, "Edit"),
          h("button", { class: "btn sm danger", onclick: async (e) => {
            if (!confirm(`Unmount and forget ${r.name}? Files on ${r.host} are not touched.`)) return;
            e.target.disabled = true;
            try { await P.api("DELETE", "/netmounts/" + enc(r.name)); P.toast(`${r.name} removed`); } catch (ex) { P.toast(ex.message, true); }
            reload();
          } }, "Remove")))));
    });

    body.replaceChildren(...kids(
      missing.length ? h("div", { class: "st-banner" }, `Not installed yet: ${missing.join(" and ")}. `, installBtn) : null,
      h("div", { style: "display:flex;gap:12px;align-items:center;justify-content:space-between;flex-wrap:wrap;margin-bottom:12px" },
        h("p", { class: "muted", style: "margin:0;flex:1;min-width:240px" }, `Shared folders from other computers and NAS boxes, mounted under ${ov.mountRoot}. Apps can use them like any other folder.`),
        h("button", { class: "btn primary", onclick: () => editDialog(ov, null, reload) }, "Add network share")),
      rows.length ? h("table", { class: "st-table" }, h("thead", {}, h("tr", {}, h("th", {}, "Share"), h("th", { class: "hide-sm" }, "Mounted at"), h("th", {}, ""))), h("tbody", {}, rows))
        : h("div", { class: "empty" }, "No network shares yet. Add one to use a folder from your NAS or another PC here.")));
  }

  (P.storageTabs ||= []).push(["network", "Network shares", tab]);
})();
