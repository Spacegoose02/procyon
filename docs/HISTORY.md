# What shipped

Released features, one entry each. The [roadmap](ROADMAP.md) has what is planned, and
[HANDOFF](HANDOFF.md) what is on main but not released yet.

**Shipped since v0.2.1** (in v0.3.0, v0.4.0, v0.4.1, v0.5.0, v0.5.1, v0.5.2, v0.5.3, v0.6.0, v0.6.1, v0.6.2 and v0.6.3):
- Access tokens can also be allowed to update apps, next to starting and stopping them (see [MCP](MCP.md)).
- Outside agents and the Assistant can list the server's own package updates, and Procyon refreshes apt's lists once a day
  (see [UPDATES](UPDATES.md#updates-for-the-server-itself)).
- Ringtail, a game server panel, in the store under Games (PR 68).
- Access tokens for outside agents and dashboards can be limited to starting, stopping and restarting apps and VMs (see
  [MCP](MCP.md)).
- Claude chats no longer stop with "Invalid signature in thinking block" when the Assistant's tools change (see
  [AI](AI.md#how-it-works)).
- Apps start again after a UPS shutdown (see [UPS](UPS.md#shutdown-rules)), and an App data tidy-up interrupted by a restart
  is undone or finished (see [APPDATA](APPDATA.md)).
- A new server asks for a one-time setup code, shown by the installer and on the console, before the first password or a
  restore (see [SECURITY](SECURITY.md#the-setup-code)).
- Outside AI agents can use the Assistant's tools through an MCP server, with read-only or full access tokens from
  Settings → AI agents (see [MCP](MCP.md)).
- The Assistant sends only the relevant tools with each question, installs and edits apps on the server, has Files and
  Terminal tools, asks approval per action with a preview, and keeps an action log at `#/ai-log` (see [AI](AI.md)).
- Disk rebuilds: **Rebuild** on the Pool tab recomputes a dead data or parity disk onto a new one, and syncs wait while a
  pool disk is missing. The pool's fstab lines no longer use `nofail`, which mergerfs 2.33 refused (see [STORAGE](STORAGE.md)).
- Browser tests in CI (see [TESTING](TESTING.md)).
- Backups interrupted by a restart start their apps again and are logged as failed (see [BACKUPS](BACKUPS.md)).
- A slow install no longer holds up other apps, a slow page no longer draws over the next one, and a long parity sync no
  longer blocks the mover's turn or disk health checks.
- The Assistant searches every App Store source, no longer sees app passwords, and its chats don't get stuck (see [AI](AI.md)).
- CPU and memory limits per app and per service (see [LIMITS](LIMITS.md)).
- Status badges on App Updates stay on one line.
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
