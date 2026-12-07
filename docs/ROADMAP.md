# Roadmap

Each step ships something usable on its own.

## v0.1: Docker app manager (done in this PR)
- Web UI with first-run password, dashboard, start, stop, restart, update, edit, logs and remove
- Unraid-style add/edit form with ports, paths, variables, network, restart, privileged, devices and a GPU picker
- Six built-in starter templates
- Installer and upgrader (`install.sh`), self-upgrade from Settings, and a Release workflow

## v0.2: Community store and CasaOS migration
- **Community store repo** (e.g. `procyon-apps`): one folder per app with `template.json` and an icon,
  plus a CI-generated `index.json`. Procyon fetches and caches the index, and anyone can add apps by pull request.
- **CasaOS store import:** convert CasaOS app-store compose files (with `x-casaos` metadata) into templates.
- **Migrate from CasaOS:** read `/var/lib/casaos/apps/*/docker-compose.yml`, show a checklist, create
  Procyon apps that point at the same data folders, then stop the CasaOS copies. Test this on the existing CasaOS VM (take a snapshot first).
- Unraid template import (XML) is a possible extra for apps that only exist there.
- Streamed pull progress in the UI instead of a spinner.

## v0.3: Storage like Unraid
- Disks page: SMART health, temperatures, usage, and mount or format (ext4/xfs/btrfs) for new drives.
- **Array:** a mergerfs pool of mixed-size data drives, mounted at `/mnt/user`.
- **Parity:** SnapRAID with one or two parity drives, a scheduled sync and scrub, and status in the UI.
- **Cache pools:** multiple named pools (single or btrfs mirror). Each share picks a cache pool and
  a "mover" policy (cache → array on a schedule), using mergerfs create policies plus a mover job.
- **Shares:** folders across the pool, with optional SMB/NFS export.

## v0.4: VMs and Proxmox
- KVM/libvirt VM create, start and stop, a noVNC console in the browser, ISO library, and VFIO GPU passthrough helper.
- Proxmox helper script: create a Debian LXC (or VM) and run the installer inside it, with notes on
  passing `/dev/dri` or an NVIDIA GPU through to the LXC.

## Later
- HTTPS (self-signed or ACME), multiple users, backups of appdata, notifications, and container
  resource limits and health in the UI.
