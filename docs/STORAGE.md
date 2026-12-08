# Storage

The Storage page (`internal/storage`, `web/storage.js`) shows every disk in the server and lets you prepare new ones.
It is the first part of v0.3 (Unraid-style storage). Pooling with mergerfs, SnapRAID parity and cache pools come next,
as their own tabs on this page. SMB shares stay on the Shares page, which the Storage tabs link to.

## Disks tab

Each disk gets a card with:

- name, model, size (decimal units, as drives are sold), type (HDD, SSD, NVMe, USB), serial, WWN, vendor, firmware and interface;
- a S.M.A.R.T. summary: temperature (green, amber at 45 °C for hard drives and 60 °C for SSDs, red at 55/70 °C),
  health (Healthy, Warning, Failing, Spun down, No health data) and power-on time;
- its partitions with filesystem, label, mountpoint and space used, with Mount or Unmount buttons.

The summary uses `smartctl -n standby`, so a spun-down disk is not woken just to draw the page. Results are cached for a minute.

**Health** rules: *Failing* when the drive's own verdict fails, a pre-fail attribute is below its threshold, or an NVMe
drive reports a critical warning. *Warning* when any of the attributes that best predict failure (5 reallocated, 187
uncorrectable, 188 command timeouts, 197 pending, 198 offline uncorrectable) has a raw value above zero, or an NVMe drive
has media errors, low spare capacity or 90%+ wear. The dashboard shows a banner when any disk is in either state.

The **Health** button opens the full report (all ATA attributes, or the NVMe health log, and the self-test log) and can
start a short or long self-test. smartctl comes from `smartmontools`, which the installer adds.

## Format

Format erases a disk and creates one GPT partition with ext4, XFS or Btrfs (`wipefs`, `sfdisk`, `mkfs.*`). ext4 is made
with no reserved root blocks, since these are data disks. It can also mount the new filesystem at `/mnt/disks/<label>`
and at every boot.

Safety:

- The system disk (anything holding `/`, `/boot`, `/boot/efi`, `/usr`, `/var`, `/home`, `/opt`, `/srv` or swap, including through
  LVM or LUKS) is never formatted. The button isn't shown, and the API refuses it.
- Disks with anything mounted, or used by LVM, RAID or encryption, are refused until that is stopped.
- The user types the disk name to confirm, and the request carries the serial number the page showed. If the disk under
  that name has a different serial (it was swapped or renamed since the page loaded), nothing happens.
- The assistant's `storage_format` tool needs the user's approval like every other state-changing tool.

## Mounts

**Mount** puts a partition at `/mnt/disks/<name>`. The folder must be empty or missing. With *at every boot*, Procyon adds
one line to `/etc/fstab`:

```
UUID=<uuid> /mnt/disks/media auto defaults,nofail,x-systemd.device-timeout=15s 0 0 # procyon
```

`nofail` keeps the server booting if the disk is gone. Procyon only edits lines ending in `# procyon`, writes fstab
atomically, and keeps the previous version in `/etc/fstab.procyon-bak`.

**Unmount** works for mounts under `/mnt` or `/media` that aren't system mounts. It removes the Procyon fstab line, and
removes the mount folder only if it is empty under `/mnt/disks`. Files are never deleted. A disk that apps or shares are
using reports that it's in use.

The **Mounts** tab lists real filesystems (disks, mergerfs, NFS, SMB, ...) with space used, and hides Docker and snap internals.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/storage/disks` | disks, partitions, usage, health summary, available mkfs tools |
| GET | `/api/storage/disks/{name}/smart` | full S.M.A.R.T. report |
| POST | `/api/storage/disks/{name}/selftest` | `{"type":"short"\|"long"}` |
| POST | `/api/storage/disks/{name}/format` | `{"filesystem","label","confirm","serial","mount"}` |
| GET | `/api/storage/mounts` | mounted filesystems |
| POST | `/api/storage/mount` | `{"device":"sdb1","name":"media","atBoot":true}` |
| POST | `/api/storage/unmount` | `{"target":"/mnt/disks/media"}` |

AI tools: `storage_disks`, `storage_smart`, `storage_mounts` (read-only), and `storage_selftest`, `storage_mount`,
`storage_unmount`, `storage_format` (each needs approval).

For development, `PROCYON_FSTAB` and `PROCYON_MOUNT_ROOT` point fstab and the mount folder somewhere harmless.

## Not verified yet

Unit tests cover lsblk parsing (util-linux 2.36 and 2.37+ formats), smartctl JSON (ATA, NVMe, standby, unsupported),
system-disk detection, the format and mount command sequences, and fstab edits. The UI was checked with fixture lsblk and
smartctl output. A real format and mount on physical disks, and smartctl against real drives behind USB bridges and HBAs,
still need a test on hardware.
