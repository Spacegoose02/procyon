# Procyon installer ISO

There are two ways to install SGIU Procyon, and both end up the same: Debian, Docker, Samba and the
`procyon` service, upgraded the same way from **Settings → Updates**.

| | One-line install | Procyon ISO |
|---|---|---|
| Starting point | A machine that already runs Debian 12+ or Ubuntu 22.04+ | A blank machine (or one you're wiping) |
| How | `curl … install.sh \| sudo bash` (see the README) | Write the ISO to a USB stick and boot it |
| OS | Yours, untouched apart from Docker, Samba and Procyon | Debian stable (13 "trixie" today), headless, SSH on |

## Using the ISO

1. Download `procyon-installer-iso-v<YYYY.N>-amd64.iso` from the newest **installer ISO** release on the
   [releases page](https://github.com/Spacegoose02/procyon/releases) (they are tagged `iso-v…`), and check it against its `.sha256`.
2. Write it to a USB stick with [balenaEtcher](https://etcher.balena.io/), Rufus (DD mode) or
   `sudo dd if=procyon-….iso of=/dev/sdX bs=4M status=progress conv=fsync`. It also boots as a VM CD (Proxmox, VirtualBox).
3. Boot it. BIOS and UEFI both work; turn Secure Boot off if you want the NVIDIA driver installed for you.
   **Install SGIU Procyon** starts after 5 seconds.
4. The Debian installer asks only: language, country, keyboard, the server name (suggests `procyon`),
   your user account (it gets `sudo`; there is no root password) and which disk to use.
   **The disk you pick is erased.** Everything else is answered for you.
5. The machine reboots into first-boot setup, which needs the internet and takes about 5 to 10 minutes. The screen shows
   progress, and the login prompt shows the address and a one-time setup code when it's done (`Open http://192.168.1.20 …`,
   `Procyon setup code: ABCD-2345`).
6. Open that address from another computer. Enter the setup code, then choose an admin password, or click
   **Restore a configuration backup** to take over the setup of an older Procyon server (see below).

SSH is on from the start: `ssh <your user>@<server>`.

## What the ISO contains

It is the official Debian netinst image, unchanged except for:
- `preseed.cfg` in the installer's initrd (`iso/preseed.cfg`): mirror `deb.debian.org`, `contrib`, `non-free` and `non-free-firmware`
  enabled, standard system plus SSH server, GRUB also installed to the removable-media EFI path, no root login.
- `/procyon/` on the medium: a Procyon binary and `install.sh` (the latest Procyon release when the ISO was built, used
  only as an offline fallback), and the first-boot files.
- Boot menus (`isolinux.cfg`, `grub.cfg`) with Procyon entries, and updated checksum lists.

At the end of the install, `iso/late.sh` copies `/procyon` to `/opt/procyon-setup` and enables `procyon-firstboot.service`.

## First boot (`iso/firstboot.sh`)

1. Waits for the internet (retries every 30 s until it has it).
2. Downloads the **latest Procyon release's** `install.sh` (checked against that release's `checksums.txt`) and runs it,
   so ISO installs and one-line installs are identical and a months-old ISO still installs today's Procyon. If GitHub
   can't be reached, or that install fails, it installs the Procyon on the ISO instead (`install.sh --binary`).
   To always use the ISO's copy, set `PROCYON_FIRSTBOOT_SOURCE=bundled` in `/etc/default/procyon-firstboot`.
3. **NVIDIA:** if an NVIDIA card is present and has no driver, it installs Debian's `nvidia-driver` (DKMS) and reboots,
   then runs the installer again, which adds `nvidia-container-toolkit`. With Secure Boot on it skips this and prints
   what to do instead (the DKMS module would need a MOK key enrolled at the console). To skip the driver, create
   `/etc/default/procyon-firstboot` with `PROCYON_NVIDIA=0` before first boot finishes. Intel and AMD GPUs need nothing extra.
4. Writes the web address into `/etc/issue.d/procyon.issue` (the login banner), prints the address and the setup code, and disables
   itself. Procyon itself keeps the code above the login prompt (`/etc/issue.d/procyon_setup.issue`) until the password is
   set, so ISOs made before setup codes show it too.

Log: `sudo less /var/log/procyon-firstboot.log`, or `journalctl -u procyon-firstboot`. If it failed, it retries; to re-run it
by hand after fixing the cause: `sudo rm -f /var/lib/procyon-setup/done && sudo systemctl start procyon-firstboot`.

## Building it

```bash
sudo apt install xorriso cpio
make build   # or download procyon-linux-amd64 from a release
iso/build.sh --binary bin/procyon --out dist/procyon-amd64.iso
```

`build.sh` downloads the current Debian stable netinst into `iso/.cache` and checks its SHA-256 (set `DEBIAN_CD`
to use another release, or `--netinst` to use a local file). `xorriso -boot_image any replay` keeps Debian's
BIOS, UEFI and USB-hybrid boot setup as it is.

**Versions and releases.** The ISO is versioned separately from Procyon, with tags like `iso-v2026.1` (year and a
counter). Because first boot installs the latest Procyon, the ISO can lag several Procyon releases; cut a new one only
when the ISO itself changes (a Debian point release, the preseed, first-boot setup). To release: push an `iso-v…` tag,
or run the ISO workflow by hand. ISO releases are never marked "latest", because `install.sh` and the in-app updater
use GitHub's latest release to find Procyon.

**CI.** `.github/workflows/iso.yml` runs only on pull requests that touch `iso/` (or the workflow), on `iso-v*` tags
and by hand, so ordinary Procyon PRs don't wait on it. It builds the ISO plus a test ISO with `iso/test/autoinstall.cfg`
(unattended answers that wipe the first disk: never ship it), installs it in QEMU/KVM with both BIOS and UEFI firmware,
boots the result and checks over HTTP that first boot brought up Procyon and Docker, that setup needs the code shown on the console, that setup and login work, that a
config backup downloads, and that SSH listens. On a pull request the test ISO installs the Procyon built from that PR
(`--prefer-bundled`); on a tag it installs the latest release the way users get it, and the release is published only
if both installs pass. A PR's ISO is kept as a workflow artifact for 7 days, for trying it on real hardware.
If a Procyon change could break a fresh install (for example `scripts/install.sh`), run the ISO workflow by hand on
that branch from the Actions tab.

Only amd64 for now. An arm64 ISO would work the same way (Debian publishes an arm64 netinst), but most arm64
boards boot their own images rather than a UEFI ISO, so the one-line installer is the better fit there.

## Later: USB boot and run-from-RAM, like Unraid

Unraid boots from a USB stick into RAM and keeps its config on the stick. That is feasible for Procyon but is a
different product from this ISO, so it isn't built yet. The plan if we want it:
- Build a Debian **live** image with `live-build` (squashfs root, `toram` boot option) with Docker, Samba and Procyon baked in.
- Keep state on the stick: mount a `PROCYON` FAT/ext4 partition at boot and point `PROCYON_DATA` and `/etc/procyon` at it,
  so moving the stick moves the server, like Unraid's `/boot/config`.
- Docker's `/var/lib/docker` and app data must live on a real disk or pool (an Unraid "cache" pool), so this waits for
  the v0.3 storage work. Upgrades would replace the squashfs on the stick instead of using apt.
- Costs: a RAM-backed root, no apt-installed extras surviving a reboot, and writes to a USB stick (which wear it out) for config only.

The configuration backup below already gives most of the "move to new hardware" benefit without it.

## Configuration backup and restore

**Settings → Configuration backup** has **Download backup** and **Restore from file…**, and the first-run screen of a
fresh server has **Restore a configuration backup** (enter the setup code first). It is Procyon's version of Unraid's flash backup: one small
`procyon-config-<host>-<date>.tar.gz` with everything needed to set the server up again:

- the Procyon state folder (`/var/lib/procyon`): apps (`app.json` and `compose.yaml`), settings, root's password hash and two-factor secret,
  store sources, widgets, SMB shares, SSH hosts and Procyon's SSH key, AI settings, backup jobs and their repository
  passwords (`backups.json`), monitoring alert rules, and the storage pool and parity setup
- custom Docker networks Procyon created (macvlan/ipvlan/bridge, including host access)
- share users' Samba password hashes (a `pdbedit` smbpasswd export)
- `/etc/procyon/procyon.env`, for reference only (the new server keeps its own port and paths)

Not included: app data folders (`/srv/appdata`, media, …), which is what Backups is for, plus caches (store, restic),
AI agents' access tokens,
backup run logs, this server's metrics history and events, and transient files such as an unconfirmed server IP change. **Keep the file private**: it holds password hashes and an SSH key.

Restoring validates the whole archive first (only regular files, no absolute or `..` paths, size limits, format version),
then writes the files into the state folder and restarts Procyon. Apps that exist only on the new server are left alone.
After the restart Procyon recreates share users (no-login Linux accounts plus their Samba passwords), rewrites the Samba
config, creates the networks (if a network's interface, say `eth0`, doesn't exist on the new machine it uses the
default-route interface and says so), and starts every restored app, pulling images as needed. The result, including
any problems, shows in Settings. Copy the app data folders over to the same paths before or after; apps that start
before their data arrives start empty, so stop them first if you copy afterwards.

The assistant can describe backups (`configbackup_info`) and save one on the server (`configbackup_save`, needs your
approval; kept in `/var/lib/procyon/config-backups`, newest 10). It cannot restore.

API: `GET /api/configbackup/info`, `GET /api/configbackup/download`, `POST /api/configbackup/restore` (body: the .tar.gz;
allowed without login only while the server has no password yet, and then only with the setup code in the
`X-Procyon-Setup-Code` header).
