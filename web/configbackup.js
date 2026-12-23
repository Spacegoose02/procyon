// Configuration backup and restore (Unraid's "flash backup" for Procyon).
// Settings gets a section to download a backup or restore one, and the
// first-run setup screen offers "Restore from a backup" so a fresh install
// (for example from the Procyon ISO) can take over an old server's setup.
(() => {
  const P = window.Procyon;

  // Upload a backup file. api() is JSON-only, so this uses fetch directly
  // with the same X-Procyon CSRF header.
  async function upload(file, setupCode) {
    const res = await fetch("/api/configbackup/restore", {
      method: "POST", headers: { "X-Procyon": "1", "Content-Type": "application/gzip", ...(setupCode ? { "X-Procyon-Setup-Code": setupCode } : {}) }, body: file });
    const data = await res.json().catch(() => ({}));
    if (!res.ok) throw new Error(data.error || res.statusText);
    return data;
  }

  // After a restore Procyon restarts. Wait for it to answer again, then reload.
  async function waitForRestart(msgEl) {
    msgEl.textContent = "Restored. Procyon is restarting and will start your apps…";
    await new Promise((r) => setTimeout(r, 3000));
    for (let i = 0; i < 60; i++) {
      try { const r = await fetch("/api/status", { cache: "no-store" }); if (r.ok) { location.hash = "#/settings"; location.reload(); return; } } catch (_) { /* still restarting */ }
      await new Promise((r) => setTimeout(r, 2000));
    }
    msgEl.textContent = "Procyon hasn't come back yet. Reload this page in a minute.";
  }

  function picker(onFile) {
    const input = P.h("input", { type: "file", accept: ".gz,.tgz,application/gzip", class: "hidden" });
    input.addEventListener("change", () => { if (input.files[0]) onFile(input.files[0]); input.value = ""; });
    return input;
  }

  function resultView(r) {
    const { h } = P;
    if (!r) return null;
    if (r.pending) return h("p", { class: "hint" }, "A restore is being finished: starting apps…");
    const when = new Date(r.restored).toLocaleString();
    return h("div", { class: "hint" },
      h("p", {}, `Last restore: from ${r.from || "unknown server"} on ${when}. Started ${(r.apps || []).length} app(s)` +
        ((r.networks || []).length ? `, created network(s) ${r.networks.join(", ")}` : "") + "."),
      (r.problems || []).length ? h("ul", { class: "err" }, r.problems.map((p) => h("li", {}, p))) : null);
  }

  async function settingsSection() {
    const { h, toast } = P;
    const info = await P.api("GET", "/configbackup/info");
    const msg = h("p", { class: "hint" });
    const restoreInput = picker(async (file) => {
      if (!confirm(`Restore the configuration from ${file.name}?\n\nApps, settings, the admin password, shares and networks from the backup replace the current ones. Apps that only exist on this server are kept. Procyon restarts afterwards.`)) return;
      try { await upload(file); waitForRestart(msg); } catch (e) { toast(e.message, true); }
    });
    const apps = info.apps.length ? info.apps.join(", ") : "no apps yet";
    return h("div", { class: "section", id: "configbackup" }, h("h3", {}, "Configuration backup"),
      h("div", { class: "multi" },
        h("p", {}, "One file with everything needed to set this server up again on new hardware: apps (",
          apps, "), settings and password, shares", info.shareUsers ? " and share users" : "",
          info.networks ? `, ${info.networks} custom network(s)` : "", ", backup jobs, alert rules, widgets, SSH hosts and AI settings."),
        h("p", { class: "hint" }, "App data folders are not included; back those up with Backups. Keep the file private: it holds password hashes and keys."),
        resultView(info.lastRestore),
        (info.saved || []).length ? h("p", { class: "hint" }, `${info.saved.length} backup(s) saved on this server in config-backups.`) : null,
        msg, restoreInput,
        h("div", { class: "foot" },
          h("button", { class: "btn", type: "button", onclick: () => restoreInput.click() }, "Restore from file…"),
          h("a", { class: "btn primary", href: "/api/configbackup/download", download: "" }, "Download backup"))));
  }

  P.settingsSections.push(() => {
    const box = P.h("div", { class: "section", id: "configbackup" }, P.h("h3", {}, "Configuration backup"), P.h("p", { class: "muted" }, "Loading…"));
    settingsSection().then((n) => box.replaceWith(n)).catch((e) => box.append(P.h("p", { class: "err" }, e.message)));
    return box;
  });

  // First-run setup: offer a restore instead of a new password. It needs the
  // setup code too, because the backup sets the password.
  const st = P.state.status;
  const form = document.getElementById("auth-form");
  if (st && st.needsSetup && form && !document.getElementById("auth-restore")) {
    const { h } = P;
    const msg = h("p", { class: "hint" });
    const code = document.getElementById("auth-setup-code");
    const fail = (text) => { msg.className = "err"; msg.textContent = text; };
    const input = picker(async (file) => {
      msg.className = "hint"; msg.textContent = "Restoring…";
      // Headers only carry plain characters, and so does the code.
      try { await upload(file, code.value.replace(/[^\x21-\x7e]/g, "")); waitForRestart(msg); } catch (e) { fail(e.message); }
    });
    const box = h("div", { id: "auth-restore" }, input,
      h("button", { class: "link", type: "button", onclick: () => {
        if (!code.value.trim()) { fail("Enter the setup code first."); code.focus(); return; }
        input.click();
      } }, "Moving from another Procyon server? Restore a configuration backup"),
      msg);
    form.append(box);
    // Only on the setup screen: the confirm field is shown just there.
    const pass2 = document.getElementById("auth-pass2");
    if (pass2) new MutationObserver(() => box.classList.toggle("hidden", pass2.classList.contains("hidden"))).observe(pass2, { attributes: true, attributeFilter: ["class"] });
  }
})();
