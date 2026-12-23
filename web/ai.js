"use strict";
// AI assistant module. The server runs the model and tools (internal/ai);
// this file is the chat page, approvals, settings, and the hooks that put
// the assistant on app cards and the dashboard.
(() => {
  const P = window.Procyon;
  if (P.pages.assistant) return; // already loaded
  const KEY = "procyon.ai.chat";
  const load = () => { try { return JSON.parse(sessionStorage.getItem(KEY)) || []; } catch { return []; } };
  const save = (msgs) => sessionStorage.setItem(KEY, JSON.stringify(msgs));

  // The calls waiting for approval are kept beside the chat, so the card is
  // still there after visiting another page or reloading. Once answered they
  // are marked: if the page closes before the result arrives, the card must
  // not come back and run the same action twice.
  const ASK = KEY + ".pending";
  const saveAsk = (v) => v ? sessionStorage.setItem(ASK, JSON.stringify(v)) : sessionStorage.removeItem(ASK);
  const loadAsk = () => { try { return JSON.parse(sessionStorage.getItem(ASK)); } catch { return null; } };
  function openCalls(msgs) {
    const last = msgs[msgs.length - 1];
    if (!last || last.role !== "assistant" || !(last.calls || []).length) return null;
    const saved = loadAsk();
    const same = saved && saved.calls.every((c) => last.calls.some((x) => x.id === c.id));
    return same ? saved : { calls: last.calls.map((c) => ({ ...c, description: "" })) };
  }
  const UNKNOWN = "The connection closed before the result came back, so I can't tell whether that finished. Ask me to check.";

  const css = `
.ai{display:grid;grid-template-columns:1fr 300px;gap:16px;align-items:start}
.ai-chat{background:var(--panel);border:1px solid var(--line);border-radius:12px;display:flex;flex-direction:column;min-height:60vh;max-height:calc(100vh - 140px)}
.ai-log{flex:1;overflow:auto;padding:16px;display:flex;flex-direction:column;gap:10px}
.ai-msg{padding:10px 14px;border-radius:12px;max-width:85%;white-space:pre-wrap;line-height:1.45}
.ai-msg.user{align-self:flex-end;background:var(--sel);border:1px solid var(--sel-line)}
.ai-msg.assistant{align-self:flex-start;background:var(--panel2);border:1px solid var(--line)}
.ai-row{align-self:flex-start;display:flex;gap:8px;align-items:flex-end;max-width:85%;min-width:0}
.ai-row .ai-msg{max-width:none;min-width:0;overflow-wrap:anywhere}
.ai-row.err-row .ai-msg{border-color:var(--red);color:var(--text)}
.ai-av{flex:none;line-height:0;margin-bottom:2px}
.ai-av.still .pip *{animation:none!important}
.ai-who{display:block;font-size:11px;color:var(--muted);margin-bottom:2px;white-space:normal}
.ai-tool{align-self:flex-start;font-size:12px;color:var(--muted)}.ai-tool summary{cursor:pointer}
.ai-tool pre{white-space:pre-wrap;max-height:200px;overflow:auto;background:var(--bg);padding:8px;border-radius:6px}
.ai-tool.bad summary{color:var(--red)}
.ai-approve{align-self:stretch;border:1px solid var(--amber);border-radius:12px;padding:12px;display:grid;gap:8px;background:var(--warn-bg)}
.ai-approve pre{margin:0;font-size:12px;white-space:pre-wrap}
.ai-input{display:flex;gap:8px;padding:12px;border-top:1px solid var(--line)}.ai-input textarea{resize:none;height:44px}
.ai-side{background:var(--panel);border:1px solid var(--line);border-radius:12px;padding:14px;display:grid;gap:10px}
.ai-side label{font-size:12px;color:var(--muted);display:grid;gap:4px}.ai-side .radio{display:flex;gap:6px;align-items:center;color:var(--text);font-size:14px}.ai-side .radio input{width:auto}
.ai-ask{display:flex;gap:8px;margin-bottom:24px}
.ai-sugg{display:flex;flex-wrap:wrap;gap:6px}
@media(max-width:900px){.ai{grid-template-columns:1fr}}
@media(max-width:600px){.ai-row{max-width:94%;gap:6px}.ai-msg{max-width:94%}.ai-log{padding:12px}}`;
  document.head.append(Object.assign(document.createElement("style"), { textContent: css }));

  let busy = false;
  let view = null; // the chat page last opened; a reply that comes in later draws there
  let chat = 0; // goes up with New chat, so a late reply can't bring the old chat back

  async function send(msgs, decisions) {
    const mine = chat;
    const asked = decisions && openCalls(msgs);
    if (asked) saveAsk({ ...asked, answered: true });
    busy = true; draw(msgs, null, true);
    try {
      const r = await P.api("POST", "/ai/chat", { messages: msgs, decisions });
      if (mine !== chat) return;
      save(r.messages);
      saveAsk(r.pending && r.pending.length ? { calls: r.pending } : null);
      busy = false;
      draw(r.messages, r.pending);
      for (const a of r.actions || []) await act(a);
    } catch (e) {
      if (mine !== chat) return;
      busy = false;
      // The server sends back what happened before the error (tools that
      // already ran), so nothing runs twice.
      const got = e.data && e.data.messages;
      if (got && got.length) { save(got); msgs = got; }
      draw(msgs, null, false, e.message);
    }
  }

  async function act(a) {
    if (a.kind === "navigate" && typeof a.data === "string" && a.data.startsWith("#/")) location.hash = a.data;
    if (a.kind === "install_form" && a.data) {
      // app.js opens #/new/<id> from state.imported (the store's import hook).
      const draft = { ...a.data, id: "ai-draft-" + Date.now() };
      draft.name ||= (draft.image || "app").split("/").pop().split(":")[0].toLowerCase().replace(/[^a-z0-9_-]/g, "-");
      P.state.imported = draft;
      P.toast("The assistant filled in the install form. Review it and click Install.");
      location.hash = "#/new/" + encodeURIComponent(draft.id);
    }
  }

  // The mascot (Baxter by default, web/fun.js) sits beside the assistant's
  // replies. Only the newest one moves, with a mood for the moment: thinking
  // while waiting, happy after a reply, worried when a tool failed, curious
  // while asking for approval, dizzy on an error. Older ones stay still.
  // Without fun.js, or with the mascot off, replies are plain bubbles.
  function said(text, mood, opts = {}) {
    const { h } = P;
    const av = P.pipFor ? P.pipFor(mood, { size: innerWidth <= 600 ? 36 : 44, label: "" }) : null;
    const msg = h("div", { class: "ai-msg assistant" }, opts.who && av ? h("span", { class: "ai-who" }, P.mascotName()) : null, text);
    if (!av) return opts.err ? h("div", { class: "err" }, text) : msg;
    return h("div", { class: "ai-row" + (opts.still ? "" : " live") + (opts.err ? " err-row" : ""), title: P.mascotName() },
      h("span", { class: "ai-av" + (opts.still ? " still" : ""), "aria-hidden": "true" }, av), msg);
  }

  // moodFor picks the newest reply's mood from the turn that produced it:
  // worried if any tool in it failed, else happy.
  function moodFor(msgs, i) {
    for (let j = i - 1; j >= 0 && msgs[j].role !== "user"; j--)
      if (msgs[j].role === "tool" && (msgs[j].results || []).some((r) => r.isError)) return "worried";
    return "happy";
  }

  function bubble(m, i, msgs, live) {
    const { h } = P;
    if (m.role === "user") return [h("div", { class: "ai-msg user" }, m.text)];
    if (m.role === "assistant") {
      if (!m.text) return [];
      const newest = live && i === msgs.findLastIndex((x) => x.role === "assistant" && x.text);
      const first = i === msgs.findIndex((x) => x.role === "assistant" && x.text);
      return [said(m.text, newest ? moodFor(msgs, i) : "idle", { still: !newest, who: first })];
    }
    if (m.role === "tool") return (m.results || []).map((r) =>
      h("details", { class: "ai-tool" + (r.isError ? " bad" : "") }, h("summary", {}, (r.isError ? "⚠ " : "✓ ") + "Used " + r.name), h("pre", {}, r.output)));
    return [];
  }

  function approval(msgs, pending) {
    const { h } = P;
    const decisions = {};
    const box = h("div", { class: "ai-approve" }, h("b", {}, "The assistant wants to:"));
    for (const p of pending) {
      let input = ""; try { input = JSON.stringify(p.input, null, 1); } catch {}
      box.append(h("div", {}, h("div", {}, p.name + " · ", h("span", { class: "muted" }, p.description)), h("pre", {}, input)));
    }
    const decide = (ok) => { for (const p of pending) decisions[p.id] = ok; send(msgs, decisions); };
    box.append(h("div", { class: "actions" },
      h("button", { class: "btn sm primary", onclick: () => decide(true) }, pending.length > 1 ? "Approve all" : "Approve"),
      h("button", { class: "btn sm", onclick: () => decide(false) }, "Decline"),
      h("span", { class: "hint" }, "Or type a message to do something else instead.")));
    return box;
  }

  function draw(msgs, pending, thinking, error) {
    const { h } = P;
    const log = view && view.querySelector(".ai-log"); if (!log) return;
    // The newest reply moves only when nothing comes after it.
    const live = !thinking && !error && !(pending && pending.length);
    log.replaceChildren(...msgs.flatMap((m, i) => bubble(m, i, msgs, live)).filter(Boolean));
    const hi = P.mascotOn && P.mascotOn() ? `Hi, I'm ${P.mascotName()}! ` : "";
    if (!msgs.length) log.append(said(hi + "Ask me to install apps, explain errors, or check on your server. I ask before changing anything.", "wave"),
      h("div", { class: "ai-sugg" }, ["What's running right now?", "Install Jellyfin with my GPU", "Set up a local AI chat with Ollama and Open WebUI", "Why is my app crashing?"].map((s) =>
        h("button", { class: "btn sm", onclick: () => ask(s) }, s))));
    if (pending && pending.length) log.append(said("Can I go ahead with this?", "curious"), approval(msgs, pending));
    if (thinking) log.append(said("Thinking…", "thinking"));
    if (error) log.append(said(error, "oops", { err: true }));
    log.scrollTop = log.scrollHeight;
    const btn = view.querySelector(".ai-input button"); if (btn) btn.disabled = busy;
  }

  // ask sends a message. A message sent instead of an approval declines the
  // waiting calls (the server gives them a result). Returns false when it
  // can't send now, so the caller keeps the text.
  function ask(text) {
    text = (text || "").trim(); if (!text || busy) return false;
    const msgs = load(); msgs.push({ role: "user", text }); save(msgs); saveAsk(null);
    send(msgs);
    return true;
  }

  // AI setup lives on the Settings page.
  async function settingsSection() {
    const { h, api, toast } = P;
    const s = await api("GET", "/ai/settings");
    const row = (l, el, hint) => h("div", { class: "row" }, h("label", {}, l), h("div", {}, el, hint ? h("div", { class: "hint" }, hint) : null));
    const models = h("select", {}, s.ollamaModel ? h("option", { value: s.ollamaModel }, s.ollamaModel) : h("option", { value: "" }, "(load models first)"));
    const url = h("input", { value: s.ollamaUrl || "", placeholder: "http://127.0.0.1:11434" });
    const cModel = h("input", { value: s.anthropicModel || "", placeholder: "claude-opus-5-5" });
    const key = h("input", { type: "password", autocomplete: "off", placeholder: s.hasKey ? "Saved. Leave blank to keep it." : "sk-ant-…" });
    const result = h("div", { class: "hint" });
    const prov = h("div", { class: "gpu-opts" }, [["", "Off"], ["ollama", "Local model (Ollama)"], ["anthropic", "Claude (your API key)"]].map(([val, label]) =>
      h("label", {}, h("input", { type: "radio", name: "ai-prov", value: val, checked: (s.provider || "") === val, onchange: () => { s.provider = val; show(); } }), label)));
    const loadModels = async () => {
      try {
        const list = await api("GET", "/ai/ollama/models?url=" + encodeURIComponent(url.value.trim()));
        models.replaceChildren(...list.map((m) => h("option", { value: m, selected: m === s.ollamaModel }, m)));
        if (!list.length) toast("Ollama has no models yet. Pull one that supports tools, such as qwen3 or llama3.1.", true);
      } catch (e) { toast(e.message, true); }
    };
    const ollamaBox = h("div", { class: "multi" },
      row("Ollama URL", url, "Install Ollama from the App Store. It runs privately on this server."),
      row("Model", h("div", { style: "display:flex;gap:8px" }, models, h("button", { class: "btn sm", type: "button", style: "white-space:nowrap", onclick: loadModels }, "Load models")),
        "Pick a model that supports tool calling."));
    const claudeBox = h("div", { class: "multi" },
      row("API key", h("div", { style: "display:flex;gap:8px" }, key,
        s.hasKey ? h("button", { class: "btn sm danger", type: "button", onclick: async () => {
          try { await api("PUT", "/ai/settings", { ...current(), anthropicKey: "", clearKey: true }); toast("API key removed"); P.route(); } catch (e) { toast(e.message, true); } } }, "Remove") : null),
        h("span", {}, "Create one at ", h("a", { href: "https://console.anthropic.com/settings/keys", target: "_blank", rel: "noopener" }, "console.anthropic.com"), ". Chats are sent to Anthropic.")),
      row("Model", cModel, "Leave blank for claude-opus-5-5."));
    const show = () => { ollamaBox.classList.toggle("hidden", s.provider !== "ollama"); claudeBox.classList.toggle("hidden", s.provider !== "anthropic"); testBtn.disabled = !s.provider; };
    const current = () => ({ provider: s.provider || "", ollamaUrl: url.value.trim(), ollamaModel: models.value, anthropicModel: cModel.value.trim(), anthropicKey: key.value.trim() });
    const testBtn = h("button", { class: "btn", type: "button", onclick: async () => {
      testBtn.disabled = true; result.className = "hint"; result.textContent = "Testing…";
      try { const r = await api("POST", "/ai/test", current()); result.textContent = `Connected in ${r.seconds}s: “${r.reply}”`; }
      catch (e) { result.className = "err"; result.textContent = e.message; }
      testBtn.disabled = false;
    } }, "Test connection");
    show();
    return h("div", { class: "section", id: "ai-settings" }, h("h3", {}, "AI assistant"), h("div", { class: "multi" },
      row("Model provider", prov, "Choose where the AI model runs, or turn the assistant off."),
      ollamaBox, claudeBox, result,
      h("div", { class: "foot" }, testBtn, h("button", { class: "btn primary", type: "button", onclick: async () => {
        try { await api("PUT", "/ai/settings", current()); key.value = ""; toast("AI settings saved"); } catch (e) { toast(e.message, true); } } }, "Save"))));
  }
  // settingsSections are synchronous: return a placeholder and fill it in.
  P.settingsSections.push(() => {
    const box = P.h("div", { class: "section", id: "ai-settings" }, P.h("h3", {}, "AI assistant"), P.h("p", { class: "muted" }, "Loading…"));
    settingsSection().then((n) => box.replaceWith(n)).catch((e) => box.append(P.h("p", { class: "err" }, e.message)));
    return box;
  });

  P.pages.assistant = async (el, arg) => {
    const { h } = P;
    const st = await P.api("GET", "/ai/settings");
    if (!el.isConnected) return; // left before it loaded
    view = el;
    const setup = st.provider
      ? h("div", { class: "hint" }, "Using ", st.provider === "ollama" ? `Ollama (${st.ollamaModel || "no model chosen"})` : `Claude (${st.anthropicModel || "claude-opus-5-5"})`, ". ", h("a", { href: "#/settings" }, "Change in Settings"))
      : h("div", {}, h("p", {}, "The assistant isn't set up yet."), h("a", { class: "btn primary", href: "#/settings" }, "Set up in Settings"));
    const input = h("textarea", { placeholder: "Ask anything about your server…", onkeydown: (e) => { if (e.key === "Enter" && !e.shiftKey) { e.preventDefault(); if (ask(input.value)) input.value = ""; } } });
    view.replaceChildren(
      h("div", { class: "head" }, h("h2", {}, "Assistant"), h("button", { class: "btn", onclick: () => { chat++; busy = false; save([]); saveAsk(null); draw([]); } }, "New chat")),
      h("div", { class: "ai" },
        h("div", { class: "ai-chat" }, h("div", { class: "ai-log" }),
          h("div", { class: "ai-input" }, input, h("button", { class: "btn primary", onclick: () => { if (ask(input.value)) input.value = ""; } }, "Send"))),
        h("div", { class: "ai-side" }, h("h3", {}, "Setup"), setup)));
    const msgs = load(), open = busy ? null : openCalls(msgs);
    draw(msgs, open && !open.answered ? open.calls : null, busy, open && open.answered ? UNKNOWN : undefined);
    if (arg) {
      history.replaceState(null, "", "#/assistant");
      if (!ask(arg)) { input.value = arg; P.toast("The assistant is still working on your last message. Send this one when it's done."); }
    }
  };
  P.nav.push({ page: "assistant", label: "Assistant", order: 10 });

  // "Ask AI" on each app card: diagnose with logs.
  P.appActions.push((a) => P.h("button", { class: "btn sm", title: "Ask the assistant about this app", onclick: () => {
    const q = a.state === "running" ? `Check on ${a.name}: read its logs and tell me if anything looks wrong.` : `${a.name} is ${a.state}. Read its logs and explain why, then suggest a fix.`;
    location.hash = "#/assistant/" + encodeURIComponent(q);
  } }, "Ask AI"));

  // A quick-ask bar on the dashboard.
  P.dashboardSections.push(Object.assign(async () => {
    const { h } = P;
    const input = h("input", { placeholder: "Ask the assistant… e.g. \"install Jellyfin with my GPU\"" });
    const go = () => { if (input.value.trim()) location.hash = "#/assistant/" + encodeURIComponent(input.value.trim()); };
    input.addEventListener("keydown", (e) => { if (e.key === "Enter") go(); });
    return h("div", { class: "ai-ask" }, input, h("button", { class: "btn primary", onclick: go }, "Ask"));
  }, { id: "assistant", title: "Assistant", w: 9, order: 10 }));
})();
