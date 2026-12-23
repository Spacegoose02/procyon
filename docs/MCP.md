# AI agents (MCP server)

Claude Code, Claude Desktop and other AI agents can use your server through the
[Model Context Protocol](https://modelcontextprotocol.io). They get the same tools as the built-in
[Assistant](AI.md): "what's running on my server?", "why did Sonarr crash last night?", or, with full access,
"update every app that has a new version".

Nothing can connect until you make an **access token** in **Settings → AI agents**.

![AI agents in Settings](screenshots/140-ai-agents.png)

## Connect an agent

1. Open **Settings → AI agents**, name the token after the agent or computer that will use it, and press
   **Create token**. Tokens are read-only and last 90 days unless you choose otherwise.
2. Copy the token or one of the ready-made snippets. Procyon shows the token once.
3. **Claude Code:** run the command it gives you:

   ```bash
   claude mcp add --transport http procyon http://<server>/api/mcp --header "Authorization: Bearer <token>"
   ```

   **Claude Desktop:** open **Claude Desktop and other agents**, and add the snippet to `claude_desktop_config.json`.
   It uses [`mcp-remote`](https://github.com/geelen/mcp-remote), so that computer needs Node.js.

   **Other agents:** use the address `http://<server>/api/mcp` (Streamable HTTP) with the header
   `Authorization: Bearer <token>`.

![A new token with its snippets](screenshots/141-ai-agents-token.png)

Connectors added on claude.ai connect from Anthropic's servers, not from your computer, so they can't reach a server
that is only on your home network.

## What a token can do

| | Read-only (default) | Start and stop | Start, stop and update | Full access |
|---|---|---|---|---|
| Look things up: apps, logs, Doctor, monitoring, disks, backups | yes | yes | yes | yes |
| Start, stop and restart apps; start, shut down and reboot VMs | no | yes | yes | yes |
| Update apps | no | no | yes | yes |
| Change anything else: edit and remove apps, run scripts, format disks, change the network | no | no | no | yes |
| Asks you in Procyon first | not needed | **no** | **no** | **no** |

- **Start and stop** is for another program that needs a few buttons, such as a dashboard for several servers. It can
  use only `app_action` and `vms_action`, and only the actions above. It can't force a VM off. Updating Procyon never adds
  to what these tokens can do. An app that stops takes its service with it, so still treat the token as a secret.
- **Start, stop and update** adds `updates_update`, which moves one app to the newest images its settings name. Procyon
  checks the app's health afterwards and goes back to the old version if that fails. It can't change which image an app
  uses, or update Procyon itself or the server's packages.

- **Full access is like giving the agent root.** The built-in Assistant shows an Approve card before each change. An
  outside agent's changes run right away, so its own approval prompts are the only check. Give full access only to an
  agent that asks you before it uses a tool.
- **Read-only still reads.** Logs, app settings, file names and User Scripts can hold private information, and the agent sends
  what it reads to its AI model. Passwords in app settings and logs are hidden the same way as for the Assistant, which
  goes by name: one in a variable called `FOO` that isn't marked secret still gets through.
- Logs and app settings can contain text written by strangers. Agents are told to treat it as data, but a model can
  still be fooled, which is another reason to stay with read-only.

Which tools count as read-only is decided by each tool's `Confirm` flag (see [AI](AI.md#adding-tools-required-for-new-features)):
the ones that make the Assistant ask first are the ones a read-only token can't use. The two levels in between also get the
short list in `internal/mcp/control.go`. Tools that only open a page in
your browser are left out.

## Keep it safe

- **Use HTTPS.** Over plain HTTP the token crosses your network unencrypted. Turn on HTTPS in [Proxy](PROXY.md) and use
  that address. With the local CA, the agent's computer has to trust it (Node.js: `NODE_EXTRA_CA_CERTS`).
- From outside your home, connect through [Tailscale or WireGuard](REMOTE.md) instead of opening a port.
- **Revoke** a token in Settings when you stop using an agent. It stops working immediately. Changing the Procyon
  password doesn't revoke tokens.
- The Assistant's [action log](AI.md) shows every call an agent made, under its token's name, with passwords hidden, and
  the changes a token was refused. Monitoring's event log (kind `agent`) shows tokens created and revoked, and
  notifications can send those.

## How it works

- `internal/mcp` serves `POST /api/mcp`. It accepts only access tokens, never the browser login, and a token can't
  reach any other part of the API, including the token list.
- Tokens are `procyon_` plus 256 random bits. `<data>/mcp.json` (mode 0600) keeps SHA-256 hashes. Configuration backups
  leave the file out, so restoring an old backup can't bring a revoked token back.
- It speaks MCP `2026-07-28` (stateless) and, for older clients, `2025-11-25` and `2025-06-18` (with the `initialize`
  handshake). There are no sessions. Requests with an `Origin` from another site are refused.
- A call that takes longer than 5 seconds, such as an app update, is answered as an event stream with progress messages.
  If the agent hangs up, a lookup is canceled but a change runs to its end, so an app isn't left half updated.
- Each token can make 120 calls a minute, and one result is cut at 12 KB, like the Assistant's.

| Method | Path | |
|---|---|---|
| POST | `/api/mcp` | the MCP endpoint (access token) |
| GET | `/api/mcp/tokens` | tokens without their secrets, and how many tools each access level gets (browser login) |
| POST | `/api/mcp/tokens` | `{name, access: "read", "control" (start and stop), "update" (start, stop and update) or "full", days}` (0 = never expires); returns the secret once |
| DELETE | `/api/mcp/tokens/{id}` | revoke |

The Assistant can list and revoke tokens (`mcp_tokens_list`, `mcp_tokens_revoke`). It can't make one, because the
token would end up in the chat. Agents don't get these two tools.

![AI agents on a phone](screenshots/142-phone-ai-agents.png)
