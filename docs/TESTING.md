# Testing

CI runs everything here on each pull request (`.github/workflows/ci.yml`).

| What | Run it | Needs |
|---|---|---|
| Go vet and unit tests | `make test` | Go |
| Store and plugin index checks | `go run ./cmd/storegen -check` | Go |
| Script syntax | `bash -n scripts/install.sh`, `node --check web/app.js` | bash, Node |
| Browser tests | `make e2e` | Go, Node 20 or newer |
| Certificates against Pebble | the `acme` job in CI | Pebble |
| ISO install | the ISO workflow, by hand after changing `install.sh` (see [ISO](ISO.md)) | GitHub Actions |

## Browser tests

The tests in `e2e/` open the web UI in headless Chromium with [Playwright](https://playwright.dev). They don't need Docker,
and don't change anything on the machine: `e2e/server.mjs` builds Procyon and runs it on `127.0.0.1:8898` with

- its state, app data and config files in a temporary folder that is removed afterwards,
- a fake `docker` (`e2e/fake/docker`) first on `PATH`, where an installed app counts as running until it's stopped, and
- a fake Ollama that asks to stop an app when told `stop <app>`, and gives a fixed reply otherwise.

| File | Checks |
|---|---|
| `pages.spec.mjs` | every page in the menu loads, on a desktop and at 390×844, without sideways scrolling |
| `setup.spec.mjs` | the first-run screen needs the setup code, for a password and for a restore |
| `router.spec.mjs` | a slow page doesn't draw over the page opened after it |
| `apps.spec.mjs` | installing from the form, and that a slow install doesn't hold up another |
| `rebuild.spec.mjs` | rebuilding a missing disk on a phone screen, and accepting a partial rebuild (the pool API is stubbed) |
| `assistant.spec.mjs` | approvals survive leaving the page and reloading, a message declines them, late replies show up |
| `agents.spec.mjs` | an access token from Settings connects an agent read-only, and stops working when revoked; a start and stop token gets only those actions |

Every test also fails on an uncaught JavaScript error. A page that a module adds to the menu is checked without a new test.
For a new flow, add `e2e/<feature>.spec.mjs` and import `test` from `helpers.mjs`, which signs in first.

```bash
cd e2e
npm ci && npx playwright install --only-shell chromium   # once
npm test                                                 # all
npx playwright test assistant                            # one file
npx playwright test --headed --trace on -g "slow page"   # watch one test
```

Failed tests leave a screenshot in `e2e/test-results/`; CI keeps them with the run as `browser-test-results`.

Playwright is a development tool only. The web UI itself still has no build step and no npm packages.

## What has been tested, and how

Most of Procyon is developed in a sandbox without real disks, GPUs or a NAS. This is how far each feature has been
checked. Update the row when you test something on real hardware.

| Feature | Docs | Notes |
|---|---|---|
| CPU and memory limits per app and per service | [LIMITS](LIMITS.md) | Tested with real Docker (cgroup v1) and Compose 5: set, change, clear, too many CPUs rolled back, a container killed at its memory limit. The form checked in headless Chromium on desktop and at 390 × 844 |
| App data: one folder (tidy-up), folder owners, access for server users | [APPDATA](APPDATA.md) | Moves, rollback, owners and ACL rules unit-tested with real folders and a fake app manager (rename and `cp -a`), including being cut off at each point of a move; Procyon killed during a move against a fake docker; the UI checked in headless Chromium on desktop and at 390 × 844 with the API stubbed. Not yet run against real Docker apps or on a server with two disks |
| Getting started guide and docs site links | [GETTING-STARTED](GETTING-STARTED.md) | Docs site built from `docs/` on GitHub |
| Docker app manager, GPU picker, installer, self-upgrade | [ARCHITECTURE](ARCHITECTURE.md), [TEMPLATES](TEMPLATES.md) | v0.1 |
| App Store and sources | [STORE](STORE.md) | 21 Procyon Community templates, about 450 apps across the sources |
| Multi-container (compose) apps | [TEMPLATES](TEMPLATES.md) | No `build:`. Images must be published |
| Terminal, app consoles, SSH hosts | [TERMINAL](TERMINAL.md) | SSH needs `openssh-client` on the server |
| Files | [FILES](FILES.md) | |
| Logs and Problems | [LOGS](LOGS.md) | The journal needs systemd |
| Networks | [NETWORKING](NETWORKING.md) | Web UI port: moved 8080 → 80 end to end in a dev container with a restart loop standing in for systemd (the page followed and stayed signed in), and the startup fallback when the saved port was taken |
| Storage: disks, S.M.A.R.T., format, mounts, pool (mergerfs, system disk optional), parity (SnapRAID), disk rebuilds, cache with a mover | [STORAGE](STORAGE.md) | Format, pool, sync and rebuilds run with real mergerfs and SnapRAID on loop devices standing in for disks; not yet on real disks or a disk that really failed. The mover is fixture-tested. Next: per-share cache choice |
| SMB shares | [SHARES](SHARES.md) | Tested against Samba 4 with smbclient. The folder picker (Browse…) and copy buttons were checked in a browser on desktop and at 390 × 844 |
| Network shares (mount SMB/NFS from a NAS or PC) | [NETMOUNTS](NETMOUNTS.md) | Share listing tested against a real Samba 4 (guest, a user, a wrong password, an unreachable host); saving, fstab, credentials files, edit and remove tested through the API. Mounting itself is unit-tested only: the sandbox kernel has no cifs or nfs module. Not yet tried against a real NAS |
| Users (root admin, two-factor sign-in, share users) | [USERS](USERS.md) | Share users tested against Samba 4 with smbclient. Two-factor tested with RFC 6238 vectors and a browser sign-in; not yet with a real phone app |
| Scheduled backups (restic) | [BACKUPS](BACKUPS.md) | Tested to a local disk and a real Samba share via rclone. Cloud remotes, SFTP, S3 and B2 not tested |
| Installer ISO, configuration backup and restore | [ISO](ISO.md) | ISO install-tested in CI (QEMU, BIOS and UEFI); not yet on real hardware or with an NVIDIA card |
| Plugins: sources, review, install, update, settings, service proxy, AI tools | [PLUGINS](PLUGINS.md) | Quick Links example plugin in `plugins/`. Service plugins tested with a fake runner and a local HTTP service, not yet with a real image |
| Dashboard widgets | [WIDGETS](WIDGETS.md) | No Spacegoose02 app serves widget JSON yet |
| Dashboard layouts: move, resize, hide widgets; Compact, Comfy, TV mode; sidebar or top bar | [LAYOUT](LAYOUT.md) | Drag, resize, hide, reload and the phone layout checked in headless Chromium (mouse and touch emulation); not yet on a real phone or TV |
| Migrate from CasaOS | [MIGRATE](MIGRATE.md) | Pull failures and retry tested with a fake docker CLI; `$AppID`/`$PUID`/`$PGID`/`$TZ` filled in and apps named by title, after a real Big Bear Immich migration lost its data paths |
| Registry logins | [REGISTRIES](REGISTRIES.md) | Validation and the `docker login` call tested with a fake docker CLI; not yet against a real private registry |
| AI assistant | [AI](AI.md) | Ollama or Claude. Every module registers tools. Installing, editing, approving one by one and the log were clicked through against real Docker with a scripted stand-in for Ollama. Tool selection is tested with the real tool list. Claude's check on thinking blocks is tested against a stand-in built from its docs, not the real API. Not yet tried with a real local model (the sandbox can't reach ollama.com) |
| AI agents: MCP server with access tokens (read-only, start and stop, or full) | [MCP](MCP.md) | Connected with Claude Code 2.1.356 (`claude mcp list`), the official TypeScript client 2.6 and 1.32 (protocols 2026-07-28 and 2025-11-25) and `mcp-remote` 0.19, both access levels. Not yet used in a real conversation with a model, or through HTTPS with the local CA |
| Welcome wizard (server name, timezone, network check, storage, AI, starter apps) | [WELCOME](WELCOME.md) | Hostname and timezone changes run `hostnamectl`/`timedatectl`; checked in a sandbox without systemd, not yet on a real server |
| Phone layout and installable app (PWA) | [MOBILE](MOBILE.md) | Every page checked at 390×844 in headless Chromium with no sideways scroll; not yet on a real phone. Full install on Android needs HTTPS |
| Monitoring, events and alerts | [MONITORING](MONITORING.md) | NVIDIA and AMD GPU readers are unit-tested only |
| Reverse proxy and HTTPS | [PROXY](PROXY.md) | Routing, local CA and HTTPS tested end to end with real containers. Let's Encrypt tested against Pebble in CI (all three challenges); not yet against real Let's Encrypt or a real Cloudflare zone |
| VMs, GPU passthrough, System Devices | [VMS](VMS.md) | VMs boot and the console works against real libvirt 10 (software emulation). Passthrough and vfio-at-boot are fixture-tested only |
| Proxmox LXC or VM | [PROXMOX](PROXMOX.md) | Dry-run against stub `pct`/`qm`; not yet run on a real Proxmox host |
| UPS (NUT, apcupsd) and safe shutdown | [UPS](UPS.md) | Tested against fake NUT and apcupsd servers. Starting apps again after a shutdown tested against real Docker with a daemon restart in place of the reboot. Not yet with a real USB UPS or a real power-off |
| Security model and review | [SECURITY](SECURITY.md) | Every page loads under the new CSP in headless Chromium. Setup code: wrong and right codes and a restore clicked through in headless Chromium, and the ISO install test reads it off the VM's console. Not yet seen on a real screen or a Proxmox host. Open items are listed there |
| Doctor (health checks, Fix, Diagnose, snooze and ignore) | [DOCTOR](DOCTOR.md) | Checked against real Docker with a crashed, a crash-looping and a running app (Fix started the crashed one). Snooze, Ignore and Restore clicked through in headless Chromium against real Docker (the banner and counts follow; no sideways scroll at 390 px). Pool, parity, certificates, UPS and failed-service checks are tested with fakes only |
| Notifications: ntfy, email (SMTP), Discord, webhooks; `procyon notify` | [NOTIFICATIONS](NOTIFICATIONS.md) | ntfy and webhooks tested end to end against local fake servers, SMTP against a fake server in tests. Not yet sent to real ntfy.sh, Gmail or Discord (the sandbox can't reach them) |
| App updates, automatic updates, rollback and image cleanup | [UPDATES](UPDATES.md) | Checked against Docker Hub with real Docker 29 (containerd image store): update, automatic rollback of a stack whose new image crash-loops, and Roll back by hand. The update dialog was checked with Docker 29.9 and Compose 5.7 against a local registry (1.4.2 → 1.5.0, then a crash-looping 1.6.0 rolled back); the Compose fallback without JSON progress is unit-tested only. Not yet with the classic image store, ghcr.io or lscr.io. Image cleanup checked against real Docker 29: an unused image removed, stopped, running and rollback images kept, after an update and by hand. The server's own package updates: unit-tested with sample apt output, and the tool was called on an Ubuntu machine; not yet on a Debian server |
| App Bundles (media server, books, photos, home automation, passwords, cloud, community) | [BUNDLES](BUNDLES.md) | Media server installed end to end against real Docker (images from Docker Hub tagged as lscr.io, which the sandbox can't reach): all five apps up on the `media` network, Sonarr reaches qBittorrent and Prowlarr by name, a hardlink from `/data/torrents` into `/data/media` works, the `media` share served by Samba 4. The books bundle is unit-tested only (ghcr.io blobs blocked in the sandbox). Against real Docker: Vaultwarden answers on 8222; Mosquitto and Node-RED installed, Node-RED runs as 1000 and reaches `mosquitto:1883` on `smarthome`; Nextcloud's setup page asked only for the admin account and installed with MariaDB and Redis, its data folder handed to `www-data`; Stirling PDF from the community Paperwork bundle (a local store source). Immich, Home Assistant, ESPHome and Paperless-ngx are on ghcr.io, so they are only validated, not run |
| Remote access: Tailscale and a WireGuard server | [REMOTE](REMOTE.md) | Fixture-tested with stub `tailscale`, `wg` and `ip`; the firewall rules were loaded into real iptables (nf_tables) in a network namespace. Not yet with a real tailnet or a phone over WireGuard |
| Themes, theme editor, sharing and community themes | [THEMES](THEMES.md) | Every theme checked on the dashboard in headless Chromium, Light on Logs, Storage and Doctor, 8-Bit Arcade on a phone (no sideways scroll). The Condensed font falls back to the system font where no condensed font is installed |
| Baxter the raccoon mascot (mood from Doctor), celebrations, crash-free streak and badges | [FUN](FUN.md) | Checked in headless Chromium against real Docker: a SIGSEGV'd app reset the streak and turned Baxter alarmed. Badges and celebrations in the screenshots come from a seeded `fun/state.json`. Themes recolor Baxter through `--pip-*` variables. Renamed from Pip to Baxter, with a name setting; Baxter is the face of the Assistant chat (moods checked in headless Chromium with the chat endpoint stubbed in Playwright). Code identifiers (`Procyon.pip`, `.pip` classes, `--pip-*`) keep the old name so themes and plugins don't break |
| Start all, Stop all, Check for updates, Update all | [BULK](BULK.md) | Check for updates (all and per app) clicked through in headless Chromium with `/api/apps` and the update endpoints stubbed; the version lookup is unit-tested against a fake registry and reached the config blob on ghcr.io (the sandbox blocks its CDN, and Docker Hub rate-limited the sandbox). Start and Stop all clicked through in headless Chromium against the real server with a fake docker CLI (dependency order, a start failure, keeping an app running, no sideways scroll at 390 px). Update all checked with `/api/updates` stubbed in Playwright. Not yet against real Docker |
| User Scripts | [SCRIPTS](SCRIPTS.md) | Runs as root. "At pool start" is checked once a minute; there is no "at pool stop" yet |
| Interrupted backups, per-app locks, waiting parity and mover jobs | [BACKUPS](BACKUPS.md), [STORAGE](STORAGE.md) | Procyon killed in the middle of a backup, and a slow install beside a quick one, against a fake docker. Job scheduling is unit-tested only |

**Verified:** `make test`, `GOOS=windows go vet`, `storegen -check`, and `node --check` on every web file. The install
and upgrade path works on a real Debian 12 VM (procyonh1). Every page loads in headless Chrome with no JavaScript
errors (the only console errors are icon downloads the sandbox blocks). All 19 ghcr.io images of the Spacegoose02 apps
download anonymously.
