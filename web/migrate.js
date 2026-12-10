"use strict";
// Migrate module: adopt CasaOS apps into Procyon (see docs/MIGRATE.md).
// Uses the helpers app.js puts on window.Procyon; all text via h().
(() => {
  const P = window.Procyon;
  // Lives under Settings (no sidebar entry); the page itself is #/migrate.
  P.settingsSections.push(() => {
    const { h, api } = P;
    const note = h("p", { class: "muted", style: "margin:0" }, "Move apps from a CasaOS install on this server into Procyon, keeping their data where it is.");
    api("GET", "/migrate/casaos").then((scan) => {
      const n = scan.found ? scan.apps.filter((a) => a.status === "ready").length : 0;
      note.textContent = !scan.found ? "CasaOS isn't installed on this server."
        : n ? `${n} CasaOS app${n === 1 ? " is" : "s are"} ready to move into Procyon, keeping their data where it is.`
        : "All CasaOS apps on this server have been migrated or need attention.";
    }).catch(() => {});
    return h("div", { class: "section" }, h("h3", {}, "Migrate from CasaOS"),
      h("div", { class: "multi" }, note, h("div", {}, h("a", { class: "btn", href: "#/migrate" }, "Open migration"))));
  });

  const stateText = { running: "running", partial: "partly running", stopped: "stopped", none: "no container" };
  const pillClass = { running: "running", partial: "created", stopped: "exited", none: "missing" };

  P.pages.migrate = async (view) => {
    const { h, api, toast, modal, icon } = P;
    const scan = await api("GET", "/migrate/casaos");
    document.querySelector('[data-nav="settings"]')?.classList.add("active");
    const head = h("div", { class: "head" }, h("h2", {}, h("a", { href: "#/settings", class: "muted", style: "text-decoration:none" }, "Settings › "), "Migrate from CasaOS"),
      h("button", { class: "btn", onclick: () => P.route() }, "Rescan"));

    if (!scan.found) {
      view.replaceChildren(head, h("div", { class: "empty" },
        "CasaOS wasn't found on this server (looked in ", h("code", {}, scan.dir), "). ",
        "To bring apps over from a CasaOS box, install Procyon on that machine and come back here."));
      return;
    }

    const ready = scan.apps.filter((a) => a.status === "ready");
    const picked = new Set(ready.map((a) => a.name));
    const rowStatus = {};
    const go = h("button", { class: "btn primary" });
    const setGo = () => { go.textContent = `Migrate selected (${picked.size})`; go.disabled = picked.size === 0; };

    const card = (a) => {
      const st = h("div", { class: "muted", style: "font-size:12px;white-space:pre-wrap" });
      rowStatus[a.name] = st;
      const box = a.status === "ready"
        ? h("input", { type: "checkbox", style: "width:auto", checked: true, title: "Migrate this app",
            onchange: (e) => { e.target.checked ? picked.add(a.name) : picked.delete(a.name); setGo(); } })
        : null;
      const badge = { migrated: "Migrated", conflict: "Name taken", error: "Can't migrate" }[a.status];
      const kind = a.mode === "stack"
        ? `Compose stack · ${a.services.length} container${a.services.length === 1 ? "" : "s"}`
        : "Single container · editable form";
      return h("div", { class: "card" },
        h("div", { class: "card-top" }, box, icon(a.icon),
          h("div", { style: "flex:1;min-width:0" }, h("h3", {}, a.title), h("div", { class: "sub" }, a.image || a.source))),
        h("div", {},
          h("span", { class: "pill " + (pillClass[a.state] || "") }, "CasaOS: " + (stateText[a.state] || a.state)), " ",
          badge ? h("span", { class: "pill " + (a.status === "migrated" ? "running" : "exited") }, badge) : null),
        a.status !== "error" ? h("div", { class: "muted", style: "font-size:12px" }, kind, " · becomes ", h("b", {}, a.name)) : null,
        a.error ? h("p", { class: "err" }, a.error) : null,
        a.status === "ready" && a.lastError ? h("p", { class: "err" },
          (a.lastStage === "pull" ? "Last try skipped, CasaOS copy untouched: " : "Last try failed, CasaOS copy restored: ") + a.lastError) : null,
        ...(a.warnings || []).map((w) => h("p", { style: "color:var(--amber)" }, w)),
        st,
        h("div", { class: "actions" },
          a.status === "ready" && a.lastError ? h("button", { class: "btn sm primary", onclick: (e) => migrateOne(a.name, e.target) }, "Retry") : null,
          a.app ? h("button", { class: "btn sm", onclick: () => modal(`${a.name} · what Procyon will run`,
            a.app.compose ? a.app.compose : JSON.stringify(a.app, null, 2)) }, "Preview") : null,
          h("button", { class: "btn sm", onclick: () => modal("CasaOS source", a.source) }, "Source file")));
    };

    // Migrate one app and show the result on its card. Returns "ok",
    // "skipped" (an image download failed; CasaOS untouched) or "failed".
    const migrateOne = async (name, btn) => {
      const st = rowStatus[name];
      if (btn) btn.disabled = true;
      st.style.color = ""; st.textContent = "Migrating… (downloading images, stopping the CasaOS copy, then starting it in Procyon)";
      try {
        await api("POST", "/migrate/casaos/" + encodeURIComponent(name));
        st.style.color = "var(--green)"; st.textContent = "Migrated."; picked.delete(name);
        if (btn) btn.remove();
        return "ok";
      } catch (err) {
        const pull = err.data && err.data.stage === "pull";
        st.style.color = "var(--red)";
        st.textContent = (pull ? "Skipped: " : "") + err.message;
        st.append(" ", h("button", { class: "link", onclick: () => modal("Migration log · " + name, err.output || err.message) }, "Show log"));
        if (btn) btn.disabled = false;
        else st.append(" ", h("button", { class: "link", onclick: (e) => migrateOne(name, e.target) }, "Retry"));
        return pull ? "skipped" : "failed";
      }
    };

    go.onclick = async () => {
      go.disabled = true;
      const n = { ok: 0, skipped: 0, failed: 0 };
      for (const name of [...picked]) n[await migrateOne(name)]++;
      const parts = [`${n.ok} app${n.ok === 1 ? "" : "s"} migrated`];
      if (n.skipped) parts.push(`${n.skipped} skipped because an image couldn't be downloaded (CasaOS left as it was)`);
      if (n.failed) parts.push(`${n.failed} failed (their CasaOS copies were restored)`);
      toast(parts.join(", ") + ((n.skipped || n.failed) ? ". Use Retry on those cards." : ""), n.skipped + n.failed > 0);
      if (!n.skipped && !n.failed) setTimeout(() => P.route(), 1200); else setGo();
    };
    setGo();

    view.replaceChildren(head,
      h("div", { class: "form", style: "margin-bottom:18px" },
        h("p", { style: "margin:0" }, `Found ${scan.apps.length} CasaOS app${scan.apps.length === 1 ? "" : "s"} in `, h("code", {}, scan.dir), "."),
        h("p", { class: "muted", style: "margin:0" },
          "Each app's images are downloaded first; if a download fails, that app is skipped and CasaOS is left as it was, so you can retry it. ",
          "Then it is stopped in CasaOS and started in Procyon with the same data folders, ports and Docker volumes. Nothing is copied or deleted, ",
          "and CasaOS's own files are left alone. If the Procyon copy fails to start, the CasaOS copy is put back."),
        h("p", { class: "muted", style: "margin:0" }, "Images from a private registry need a login: add it under ",
          h("a", { href: "#/settings" }, "Settings › Registry logins"), "."),
        h("p", { class: "muted", style: "margin:0" }, "On a VM, take a snapshot first. After migrating, don't start these apps from CasaOS again: both would want the same ports."),
        ready.length ? h("div", {}, go) : h("p", { class: "muted", style: "margin:0" }, "Nothing left to migrate.")),
      scan.apps.length ? h("div", { class: "grid" }, scan.apps.map(card)) : h("div", { class: "empty" }, "CasaOS has no installed apps."));
  };

  // Dashboard nudge while there are CasaOS apps left to migrate.
  P.dashboardSections.push(async () => {
    const { h, api } = P;
    let scan;
    try { scan = await api("GET", "/migrate/casaos"); } catch { return null; }
    const n = scan.found ? scan.apps.filter((a) => a.status === "ready").length : 0;
    if (!n) return null;
    return h("div", { class: "stat", style: "margin:14px 0;display:flex;align-items:center;gap:12px;justify-content:space-between" },
      h("div", {}, h("div", { class: "k" }, "CasaOS detected"), h("div", {}, `${n} CasaOS app${n === 1 ? " is" : "s are"} ready to move into Procyon.`)),
      h("a", { class: "btn primary sm", href: "#/migrate" }, "Migrate"));
  });
})();
