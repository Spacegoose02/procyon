<p align="center"><img src="web/logo-full.png" width="260" alt="SGIU Procyon logo"></p>

<h1 align="center">SGIU Procyon</h1>
<p align="center">A simple home server OS for Docker apps, inspired by Unraid. A friendlier alternative to CasaOS.</p>
<p align="center"><b><a href="https://notes.sgiu.net/procyon">📖 Read the docs</a></b> · <a href="docs/GETTING-STARTED.md">Getting started</a> · <a href="https://github.com/Spacegoose02/procyon/releases">Releases</a></p>

---

Procyon turns any Debian or Ubuntu machine (bare metal, a VM, or a Proxmox LXC) into an
app server you manage from the browser. Install apps from the store, or add any Docker
image through an Unraid-style form with ports, paths, variables and a GPU picker.

![Dashboard](docs/screenshots/02-dashboard.png)

## Why Procyon

- **Reliable custom apps.** Every app is a plain `compose.yaml` that `docker compose` runs.
  Nothing is hidden, and you can always manage apps from the command line.
- **Unraid-style container setup.** Name, image, ports, paths, variables, network, GPU and
  restart policy are all on one form. Edit and apply at any time.
- **CPU and memory limits.** Cap what each app may use, or each container of a multi-container app, so one busy app
  can't slow down the rest. See [docs/LIMITS.md](docs/LIMITS.md).
- **GPU passthrough in one click.** Supports NVIDIA (via nvidia-container-toolkit), Intel QuickSync and AMD.
- **One command to install, one click to upgrade.** Releases are checksummed, and the
  previous binary is kept for rollback.
- **Storage like Unraid.** Every disk with S.M.A.R.T. health, temperature and serial; format new drives (ext4, XFS,
  Btrfs). Join mixed-size disks into one pool at `/mnt/user` (mergerfs), including spare room on the system disk, protected by one or two parity disks (SnapRAID)
  with a scheduled sync and scrub. When a disk dies, rebuild it onto a new one from the Storage page. Add an SSD (or the system disk) as a cache with a nightly mover. The system disk is never formatted. See [docs/STORAGE.md](docs/STORAGE.md).
- **SMB shares with per-user access.** Share folders on your network, add users and set
  no access, read-only or read/write per share, with Unraid's private, secure and public modes. Pick the folder
  by browsing your disks and mounts, and copy each share's address for Windows, macOS, Linux or a phone.
  See [docs/SHARES.md](docs/SHARES.md).
- **Mount your NAS or another PC.** Find SMB and NFS servers on your network, list their shares, and mount one under
  `/mnt/remotes` with a login that never touches a command line. Mounts come back at boot and are retried if the NAS
  is off. See [docs/NETMOUNTS.md](docs/NETMOUNTS.md).
- **Users like Unraid.** root is the admin and the only account that signs in to Procyon, with optional two-factor
  sign-in (authenticator app codes and recovery codes). Every other user is for file sharing, with a password and
  access per share. See [docs/USERS.md](docs/USERS.md).
- **Scheduled, encrypted backups.** Back up app data and folders to a USB disk, a NAS share,
  Dropbox/Google Drive/OneDrive (rclone), SFTP, S3 or B2 with restic. Apps are stopped during the
  backup, old snapshots are pruned, and you can browse and restore files. See [docs/BACKUPS.md](docs/BACKUPS.md).
- **One-click app bundles.** Set up a whole media server (Jellyfin, Sonarr, Radarr, Prowlarr, qBittorrent), a
  books and audiobooks library, photo backup (Immich), home automation (Home Assistant, Mosquitto, Node-RED), a
  password manager (Vaultwarden) or a private cloud (Nextcloud) in one step, with one data folder mounted the same
  way in every app (so downloads are hardlinked, not copied), a shared network so the apps find each other by name,
  folders created with the right owner, generated database passwords and an SMB share. Store sources can publish
  community bundles too. See [docs/BUNDLES.md](docs/BUNDLES.md).
