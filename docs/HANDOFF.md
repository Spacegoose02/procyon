# Handoff

_Last updated: 2026-12-23 (Assistant: relevant tools only, installs and edits apps, Files and Terminal tools, one approval per action, action log; before that, rebuild a failed disk from the UI; before that, browser tests in CI; before that, backups survive a restart, one slow install no longer blocks others, the mover waits for a long parity sync; before that, Assistant fixes: whole store, hidden passwords, no stuck chats; before that, CPU and memory limits per app; before that, App Updates status badges stay on one line; before that, v0.5.3 released: App data (Tidy up into one folder, folder owners, access for server users), Network shares for SMB and NFS, a folder picker and copy buttons on Shares, Stop and Restart on partly running and crash-looping apps, and Check for updates on the dashboard and app cards with the version change)_

Read [AGENTS.md](../AGENTS.md) first. This file says where things stand and what to do next.

## Status

**Released:** v0.5.3 (2026-12-14) with `procyon-linux-amd64`, `procyon-linux-arm64`, `install.sh` and
`checksums.txt`. Servers update from **Settings → Updates**, `sudo procyon upgrade`, or by re-running the installer.

**Docs site:** [notes.sgiu.net/procyon](https://notes.sgiu.net/procyon) is built from `docs/` on GitHub (README.md
is its Overview page, and every `docs/*.md` becomes a page). The web UI links to it from the sidebar (**Help and
docs**) and **Settings → Help**; the address is `DOCS_URL` in `web/app.js` (also `Procyon.docsURL` for modules).
New users start at [GETTING-STARTED](GETTING-STARTED.md).

**On main, not yet released:** the App Updates page's Status badges (up to date, update available, updating…,
skipped, can't check, not checked, pinned) stay on one line in a fixed-width column, and pills everywhere no longer wrap.
An MCP server (Settings → AI agents) lets outside AI agents use the Assistant's tools with an access token.
Apps can have CPU and memory limits, per service in multi-container apps (see [LIMITS](LIMITS.md)).

Assistant fixes, also not yet released: it searches every App Store source (it only knew the 8 built-in apps), app
passwords in compose text no longer reach the model, and chats no longer get stuck when the approval card is left or
a reply is cut off.

Assistant improvements, also not yet released (see [AI](AI.md)): each question carries only the relevant tools (5 to
16 KB instead of 75 KB for Ollama) plus `find_tools` for the rest, and Ollama is asked for a 16K context (a setting);
`install_app` and `edit_app` act on the server after approval; `files_*` and `terminal_run` tools; every action is
approved on its own, with a preview; and an action log at `#/ai-log`.

