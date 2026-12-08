# Roadmap

Each step ships something usable on its own.

## v0.1: Docker app manager (released)
- Web UI with first-run password, dashboard, start, stop, restart, update, edit, logs and remove
- Unraid-style add/edit form with ports, paths, variables, network, restart, privileged, devices and a GPU picker
- Six built-in starter templates
- Installer and upgrader (`install.sh`), self-upgrade from Settings, and a Release workflow

## v0.2: Store, migration and tools (in progress, built in parallel)
- **Done:** a community store (`store/`) with all Spacegoose02 apps, the CasaOS app store as a source, and import from
  Unraid templates, compose files or URLs. Also multi-container (compose) apps, store sources in Settings, and Windows dev builds.
- **Done:** dashboard widgets (docs/WIDGETS.md) and the web terminal with SSH to other machines.
- **In progress, each in its own PR:** the Files page, Migrate from CasaOS, Docker networking (custom networks, macvlan,
  static IPs), and an AI assistant.
- **Next:** widget endpoints inside the Spacegoose02 apps (sports-tracker, weather-scout, Cinemask, matinee, lootden), and
  streamed pull progress.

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

## Installer ISO and config backup (in progress, PR 22)
- Procyon ISO (Debian netinst + preseed + first-boot setup, NVIDIA driver when present), built and install-tested in CI, attached to releases.
- One-click configuration backup and restore (Unraid flash backup equivalent), also from the first-run screen.
- Later, after v0.3 storage: a USB-boot, run-from-RAM live image with config on the stick (see docs/ISO.md).

## Later
- HTTPS (self-signed or ACME), multiple users, backups of appdata, notifications, and container
  resource limits and health in the UI.
