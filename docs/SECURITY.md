# Security

How Procyon protects the server, what it trusts, and what a December 2026 review found. Procyon runs as root and
its admin can open a root shell, so anything that gets the admin's session, or runs script in Procyon's page, owns
the server. Most of the rules below exist to keep other people's code and data from doing either.

## Model

- **One admin.** Only root signs in to the web UI. Share users are for SMB and can't sign in (see [USERS](USERS.md)).
- **Sessions** are random 256-bit tokens kept in memory for 7 days, in an `HttpOnly`, `SameSite=Strict` cookie
  (`Secure` over HTTPS). Changing the password signs out every session.
- **Sign-in throttling.** After 5 wrong passwords from one address (IPv6: one /64), that address waits 30 seconds,
  doubling with each further miss up to 15 minutes. Another address is not affected, so nobody can lock the owner
  out. A correct sign-in clears the count. Two-factor codes have their own lockout.
- **First-run setup** needs a one-time [setup code](#the-setup-code) from the server itself, so nobody else on the network
  can claim a new server.
- **CSRF.** Every write, including the public `/api/setup`, `/api/login` and `/api/logout`, needs the
  `X-Procyon: 1` header, which a cross-site page can't send. Websockets (terminal, VM console) check that `Origin`
  matches the host instead, because other ports on the same host count as the same site.
- **The page.** UI text goes through `textContent` (`h()` in app.js), and the UI is served with a
  Content-Security-Policy that only runs scripts from Procyon itself (`script-src 'self'`), so a `javascript:` link
  or injected inline script can't run. Links that come from store templates are kept only if they are http(s).
- **Themes** are data, not CSS: hex colors, a font name and effect names, checked on the server and again in the
  browser before they become CSS custom properties and class names. A shared or store theme can't load URLs or add
  rules. `GET /api/themes/active` is public (the login page is themed) and returns only the active theme's colors and
  name. See [THEMES](THEMES.md#safety).
- **Files** are downloaded as attachments with `Content-Security-Policy: sandbox`; only raster images preview inline.
- **Commands** use `exec.Command` with argument lists, never a shell, and put `--` before user-supplied paths and hosts.
- **Access tokens** for AI agents work only at `/api/mcp`, are saved as hashes, and are read-only and expire after 90 days
  unless the owner chooses otherwise. A start and stop token adds only starting, stopping and restarting apps and VMs.
  A full-access token is as powerful as the admin login. Neither asks a question in Procyon first.
  Changing the password doesn't revoke tokens. See [MCP](MCP.md).
- **Secrets** (password hash, two-factor secret, AI key, Cloudflare token, plugin secrets) are never returned by
  the API. `config.json` and each app's `app.json` and `compose.yaml` (which hold app passwords) are readable by root
  only.
- **The assistant** sees `(hidden)` instead of the passwords, keys and tokens in an app's settings. They are recognized
  by the setting's name or its secret mark, so an unmarked password under an ordinary name still gets through (see
  [AI](AI.md#how-it-works)).
- **Everything the assistant changes needs your approval**, one action at a time, with the settings, the difference or
  the command on the card. That includes reading files and running commands as root, because text the model reads (a
  log line, a web page's title in a log) could try to talk it into something. Read a command before approving it. Every
  call ends up in the [action log](AI.md#action-log).
- **Updates** are checked against the release's `checksums.txt` before the binary is swapped, both by
  `procyon upgrade` and by `install.sh`.

## The setup code

A server without an admin password can be claimed by whoever sets the first one, or by restoring a configuration backup
that brings its own. Both need a one-time code such as `ABCD-2345`, which proves access to the server and not just to
the network. It also stops a web page that reaches the server through DNS rebinding.

| Desktop | Phone |
|---|---|
| ![First-run setup with the setup code](screenshots/01-first-run-setup.png) | ![The same on a phone](screenshots/135-phone-first-run-setup.png) |

- **Where to find it:** at the end of the installer's output (`install.sh`, `proxmox.sh` and the ISO's first boot), above the
  login prompt on the server's own screen, or with `sudo procyon setup-code` (`-data` points it at another state folder).
- Procyon makes the code on the first start and keeps it in `/var/lib/procyon/setup-code`, readable by root only. It
  stays the same across restarts and upgrades. Setting the password deletes it and takes it off the console.
- It is 8 random characters (about 40 bits, without look-alikes such as 0 and O). Upper or lower case and the dash don't
  matter. After 5 wrong codes, an address waits 30 seconds, doubling up to 15 minutes, like sign-in.
- The API never returns it, Procyon's own log only says how to read it, and configuration backups leave it out. The
  installer's output on an ISO install also goes to the system journal, which only root and the server's administrators can read.
- A server that was upgraded before anyone set a password gets a code too. Servers with a password don't notice anything.

## What Procyon trusts

- **Store sources and templates.** A template can ask for privileged mode, host folders and devices. The install form
  shows all of it before anything runs; read it for apps from sources you don't know.
- **Plugins** run their JavaScript in Procyon's page with your login, and their service answers under
  `/api/plugins/<id>/api/` on Procyon's address. Install them only from sources you trust ([PLUGINS](PLUGINS.md)).
- **The server's screen before setup.** Anyone who can see the console of a new server can read its setup code. Someone
  with physical access could take it over anyway.

## Review, December 2026

A review of main at `cd27507` covered sign-in and sessions, CSRF and websockets, command execution, file paths,
privileges, secrets, plugins, the store, the assistant's tools and the installer. Fixed in the same PR:

| Severity | Finding | Fix |
|---|---|---|
| High | `/api/setup` accepted a cross-site form post (no header check, and JSON is read whatever the content type), so any web page the owner opened before finishing setup could set the admin password | `X-Procyon` required on setup, login and logout |
| Medium | Sign-in had no limit beyond a 1-second delay per failed request, so parallel guessing was unbounded | Per-address throttling (above) |
| Medium | A store template's `project` link was rendered as-is, so a `javascript:` URL from a third-party catalog or an imported template ran script as the admin when **Project site** was clicked | Only http(s) links are kept, on the server and in the page |
| Medium | Each app's `app.json` and `compose.yaml` were world-readable (0644 in a 0755 folder), exposing app passwords to every local account | Written 0600; existing files are fixed at startup |
| Low | No Content-Security-Policy on the UI | `script-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'` |

Fixed later:

| Severity | Finding | Fix |
|---|---|---|
| Medium | The first-run window was open to the network, and Procyon answers any `Host`, so a web page could also reach it through DNS rebinding | A one-time [setup code](#the-setup-code), required by setup and by a restore before setup |

Open items, not yet fixed:

| Severity | Finding | Suggested fix |
|---|---|---|
| Low | Plain HTTP by default: the session cookie crosses the LAN in clear text until HTTPS is turned on in Proxy | Offer HTTPS with the local CA in the welcome wizard |
| Low | Turning on two-factor sign-in doesn't end other sessions | Sign out everywhere (and reissue the current cookie) when two-factor is turned on or off |
| Low | Releases are checked against a checksum from the same release, which proves integrity but not who built it | Sign `checksums.txt` (minisign or cosign) and pin the public key in the binary and installer |
| Low | A share's "write as" user can be root, and folders like `/var` and `/opt` can be shared, so a public share could let guests write root-owned files into system folders | Refuse root as the write-as user; add `/var` and `/opt` to the refused roots (keeping `/var/lib/docker` volumes in mind) |
| Low | A plugin's service responses are served from Procyon's address without a sandbox, so a service-only plugin gets the same power as one with scripts | Add `Content-Security-Policy: sandbox` to proxied responses unless the plugin declares `web` scripts |
| Info | Custom widgets and the widget preview fetch any URL from the server | Admin-only; fine as long as only the admin signs in |
