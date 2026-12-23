"use strict";
// AI agents: access tokens that let Claude Code, Claude Desktop and other MCP
// clients use this server. Lives in Settings; a token is shown once, right
// after it is made. Backend: internal/mcp.
(() => {
  const P = window.Procyon;

  document.head.append(Object.assign(document.createElement("style"), { textContent: `
.mcp-row{grid-template-columns:minmax(0,1fr) auto}.mcp-row>div{min-width:0;overflow-wrap:anywhere}.mcp-row .pill{margin-left:6px}
.pill.mcp-full{color:var(--amber);border-color:var(--warn-line)}
.mcp-new{border:1px solid var(--line);background:var(--panel2);border-radius:10px;padding:12px 14px;margin-bottom:14px;display:grid;gap:10px}
.mcp-new p{margin:0}
.mcp-snip{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:8px;align-items:start}
.mcp-snip pre{margin:0;padding:8px 10px;background:var(--bg);border:1px solid var(--line);border-radius:8px;font-size:12px;white-space:pre-wrap;overflow-wrap:anywhere}
.mcp-new summary{cursor:pointer}.mcp-new details[open] summary{margin-bottom:8px}
` }));

  // Works on plain-http LAN pages too, where navigator.clipboard is missing.
  async function copy(text) {
    try {
      if (navigator.clipboard && window.isSecureContext) await navigator.clipboard.writeText(text);
      else {
        const t = P.h("textarea", { style: "position:fixed;opacity:0" }); t.value = text;
        document.body.append(t); t.select(); const ok = document.execCommand("copy"); t.remove();
        if (!ok) throw new Error("copy failed");
      }
      P.toast("Copied");
    } catch { P.toast("Couldn't copy. Select the text instead.", true); }
  }

  const day = (t) => new Date(t).toLocaleDateString([], { year: "numeric", month: "short", day: "numeric" });

  function section() {
    const { h, api, toast } = P;
    const url = location.origin + "/api/mcp";
    const list = h("div", { class: "multi", style: "margin-bottom:14px" }, h("p", { class: "muted" }, "Loading…"));
    const fresh = h("div", {});
    const name = h("input", { placeholder: "Claude Code on my laptop", maxlength: "60", autocomplete: "off", "aria-label": "Name" });
    const access = h("select", { "aria-label": "Access" }, h("option", { value: "read" }, "Read-only"), h("option", { value: "control" }, "Start and stop"), h("option", { value: "update" }, "Start, stop and update"), h("option", { value: "full" }, "Full access"));
    const accessName = { control: "start and stop", update: "start, stop and update", full: "full access" };
    const days = h("select", { "aria-label": "Expires" }, h("option", { value: "30" }, "In 30 days"), h("option", { value: "90" }, "In 90 days"),
      h("option", { value: "365" }, "In 1 year"), h("option", { value: "0" }, "Never"));
    days.value = "90";
    const accessHint = h("p", { class: "hint", style: "margin:0" });
    let counts = null;
    const drawHint = () => {
      const n = counts && counts[access.value + "Tools"];
      accessHint.textContent = access.value === "full"
        ? `Full access is like giving the agent root on this server${n ? ` (${n} tools)` : ""}. It can stop and remove apps, format disks and run scripts, and Procyon doesn't ask you first. Your agent's own approval prompts are the only check.`
        : access.value === "control"
        ? `The agent can look things up, and start, stop and restart apps and VMs${n ? ` (${n} tools)` : ""}. It can't update, change or remove them, force a VM off, or change anything else. Procyon doesn't ask you first.`
        : access.value === "update"
        ? `The agent can look things up, start, stop and restart apps and VMs, and update apps${n ? ` (${n} tools)` : ""}. An update that fails its health check is undone. It can't change or remove apps, force a VM off, or change anything else. Procyon doesn't ask you first.`
        : `The agent can look things up but not change anything${n ? ` (${n} tools)` : ""}. It can read logs, app settings and User Scripts, which may contain private information.`;
    };
    access.onchange = drawHint;
    drawHint();
    const row = (l, el) => h("div", { class: "row" }, h("label", {}, l), el);
    const snip = (text) => h("div", { class: "mcp-snip" }, h("pre", {}, text), h("button", { class: "btn sm", type: "button", onclick: () => copy(text) }, "Copy"));

    const load = async () => {
      try {
        const res = await api("GET", "/mcp/tokens");
        counts = res; drawHint();
        list.replaceChildren(...(res.tokens.length ? res.tokens.map((t) => {
          const expired = t.expires && new Date(t.expires) <= new Date();
          return h("div", { class: "multi-row mcp-row" },
            h("div", {}, h("b", {}, t.name),
              h("span", { class: "pill" + (t.access === "full" ? " mcp-full" : "") }, accessName[t.access] || "read-only"),
              h("div", { class: "hint" }, [t.lastUsed ? "Last used " + day(t.lastUsed) : "Never used",
                expired ? "expired " + day(t.expires) : t.expires ? "expires " + day(t.expires) : "never expires"].join(" · "))),
            h("button", { class: "btn sm", type: "button", "aria-label": "Revoke " + t.name, onclick: async () => {
              if (!confirm(`Revoke ${t.name}? The agent using it can't connect any more.`)) return;
              try { await api("DELETE", "/mcp/tokens/" + encodeURIComponent(t.id)); toast("Revoked " + t.name); fresh.replaceChildren(); load(); }
              catch (e) { toast(e.message, true); }
            } }, "Revoke"));
        }) : [h("p", { class: "muted", style: "margin:0" }, "No access tokens yet, so no agent can connect.")]));
      } catch (e) { list.replaceChildren(h("p", { class: "err" }, e.message)); }
    };

    const showSecret = (t, secret) => {
      const desktopArgs = ["-y", "mcp-remote", url, "--header", "Authorization:${AUTH_HEADER}", "--no-oauth"];
      if (location.protocol === "http:") desktopArgs.push("--allow-http");
      const box = h("div", { class: "mcp-new", role: "status" },
        h("p", {}, h("b", {}, `Token for ${t.name}. `), "Copy it now, because Procyon won't show it again."),
        snip(secret),
        h("p", { class: "hint" }, "Claude Code: run this command, then ask it something like \"what's running on my server?\""),
        snip(`claude mcp add --transport http procyon ${url} --header "Authorization: Bearer ${secret}"`),
        h("details", {}, h("summary", { class: "hint" }, "Claude Desktop and other agents"),
          h("p", { class: "hint", style: "margin-bottom:8px" }, "Agents that can connect to an MCP server over HTTP need this address and the header \"Authorization: Bearer\" with the token:"),
          snip(url),
          h("p", { class: "hint", style: "margin:8px 0" }, "Claude Desktop: add this to claude_desktop_config.json (Settings, Developer, Edit Config). It needs Node.js on that computer."),
          snip(JSON.stringify({ mcpServers: { procyon: { command: "npx", args: desktopArgs, env: { AUTH_HEADER: "Bearer " + secret } } } }, null, 2))),
        h("div", { class: "foot" }, h("button", { class: "btn", type: "button", onclick: () => fresh.replaceChildren() }, "Done")));
      fresh.replaceChildren(box);
      box.scrollIntoView({ block: "nearest" });
    };

    const add = h("button", { class: "btn primary", type: "button", onclick: async () => {
      add.disabled = true;
      try {
        const res = await api("POST", "/mcp/tokens", { name: name.value, access: access.value, days: Number(days.value) });
        name.value = ""; access.value = "read"; drawHint();
        showSecret(res.token, res.secret);
        load();
      } catch (e) { toast(e.message, true); }
      finally { add.disabled = false; }
    } }, "Create token");

    load();
    return h("div", { class: "section", id: "agents" }, h("h3", {}, "AI agents"),
      h("p", { class: "hint" }, "Let Claude Code, Claude Desktop or another AI agent use this server through MCP, with the same tools as the Assistant. ",
        "Each agent needs its own access token. ",
        h("a", { href: P.docsURL, target: "_blank", rel: "noopener noreferrer" }, "See the docs")),
      location.protocol === "http:" ? h("p", { class: "hint" }, "You opened Procyon over plain HTTP, so a token used at this address can be read by others on the network. Turn on HTTPS on the Proxy page to protect it.") : null,
      list, fresh,
      h("div", { class: "multi" }, row("Name", name), row("Access", access), accessHint, row("Expires", days),
        h("div", { class: "foot" }, add)));
  }

  P.settingsSections.push(section);
})();
