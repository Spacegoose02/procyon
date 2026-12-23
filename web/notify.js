"use strict";
// Notifications: send Procyon's events to ntfy, email, Discord or a webhook.
// Lives on the Settings page. Backend: internal/notify (docs/NOTIFICATIONS.md).
(() => {
  const P = window.Procyon;
  const css = `
.nt-list{display:grid;gap:8px}
.nt-item{display:grid;grid-template-columns:1fr auto;gap:8px;align-items:center;border:1px solid var(--line);border-radius:10px;padding:10px 12px}
.nt-item .nt-name{display:flex;gap:8px;align-items:center;flex-wrap:wrap;font-weight:600}
.nt-item .nt-sub{color:var(--muted);font-size:12px;word-break:break-all;margin-top:2px}
.nt-item .nt-err{color:var(--red);font-size:12px;margin-top:2px;word-break:break-word}
.nt-item .actions{margin:0;justify-content:flex-end}
.nt-item.off{opacity:.6}
.nt-dlg{border:1px solid var(--line);border-radius:14px;background:var(--panel);color:var(--text);padding:0;width:min(560px,94vw);max-height:90vh}
.nt-dlg::backdrop{background:#000a}.nt-dlg form{padding:18px;display:grid;gap:12px}.nt-dlg h3{margin:0}
.nt-field{display:grid;gap:4px;font-size:12px;color:var(--muted)}
.nt-grid{display:grid;grid-template-columns:1fr 1fr;gap:10px}
.nt-chips{display:flex;flex-wrap:wrap;gap:6px}.nt-chips label{border:1px solid var(--line);border-radius:99px;padding:4px 10px;cursor:pointer;display:flex;gap:6px;align-items:center;font-size:12px;color:var(--text)}
.nt-chips input{width:auto;margin:0}.nt-chips label:has(input:checked){border-color:var(--indigo);background:var(--sel)}
.nt-row{display:flex;gap:6px}.nt-row input{flex:1}
.nt-recent{font-size:12px;color:var(--muted);display:grid;gap:4px;margin-top:6px}
.nt-recent .bad{color:var(--red)}
@media(max-width:760px){.nt-grid{grid-template-columns:1fr}.nt-item{grid-template-columns:1fr}.nt-item .actions{justify-content:flex-start}}
`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  const MASK = "••••••••";
  const TYPES = { ntfy: "ntfy", email: "Email", discord: "Discord", webhook: "Webhook" };
  const LEVELS = [["warn", "Problems: warnings and errors"], ["err", "Errors only"], ["info", "Everything: also recoveries, finished backups and updates"]];
  const ago = (t) => {
    const s = Math.round((Date.now() - new Date(t)) / 1000);
    if (s < 60) return "just now";
    if (s < 3600) return Math.round(s / 60) + " min ago";
    if (s < 86400) return Math.round(s / 3600) + " h ago";
    return Math.round(s / 86400) + " d ago";
  };
  const randomTopic = () => "procyon-" + Array.from(crypto.getRandomValues(new Uint8Array(9)), (b) => b.toString(36).padStart(2, "0")).join("").slice(0, 16);

  function target(c) {
    if (c.type === "ntfy") return `${(c.url || "https://ntfy.sh").replace(/\/$/, "")}/${c.topic}`;
    if (c.type === "email") return (c.to || []).join(", ") + ` via ${c.host}`;
    if (c.type === "discord") return "Discord webhook";
    return c.url;
  }

  function dialog(title, build, onSubmit) {
    const { h } = P;
    const err = h("p", { class: "err" });
    const btn = h("button", { class: "btn primary", type: "submit" }, "Save");
    const dlg = h("dialog", { class: "nt-dlg", onclose: () => dlg.remove() });
    const form = h("form", { method: "dialog", onsubmit: async (e) => {
      e.preventDefault(); err.textContent = ""; btn.disabled = true;
      try { if ((await onSubmit()) !== false) dlg.close(); } catch (ex) { err.textContent = ex.message; }
      btn.disabled = false;
    } });
    const { body, extra } = build(err);
    form.append(h("h3", {}, title), body, err, h("div", { class: "foot" }, extra, h("button", { class: "btn", type: "button", onclick: () => dlg.close() }, "Cancel"), btn));
    dlg.append(form);
    document.body.append(dlg);
    dlg.showModal();
  }

  const field = (label, input, hint) => P.h("label", { class: "nt-field" }, label, input, hint ? P.h("span", { class: "hint" }, hint) : null);

  function editChannel(view, ch, save) {
    const { h, api } = P;
    const isNew = !ch;
    const c = ch ? { ...ch } : { id: "", name: "", type: "ntfy", enabled: true, minLevel: "warn", kinds: [], url: "", topic: randomTopic() };
    const secret = (v, ph) => h("input", { type: "password", autocomplete: "new-password", value: v || "", placeholder: ph || "" });
    const name = h("input", { value: c.name, placeholder: "My phone", maxlength: 60, required: true });
    const type = h("select", { disabled: !isNew }, Object.entries(TYPES).map(([v, l]) => h("option", { value: v, selected: v === c.type }, l)));
    const level = h("select", {}, LEVELS.map(([v, l]) => h("option", { value: v, selected: v === (c.minLevel || "warn") }, l)));
    const allKinds = view.kinds || [];
    const kindBoxes = allKinds.map((k) => h("input", { type: "checkbox", value: k.id, checked: !c.kinds || !c.kinds.length || c.kinds.includes(k.id) }));
    const chips = h("div", { class: "nt-chips" }, allKinds.map((k, i) => h("label", {}, kindBoxes[i], k.label)));

    // Per-type fields.
    const nUrl = h("input", { value: c.type === "ntfy" ? c.url || "" : "", placeholder: "https://ntfy.sh" });
    const nTopic = h("input", { value: c.topic || "", placeholder: "procyon-…" });
    const nToken = secret(c.token, "Only for a protected topic or your own server");
    const dUrl = secret(c.type === "discord" ? c.url : "", "https://discord.com/api/webhooks/…");
    const wUrl = h("input", { value: c.type === "webhook" ? c.url || "" : "", placeholder: "https://example.com/hooks/procyon" });
    const wSecret = secret(c.secret, "Optional");
    const eHost = h("input", { value: c.host || "", placeholder: "smtp.gmail.com" });
    const ePort = h("input", { type: "number", min: 1, max: 65535, value: c.port || "", placeholder: "587" });
    const eSec = h("select", {}, [["starttls", "STARTTLS (port 587)"], ["tls", "TLS (port 465)"], ["none", "None (local relay only)"]].map(([v, l]) => h("option", { value: v, selected: v === (c.security || "starttls") }, l)));
    const eUser = h("input", { value: c.username || "", autocomplete: "off" });
    const ePass = secret(c.password, "App password");
    const eFrom = h("input", { value: c.from || "", placeholder: "Procyon <you@gmail.com>" });
    const eTo = h("input", { value: (c.to || []).join(", "), placeholder: "you@example.com" });

    const boxes = {
      ntfy: h("div", { style: "display:grid;gap:10px" },
        h("div", { class: "nt-grid" }, field("Server", nUrl, "ntfy.sh or your own ntfy app"),
          field("Topic", h("div", { class: "nt-row" }, nTopic, h("button", { class: "btn sm", type: "button", onclick: () => { nTopic.value = randomTopic(); } }, "New"))),
          ),
        field("Access token", nToken),
        h("p", { class: "hint" }, "Install the ntfy app on your phone and subscribe to this topic. Anyone who knows a topic on ntfy.sh can read it, so keep the random name or use a token.")),
      discord: h("div", { style: "display:grid;gap:10px" }, field("Webhook URL", dUrl, "In Discord: Server Settings, Integrations, Webhooks, New Webhook, Copy Webhook URL.")),
      webhook: h("div", { style: "display:grid;gap:10px" }, field("URL", wUrl, "Procyon POSTs JSON: server, level, kind, subject, title, text and time."),
        field("Signing secret", wSecret, "Adds X-Procyon-Signature: sha256=<HMAC of the body> so the receiver can check the sender.")),
      email: h("div", { style: "display:grid;gap:10px" },
        h("div", { class: "nt-grid" }, field("SMTP server", eHost), field("Port", ePort), field("Security", eSec), h("span"),
          field("User name", eUser), field("Password", ePass)),
        field("From", eFrom), field("To", eTo, "One or more addresses, separated by commas."),
        h("p", { class: "hint" }, "Gmail and Outlook need an app password, not your account password.")),
    };
    const typeBox = h("div");
    const showType = () => typeBox.replaceChildren(boxes[type.value]);
    type.addEventListener("change", showType);
    showType();

    const current = () => {
      const t = type.value;
      const checked = kindBoxes.filter((b) => b.checked).map((b) => b.value);
      const out = {
        id: c.id || (name.value.toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "").slice(0, 30) || t) + "-" + Math.random().toString(36).slice(2, 6),
        name: name.value.trim(), type: t, enabled: c.enabled !== false, minLevel: level.value,
        kinds: checked.length === allKinds.length ? [] : checked,
      };
      if (!checked.length) throw new Error("Pick at least one kind of event");
      if (t === "ntfy") Object.assign(out, { url: nUrl.value.trim(), topic: nTopic.value.trim(), token: nToken.value });
      if (t === "discord") out.url = dUrl.value.trim();
      if (t === "webhook") Object.assign(out, { url: wUrl.value.trim(), secret: wSecret.value });
      if (t === "email") Object.assign(out, { host: eHost.value.trim(), port: +ePort.value || 0, security: eSec.value, username: eUser.value.trim(),
        password: ePass.value, from: eFrom.value.trim(), to: eTo.value.split(",").map((s) => s.trim()).filter(Boolean) });
      if (!c.id) c.id = out.id; // keep one id across test and save
      return out;
    };
    dialog(isNew ? "Add a notification channel" : "Edit " + c.name, (err) => {
      const result = h("span", { class: "hint" });
      const test = h("button", { class: "btn", type: "button", onclick: async () => {
        err.textContent = ""; test.disabled = true; result.textContent = "Sending…";
        try { await api("POST", "/notify/test", current()); result.textContent = "Sent. Check that it arrived."; }
        catch (e) { result.textContent = ""; err.textContent = e.message; }
        test.disabled = false;
      } }, "Send test");
      return {
        body: h("div", { style: "display:grid;gap:12px" },
          h("div", { class: "nt-grid" }, field("Name", name), field("Type", type)),
          typeBox,
          field("Send", level),
          h("div", { class: "nt-field" }, "About", chips)),
        extra: h("span", { style: "display:flex;gap:8px;align-items:center;margin-right:auto" }, test, result),
      };
    }, async () => {
      const next = current();
      await save((list) => isNew ? [...list, next] : list.map((x) => x.id === next.id ? next : x));
    });
  }

  async function section() {
    const { h, api, toast } = P;
    let view = await api("GET", "/notify/settings");
    const box = h("div", { class: "section", id: "notifications" });
    const save = async (change) => {
      view = await api("PUT", "/notify/settings", { channels: change(view.channels) });
      draw();
    };
    const draw = () => {
      const list = h("div", { class: "nt-list" }, view.channels.map((c) => {
        const st = view.status[c.id] || {};
        const levelText = { info: "everything", warn: "warnings and errors", err: "errors only" }[c.minLevel];
        const kinds = c.kinds && c.kinds.length ? c.kinds.length + " kinds" : "all events";
        return h("div", { class: "nt-item" + (c.enabled ? "" : " off") },
          h("div", {},
            h("div", { class: "nt-name" }, c.name, h("span", { class: "pill" }, TYPES[c.type] || c.type), c.enabled ? null : h("span", { class: "pill" }, "off")),
            h("div", { class: "nt-sub" }, target(c)),
            h("div", { class: "nt-sub" }, `${levelText}, ${kinds}` + (st.lastSent ? ` · last sent ${ago(st.lastSent)}` : "") + (st.dropped ? ` · ${st.dropped} over the hourly limit` : "")),
            st.lastError ? h("div", { class: "nt-err" }, `Failed ${ago(st.errorAt)}: ${st.lastError}`) : null),
          h("div", { class: "actions" },
            h("button", { class: "btn sm", onclick: async (e) => {
              e.target.disabled = true;
              try { await api("POST", "/notify/test", c); toast("Test sent to " + c.name); } catch (ex) { toast(ex.message, true); }
              e.target.disabled = false; view = await api("GET", "/notify/settings"); draw();
            } }, "Test"),
            h("button", { class: "btn sm", onclick: () => editChannel(view, c, save) }, "Edit"),
            h("button", { class: "btn sm", onclick: () => save((l) => l.map((x) => x.id === c.id ? { ...x, enabled: !x.enabled } : x)).catch((ex) => toast(ex.message, true)) }, c.enabled ? "Turn off" : "Turn on"),
            h("button", { class: "btn sm danger", onclick: () => { if (confirm(`Remove ${c.name}?`)) save((l) => l.filter((x) => x.id !== c.id)).catch((ex) => toast(ex.message, true)); } }, "Remove")));
      }));
      const recent = view.recent && view.recent.length ? h("details", {}, h("summary", { class: "hint" }, "Recent deliveries"),
        h("div", { class: "nt-recent" }, view.recent.slice(0, 20).map((d) => h("div", { class: d.error ? "bad" : "" },
          `${new Date(d.t).toLocaleString([], { dateStyle: "short", timeStyle: "short" })} · ${d.channel} · ${d.title}` + (d.error ? ` · ${d.error}` : ""))))) : null;
      box.replaceChildren(h("h3", {}, "Notifications"),
        h("p", { class: "hint" }, "Get backup failures, disk warnings, power events, app crashes, alerts and updates on your phone, by email or in Discord. " +
          `Repeats of the same event within ${view.limits.dedupeMinutes} minutes are skipped, and each channel sends at most ${view.limits.hourly} messages an hour.`),
        view.channels.length ? list : h("p", { class: "muted" }, "No channels yet."),
        recent || "",
        h("p", { class: "hint" }, "From User Scripts: procyon notify -level warn -title \"Disk check\" \"Something happened\""),
        h("div", { class: "foot" }, h("button", { class: "btn primary", type: "button", onclick: () => editChannel(view, null, save) }, "Add channel")));
    };
    draw();
    return box;
  }

  P.settingsSections.push(() => {
    const box = P.h("div", { class: "section", id: "notifications" }, P.h("h3", {}, "Notifications"), P.h("p", { class: "muted" }, "Loading…"));
    section().then((n) => box.replaceWith(n)).catch((e) => box.append(P.h("p", { class: "err" }, e.message)));
    return box;
  });
})();
