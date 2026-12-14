"use strict";
// shares module: SMB (Samba) shares, with per-user access
// (no access, read-only, read/write) like Unraid. Users themselves are
// managed on the Users page (users.js). Backend: internal/shares.
// Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;

  const css = `
.sh-banner{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--amber);border-radius:10px;padding:10px 14px;margin-bottom:16px}
.sh-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden;margin-bottom:24px}
.sh-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.sh-table td{padding:10px 12px;border-bottom:1px solid var(--line);vertical-align:middle}
.sh-table tr:last-child td{border-bottom:0}.sh-table td.act{text-align:right;white-space:nowrap}
.sh-table .sub{font-size:12px;color:var(--muted);font-family:ui-monospace,monospace}
.sh-acc{display:flex;flex-wrap:wrap;gap:4px}
.pill.private{color:var(--mint);border-color:var(--mint-line)}.pill.secure{color:var(--amber);border-color:var(--warn-line)}.pill.public{color:var(--red);border-color:var(--bad-line)}
.pill.write{color:var(--green);border-color:var(--ok-line)}.pill.read{color:var(--mint);border-color:var(--mint-line)}
.sh-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(640px,94vw)}
.sh-dlg::backdrop{background:#000a}.sh-dlg form{padding:18px;display:grid;gap:12px}.sh-dlg h3{margin:0}
.sh-sec{display:grid;grid-template-columns:repeat(3,1fr);gap:8px}
.sh-sec label{border:1px solid var(--line);border-radius:8px;padding:8px 10px;cursor:pointer;display:grid;gap:2px}
.sh-sec label:has(input:checked){border-color:var(--indigo);background:var(--sel)}.sh-sec input{width:auto;margin:0 6px 0 0}
.sh-sec b{display:flex;align-items:center}.sh-sec span{font-size:12px;color:var(--muted)}
.sh-users{display:grid;gap:6px}.sh-user{display:grid;grid-template-columns:1fr auto;gap:10px;align-items:center;background:var(--panel2);border-radius:8px;padding:6px 10px}
.sh-seg{display:inline-flex;border:1px solid var(--line);border-radius:8px;overflow:hidden}
.sh-seg button{background:none;border:0;color:var(--muted);padding:5px 10px;font:inherit;font-size:12px;cursor:pointer}
.sh-seg button+button{border-left:1px solid var(--line)}.sh-seg button.on{background:var(--sel);color:var(--text)}
.sh-seg button:disabled{cursor:not-allowed;opacity:.5}
.sh-folder{display:flex;gap:6px}.sh-folder input{flex:1;min-width:0}
.sh-links{display:flex;flex-wrap:wrap;gap:4px;margin-top:4px}
.sh-copy{background:none;border:1px solid var(--line);border-radius:6px;color:var(--muted);font:inherit;font-size:11px;padding:2px 6px;cursor:pointer}.sh-copy:hover{color:var(--text)}
.sh-sm{display:none}
.sh-chk{display:flex;gap:6px;align-items:center}.sh-chk input{width:auto}
@media(max-width:760px){.sh-sec{grid-template-columns:1fr}.sh-table td{padding:10px 8px}.sh-table td.act .btn{display:block;margin:3px 0 3px auto}.sh-table .pill.sh-sm{display:inline-block;margin-top:4px}.sh-table .hide-sm{display:none}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const SEC = {
    private: ["Private", "Only the users you pick. No guests."],
    secure: ["Secure", "Guests can read. Users you pick can write."],
    public: ["Public", "Anyone on the network can read and write."],
  };
  const LEVEL = { none: "No access", read: "Read-only", write: "Read/Write" };

  function dialog(title, build, onSubmit, submitLabel = "Save") {
    const h = P.h;
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn primary", type: "submit" }, submitLabel);
    const dlg = h("dialog", { class: "sh-dlg", onclose: () => dlg.remove() });
    dlg.append(h("form", { method: "dialog", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = ""; btn.disabled = true;
        try { await onSubmit(); dlg.close(); } catch (ex) { err.textContent = ex.message; }
        btn.disabled = false;
      } },
      h("h3", {}, title), ...build(), err,
      h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"), btn)));
    document.body.append(dlg);
    dlg.showModal();
    return dlg;
  }
  const field = (label, input, hint) => P.h("label", { class: "hint" }, label, input, hint ? P.h("div", { class: "hint", style: "margin-top:4px" }, hint) : null);

  // Folder text box plus a Browse button that opens the Files folder picker.
  function folderInput(s) {
    const h = P.h;
    const inp = h("input", { required: true, value: s.path, placeholder: "/srv/media", spellcheck: "false", autocapitalize: "off", oninput: (e) => (s.path = e.target.value) });
    const browse = P.pickFolder ? h("button", { class: "btn", type: "button", onclick: async (e) => {
      e.preventDefault();
      const p = await P.pickFolder(inp.value);
      if (p) { inp.value = s.path = p; inp.focus(); }
    } }, "Browse…") : null;
    return h("div", { class: "sh-folder" }, inp, browse);
  }

  // Copy works on plain-http LAN pages too, where navigator.clipboard is missing.
  async function copy(text) {
    try {
      if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(text);
      else {
        const t = P.h("textarea", { style: "position:fixed;opacity:0" }); t.value = text;
        document.body.append(t); t.select(); const ok = document.execCommand("copy"); t.remove();
        if (!ok) throw new Error("copy failed");
      }
      P.toast("Copied " + text);
    } catch { P.toast("Couldn't copy. Select the address instead.", true); }
  }
  const copyBtn = (text, label) => P.h("button", { class: "sh-copy", type: "button", title: "Copy " + text, onclick: () => copy(text) }, label);

  function shareDialog(ov, existing, reload) {
    const h = P.h;
    const s = existing ? structuredClone(existing) : { name: "", path: "", comment: "", security: "private", hidden: false, access: {}, forceUser: "" };
    s.access ||= {};
    const users = h("div", { class: "sh-users" });
    const drawUsers = () => {
      if (!ov.users.length) { users.replaceChildren(h("div", { class: "hint" }, "No share users yet. Add them on the Users page to give people access.")); return; }
      const pub = s.security === "public";
      users.replaceChildren(...(pub ? [h("div", { class: "hint" }, "Public shares let everyone read and write, so per-user access doesn't apply.")] : []),
        ...ov.users.map((u) => {
          const cur = pub ? "write" : s.access[u.name] || "none";
          const seg = h("div", { class: "sh-seg" }, Object.entries(LEVEL).map(([lvl, label]) =>
            h("button", { type: "button", class: cur === lvl ? "on" : "", disabled: pub, onclick: () => { s.access[u.name] = lvl; drawUsers(); } }, label)));
          return h("div", { class: "sh-user" }, h("div", {}, u.name, u.description ? h("span", { class: "muted" }, " · " + u.description) : null), seg);
        }));
    };
    const secOpts = h("div", { class: "sh-sec" }, Object.entries(SEC).map(([v, [label, desc]]) => h("label", {},
      h("b", {}, h("input", { type: "radio", name: "sh-sec", value: v, checked: s.security === v, onchange: () => { s.security = v; drawUsers(); } }), label),
      h("span", {}, desc))));
    drawUsers();
    dialog(existing ? "Edit share " + existing.name : "Add share", () => [
      field("Share name", h("input", { required: true, value: s.name, pattern: "[A-Za-z0-9][A-Za-z0-9_.\\-]*", maxlength: 64, placeholder: "Media",
        title: "Letters, digits, _ . - only, starting with a letter or digit. No spaces.",
        oninput: (e) => { s.name = e.target.value; e.target.setCustomValidity(e.target.validity.patternMismatch ? `"${s.name}" can't be a share name: use letters, digits, _ . - only (no spaces), starting with a letter or digit. For example ${s.name.replace(/[^A-Za-z0-9_.-]+/g, "-").replace(/^[^A-Za-z0-9]+/, "") || "Media"}.` : ""); } }),
        "What people see on the network. Letters, digits, _ . -"),
      field("Folder", folderInput(s),
        existing ? "Type a path or pick one with Browse." : "Type a path or pick one with Browse. Created if it doesn't exist. Files already in it are never changed."),
      field("Comment", h("input", { value: s.comment || "", maxlength: 200, placeholder: "Optional description", oninput: (e) => (s.comment = e.target.value) })),
      h("div", { class: "hint" }, "Security", secOpts),
      h("div", { class: "hint" }, "User access", users),
      h("details", {}, h("summary", { class: "muted", style: "cursor:pointer" }, "Advanced"),
        h("div", { style: "display:grid;gap:10px;margin-top:10px" },
          h("label", { class: "sh-chk hint" }, h("input", { type: "checkbox", checked: s.hidden, onchange: (e) => (s.hidden = e.target.checked) }), "Hide from network browsing (still reachable by name)"),
          field("Write files as", h("input", { value: s.forceUser || "", placeholder: "Folder owner", oninput: (e) => (s.forceUser = e.target.value.trim()) }),
            "Linux account that owns new files, so every user with write access can write. Blank = the folder's owner (none if root owns it)."))),
    ], async () => {
      await P.api(existing ? "PUT" : "POST", existing ? "/shares/shares/" + encodeURIComponent(existing.name) : "/shares/shares", s);
      P.toast(existing ? `Share ${s.name} saved` : `Share ${s.name} created`); reload();
    }, existing ? "Save" : "Create share");
  }

  async function page(view) {
    const h = P.h;
    const reload = () => page(view);
    const ov = await P.api("GET", "/shares");
    const st = ov.status;
    const host = st.hostname || location.hostname;
    const banners = [];
    if (!st.installed) banners.push(st.error);
    else {
      if (!st.running) banners.push("The Samba service (smbd) isn't running. Saving a share starts it, or run: sudo systemctl enable --now smbd");
      if (!st.included) banners.push("smb.conf doesn't include Procyon's shares yet. Saving a share adds the include line.");
    }

    const accessPills = (s) => {
      if (s.security === "public") return h("span", { class: "muted" }, "Everyone");
      const e = Object.entries(s.access || {}).sort();
      const pills = e.map(([u, l]) => h("span", { class: "pill " + l, title: LEVEL[l] }, `${u} · ${l === "write" ? "RW" : "R"}`));
      if (s.security === "secure") pills.unshift(h("span", { class: "pill read", title: "Guests can read" }, "guests · R"));
      return pills.length ? h("div", { class: "sh-acc" }, pills) : h("span", { class: "muted" }, "Nobody yet");
    };
    const shareRows = ov.shares.map((s) => h("tr", {},
      h("td", {}, h("div", {}, s.name, s.hidden ? h("span", { class: "muted" }, " (hidden)") : null), h("div", { class: "sub" }, `\\\\${host}\\${s.name}`),
        h("span", { class: "pill sh-sm " + s.security, title: SEC[s.security][1] }, SEC[s.security][0]),
        h("div", { class: "sh-links" }, copyBtn(`\\\\${host}\\${s.name}`, "📋 Windows"), copyBtn(`smb://${host}/${encodeURIComponent(s.name)}`, "📋 smb://"))),
      h("td", { class: "hide-sm" }, h("div", { class: "sub" }, s.path), s.comment ? h("div", { class: "hint" }, s.comment) : null),
      h("td", { class: "hide-sm" }, h("span", { class: "pill " + s.security, title: SEC[s.security][1] }, SEC[s.security][0])),
      h("td", {}, accessPills(s)),
      h("td", { class: "act" },
        h("button", { class: "btn sm", onclick: () => shareDialog(ov, s, reload) }, "Edit"), " ",
        h("button", { class: "btn sm danger", onclick: async (e) => {
          if (!confirm(`Stop sharing ${s.name}? The folder ${s.path} and its files are kept.`)) return;
          e.target.disabled = true;
          try { await P.api("DELETE", "/shares/shares/" + encodeURIComponent(s.name)); P.toast(`Share ${s.name} removed`); } catch (ex) { P.toast(ex.message, true); }
          reload();
        } }, "Remove"))));

    const table = (cols, rows, empty) => rows.length
      ? h("table", { class: "sh-table" }, h("thead", {}, h("tr", {}, cols.map(([c, cls]) => h("th", { class: cls || "" }, c)))), h("tbody", {}, rows))
      : h("div", { class: "empty", style: "padding:24px;margin-bottom:24px" }, empty);

    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Shares"),
        h("div", {}, h("a", { class: "btn", href: "#/users" }, "Users"), " ",
          h("button", { class: "btn primary", disabled: !st.installed, onclick: () => shareDialog(ov, null, reload) }, "Add share"))),
      ...banners.map((b) => h("div", { class: "sh-banner" }, b)),
      h("p", { class: "muted" }, "Share folders on your network with SMB. Windows: open ", h("code", {}, `\\\\${host}`),
        " in File Explorer. macOS: Finder › Go › Connect to Server › ", h("code", {}, `smb://${host}`), ". Linux and phones: open the same smb:// address in the file manager. Each share below has copy buttons for its address."),
      h("p", { class: "hint" }, "Want a folder from your NAS or another PC on this server? Mount it under ", h("a", { href: "#/storage/network" }, "Storage › Network shares"), "."),
      table([["Share"], ["Folder", "hide-sm"], ["Security", "hide-sm"], ["Access"], ["", "act"]], shareRows,
        "No shares yet. Add one to make a folder available on your network."),
      h("p", { class: "hint" }, `${ov.users.length} share user${ov.users.length === 1 ? "" : "s"}. Add users, change passwords and see each user's access on the `,
        h("a", { href: "#/users" }, "Users"), " page."));
  }

  P.pages.shares = page;
  P.nav.push({ page: "shares", label: "Shares", order: 30 });
})();
