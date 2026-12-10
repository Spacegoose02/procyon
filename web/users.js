"use strict";
// users module: accounts the Unraid way. root is the admin and the only
// account that signs in to Procyon; every other user is for file sharing
// (SMB) and gets per-share access. Also root's password and two-factor
// sign-in. Backend: internal/users (users), internal/config (root).
// Everything goes through h()/textContent, never innerHTML.
(() => {
  const P = window.Procyon;

  const css = `
.us-banner{border:1px solid var(--warn-line);background:var(--warn-bg);color:var(--amber);border-radius:10px;padding:10px 14px;margin-bottom:16px}
.us-admin{display:flex;gap:16px;align-items:center;flex-wrap:wrap;background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px 16px;margin-bottom:24px}
.us-avatar{width:40px;height:40px;border-radius:50%;background:var(--grad);color:var(--on-accent);display:grid;place-items:center;font-weight:700;flex:none}
.us-admin .who{flex:1;min-width:200px}.us-admin .who b{font-size:15px}.us-admin .acts{display:flex;gap:6px;flex-wrap:wrap}
.us-table{width:100%;border-collapse:collapse;background:var(--panel);border:1px solid var(--line);border-radius:12px;overflow:hidden;margin-bottom:16px}
.us-table th{text-align:left;font-size:11px;text-transform:uppercase;letter-spacing:.06em;color:var(--muted);font-weight:600;padding:10px 12px;border-bottom:1px solid var(--line)}
.us-table td{padding:10px 12px;border-bottom:1px solid var(--line);vertical-align:middle}
.us-table tr:last-child td{border-bottom:0}.us-table td.act{text-align:right;white-space:nowrap}
.us-acc{display:flex;flex-wrap:wrap;gap:4px}
.pill.us-on{color:var(--green);border-color:var(--ok-line)}.pill.us-off{color:var(--amber);border-color:var(--warn-line)}
.pill.us-write{color:var(--green);border-color:var(--ok-line)}.pill.us-read{color:var(--mint);border-color:var(--mint-line)}
.us-dlg{border:1px solid var(--line);border-radius:12px;background:var(--panel);color:var(--text);padding:0;width:min(600px,94vw)}
.us-dlg::backdrop{background:#000a}.us-dlg form{padding:18px;display:grid;gap:12px}.us-dlg h3{margin:0}
.us-shares{display:grid;gap:6px}.us-share{display:grid;grid-template-columns:1fr auto;gap:10px;align-items:center;background:var(--panel2);border-radius:8px;padding:6px 10px}
.us-seg{display:inline-flex;border:1px solid var(--line);border-radius:8px;overflow:hidden}
.us-seg button{background:none;border:0;color:var(--muted);padding:5px 10px;font:inherit;font-size:12px;cursor:pointer}
.us-seg button+button{border-left:1px solid var(--line)}.us-seg button.on{background:var(--sel);color:var(--text)}
.us-seg button:disabled{cursor:not-allowed;opacity:.5}
.us-qr{display:flex;gap:16px;align-items:center;flex-wrap:wrap}.us-qr canvas{background:#fff;border-radius:8px;padding:8px;width:184px;height:184px}
.us-secret{font-family:ui-monospace,monospace;letter-spacing:.08em;word-break:break-all;background:var(--panel2);border-radius:8px;padding:8px 10px}
.us-codes{display:grid;grid-template-columns:repeat(2,1fr);gap:6px;font-family:ui-monospace,monospace;font-size:15px;background:var(--panel2);border-radius:8px;padding:12px}
@media(max-width:760px){.us-table .hide-sm{display:none}.us-share{grid-template-columns:1fr}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const LEVEL = { none: "No access", read: "Read-only", write: "Read/Write" };
  const SEC = { private: "Private", secure: "Secure", public: "Public" };

  function dialog(title, build, onSubmit, submitLabel = "Save") {
    const h = P.h;
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn primary", type: "submit" }, submitLabel);
    const dlg = h("dialog", { class: "us-dlg", onclose: () => dlg.remove() });
    dlg.append(h("form", { method: "dialog", onsubmit: async (e) => {
        e.preventDefault(); err.textContent = ""; btn.disabled = true;
        try { if ((await onSubmit()) !== false) dlg.close(); } catch (ex) { err.textContent = ex.message; }
        btn.disabled = false;
      } },
      h("h3", {}, title), ...build(), err,
      h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"), btn)));
    document.body.append(dlg);
    dlg.showModal();
    return dlg;
  }
  const field = (label, input, hint) => P.h("label", { class: "hint" }, label, input, hint ? P.h("div", { class: "hint", style: "margin-top:4px" }, hint) : null);

  // ---------- root (the admin) ----------

  function rootPasswordDialog() {
    const h = P.h;
    let cur = "", pw = "", pw2 = "";
    dialog("Change root password", () => [
      field("Current password", h("input", { type: "password", required: true, autocomplete: "current-password", oninput: (e) => (cur = e.target.value) })),
      field("New password", h("input", { type: "password", required: true, autocomplete: "new-password", placeholder: "8+ characters", oninput: (e) => (pw = e.target.value) })),
      field("Confirm new password", h("input", { type: "password", required: true, autocomplete: "new-password", oninput: (e) => (pw2 = e.target.value) })),
      h("div", { class: "hint" }, "This signs you out everywhere, including here."),
    ], async () => {
      if (pw !== pw2) throw new Error("Passwords don't match");
      await P.api("POST", "/password", { current: cur, next: pw });
      P.toast("Password changed. Log in with the new password.");
      setTimeout(() => location.reload(), 1500);
    }, "Change password");
  }

  let qrLoaded;
  const loadQR = () => (qrLoaded ||= new Promise((resolve, reject) => {
    if (window.qrcode) return resolve();
    const s = Object.assign(document.createElement("script"), { src: "vendor/qrcode/qrcode.js", onload: resolve, onerror: () => reject(new Error("QR code library didn't load")) });
    document.body.append(s);
  }));

  function drawQR(canvas, text) {
    const qr = window.qrcode(0, "M");
    qr.addData(text); qr.make();
    const n = qr.getModuleCount(), scale = Math.max(2, Math.floor(168 / n));
    canvas.width = canvas.height = n * scale;
    const ctx = canvas.getContext("2d");
    ctx.fillStyle = "#fff"; ctx.fillRect(0, 0, canvas.width, canvas.height); ctx.fillStyle = "#000";
    for (let r = 0; r < n; r++) for (let c = 0; c < n; c++) if (qr.isDark(r, c)) ctx.fillRect(c * scale, r * scale, scale, scale);
  }

  function showRecoveryCodes(codes) {
    const h = P.h;
    const text = "SGIU Procyon recovery codes for root (" + location.host + ")\nEach code works once.\n\n" + codes.join("\n") + "\n";
    dialog("Save your recovery codes", () => [
      h("p", { class: "muted", style: "margin:0" }, "If you lose your phone, sign in with one of these instead of a code. Each works once. Keep them somewhere safe: they aren't shown again."),
      h("div", { class: "us-codes" }, codes.map((c) => h("div", {}, c))),
      h("div", { style: "display:flex;gap:6px" },
        h("button", { class: "btn sm", type: "button", onclick: async () => { try { await navigator.clipboard.writeText(text); P.toast("Copied"); } catch { P.toast("Copy didn't work; select the codes instead", true); } } }, "Copy"),
        h("button", { class: "btn sm", type: "button", onclick: () => {
          const a = h("a", { href: URL.createObjectURL(new Blob([text], { type: "text/plain" })), download: "procyon-recovery-codes.txt" });
          a.click(); setTimeout(() => URL.revokeObjectURL(a.href), 1000);
        } }, "Download")),
    ], async () => {}, "I saved them");
  }

  async function setupTwoFactor(reload) {
    const h = P.h;
    const [setup] = await Promise.all([P.api("POST", "/users/root/2fa/setup"), loadQR().catch(() => {})]);
    const canvas = h("canvas", { "aria-label": "QR code for your authenticator app" });
    let code = "";
    dialog("Turn on two-factor sign-in", () => [
      h("p", { class: "muted", style: "margin:0" }, "After your password, Procyon will ask for a 6-digit code from an authenticator app on your phone (Google Authenticator, Aegis, 1Password, Bitwarden, ...)."),
      h("div", { class: "us-qr" }, window.qrcode ? canvas : null,
        h("div", { style: "flex:1;min-width:200px;display:grid;gap:6px" },
          h("div", { class: "hint" }, "1. Scan the QR code with the app, or type this key:"),
          h("div", { class: "us-secret" }, setup.secret.replace(/(.{4})/g, "$1 ").trim()),
          h("div", { class: "hint" }, "2. Enter the code the app shows."))),
      field("Code", h("input", { required: true, inputmode: "numeric", autocomplete: "one-time-code", maxlength: 6, placeholder: "123456", oninput: (e) => (code = e.target.value.trim()) })),
    ], async () => {
      const r = await P.api("POST", "/users/root/2fa/enable", { code });
      P.toast("Two-factor sign-in is on");
      reload();
      showRecoveryCodes(r.recoveryCodes);
    }, "Turn on");
    if (window.qrcode) drawQR(canvas, setup.uri);
  }

  function passwordConfirm(title, intro, submit, action) {
    const h = P.h;
    let pw = "";
    dialog(title, () => [
      h("p", { class: "muted", style: "margin:0" }, intro),
      field("root password", h("input", { type: "password", required: true, autocomplete: "current-password", oninput: (e) => (pw = e.target.value) })),
    ], () => action(pw), submit);
  }

  // adminCard is root's row: password and two-factor. Shown on the Users
  // page and in Settings.
  function adminCard(admin, reload, inSettings) {
    const h = P.h;
    const tf = admin.twoFactor;
    const acts = [h("button", { class: "btn sm", onclick: rootPasswordDialog }, "Change password")];
    if (!tf.enabled) acts.push(h("button", { class: "btn sm primary", onclick: () => setupTwoFactor(reload).catch((e) => P.toast(e.message, true)) }, "Turn on two-factor"));
    else acts.push(
      h("button", { class: "btn sm", onclick: () => passwordConfirm("New recovery codes", "Your old recovery codes stop working.", "Make new codes", async (pw) => {
        const r = await P.api("POST", "/users/root/2fa/recovery", { password: pw }); reload(); showRecoveryCodes(r.recoveryCodes);
      }) }, "New recovery codes"),
      h("button", { class: "btn sm danger", onclick: () => passwordConfirm("Turn off two-factor sign-in", "Signing in will need only the root password again.", "Turn off", async (pw) => {
        await P.api("POST", "/users/root/2fa/disable", { password: pw }); P.toast("Two-factor sign-in is off"); reload();
      }) }, "Turn off two-factor"));
    return h("div", { class: "us-admin" },
      h("div", { class: "us-avatar" }, "R"),
      h("div", { class: "who" },
        h("div", {}, h("b", {}, admin.name), " ", h("span", { class: "pill" }, "Admin"), " ",
          tf.enabled ? h("span", { class: "pill us-on", title: `${tf.recoveryLeft} recovery codes left` }, "Two-factor on") : h("span", { class: "pill us-off" }, "Two-factor off")),
        h("div", { class: "hint" }, "Signs in to Procyon and manages everything. " +
          (inSettings ? "Other users are for file sharing and can't sign in here." : "The users below are for file sharing and can't sign in here."),
          tf.enabled && tf.recoveryLeft < 3 ? ` Only ${tf.recoveryLeft} recovery codes left: make new ones.` : "")),
      h("div", { class: "acts" }, acts));
  }

  // ---------- share users ----------

  function userDialog(ov, existing, reload, adoptName) {
    const h = P.h;
    const u = { name: existing ? existing.name : adoptName || "", description: existing ? existing.description || "" : "", password: "" };
    const access = existing ? { ...existing.access } : {};
    let confirmPw = "";
    const list = h("div", { class: "us-shares" });
    const draw = () => list.replaceChildren(...(ov.shares.length ? ov.shares.map((s) => {
      const pub = s.security === "public";
      const cur = pub ? "write" : access[s.name] || "none";
      return h("div", { class: "us-share" },
        h("div", {}, s.name, h("span", { class: "muted" }, " · " + SEC[s.security] + (pub ? ", everyone can read and write" : s.security === "secure" ? ", guests can read" : ""))),
        h("div", { class: "us-seg" }, Object.entries(LEVEL).map(([lvl, label]) =>
          h("button", { type: "button", class: cur === lvl ? "on" : "", disabled: pub, onclick: () => { access[s.name] = lvl; draw(); } }, label))));
    }) : [h("div", { class: "hint" }, "No shares yet. Add one on the ", h("a", { href: "#/shares" }, "Shares"), " page, then give this user access.")]));
    draw();
    const editing = !!existing;
    dialog(editing ? "Edit user " + u.name : adoptName ? "Manage Samba user " + adoptName : "Add user", () => [
      field("User name", h("input", { required: true, value: u.name, disabled: editing || !!adoptName, pattern: "[a-z_][a-z0-9_\\-]*", maxlength: 32, placeholder: "alice", autocomplete: "off", oninput: (e) => (u.name = e.target.value) }),
        editing ? null : "Lowercase. This is the name people type when they connect to a share."),
      field("Description", h("input", { value: u.description, maxlength: 100, placeholder: "Optional, e.g. Alice's laptop", oninput: (e) => (u.description = e.target.value) })),
      field(editing ? "New password" : "Password", h("input", { type: "password", required: !editing && !adoptName, autocomplete: "new-password",
        placeholder: editing || adoptName ? "Leave blank to keep the current password" : "8+ characters", oninput: (e) => (u.password = e.target.value) })),
      field("Confirm password", h("input", { type: "password", autocomplete: "new-password", oninput: (e) => (confirmPw = e.target.value) })),
      h("div", { class: "hint" }, "Share access", list),
      editing || adoptName ? null : h("div", { class: "hint" }, "Creates a Linux account with no login shell, used only for file sharing. An existing regular account with this name is reused."),
    ], async () => {
      if (u.password !== confirmPw) throw new Error("Passwords don't match");
      if (editing) {
        const body = { description: u.description, access };
        if (u.password) body.password = u.password;
        await P.api("PUT", "/users/" + encodeURIComponent(u.name), body);
        P.toast(`User ${u.name} saved`);
      } else {
        await P.api("POST", "/users", { ...u, access });
        P.toast(`User ${u.name} added`);
      }
      reload();
    }, editing ? "Save" : adoptName ? "Add to Procyon" : "Add user");
  }

  async function page(view) {
    const h = P.h;
    const reload = () => page(view);
    const ov = await P.api("GET", "/users");
    const smb = ov.samba;
    const accessPills = (u) => {
      const e = Object.entries(u.access || {}).sort();
      return e.length ? h("div", { class: "us-acc" }, e.map(([s, l]) => h("span", { class: "pill us-" + l, title: LEVEL[l] }, `${s} · ${l === "write" ? "RW" : "R"}`)))
        : h("span", { class: "muted" }, "No private shares");
    };
    const rows = ov.users.map((u) => h("tr", {},
      h("td", {}, h("b", {}, u.name), u.description ? h("div", { class: "hint" }, u.description) : null),
      h("td", { class: "hide-sm" }, h("span", { class: "pill" }, "SMB")),
      h("td", {}, accessPills(u)),
      h("td", { class: "act" },
        h("button", { class: "btn sm", onclick: () => userDialog(ov, u, reload) }, "Edit"), " ",
        h("button", { class: "btn sm danger", onclick: async (e) => {
          const extra = u.created ? " Its Linux account is deleted too (files are kept)." : " The Linux account is kept.";
          if (!confirm(`Remove user ${u.name}? They lose access to every share.${extra}`)) return;
          e.target.disabled = true;
          try { await P.api("DELETE", "/users/" + encodeURIComponent(u.name)); P.toast(`User ${u.name} removed`); } catch (ex) { P.toast(ex.message, true); }
          reload();
        } }, "Remove"))));

    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Users"),
        h("div", {}, h("button", { class: "btn primary", disabled: !smb.installed, onclick: () => userDialog(ov, null, reload) }, "Add user"))),
      !smb.installed ? h("div", { class: "us-banner" }, smb.error || "Samba isn't installed, so file-sharing users can't be added yet.") : "",
      adminCard(ov.admin, reload),
      rows.length
        ? h("table", { class: "us-table" }, h("thead", {}, h("tr", {}, h("th", {}, "User"), h("th", { class: "hide-sm" }, "Used for"), h("th", {}, "Share access"), h("th", { class: "act" }))), h("tbody", {}, rows))
        : h("div", { class: "empty", style: "padding:24px;margin-bottom:16px" }, "No users yet. Add one for each person or device that opens your shares."),
      h("p", { class: "hint" }, "Users connect to shares with their own name and password. Public shares are open to everyone, so they aren't listed per user. Set guest access per share on the ",
        h("a", { href: "#/shares" }, "Shares"), " page."),
      ov.unmanaged && ov.unmanaged.length ? h("div", { class: "hint" }, "Samba users already on this server: ",
        ...ov.unmanaged.flatMap((n, i) => [i ? ", " : "", h("a", { href: "#/users", onclick: (e) => { e.preventDefault(); userDialog(ov, null, reload, n); } }, n)]),
        ". Click one to manage it in Procyon.") : "");
  }

  P.pages.users = page;
  P.nav.push({ page: "users", label: "Users", order: 32 });
  // Settings: root's password and two-factor (the full list is on the Users page).
  P.settingsSections.push(() => {
    const h = P.h;
    const box = h("div", {}, h("p", { class: "muted" }, "Loading…"));
    const fill = () => P.api("GET", "/users").then((ov) => box.replaceChildren(adminCard(ov.admin, fill, true))).catch((e) => box.replaceChildren(e.message));
    fill();
    return h("div", { class: "section" }, h("h3", {}, "Admin account", h("a", { href: "#/users", style: "text-transform:none;letter-spacing:0" }, "All users")), box);
  });
  P.users = { adminCard };
})();
