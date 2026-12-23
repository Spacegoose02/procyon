# Storage

The Storage page (`internal/storage`, `web/storage.js`) shows every disk in the server and lets you prepare new ones.
It covers v0.3's disks, the pool (mergerfs) and parity (SnapRAID). Cache pools with a mover come next. SMB shares stay on
the Shares page, which the Storage tabs link to.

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

Every 30 minutes Procyon checks the same summary for changes (still without waking disks). A disk that starts failing,
gets a warning or new warnings (say, more reallocated sectors), or passes again is logged to Monitoring's event log
and sent through [Notifications](NOTIFICATIONS.md). Parity sync, scrub and mover results are logged too: failures as
errors, skipped syncs as warnings. What was last reported per disk is kept in `/var/lib/procyon/storage-health.json`.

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

## Pool tab

![Pool tab](screenshots/12-storage-pool.png)

The pool works like Unraid's array, built from standard Linux tools:

- **Data disks** keep their own filesystem and are mounted at `/mnt/disk1`, `/mnt/disk2`, ... Sizes can be mixed.
- **mergerfs** joins them into one folder, `/mnt/user`. Point apps and shares there. Each file lives whole on one disk,
  so if a disk dies without parity, only the files on that disk are lost.
- **SnapRAID** keeps parity on one or two **parity disks** (`/mnt/parity1`, `/mnt/parity2`). With one parity disk,
  any one failed disk can be rebuilt; with two, any two. Parity is updated by a scheduled **sync**, not on every write
  (unlike Unraid), so files written since the last sync aren't protected yet.

**Adding a disk.** Format it on the Disks tab first (it may also be mounted under `/mnt/disks`; Procyon moves it). A data
disk keeps its files, which show up in `/mnt/user` right away. A parity disk must be empty and at least as big as the
biggest data disk, and a data disk can't be bigger than the parity disk. Members are tracked by filesystem UUID, so it
doesn't matter if `sdb` becomes `sdc` after a reboot. Disks on the system disk are never offered.

**System disk.** The disk Debian runs from is shown at the top of the Pool tab with its free space and what uses it
(Docker in `/var/lib/docker` and the app data folder, measured with `du` and cached for ten minutes). It is never formatted
or offered as a pool disk, but **Use in pool** lends its free space to the pool: Procyon adds the folder `/mnt/disk0` on
the system disk as a mergerfs branch with its own free-space floor (`/mnt/disk0=RW,50G`, default 50 GB, at least
20 GB), so new pool files stop going there before Debian and Docker run short. This makes a one-disk server useful, and
on a bigger server it's spare room. Without parity those files aren't protected. With parity, the system disk is also
SnapRAID data disk `d0`, and parity disks must be at least as big as it. Taking it out keeps its files in `/mnt/disk0`.
Folders on the system disk can also be shared directly from the Shares page.

![System disk on a one-disk server](screenshots/13-storage-system-disk.png)

When there's nothing to add, the Add disk dialog and the empty state say why: the system disk can't be a pool disk (with
a link to use its space instead), which disks still need formatting, and which are in use elsewhere.

**Removing a disk.** The disk leaves `/mnt/user` and is unmounted. Its files stay on it. When parity exists, the removed
disk's slot is pointed at an empty folder (SnapRAID's documented way to drop a disk) and the next sync runs with `-E`.
Parity levels are removed from the top (parity2 before parity1). Pool disks can't be unmounted or mounted elsewhere
from the other tabs.

**Cache.** A cache is a fast disk (an SSD is best), or a folder on the system disk, that sits in front of the data disks.
**Add cache** on the Pool tab picks an empty formatted partition (mounted at `/mnt/cache`, by UUID, with a `# procyon`
fstab line) or the system disk's free space (the folder `/mnt/cache` on `/`; the system disk can't be the cache and
disk0 at the same time). While there is a cache:

- `/mnt/user` lists the cache first with the `ff` (first found) create policy, so new files land on the cache until its
  free space drops to *Keep free on the cache* (default 20 GB, and never less than the system disk reserve when the cache
  is on the system disk). After that, new files go to the first data disk with room. Reads see every disk as before.
- `/mnt/user0` is a second mergerfs mount of the data disks only, with your create policy. It's where the mover writes,
  so moved files are spread over the data disks as usual.
- The **mover** runs daily (default 02:00, or Off) and on **Move now**. It lists the files on the cache, skips the
  *Folders that stay on the cache* (default `appdata`, `system`, `domains`, so app databases and VM disks stay fast), and
  hands the list to `rsync -aHAX --preallocate --remove-source-files --files-from=-` from `/mnt/cache/` to `/mnt/user0/`.
  rsync keeps owners, permissions, times, ACLs and xattrs, and deletes each cache copy only after it is copied, so an
  interrupted run loses nothing. The paths in `/mnt/user` don't change, because the file is in the same folder on
  another branch. Empty folders stay on the cache.