Disk rebuilds, also not yet released: **Rebuild** on the Pool tab recomputes a dead data or parity disk onto a new one, resumes after
a restart, and puts file owners back. Syncs wait while a pool disk is missing. Two fixes came out of it: the pool's
fstab lines no longer use `nofail` (mergerfs 2.33 refused it, so the pool didn't mount), and syncs work after adding a second parity disk.

Reliability fixes, also not yet released: a restart or upgrade during a backup no longer leaves its apps stopped (they are
started again and the run is logged as failed), a slow install no longer holds up other apps, a slow page no longer
draws over the page you moved on to, and a parity sync that takes days no longer blocks the mover's turn or disk health
checks. Checked with a kill in the middle of a backup and with slow installs against a fake docker; the storage part is
unit-tested only.

CI now also opens the web UI in Chromium: every page on a desktop and a phone, installing an app, and the Assistant's
approvals (see [TESTING](TESTING.md)).

**Shipped since v0.2.1** (in v0.3.0, v0.4.0, v0.4.1, v0.5.0, v0.5.1, v0.5.2 and v0.5.3):
- AI setup moved into Settings, with a Test connection button (PR 18).
- App cards offer Stop for partly running and crash-looping apps, name the crash-looping container, and Doctor fails
  a multi-container app whose container crash loops (an app with no running container but one restarting no longer
  shows as stopped).
- Trailmark in the store, as an NVIDIA version and a no-GPU version (PRs 15 and 16). Store templates reach servers
  without a release, because each server downloads `store/index.json` from main.
- A stable sidebar order (modules set `order` in `Procyon.nav`), and `make run` uses absolute paths.
- Monitoring page: resource and per-container history, events and threshold alerts (PR 24).
- A welcome wizard after the first password (server name, timezone, network, storage, AI, starter apps). Existing
  servers and restored servers skip it; Settings can run it again.
- Phone layout: a drawer menu below 760 px, touch-sized controls, and a web app manifest with icons so Procyon can be
  added to a home screen.
- Scheduled backups with restic: repositories, schedules, keep rules, stop apps, browse and restore (PR 23).
- UPS support: USB (NUT set up by Procyon), network NUT or apcupsd, status on the dashboard and in Monitoring,
  power alerts, and a safe shutdown on battery that stops VMs, containers and the pool first.
  The installer now installs `restic` and `rclone`.
- Users page, Unraid style: root is the admin (login asks for a user name now), optional two-factor sign-in with
  recovery codes and `procyon reset-2fa`, and file-sharing users with access to every share in one dialog. Share
  users moved off the Shares page.
- Reverse proxy with automatic HTTPS: a Proxy page, per-app hostnames in the install form, Let's Encrypt over the
  HTTP, TLS-ALPN and Cloudflare DNS challenges, a local CA for LAN names, and Procyon itself over HTTPS.
- VMs page (KVM/libvirt): ISO library, noVNC console, GPU/PCI/USB passthrough, System Devices with IOMMU groups and
  vfio-pci at boot, CPU pinning. QEMU and libvirt install on demand from the page. Plus `scripts/proxmox.sh` for running
  Procyon in a Proxmox LXC (GPU shared) or VM.
- Plugins: a Plugins page with sources (default: `plugins/index.json` on main), review of permissions, SHA-256
  checked install and update, enable/disable, settings, a container service proxied under `/api/plugins/<id>/api/`,
  plugin assistant tools, and `?safemode`.
- Security review (see [SECURITY](SECURITY.md)): setup, login and logout need the `X-Procyon` header, sign-in is
  throttled per address, store links must be http(s), app files are root-only, and the UI has a CSP.
- Doctor: one health page (Docker, apps, ports, disk space, S.M.A.R.T., pool and parity, backups, DNS, internet,
  clock, services, certificates, UPS, updates) with Fix buttons that only run what the latest report offers, a
  Diagnose button that opens the assistant, `doctor_check`/`doctor_fix`/`doctor_dismiss` tools, a background run
  every 6 hours and a dashboard banner. Findings can be snoozed (1 hour to 1 month) or ignored per check and target,
  which hides them from the banner, Baxter and events until they get worse; a "Snoozed and ignored" section restores them.
- Notifications (Settings → Notifications): ntfy, email, Discord and webhook channels with level and kind filters,
  a test button, dedupe (15 min) and an hourly limit. Monitoring's event log is the bus: every event (except clean
  container starts and stops) is offered to the channels. New events: backups and restores, disk S.M.A.R.T. changes
  every 30 minutes, parity and mover results, and a new Procyon release. `procyon notify` for scripts.
- App Bundles: a media server and a books bundle installed in one step, with a shared data folder (hardlinks), a
  `media` network, folders owned by PUID:PGID and a private SMB share. Install runs in the background with progress.
- More bundles: photos (Immich), home automation (Home Assistant, Mosquitto, Node-RED, ESPHome), a password manager
  (Vaultwarden) and a private cloud (Nextcloud). `{{SECRET_<NAME>}}` placeholders give each install random database
  passwords, and members can have their own folders. Community bundles come from the `bundles` list of Procyon store
  sources, validated on load (folders must stay inside the picked folders), and `storegen` builds and checks
  `store/bundles/*.json`; Paperwork (Paperless-ngx, Stirling PDF) is the first one.
- Remote access: a Remote access page with Tailscale (installed from Tailscale's apt repository, login link with a
  QR code or an auth key, subnet router, exit node, devices) and a WireGuard server (keys made by Procyon, a QR code
  per device, access enforced with iptables, brought back up at boot and after a configuration restore).
- User Scripts: scripts written in the browser, run by hand, on a schedule, at server start or at pool start, with
  live output and logs of the last 10 runs.
- Web UI port: **Networks → Web UI port** moves Procyon to another port (back to 80 after CasaOS) by saving
  `PROCYON_LISTEN` in `/etc/procyon/procyon.env` and restarting; if the port is taken at startup, Procyon falls back
  to the first free one from 8080 up and says so instead of restarting forever.