- **Themes, including a retro pack.** Procyon, Light and Modern, plus Phosphor (green CRT terminal), Wasteland,
  Reactor, Civil Defense, 8-Bit Arcade and Atomic Age. Make your own in the browser, export and import theme files,
  and get community themes from store sources. See [docs/THEMES.md](docs/THEMES.md).
- **A welcome wizard.** After you choose a password, a short wizard names the server, sets the timezone, checks
  the network, picks where app data lives, turns on the assistant and installs a few starter apps. Skip any step.
  See [docs/WELCOME.md](docs/WELCOME.md).
- **VMs with GPU passthrough.** Create KVM virtual machines from an ISO library, use their screen in the browser
  (noVNC), pass a GPU or any PCI or USB device through, pin vCPUs to cores, and bind devices to vfio-pci at boot from a
  System Devices view with IOMMU groups, like Unraid. See [docs/VMS.md](docs/VMS.md).
- **Proxmox friendly.** One script on the Proxmox host creates a Procyon LXC (with the host's Intel, AMD or NVIDIA GPU
  shared for Docker apps) or a Procyon VM. See [docs/PROXMOX.md](docs/PROXMOX.md).
- **App updates with automatic rollback.** Apps show an "update available" badge when their image has a newer
  version. Update by hand or on a schedule, and watch it live in the update dialog (download, recreate, health
  check, old → new version); if the new version doesn't come up healthy, Procyon goes back to the previous one. Old
  images are cleaned up weekly and after each update, so they don't fill the disk. See [docs/UPDATES.md](docs/UPDATES.md).
- **Start all, Stop all, Check for updates, Update all.** One click on the dashboard starts every app in dependency
  order (databases first), stops them (keeping the ones you untick), checks every app for a newer version (with the
  version change, `1.4.2 → 1.5.0`), or updates every app with an update, with live progress. Each app card can
  check just that app.
  See [docs/BULK.md](docs/BULK.md).
- **App data in one place.** Migrated CasaOS apps in `/DATA/AppData` and Procyon apps in `/srv/appdata`? Tidy up
  moves each app's folders into one folder with a preview first, a health check after, and everything put back if
  an app doesn't come up. It also fixes folders an app can't write to, gives new folders to the user the app runs as,
  and lets your own login account open all app data. See [docs/APPDATA.md](docs/APPDATA.md).
- **User Scripts.** Write shell scripts in the browser and run them by hand, on a schedule, at server start or
  when the storage pool starts, with live output and the last runs' logs. See [docs/SCRIPTS.md](docs/SCRIPTS.md).
- **Plugins.** Add pages, dashboard sections, settings, a backend container and assistant tools from plugin
  sources, with a review of what each plugin can do before it installs. See [docs/PLUGINS.md](docs/PLUGINS.md).
- **Works on your phone.** Every page fits a phone screen with a slide-out menu, and you can add Procyon to your
  home screen as an app. See [docs/MOBILE.md](docs/MOBILE.md).
- **Your data stays put.** Removing an app never deletes its data folders.
- **Built-in AI assistant.** Ask "install Jellyfin with my GPU" or "why is Sonarr crashing?". It reads logs,
  installs and edits apps, works with files and runs commands. You approve each action on its own after seeing what it
  will do, and a log keeps them all. Use a private local model (Ollama, one click
  from the store) or Claude with your own API key. See [docs/AI.md](docs/AI.md).
- **Works with your AI agents.** Connect Claude Code, Claude Desktop or any MCP client with an access token, read-only
  unless you choose full access, and ask about or manage the server from there. See [docs/MCP.md](docs/MCP.md).
- **A big app store on day one.** The Spacegoose02 apps come first, then the CasaOS app store and the
  linuxserver.io and binhex Unraid template repos (about 450 apps). Import any Unraid template or compose file
  in one click. Multi-container apps are supported. See [docs/STORE.md](docs/STORE.md).
- **Web terminal and SSH.** A root shell, a console into any app, and saved SSH hosts for your other machines,
  all in the browser. See [docs/TERMINAL.md](docs/TERMINAL.md).
- **File manager.** Browse, upload, download, edit, copy and set permissions from the browser.
  See [docs/FILES.md](docs/FILES.md).
