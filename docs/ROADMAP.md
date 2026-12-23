# Roadmap

Each step ships something usable on its own.

## v0.1: Docker app manager (released)
- Web UI with first-run password, dashboard, start, stop, restart, update, edit, logs and remove
- Unraid-style add/edit form with ports, paths, variables, network, restart, privileged, devices and a GPU picker
- Six built-in starter templates
- Installer and upgrader (`install.sh`), self-upgrade from Settings, and a Release workflow

## v0.2: Store, migration and tools (released as v0.2.0 and v0.2.1)
- **App Store:** Procyon Community (the Spacegoose02 apps, featured first), the CasaOS app store, and the linuxserver.io
  and binhex Unraid template repos. Import from Unraid templates, compose files or URLs. Multi-container (compose) apps.
  Store sources in Settings.
- **Tools:** web terminal with app consoles and SSH hosts, Files, Logs with a Problems view, Docker networking
  (custom networks, macvlan, ipvlan, static IPs), SMB shares with per-user access, dashboard widgets.
- **Migrate from CasaOS**, and an **AI assistant** (Ollama or Claude) that uses every module's tools and asks before
  changing anything.
- **Still to do:** widget endpoints inside the Spacegoose02 apps (sports-tracker, weather-scout, Cinemask, matinee,
  lootden), streamed image-pull progress, and a GPU-picker option for multi-container apps.
- **Since v0.2.1:** a Monitoring page with resource and per-container history, events and threshold alerts
  (see [MONITORING](MONITORING.md)). **Notifications (done):** ntfy, email, Discord and webhooks for alerts, backups,
  disks, UPS, app crashes and updates, plus `procyon notify` for scripts (see [NOTIFICATIONS](NOTIFICATIONS.md)).
  Next: a daily digest option, and more channel types (Telegram, Pushover, Gotify) if people ask.
- **User Scripts (done):** scripts run by hand, on a schedule, at server start or at pool start, with live output
  (see [SCRIPTS](SCRIPTS.md)). Next: an "at pool stop" trigger once the pool has a stop action.