- Install and migration reliability: the installer picks the first free port from 8080 up when port 80 is taken
  instead of stopping; the CasaOS migration downloads images before touching CasaOS, skips an app whose download
  fails (CasaOS untouched) and offers Retry; Registry logins in Settings for private images; sign-ins survive
  restarts and upgrades.
- Dashboard layouts: Customize on the dashboard to drag, resize and hide widgets, Compact/Comfy/TV mode densities, a
  sidebar or top-bar menu, saved per user in `layout.json` with a reset; `layout_get`/`layout_set` tools. A
  `dashboardSections` function with an `id` is a movable widget, one without is a banner pinned to the top.
- App Updates: "update available" badges on app cards and a dashboard banner, an App Updates page, checks against
  the image registries every 12 hours, automatic updates on a schedule (all apps or chosen ones), and a health check
  after every update (including the card's Update button) that rolls back to the previous images when it fails.
  Update opens a dialog with live progress (image download percent and layers, recreate, health check, the automatic
  rollback) that ends with the result and the old → new version; the update runs on the server, so closing it is safe.
  An image cleanup removes unused images weekly and after each successful update (rollback images kept), with the
  last run on the App Updates page.
- Start all, Stop all and Update all in the dashboard's Apps header (see [BULK](BULK.md)): apps start in dependency
  order worked out from their settings (an app waits for the apps its environment or compose file names), stop in
  reverse after a confirm that lets you keep some running, and Update all reuses App Updates with a per-app list and
  each app's update dialog. Runs happen on the server with live progress; `apps_start_all`, `apps_stop_all` and
  `apps_bulk_status` tools. **Check for updates** beside them checks every app now and lists the ones with a newer
  version, with the version change and an Update button each; each app card (and each row on App Updates) has its
  own check. Checks name versions from the `org.opencontainers.image.version` label (the registry's image is read
  once per new digest), or short digests.
- App data (Settings → App data, see [APPDATA](APPDATA.md)): Tidy up gathers every app's folders into one app data
  folder (a preview, then per app: stop, rename or copy, repoint, start, health check, roll back on failure; originals
  of copies kept until removed), new installs give the folders they create to the user the container runs as, Fix
  owner for root-owned folders (also a Doctor check), and server users who get read or read and write access to all
  app data through inherited ACLs (private files and PostgreSQL folders excluded). The installer now installs `acl`.
- Themes (Settings → Appearance): Procyon, Light, Modern and a retro pack (Phosphor, Wasteland, Reactor, Civil
  Defense, 8-Bit Arcade, Atomic Age). A theme is twelve hex colors, a font name and effect names (scanlines, glow,
  pixel, square, grain, caps, hazard), checked on the server and in the browser, so a shared theme can't inject CSS.
  An editor in the browser, export and import of `.procyon-theme.json` files, and community themes from the `themes`
  list of Procyon store sources (`store/themes/*.json`, built by `storegen`; Synthwave is the first). The login page is
  themed too; `?theme=default` skips a bad theme for one page load. Hardcoded dark shades in every module's CSS now
  come from variables derived from the theme colors, so light themes work on every page.

| Feature | Docs | Notes |
|---|---|---|
| CPU and memory limits per app and per service | [LIMITS](LIMITS.md) | Tested with real Docker (cgroup v1) and Compose 5: set, change, clear, too many CPUs rolled back, a container killed at its memory limit. The form checked in headless Chromium on desktop and at 390 × 844 |
| App data: one folder (tidy-up), folder owners, access for server users | [APPDATA](APPDATA.md) | Moves, rollback, owners and ACL rules unit-tested with real folders and a fake app manager (rename and `cp -a`); the UI checked in headless Chromium on desktop and at 390 × 844 with the API stubbed. Not yet run against real Docker apps or on a server with two disks |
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
| AI assistant | [AI](AI.md) | Ollama or Claude. Every module registers tools. Installing, editing, approving one by one and the log were clicked through against real Docker with a scripted stand-in for Ollama. Tool selection is tested with the real tool list. Not yet tried with a real local model (the sandbox can't reach ollama.com) |
| AI agents: MCP server with access tokens (read-only or full) | [MCP](MCP.md) | Connected with Claude Code 2.1.356 (`claude mcp list`), the official TypeScript client 2.6 and 1.32 (protocols 2026-07-28 and 2025-11-25) and `mcp-remote` 0.19, both access levels. Not yet used in a real conversation with a model, or through HTTPS with the local CA |
| Welcome wizard (server name, timezone, network check, storage, AI, starter apps) | [WELCOME](WELCOME.md) | Hostname and timezone changes run `hostnamectl`/`timedatectl`; checked in a sandbox without systemd, not yet on a real server |
| Phone layout and installable app (PWA) | [MOBILE](MOBILE.md) | Every page checked at 390×844 in headless Chromium with no sideways scroll; not yet on a real phone. Full install on Android needs HTTPS |
| Monitoring, events and alerts | [MONITORING](MONITORING.md) | NVIDIA and AMD GPU readers are unit-tested only |
| Reverse proxy and HTTPS | [PROXY](PROXY.md) | Routing, local CA and HTTPS tested end to end with real containers. Let's Encrypt tested against Pebble in CI (all three challenges); not yet against real Let's Encrypt or a real Cloudflare zone |
| VMs, GPU passthrough, System Devices | [VMS](VMS.md) | VMs boot and the console works against real libvirt 10 (software emulation). Passthrough and vfio-at-boot are fixture-tested only |
| Proxmox LXC or VM | [PROXMOX](PROXMOX.md) | Dry-run against stub `pct`/`qm`; not yet run on a real Proxmox host |
| UPS (NUT, apcupsd) and safe shutdown | [UPS](UPS.md) | Tested against fake NUT and apcupsd servers only. Not yet with a real USB UPS |
| Security model and review | [SECURITY](SECURITY.md) | Every page loads under the new CSP in headless Chromium. Open items are listed there |
| Doctor (health checks, Fix, Diagnose, snooze and ignore) | [DOCTOR](DOCTOR.md) | Checked against real Docker with a crashed, a crash-looping and a running app (Fix started the crashed one). Snooze, Ignore and Restore clicked through in headless Chromium against real Docker (the banner and counts follow; no sideways scroll at 390 px). Pool, parity, certificates, UPS and failed-service checks are tested with fakes only |
| Notifications: ntfy, email (SMTP), Discord, webhooks; `procyon notify` | [NOTIFICATIONS](NOTIFICATIONS.md) | ntfy and webhooks tested end to end against local fake servers, SMTP against a fake server in tests. Not yet sent to real ntfy.sh, Gmail or Discord (the sandbox can't reach them) |
| App updates, automatic updates, rollback and image cleanup | [UPDATES](UPDATES.md) | Checked against Docker Hub with real Docker 29 (containerd image store): update, automatic rollback of a stack whose new image crash-loops, and Roll back by hand. The update dialog was checked with Docker 29.9 and Compose 5.7 against a local registry (1.4.2 → 1.5.0, then a crash-looping 1.6.0 rolled back); the Compose fallback without JSON progress is unit-tested only. Not yet with the classic image store, ghcr.io or lscr.io. Image cleanup checked against real Docker 29: an unused image removed, stopped, running and rollback images kept, after an update and by hand |
| App Bundles (media server, books, photos, home automation, passwords, cloud, community) | [BUNDLES](BUNDLES.md) | Media server installed end to end against real Docker (images from Docker Hub tagged as lscr.io, which the sandbox can't reach): all five apps up on the `media` network, Sonarr reaches qBittorrent and Prowlarr by name, a hardlink from `/data/torrents` into `/data/media` works, the `media` share served by Samba 4. The books bundle is unit-tested only (ghcr.io blobs blocked in the sandbox). Against real Docker: Vaultwarden answers on 8222; Mosquitto and Node-RED installed, Node-RED runs as 1000 and reaches `mosquitto:1883` on `smarthome`; Nextcloud's setup page asked only for the admin account and installed with MariaDB and Redis, its data folder handed to `www-data`; Stirling PDF from the community Paperwork bundle (a local store source). Immich, Home Assistant, ESPHome and Paperless-ngx are on ghcr.io, so they are only validated, not run |
| Remote access: Tailscale and a WireGuard server | [REMOTE](REMOTE.md) | Fixture-tested with stub `tailscale`, `wg` and `ip`; the firewall rules were loaded into real iptables (nf_tables) in a network namespace. Not yet with a real tailnet or a phone over WireGuard |
| Themes, theme editor, sharing and community themes | [THEMES](THEMES.md) | Every theme checked on the dashboard in headless Chromium, Light on Logs, Storage and Doctor, 8-Bit Arcade on a phone (no sideways scroll). The Condensed font falls back to the system font where no condensed font is installed |
| Baxter the raccoon mascot (mood from Doctor), celebrations, crash-free streak and badges | [FUN](FUN.md) | Checked in headless Chromium against real Docker: a SIGSEGV'd app reset the streak and turned Baxter alarmed. Badges and celebrations in the screenshots come from a seeded `fun/state.json`. Themes recolor Baxter through `--pip-*` variables. Renamed from Pip to Baxter, with a name setting; Baxter is the face of the Assistant chat (moods checked in headless Chromium with the chat endpoint stubbed in Playwright). Code identifiers (`Procyon.pip`, `.pip` classes, `--pip-*`) keep the old name so themes and plugins don't break |
| Start all, Stop all, Check for updates, Update all | [BULK](BULK.md) | Check for updates (all and per app) clicked through in headless Chromium with `/api/apps` and the update endpoints stubbed; the version lookup is unit-tested against a fake registry and reached the config blob on ghcr.io (the sandbox blocks its CDN, and Docker Hub rate-limited the sandbox). Start and Stop all clicked through in headless Chromium against the real server with a fake docker CLI (dependency order, a start failure, keeping an app running, no sideways scroll at 390 px). Update all checked with `/api/updates` stubbed in Playwright. Not yet against real Docker |
| User Scripts | [SCRIPTS](SCRIPTS.md) | Runs as root. "At pool start" is checked once a minute; there is no "at pool stop" yet |

**Verified:** `make test`, `GOOS=windows go vet`, `storegen -check`, and `node --check` on every web file. The install
and upgrade path works on a real Debian 12 VM (procyonh1). Every page loads in headless Chrome with no JavaScript
errors (the only console errors are icon downloads the sandbox blocks). All 19 ghcr.io images of the Spacegoose02 apps
download anonymously.

**Not yet verified:**
- GPU passthrough on real NVIDIA, Intel or AMD hardware. An NVIDIA server is being set up next.
- VM GPU passthrough (vfio-pci at boot, `update-grub` for the IOMMU) and `scripts/proxmox.sh` on a real Proxmox host.
- The Racky image (`git.sgiu.net/underwood02/racky`), which the sandbox can't reach.
- Migrating a real CasaOS box end to end. A first real run (Big Bear Immich, copied from another server) found the
  `$AppID` bug, now fixed; re-run it on a fresh copy to confirm.

## Next actions

- **Installer ISO:** it is released separately from Procyon (tags `iso-v*`; a Procyon `v*` tag doesn't rebuild it).
  `iso-v2026.1` is out and installs the latest Procyon release on first boot, so it picks up v0.5.3 without a rebuild.
  Push a new `iso-v*` tag only when the ISO itself changes (see docs/ISO.md).
1. On the CasaOS-migrated server: run Settings → App data → Tidy up into `/srv/appdata`, check each app afterwards,
   and add the admin's login under Access for server users. Fix owner should clear Trailmark's PermissionError.
1. Help set up the NVIDIA server: install Procyon, check that the dashboard detects the GPU, and install
   Trailmark (NVIDIA) and an app using the NVIDIA option in the GPU picker.
2. Check that the docs site picked up v0.5.3's pages (the new App data and Network shares pages, and the folder
   picker in Shares) and its version badge says v0.5.3.
3. Widget endpoints inside the Spacegoose02 apps, then add `widget` blocks to their store templates.
4. Try the reverse proxy on a real server: a public name with the HTTP challenge (port 80 forwarded), a name with
   the Cloudflare DNS challenge, and a `.lan` name with the CA trusted on a phone.
5. On the NVIDIA server: install VM support, bind the card to vfio-pci at boot, and boot a Windows 11 VM with it
   (see [VMS](VMS.md)). Try `scripts/proxmox.sh` on a Proxmox host, LXC with `--gpu` and `--vm`.
6. Try the UPS page with a real USB UPS (check the driver starts and `upsc ups@localhost` reads it) and a Synology
   NUT server. Pull the plug once with a short "time on battery" rule to watch the whole shutdown.
7. v0.3 storage: try the Storage page on real disks (format, pool, a parity sync, a cache with Move now). Then unplug a data disk that holds only copies and rebuild it onto a spare, then per-share cache settings (see [ROADMAP](ROADMAP.md)).
8. Security open items in [SECURITY](SECURITY.md), first the one-time setup code for the first-run window.
9. Set up a real ntfy topic, a Gmail app password and a Discord webhook on a server, and press Test on each
   (see [NOTIFICATIONS](NOTIFICATIONS.md)). Unplug the UPS once to check the "on battery" message arrives.
10. Publish a first plugin with a service (a small image on ghcr.io) to try the plugin service path on a real server.
11. Turn on automatic updates on a real server for a few apps and watch a week of nightly runs (Monitoring → Events,
   kind `updates`). Check an lscr.io and a ghcr.io app show the right status, and that **Check for updates** shows
   their version change (for example a linuxserver image, which carries a version label).
12. Try the Media server bundle on a real server with the pool mounted (`/mnt/user/data`), then automate the
   finishing steps (see [BUNDLES](BUNDLES.md#what-is-not-automatic-yet)). Install the Photos, Home automation and
   Paperwork bundles there too (their images are on ghcr.io, which the sandbox can't pull), and check the phone apps
   connect to Immich and Vaultwarden (behind the proxy with HTTPS).
13. Watch Baxter on a real server for a week: a nightly backup should bring confetti once the next morning, and a
   crashing app should reset the streak (Monitoring → Events shows the crash). Themes threads: recolor Baxter with the
   `--pip-*` variables (see [FUN](FUN.md#themes)). Chat with the assistant on a real model and check Baxter's moods
   follow along (worried after a failed tool, curious on approval) and that he answers to a custom name.
14. Try Remote access on a real server: install Tailscale, log in with the link, approve the subnet route and the
   exit node, and open Procyon from a phone on mobile data. Then turn on WireGuard, forward the UDP port, scan a
   peer's QR code, and check that a "server only" peer can't reach the router.
15. Themes: open Procyon on a real phone and a TV browser in Phosphor, 8-Bit Arcade and Light, and check the effects
   (scanlines, grain) don't slow scrolling on a low-end device. Publish a second community theme to Procyon Community.
16. Network shares on a real server: mount a share from a Synology or TrueNAS over SMB (with a login) and NFS, reboot
   with the NAS off and check Monitoring logs the failure and the share mounts within 5 minutes of the NAS coming back.
   Check Find servers lists the NAS (see [NETMOUNTS](NETMOUNTS.md)).
18. AI agents: on a real server, make a read-only token, connect Claude Code and ask it what is running and why an app
   crashed. Then try a full-access token with an app update that takes over a minute (see [MCP](MCP.md)).

17. Try the assistant on a real server with a real local model (`qwen3` 8B or larger): ask it to install an app, change a
   port and find a crash, watch `ollama ps` for the 16K context and whether it stays on the GPU, and see if it calls
   `find_tools` when it should. Questions it lacks a tool for belong in `internal/ai/select_test.go`.

## Adding an app to the Procyon Community store

1. The app needs a public image. If the repo only builds from source, add a workflow that pushes
   `ghcr.io/spacegoose02/<app>` (see Spacegoose02/trailmark `.github/workflows/image.yml`), then make the package
   public once (GitHub → Packages → the package → Package settings → Change visibility).
2. Add `store/apps/<name>.json`. `go run ./cmd/storegen -convert <unraid.xml|compose.yml|URL>` gives you a start.
3. Run `go run ./cmd/storegen` and commit the regenerated `store/index.json`. CI runs `-check`.

Servers see the app within 6 hours of the merge, or right away with **Refresh** in the App Store.

## Known limitations and decisions

- The Unraid Community Applications feed is not used, because it has no license (see [STORE](STORE.md)).
- Sessions survive restarts and upgrades (token hashes in `sessions.json`). Only root signs in to the web UI (by
  design, like Unraid); other users are for file sharing.
- HTTPS is off until turned on in the Proxy page. LAN names and IP access use a local CA that each device must
  trust once. The DNS challenge supports Cloudflare only, and there are no wildcard certificates.
- Image pulls run synchronously, and the UI shows a spinner without progress.
- The GPU picker covers single-container apps. Multi-container apps set GPUs in their compose text.
- No license has been chosen for Procyon itself yet.

## Retaking screenshots

Screenshots live in `docs/screenshots/`, numbered by page. Retake the ones a change affects.

1. Start Docker, then `rm -rf .dev && make run VERSION=vX.Y.Z` (the version shows in the sidebar).
2. Set a password with `POST /api/setup`. Then, through the API, install a single-container app, a multi-container
   app and an app with a data folder, and create one custom network, so the pages have content.
3. To show every store source offline, copy the source zips into `.dev/data/store-cache/` under their cache names.
4. Capture with Playwright and headless Chromium at a 1360×860 viewport. Use full-page captures for the install form,
   the multi-container form and Settings.

| File | Page |
|---|---|
| 01–06 | first-run setup, dashboard, App Store, install form, multi-container form, import |
| 07–14 | terminal, files, logs, networks, shares, assistant, migrate, settings |
| 15–20 | widgets, add widget, app network section, file editor, logs Problems, share access |
| 21–22 | reverse proxy, add a hostname |
| 23–27 | users, edit user, two-factor setup, recovery codes, sign-in with a code |
| 28–33 | VMs, VM console, create VM, VM passthrough and pinning, ISO library, system devices |
| 34–35 | UPS page, dashboard on battery (seed `.dev/data/ups/history.json.gz` and run a fake NUT server, see [UPS](UPS.md#development)) |
| 36–39 | Remote access (Tailscale connected, WireGuard with peers), Tailscale login link, WireGuard QR code, add a device. Run the dev server with stub `tailscale`, `wg`, `ip` and `iptables` first on `PATH` (see [REMOTE](REMOTE.md#development)) |
| 40–42 | User Scripts list, script editor, live script output |
| 50–55 `welcome-*` | welcome wizard: server, network, storage, assistant, apps, done (log in on a fresh `.dev` and the wizard opens) |
| 43–45 | Plugins (installed), plugin review before install, Quick Links plugin on the dashboard |
| 61–62 | Doctor (with the Snoozed and ignored section open), Doctor on a phone, full page with Remind me later open (install an app, stop it with `docker kill -s SIGSEGV <name>` and set `"restart":"no"` so it shows a Fix; nginx ignores that signal, so mounting a broken config over `/etc/nginx/conf.d` also works). Snooze one finding with `POST /api/doctor/dismiss` |
| 107–112 | Apps header with Start all, Stop all and Update all (scrolled to Apps), Start all running and finished (one app made to fail), Stop all confirm, Update all running, the Apps header on a phone. Seven apps where `immich` names `postgres` and `homeassistant` names `mosquitto` in their environment; a fake `docker` on `PATH` with a 1.2 s delay per start or stop, and `/api/updates` stubbed in Playwright for 111 |
| 113–114 | Baxter in the Assistant chat: thinking, asking for approval, worried after a failed tool and dizzy on an error (a 2×2 sheet cropped from four captures), and a phone chat (390×844, cropped to 780 wide). Stub `POST /api/ai/chat` in Playwright (never answer for thinking; 502 for the error) and seed `procyon.ai.chat` in sessionStorage. 12 is the approval state |
| 115 | Networks → Web UI port with Change open (element capture of the Server network section). Write `/etc/procyon/procyon.env` with `PROCYON_LISTEN=:8080` and run the dev server on `:8080`; to show a LAN address in the hint, point Chromium at the server with `--proxy-server=http://127.0.0.1:8080` and open `http://192.168.1.10:8080`. 12 shows the port too |
| 116–117 | Shares folder picker (Browse… in Add share) on a desktop and on a phone. `/api/shares` and `/api/files/places` stubbed in Playwright (three shares, `user`, `disk1`, `disk2` as disks), with real folders under `/mnt/disk1/media`. 11 and 20 use the same stub |
| 121 | A partly running multi-container app on the dashboard: `trailmark` crash looping beside a running `trailmark-ollama` and an exited `trailmark-ollama-pull` beside a running Jellyfin and a crash-looping Sonarr (element capture of `.grid`). `GET /api/apps` stubbed in Playwright |
| 130–134 | Storage → Pool: a missing disk, the Rebuild dialog, a rebuild running, a partial one with Details open, a missing disk on a phone. `GET /api/storage/pool` stubbed in Playwright (three 12 TB data disks with `disk2` missing, one 14 TB parity disk) |
| 118–120 | Storage → Network shares with three remotes (mounted SMB, mounted read-only NFS, an unmounted guest share), Add a network share after Find servers and List shares, and the list on a phone. `GET /api/netmounts`, `/api/netmounts/scan` and `/api/netmounts/browse` stubbed in Playwright. 11 was retaken for the Shares page's new hint |
| 122–125 | Settings → App data (element capture of `#appdata`), the Tidy up preview, Tidy up finished with one group rolled back, and the section on a phone. `/api/appdata`, `/api/appdata/owners`, `/api/appdata/plan` and `/api/appdata/tidy` stubbed in Playwright: `/srv/appdata` with three apps, `/DATA/AppData` with four, Trailmark's data folder owned by root |
| 130–131 | Resource limits in the form: one container (with "Using now"), and per service for a multi-container app (element captures of the section). 04, 05 and 58 show it too |
| 105–106 | Doctor: Remind me later choices (element capture of the first `.doc-list`), the Snoozed and ignored section (element capture of `.doc-hidden`) |
| 46–47 | Settings → Notifications with channels and recent deliveries, the add-channel dialog (email). Element captures of `#notifications` and `.nt-dlg`; see [NOTIFICATIONS](NOTIFICATIONS.md) |
| 66–71 | App Bundles list, media server setup with Review, install in progress, installed with finishing steps, phone, a community bundle (Paperwork) with Review (Docker images present locally; run `smbd` for the share step; for 71, serve `store/` with `python3 -m http.server` and add it as a Procyon source) |
| 60 | Settings → Registry logins |
| 140–142 | Settings → AI agents (element captures of `#agents`): two tokens, a new token with the Claude Desktop snippet open, and the section on a phone (make `.topbar` static first, or it lands in the capture). `/api/mcp/tokens` stubbed in Playwright so no real token is shown |
| 48 | App Updates → Image cleanup (element capture of `#image-cleanup`, after an update so it shows a last run) |
| 100–104 | Update dialog: downloading (100, the progress response stubbed in Playwright because a local pull is too quick to catch), health check, finished with old → new, rolled back, and downloading on a phone. Run `registry:2` on port 5000, install an app from `localhost:5000/demo:latest`, and push images labeled `org.opencontainers.image.version` (1.4.2, 1.5.0, then a 1.6.0 whose command exits 1) to that tag before each update |
| 12, 132, 133 | Assistant with three actions to approve, the action log, the Ollama settings (element capture of `#ai-settings`). Point the assistant at a small script that answers `POST /api/chat` like Ollama with the tool calls you want |
| 126–129 | Check for updates: the dashboard dialog, one app with an update (element capture of `.up-dlg`), one app up to date, the dashboard dialog on a phone. Same seven apps as 107 with `GET /api/apps`, `/api/bulk`, `/api/updates`, `POST /api/updates/check` and `.../apps/*/check` stubbed in Playwright (images with `version` and `latest`). 107, 112, 63 and 64 were retaken from the same stubs |
| 63–65 | App Updates page, update badges on the dashboard, App Updates on a phone (install an app whose tag is retagged to an older image, e.g. `docker tag nginx:1.27-alpine nginx:alpine`, then Check now) |
| 73–78 | Dashboard layouts: custom layout, Customize mode, Compact with the top bar, TV mode at 1920×1080, Settings → Dashboard layout (element capture of `#layout`), Customize on a phone. Seed the layout with `PUT /api/layout`, two custom JSON widgets and three apps |
| 91–99 | Baxter: dashboard (worried), celebration, Settings → Fun touches (element capture of `#fun`), error page, welcome wizard first and last step, phone dashboard, alarmed after a crash, the mood sheet (every mood in `Procyon.pipMoods` at 76 px, reduced motion). Seed `.dev/data/fun/state.json` (streak, counts and a celebration from the last minutes) with the server stopped; crash an app with `docker kill -s SIGSEGV <name>` for 98. Celebration shots need `reducedMotion: 'no-preference'` and a capture about 1.5 s after load |
| 71–72 | Help and docs link: Settings with the sidebar link, the phone menu scrolled to the bottom |
| 79–90 | Settings → Appearance (element capture of `#appearance`, Procyon theme), theme editor (Customize Phosphor), dashboards in Phosphor, Wasteland, Reactor, Civil Defense, 8-Bit Arcade, Atomic Age, Modern and Light, the login page in Wasteland, and 8-Bit Arcade on a phone. Serve `store/` with `python3 -m http.server` and add it as the Procyon Community source so Synthwave shows |
| 56–59 `phone-*` | dashboard, open menu, install form and Remote access at 390×844 (deviceScaleFactor 2, `isMobile: true`) |

For the VM screenshots, run the dev server with `PROCYON_VM_SYS`, `PROCYON_VM_ETC` and `PROCYON_VM_DEV` pointing at a
fixture tree (fake PCI devices, IOMMU groups and CPU topology), and a stub `lspci` first on `PATH` for device names.