- **Logs in one place.** The system journal, kernel, Procyon and every container, live, with search and a
  Problems view. See [docs/LOGS.md](docs/LOGS.md).
- **Monitoring and alerts.** CPU, memory, network, disk and GPU history for the last hour, day or month, what each
  container uses, an event log of crashes and restarts, and alerts when something stays too high.
  See [docs/MONITORING.md](docs/MONITORING.md).
- **Doctor.** One page of health checks: Docker, apps, port conflicts, disk space and S.M.A.R.T., the pool and
  parity, backups, DNS, the internet, the clock, failed services, certificates and the UPS. Each problem has a
  Fix button when Procyon can fix it, and Diagnose hands it to the AI assistant. Findings you don't care about
  can be snoozed (Remind me later) or ignored, and restored later. See [docs/DOCTOR.md](docs/DOCTOR.md).
- **Baxter, the raccoon mascot.** Baxter's mood follows Doctor, Baxter cheers with confetti when a backup or parity check
  finishes, and the dashboard keeps a streak of days without an app crash, with badges. In the Assistant chat, an
  animated Baxter sits beside the replies (thinking, happy, worried, asking, dizzy). Rename him in Settings, or turn
  any of it off.
  See [docs/FUN.md](docs/FUN.md).
- **Notifications.** Backup failures, failing disks, power events, app crashes, alerts and updates, sent to your
  phone with ntfy, by email, to Discord or to any webhook, with per-channel filters and a test button. Scripts can
  send their own with `procyon notify`. See [docs/NOTIFICATIONS.md](docs/NOTIFICATIONS.md).
- **Reverse proxy with automatic HTTPS.** Give apps names like `jellyfin.example.com` or `jellyfin.lan` from the
  install form. Certificates come from Let's Encrypt (HTTP, TLS or Cloudflare DNS challenge) or the server's own
  local CA, and Procyon itself is served over HTTPS. See [docs/PROXY.md](docs/PROXY.md).
- **Remote access without opening Procyon to the internet.** Install and log in to Tailscale from the page (no
  router changes, share the home network, exit node), or run a WireGuard server with a QR code per phone or laptop
  and a choice of what each one can reach. See [docs/REMOTE.md](docs/REMOTE.md).
- **UPS support.** A USB UPS (Procyon sets up NUT for you), a NUT server on the network or apcupsd. Battery, runtime
  and load on the dashboard, alerts when the power goes out, and a safe shutdown on battery: VMs, containers and the
  pool are stopped before the server powers off. See [docs/UPS.md](docs/UPS.md).
- **Docker networking.** Custom bridge networks, macvlan and ipvlan for apps with their own LAN IP, and static IPs.
  The server's own IP, DNS servers and web UI port (move Procyon back to port 80 after CasaOS) are set on the same
  page. See [docs/NETWORKING.md](docs/NETWORKING.md).
- **Dashboard widgets.** Live tiles from your apps and servers (sports, weather, media and more).
  See [docs/WIDGETS.md](docs/WIDGETS.md).
- **Dashboard layouts.** Drag widgets around, resize and hide them, pick Compact, Comfy or TV mode, and a sidebar or
  top-bar menu. Saved on the server, with a reset to default. See [docs/LAYOUT.md](docs/LAYOUT.md).
- **Migrate from CasaOS.** Install Procyon on the CasaOS machine and move its apps over, keeping their data. An app
  whose image can't be downloaded is skipped, with CasaOS left as it was, and can be retried.
  See [docs/MIGRATE.md](docs/MIGRATE.md).
- **Registry logins.** Sign in to private registries (ghcr.io, your own, Docker Hub) in Settings so apps can pull
  private images. See [docs/REGISTRIES.md](docs/REGISTRIES.md).

## Install