## v0.3: Storage like Unraid (released as v0.3.0)
- Disks page: SMART health, temperatures, usage, and mount or format (ext4/xfs/btrfs) for new drives. **Done**, see [STORAGE.md](STORAGE.md).
- **Array:** a mergerfs pool of mixed-size data drives, mounted at `/mnt/user`. **Done** (Pool tab).
- **Parity:** SnapRAID with one or two parity drives, a scheduled sync and scrub, and status in the UI. **Done** (Pool tab).
  Rebuilding a failed data or parity disk from the UI is done too ([STORAGE](STORAGE.md#rebuilding-a-failed-disk)).
- **Cache:** an SSD or the system disk in front of the array, with a scheduled mover (cache → array) and folders that stay
  on the cache. **Done** (Pool tab). Still to do: multiple named cache pools, btrfs mirrored cache, and a cache choice per share.
- **Shares:** folders across the pool, with optional SMB/NFS export. SMB is done ([SHARES](SHARES.md)), with a folder picker for disks and mounts. Mounting other machines' SMB and NFS shares under `/mnt/remotes` is done too ([NETMOUNTS](NETMOUNTS.md)). Next: NFS export of local folders.

## v0.4: VMs and Proxmox (released as v0.4.0 and v0.4.1)
- KVM/libvirt VM create, start and stop, a noVNC console in the browser, ISO library, and VFIO GPU passthrough helper.
  **Done**, see [VMS.md](VMS.md): VMs page, ISO library with downloads, GPU/PCI/USB passthrough, a System Devices view
  (IOMMU groups, vfio-pci at boot, bind now, turn on the IOMMU), CPU pinning, Windows 11 presets (Secure Boot, TPM).
- Proxmox helper script: create a Debian LXC (or VM) and run the installer inside it, with notes on
  passing `/dev/dri` or an NVIDIA GPU through to the LXC. **Done**, see [PROXMOX.md](PROXMOX.md) (`scripts/proxmox.sh`).
- Next: VM snapshots and backups, editing disks of a running VM (hot-plug), a GPU vBIOS ROM file option, and
  trying passthrough on real NVIDIA, AMD and Intel cards.

## Installer ISO and config backup (in progress, PR 22)
- Procyon ISO (Debian netinst + preseed + first-boot setup, NVIDIA driver when present), built and install-tested in CI, released separately as `iso-v…` (first boot installs the latest Procyon).
- One-click configuration backup and restore (Unraid flash backup equivalent), also from the first-run screen.
- Later, after v0.3 storage: a USB-boot, run-from-RAM live image with config on the stick (see docs/ISO.md).

## Easier setup
- **Docs for new users (done):** a public docs site at [notes.sgiu.net/procyon](https://notes.sgiu.net/procyon),
  built from `docs/`, linked from the README, the sidebar and Settings → Help, with a
  [Getting started](GETTING-STARTED.md) guide. Next: a demo server or a short video tour.
- **Install and migration reliability (done):** the installer picks a free port when 80 is taken, the CasaOS migration
  skips an app whose image download fails and lets you retry it, registry logins for private images
  ([REGISTRIES](REGISTRIES.md)), and sign-ins that survive restarts. After migrating, **Networks → Web UI port**
  moves Procyon back to port 80 ([NETWORKING](NETWORKING.md#web-ui-port)).
- **Welcome wizard** after the first password: server name, timezone, network check, storage, AI assistant and
  starter apps. **Done**, see [WELCOME](WELCOME.md).
- **Phone layout:** every page works on a phone (a drawer menu, touch-sized controls), and Procyon installs as an
  app (web app manifest and icons). **Done**, see [MOBILE](MOBILE.md).
- **One-click app bundles:** a media server (Jellyfin, Sonarr, Radarr, Prowlarr, qBittorrent, optional Bazarr and
  Lidarr) and a books and audiobooks bundle, with the data folder, container paths, network, folder owners and an
  SMB share wired up. **Done**, see [BUNDLES](BUNDLES.md).
- **More bundles and community bundles:** photos (Immich), home automation (Home Assistant, Mosquitto, Node-RED,
  ESPHome), a password manager (Vaultwarden) and a private cloud (Nextcloud), with generated database passwords;
  bundles served from store sources' `index.json` so new ones reach servers without a release (Paperwork, with
  Paperless-ngx, is the first in Procyon Community). **Done**, see [BUNDLES](BUNDLES.md#community-bundles). Next: set
  the apps' own links automatically (pre-seeded API keys, root folders, download client, Prowlarr apps), Zigbee2MQTT
  with an adapter picker, and hardware acceleration for Immich.

## Personality (released in v0.5.0)
- **Dashboard layouts (done, see [LAYOUT](LAYOUT.md)):** drag-and-drop, resizable and hideable widgets, Compact,
  Comfy and TV mode densities, a sidebar or top-bar menu, saved per user with a reset.
- **Themes and a retro pack (done, see [THEMES](THEMES.md)):** a theme picker in Settings with Procyon, Light, Modern
  and retro themes (Phosphor, Wasteland, Reactor, Civil Defense, 8-Bit Arcade, Atomic Age), an in-browser theme
  editor, export and import of theme files, and community themes from store sources. Next: a per-browser theme
  choice and sharing layouts as files.
- **Baxter the raccoon (done, see [FUN](FUN.md)):** a mascot whose mood follows Doctor, on the dashboard, in the menu,
  on empty and error pages and in the welcome wizard; confetti when a backup or parity check finishes; a crash-free
  streak and badges; an animated Baxter beside the assistant's replies whose mood follows the chat; a name setting.
  All switchable in Settings, and still with reduced motion.

## Power
- **UPS support (done, see [UPS](UPS.md)):** USB UPS through NUT, network NUT and apcupsd, status and history,
  power alerts, and shutdown rules (battery %, runtime, time on battery) that stop VMs, containers and the pool
  before powering off. Next: telling the UPS to cut its output after the shutdown, so the server comes back on
  when power returns.

## Remote access (done)
- Tailscale and a WireGuard server, set up from a **Remote access** page like Unraid's VPN manager (see
  [REMOTE](REMOTE.md)): Tailscale install and login (link, QR code or auth key), subnet router and exit node;
  WireGuard with per-device QR codes and enforced access (server only, server and home network, all traffic).
  Next: `tailscale serve` for HTTPS on the tailnet name, UPnP for the WireGuard port, and IPv6 inside the tunnel.

## Plugins (done)
- Plugin sources, review before install, SHA-256 checked install and update, settings, a container service and
  assistant tools (see [PLUGINS](PLUGINS.md)). Next: signed plugins, and letting services call the Procyon API.

## App updates (done)
- "Update available" badges, checks every 12 hours against the image registries, update by hand or on a schedule
  (all apps or chosen ones), a health check after each update and an automatic rollback when it fails, and Roll back
  by hand, and an update dialog with live progress and the old → new version (see [UPDATES](UPDATES.md)). Unused
  images are removed weekly and after each update, keeping the rollback images. **Check for updates** on the dashboard and on each app card shows the version change for the new image (done). Next:
  checking private images with registry credentials, and showing release notes for the new image.

## Start all, Stop all, Check for updates, Update all (done)
- Bulk actions on the dashboard's Apps section with dependency order and live progress (see [BULK](BULK.md)). Next:
  an explicit "start after" setting per app for references Procyon can't see, and waiting for a dependency's health
  check before starting the next app.

## AI agents (done)
- An MCP server with access tokens, read-only by default, so Claude Code and other agents can use the Assistant's tools
  (see [MCP](MCP.md)). A start and stop token can only start, stop and restart
  apps and VMs. Next: choosing which features a token can use.

## App data (done)
- One app data folder for all apps (tidy-up with a preview, health check and rollback), folder owners that match the
  container's user, and access for server users through inherited ACLs (see [APPDATA](APPDATA.md)). Next: offer to
  update backup sources and shares that name a moved folder, and a tidy-up for folders outside the app data folders.

## Later
- Container health in the UI.
- Reverse proxy follow-ups: wildcard certificates, more DNS providers than Cloudflare, and an optional Procyon login
  in front of apps (forward auth).

## Done
- One-time setup code: a new server can only be claimed by someone who can read its installer output or console
  (see [SECURITY](SECURITY.md#the-setup-code)).
- CPU and memory limits per app, and per service in multi-container apps (see [LIMITS](LIMITS.md)).
- **Assistant that does the work:** it installs and edits apps itself, works with files and runs commands, each action
  approved on its own with a preview, and logged (see [AI](AI.md)). Only the relevant tools go to the model, so small
  local models keep up.
- Doctor: one health page with checks across the server, Fix buttons and Diagnose with the assistant
  (see [DOCTOR](DOCTOR.md)). Findings can be snoozed or ignored (done). Next: more fixes (mount the pool, free a port) and notifications outside Procyon.
- Reverse proxy with automatic HTTPS: per-app hostnames, Let's Encrypt (HTTP, TLS-ALPN and Cloudflare DNS
  challenges), a local CA for LAN names, and Procyon served over HTTPS (see [PROXY](PROXY.md)).
- Users like Unraid: root admin with optional two-factor sign-in, file-sharing users with per-share access
  (see [USERS](USERS.md)).
