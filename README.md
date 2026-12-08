<p align="center"><img src="web/logo-full.png" width="260" alt="SGIU Procyon logo"></p>

<h1 align="center">SGIU Procyon</h1>
<p align="center">A simple home server OS for Docker apps, inspired by Unraid. A friendlier alternative to CasaOS.</p>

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
- **GPU passthrough in one click.** Supports NVIDIA (via nvidia-container-toolkit), Intel QuickSync and AMD.
- **One command to install, one click to upgrade.** Releases are checksummed, and the
  previous binary is kept for rollback.
- **SMB shares with per-user access.** Share folders on your network, add users and set
  no access, read-only or read/write per share, with Unraid's private, secure and public modes.
  See [docs/SHARES.md](docs/SHARES.md).
- **Your data stays put.** Removing an app never deletes its data folders.
- **Built-in AI assistant.** Ask "install Jellyfin with my GPU" or "why is Sonarr crashing?". It reads logs,
  fills in install forms and asks before changing anything. Use a private local model (Ollama, one click
  from the store) or Claude with your own API key. See [docs/AI.md](docs/AI.md).
- **A big app store on day one.** The Procyon Community store (featured first), the CasaOS app store, the linuxserver.io and binhex Unraid template repos, and one-click import of any
  Unraid template or compose file. Multi-container apps are supported.

## Install

Two ways, same result:
- **Procyon ISO** for a blank machine: download `procyon-<version>-amd64.iso` from the
  [latest release](https://github.com/Spacegoose02/procyon/releases/latest), write it to a USB stick and boot it.
  Debian installs with only a few questions (disk, user, name), then first boot sets up Docker and Procyon,
  and the NVIDIA driver if you have an NVIDIA card. See [docs/ISO.md](docs/ISO.md).
- **One line** on a machine that already runs Debian 12+ or Ubuntu 22.04+:

```bash
curl -fsSL https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/install.sh | sudo bash
```

Then open the URL the installer prints and choose an admin password.

The installer:
1. Installs Docker Engine and the compose plugin from docker.com, if they're missing.
2. Installs `nvidia-container-toolkit` if an NVIDIA driver is present.
3. Installs Samba for SMB shares and adds one include line to `smb.conf`.
4. Downloads the Procyon binary for your CPU (amd64 or arm64) and verifies its SHA-256.
5. Sets up the `procyon` systemd service on port 80. It falls back to 8080 if port 80 is taken,
   for example by CasaOS.

| Option | Example | Purpose |
|---|---|---|
| `PROCYON_PORT` | `PROCYON_PORT=8088` | Use a different web UI port |
| `PROCYON_VERSION` | `PROCYON_VERSION=v0.1.0` | Install a specific release |
| `PROCYON_APPDATA` | `PROCYON_APPDATA=/mnt/pool/appdata` | Default folder for app data |
| `PROCYON_SAMBA` | `PROCYON_SAMBA=0` | Don't install Samba (SMB shares) |
| `PROCYON_GITHUB_TOKEN` | a fine-grained read-only token | Needed only while the repo is private |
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

**Settings → Configuration backup → Download backup** saves your apps, settings, shares, share users and networks in one
small file. On the new server (ISO or one-line install), click **Restore a configuration backup** on the first screen.
Copy your app data folders across too. See [docs/ISO.md](docs/ISO.md#configuration-backup-and-restore).

## Screenshots

| First run | App Store |
|---|---|
| ![Setup](docs/screenshots/01-first-run-setup.png) | ![Store](docs/screenshots/03-app-store.png) |
| **Install form** | **Settings and updates** |
| ![Install](docs/screenshots/04-install-form.png) | ![Settings](docs/screenshots/06-settings.png) |
| **CasaOS App Store** | **Multi-container apps** |
| ![CasaOS](docs/screenshots/07-casaos-store.png) | ![Stack](docs/screenshots/09-multi-container.png) |

## Where things live

| Path | What |
|---|---|
| `/usr/local/bin/procyon` | The binary |
| `/etc/procyon/procyon.env` | Port, folders and optional token |
| `/var/lib/procyon/config.json` | Admin password hash and settings |
| `/var/lib/procyon/apps/<name>/app.json` | App definition (source of truth) |
| `/var/lib/procyon/apps/<name>/compose.yaml` | Generated compose file |
| `/srv/appdata/<name>/` | Default app data |

Logs: `journalctl -u procyon -f`

## Develop

Requires Go 1.26 and Docker.

```bash
make test      # vet and unit tests
make run       # http://127.0.0.1:8899 with state in ./.dev
make dist      # linux amd64 and arm64 binaries in ./dist
```

Releases: push a tag such as `v0.1.0`. The Release workflow builds the binaries and `checksums.txt`,
and the installer and in-app updater pick them up.

## Roadmap

- **v0.1 (this release):** Docker app manager, starter store, installer, self-upgrade, GPU picker.
- **v0.2:** Community app store repo, CasaOS store import, and "Migrate from CasaOS".
- **v0.3:** Unraid-style storage: a mergerfs pool of mixed drives, SnapRAID parity, multiple cache pools with a mover.
- **v0.4:** VMs (KVM/libvirt with a browser console and GPU passthrough) and a Proxmox helper script.

See [docs/ROADMAP.md](docs/ROADMAP.md) for details, and [docs/HANDOFF.md](docs/HANDOFF.md) for current status.

## Docs

- [Architecture](docs/ARCHITECTURE.md)
- [App template format](docs/TEMPLATES.md)
- [App Store and sources](docs/STORE.md)
- [Installer ISO and configuration backup](docs/ISO.md)
- [Handoff and status](docs/HANDOFF.md)
- [Roadmap](docs/ROADMAP.md)
- [Guide for AI agents and contributors](AGENTS.md)