Two ways, same result:
- **Procyon ISO** for a blank machine: download the newest installer ISO (`iso-v…` releases on the
  [releases page](https://github.com/Spacegoose02/procyon/releases)), write it to a USB stick and boot it.
  Debian installs with only a few questions (disk, user, name), then first boot sets up Docker and Procyon,
  and the NVIDIA driver if you have an NVIDIA card. See [docs/ISO.md](docs/ISO.md).
- **One line** on a machine that already runs Debian 12+ or Ubuntu 22.04+:

```bash
curl -fsSL https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/install.sh | sudo bash
```

Then open the URL the installer prints, enter the setup code it shows (`sudo procyon setup-code` prints it again), choose a password
for `root`, the admin account, and follow the welcome wizard (or skip it). The code keeps anyone else on your network from claiming the server first.

The installer:
1. Installs Docker Engine and the compose plugin from docker.com, if they're missing.
2. Installs `nvidia-container-toolkit` if an NVIDIA driver is present.
3. Installs Samba for SMB shares and adds one include line to `smb.conf`.
4. Downloads the Procyon binary for your CPU (amd64 or arm64) and verifies its SHA-256.
5. Sets up the `procyon` systemd service on port 80. If port 80 is taken, for example by CasaOS, it uses the first
   free port from 8080 up (8080 to 8099, then 18080 to 18099) and prints the address to open. Move it to another
   port later from **Networks → Web UI port** (see [docs/NETWORKING.md](docs/NETWORKING.md#web-ui-port)).

| Option | Example | Purpose |
|---|---|---|
| `PROCYON_PORT` | `PROCYON_PORT=8088` | Use a different web UI port |
| `PROCYON_VERSION` | `PROCYON_VERSION=v0.6.3` | Install a specific release |
| `PROCYON_APPDATA` | `PROCYON_APPDATA=/mnt/pool/appdata` | Default folder for app data |
| `PROCYON_SAMBA` | `PROCYON_SAMBA=0` | Don't install Samba (SMB shares) |
| `PROCYON_NETMOUNTS` | `PROCYON_NETMOUNTS=0` | Don't install the SMB and NFS clients (Network shares) |
| `PROCYON_BACKUPS` | `PROCYON_BACKUPS=0` | Don't install restic and rclone (Backups) |
| `PROCYON_GITHUB_TOKEN` | a fine-grained read-only token | Only for installing from a private fork |
| `--binary PATH` | `--binary ./bin/procyon` | Install a binary you built yourself |
| `--uninstall` | | Remove the service and binary. Apps and data are kept |

Pass options like this: `curl … | sudo PROCYON_PORT=8088 bash`

## Upgrade

Use whichever is easiest:
- **Settings → Updates → Upgrade now** in the web UI.
- `sudo procyon upgrade && sudo systemctl restart procyon`
- Re-run the install command. It keeps your settings.

To roll back, use the previous binary saved at `/usr/local/bin/procyon.old`.

## Move to new hardware

**Settings → Configuration backup → Download backup** saves your apps, settings, shares, share users, networks and
backup jobs in one small file. On the new server (ISO or one-line install), click **Restore a configuration backup**
on the first screen, and copy your app data across (or restore it with Backups).
See [docs/ISO.md](docs/ISO.md#configuration-backup-and-restore).

## Screenshots

| App Store | Install form |
|---|---|
| ![Store](docs/screenshots/03-app-store.png) | ![Install](docs/screenshots/04-install-form.png) |
| **Terminal** | **Files** |
| ![Terminal](docs/screenshots/07-terminal.png) | ![Files](docs/screenshots/08-files.png) |
| **Logs** | **Networks** |
| ![Logs](docs/screenshots/09-logs.png) | ![Networks](docs/screenshots/10-networks.png) |
| **Shares** | **Assistant** |
| ![Shares](docs/screenshots/11-shares.png) | ![Assistant](docs/screenshots/12-assistant.png) |
| **Users** | **Two-factor sign-in** |
| ![Users](docs/screenshots/23-users.png) | ![Two-factor](docs/screenshots/25-two-factor-setup.png) |
| **Multi-container apps** | **Settings** |
| ![Stack](docs/screenshots/05-multi-container.png) | ![Settings](docs/screenshots/14-settings.png) |
| **Reverse proxy** | **Add a hostname** |
| ![Proxy](docs/screenshots/21-proxy.png) | ![Add hostname](docs/screenshots/22-proxy-add-hostname.png) |
| **Remote access (Tailscale and WireGuard)** | **WireGuard QR code for a phone** |
| ![Remote access](docs/screenshots/36-remote-access.png) | ![WireGuard QR](docs/screenshots/38-remote-wireguard-qr.png) |
| **VMs** | **System devices (GPU passthrough)** |
| ![VMs](docs/screenshots/28-vms.png) | ![System devices](docs/screenshots/33-system-devices.png) |
| **App updates** | **Update badges on the dashboard** |
| ![App Updates](docs/screenshots/63-app-updates.png) | ![Update badges](docs/screenshots/64-update-badges.png) |
| **User Scripts** | **Live script output** |
| ![User Scripts](docs/screenshots/40-user-scripts.png) | ![Script output](docs/screenshots/42-script-output.png) |
| **App Bundles** | **Set up a media server** |
| ![App Bundles](docs/screenshots/66-bundles.png) | ![Bundle setup](docs/screenshots/67-bundle-setup.png) |
| **Themes (Settings → Appearance)** | **Phosphor theme** |
| ![Appearance](docs/screenshots/79-appearance.png) | ![Phosphor](docs/screenshots/81-theme-phosphor.png) |
| **Plugins** | **Review before install** |
| ![Plugins](docs/screenshots/43-plugins.png) | ![Plugin review](docs/screenshots/44-plugin-review.png) |

More in [docs/screenshots](docs/screenshots).

## Where things live

| Path | What |
|---|---|
| `/usr/local/bin/procyon` | The binary |
| `/etc/procyon/procyon.env` | Port, folders and optional token |
| `/var/lib/procyon/config.json` | root's password hash, two-factor secret and settings |
| `/var/lib/procyon/store-cache/` | Downloaded store catalogs (refreshed every 6 hours) |
| `/var/lib/procyon/apps/<name>/app.json` | App definition (source of truth) |
| `/var/lib/procyon/apps/<name>/compose.yaml` | Generated compose file |
| `/var/lib/procyon/proxy/` | Reverse proxy settings, hostnames and certificates |
| `/var/lib/procyon/ups/settings.json` | UPS connection and shutdown rules |
| `/var/lib/procyon/scripts/` | User Scripts and their run logs |
| `/var/lib/procyon/updates/` | App update settings, check results, rollback records and history |
| `/var/lib/procyon/bundles.json` | Which apps each app bundle installed |
| `/var/lib/procyon/themes.json` | The active theme and your own themes |
| `/var/lib/procyon/plugins/` | Installed plugins (`plugins.json` holds sources and settings) |
| `/srv/appdata/<name>/` | Default app data |
| `/var/lib/procyon/vms/<name>.json` | VM definition (source of truth for the libvirt domain) |
| `/srv/vms/<name>/`, `/srv/isos/` | Default VM disks and ISO library |

Logs: `journalctl -u procyon -f`

## Develop

Requires Go 1.26 and Docker.

```bash
make test      # vet and unit tests
make run       # http://127.0.0.1:8899 with state in ./.dev
make dist      # linux amd64 and arm64 binaries in ./dist
```

Releases: publish a release (or push a tag) such as `v0.6.3`. The Release workflow builds the binaries and
`checksums.txt`, and the installer and in-app updater pick them up.

## Roadmap

- **v0.1 (released):** Docker app manager, starter store, installer, self-upgrade, GPU picker.
- **v0.2 (released):** the App Store with sources, CasaOS migration, terminal and SSH, files, logs,
  networking, SMB shares, widgets and the AI assistant.
- **v0.3 (released):** Unraid-style storage: a mergerfs pool of mixed drives, SnapRAID parity and a cache with a mover.
- **v0.4 (released, now v0.4.1):** VMs (KVM/libvirt with a browser console and GPU passthrough), a Proxmox helper
  script, and in v0.4.1 the Doctor, notifications, app updates with rollback, app bundles and remote access.
- **v0.5 (released, now v0.5.3):** personality: dashboard layouts, themes with a retro pack and theme sharing, Baxter the
  raccoon mascot, and more app bundles (photos, home automation, passwords, cloud, community bundles). v0.5.1 adds
  live update progress, automatic image cleanup, snoozing Doctor findings and CasaOS migration fixes;
  v0.5.2 adds Start all, Stop all and Update all on the dashboard, Baxter in the Assistant chat, and a Web UI
  port setting on the Networks page; v0.5.3 adds App data tidy-up, folder owners and access, mounting network
  shares, a folder picker for shares, Stop for crash-looping apps and Check for updates on the dashboard.
- **v0.6 (released, now v0.6.3):** a one-time setup code for new servers, AI agents over MCP with access tokens
  (read-only, start and stop, or full), a more capable Assistant with one approval per action and an action log,
  rebuilding a failed disk from parity, CPU and memory limits per app, and apps coming back after a UPS shutdown or
  an interrupted backup or tidy-up. v0.6.1 fixes Claude chats failing with "Invalid signature in thinking block".
  v0.6.3 lists the server's own package updates and adds a token that can also update apps.
- **Next:** testing on real hardware, more app bundles and store templates.

See [docs/ROADMAP.md](docs/ROADMAP.md) for details, and [docs/HANDOFF.md](docs/HANDOFF.md) for current status.

## Docs

The docs are online at **[notes.sgiu.net/procyon](https://notes.sgiu.net/procyon)**, built from the `docs/` folder here, and
the web UI links to them from the sidebar (**Help and docs**) and **Settings → Help**. New to Procyon? Start with
[Getting started](docs/GETTING-STARTED.md).

- [Getting started](docs/GETTING-STARTED.md), [Welcome wizard](docs/WELCOME.md)
- [Architecture](docs/ARCHITECTURE.md), [Security](docs/SECURITY.md)
- [Storage, pool and parity](docs/STORAGE.md), [Backups](docs/BACKUPS.md), [Plugins](docs/PLUGINS.md)
- [App template format](docs/TEMPLATES.md)
- [App Store and sources](docs/STORE.md), [App Bundles](docs/BUNDLES.md), [Themes](docs/THEMES.md)
- [Terminal and SSH](docs/TERMINAL.md), [Files](docs/FILES.md), [Logs](docs/LOGS.md)
- [Reverse proxy and HTTPS](docs/PROXY.md), [Remote access (Tailscale, WireGuard)](docs/REMOTE.md)
- [Networking](docs/NETWORKING.md), [Shares](docs/SHARES.md), [Network shares (mount a NAS)](docs/NETMOUNTS.md), [Users and two-factor sign-in](docs/USERS.md), [Widgets](docs/WIDGETS.md), [Dashboard layouts](docs/LAYOUT.md)
- [Migrate from CasaOS](docs/MIGRATE.md), [Registry logins](docs/REGISTRIES.md), [AI assistant](docs/AI.md)
- [App updates and rollback](docs/UPDATES.md), [Start all, Stop all, Check for updates, Update all](docs/BULK.md), [App data (tidy up, owners, access)](docs/APPDATA.md), [CPU and memory limits](docs/LIMITS.md)
- [AI agents (MCP server)](docs/MCP.md)
- [Monitoring and alerts](docs/MONITORING.md), [Notifications](docs/NOTIFICATIONS.md), [Doctor](docs/DOCTOR.md), [UPS](docs/UPS.md), [User Scripts](docs/SCRIPTS.md)
- [Baxter the mascot, celebrations and badges](docs/FUN.md)
- [VMs and GPU passthrough](docs/VMS.md), [Proxmox](docs/PROXMOX.md)
- [Phone layout and installing the app](docs/MOBILE.md)
- [Tests, including the browser tests](docs/TESTING.md)
- [Installer ISO and configuration backup](docs/ISO.md)
- [Handoff and status](docs/HANDOFF.md)
- [What shipped](docs/HISTORY.md)
- [Retaking screenshots](docs/SCREENSHOTS.md)
- [Roadmap](docs/ROADMAP.md)
- [Guide for AI agents and contributors](AGENTS.md)