- Optional limits: run only when the cache is at least N % full, and only move files not changed for N hours (use this
  if apps write big files slowly, like recordings, so the mover doesn't take a file that is still being written).
- The mover refuses to run when `/mnt/user0` isn't mounted, so it never copies into an empty folder on the system disk.
- Files on the cache aren't in SnapRAID parity until they are moved. A failed cache disk loses what's on it.

- The mover, parity sync, scrub and other parity jobs never run at the same time. If the mover's or the sync's hour comes
  while another one runs, it waits and starts when that one ends, even hours later. Long jobs run in the background, so
  disk health checks go on during a sync that takes days. A schedule missed while Procyon was stopped isn't caught up.

**Remove** the cache only when it is empty: take the kept folders out of the list, run Move now, then remove it. The
mergerfs pools are updated live, the cache is unmounted and its fstab line removed. The last data disk can't be removed
while there is a cache.

![Adding a cache](screenshots/13-storage-cache.png)

**Settings:**

| Setting | Default | |
|---|---|---|
| New files go to | Spread out, favoring emptier disks (`pfrd`) | mergerfs create policy: also most free space (`mfs`), fill one disk at a time (`lfs`), keep each folder on one disk (`epmfs`) |
| Keep free on each disk | 20 GB | mergerfs `minfreespace` |
| Daily parity sync | 03:00 | `snapraid sync`, or Off |
| Scrub after the sync on | Sunday | `snapraid scrub -p 8 -o 10`: checks 8% of the data, oldest-checked first |
| Daily mover run | 02:00 | with a cache: moves files from the cache to the data disks, or Off |
| Only when the cache is at least | 0 % full | skip scheduled runs while the cache is emptier than this (Move now always runs) |
| Only move files older than | 0 hours | files changed more recently stay on the cache |
| Keep free on the cache | 20 GB | per-branch `minfreespace` on the cache |
| Folders that stay on the cache | `appdata, system, domains` | top-level pool folders the mover never touches |
| Skip sync if more files deleted than | 500 | before a scheduled sync, `snapraid diff` counts deletions. Above the limit the sync is skipped, so a missing disk can't wipe the parity that would rebuild it. **Sync now** skips this check |

mergerfs settings change live (through its `.mergerfs` control file), so running apps aren't interrupted.

**Sync now**, **Scrub now** and **Status report** (`snapraid status`) run on demand. The last sync and scrub are kept
with their output. Restoring a failed disk is not in the UI yet: replace the disk, format it, mount it at the old
`/mnt/diskN`, then run `snapraid -d dN fix` in the Terminal.

**Files Procyon writes:**

- `/etc/fstab`: one `# procyon` line per member (`nofail`) and one for the mergerfs pool, like
  `/mnt/disk1:/mnt/disk2 /mnt/user fuse.mergerfs defaults,allow_other,cache.files=off,dropcacheonclose=true,moveonenospc=true,category.create=pfrd,minfreespace=20G,fsname=procyon-pool,nofail 0 0 # procyon`
- `/etc/snapraid.conf`: written from the pool. A config Procyon didn't write is kept once as `snapraid.conf.pre-procyon`.
  Content files go on the system disk (`/var/lib/procyon/snapraid/`) and the first three data disks.
- `/etc/fstab` with a cache: the cache partition's line (`/mnt/cache`), `/mnt/user` with the cache first and `category.create=ff`,
  and `/mnt/user0` (`fsname=procyon-array`) over the data disks.
- `/var/lib/procyon/storage.json`: members, cache, settings and the last runs.

The installer adds `rsync`, and `mergerfs` and `snapraid` when the release has them. Otherwise the Pool tab offers to install them.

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

## Network shares

The **Network shares** tab mounts SMB and NFS shares from a NAS or another PC under `/mnt/remotes`. See
[NETMOUNTS](NETMOUNTS.md). Other modules can add a tab to this page with
`Procyon.storageTabs.push([id, label, render(body, reload)])`.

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
| GET | `/api/storage/pool` | members with health and space, settings, runs, candidates |
| POST | `/api/storage/pool/disks` | `{"partition":"sdb1","role":"data"\|"parity"}` |
| DELETE | `/api/storage/pool/disks/{name}` | `disk2`, `parity1`, ... |
| PUT | `/api/storage/pool/settings` | the settings above |
| PUT | `/api/storage/pool/system` | `{"inPool":true,"reserveGB":50}` |
| PUT | `/api/storage/pool/cache` | `{"partition":"nvme1n1p1"}`, or `"system"` for the system disk |
| DELETE | `/api/storage/pool/cache` | removes an empty cache |
| POST | `/api/storage/mover` | starts the mover in the background |
| POST | `/api/storage/parity/{sync\|scrub}` | starts a background job |
| GET | `/api/storage/parity/status` | `snapraid status` output |
| POST | `/api/storage/tools/install` | `apt-get install mergerfs snapraid rsync` |

AI tools: `storage_disks`, `storage_smart`, `storage_mounts`, `storage_pool`, `storage_parity_status` (read-only), and
`storage_selftest`, `storage_mount`, `storage_unmount`, `storage_format`, `storage_pool_add_disk`,
`storage_pool_remove_disk`, `storage_pool_settings`, `storage_pool_system_disk`, `storage_cache_set`, `storage_cache_remove`,
`storage_mover_run`, `storage_parity_run` (each needs approval).

For development, `PROCYON_FSTAB`, `PROCYON_MOUNT_ROOT`, `PROCYON_DISK_ROOT`, `PROCYON_POOL_PATH`, `PROCYON_ARRAY_PATH`, `PROCYON_SNAPRAID_CONF` and
`PROCYON_MOUNTS_FILE` point the system files and folders somewhere harmless.

## Not verified yet

Unit tests cover lsblk parsing (util-linux 2.36 and 2.37+ formats), smartctl JSON (ATA, NVMe, standby, unsupported),
system-disk detection, the format and mount command sequences, fstab edits, and the pool: adding and removing disks,
size and emptiness rules, the mergerfs fstab line and live xattr updates, snapraid.conf, retired disks with `-E`, and the
schedule with its deletion guard, and the cache: adding a partition or the system disk, the cache-first `ff` line and
`/mnt/user0`, the mover's file list (kept folders, minimum age), the rsync call, its threshold and schedule, and removal. The UI was checked with fixture lsblk and smartctl output.

Still to test on real hardware: a real format and mount, smartctl behind USB bridges and HBAs, mergerfs and SnapRAID on
real disks (including the live branch change), the mover with real rsync on a live mergerfs pool, and booting with the generated fstab.
