# Backups

The **Backups** page saves folders and app data on a schedule, encrypted and deduplicated,
using [restic](https://restic.net). Backups can go to a local or USB disk, an SMB/NAS share,
cloud storage through [rclone](https://rclone.org) (Dropbox, Google Drive, OneDrive and 70 more),
SFTP, S3-compatible storage, Backblaze B2 or a restic REST server.

![Backups](screenshots/11-backups.png)

## Concepts

- **Repository**: where backups are stored, plus its encryption password. One repository can hold
  many backups, and identical files are stored once.
- **Backup**: a list of folders saved into a repository on a schedule. Each run makes a
  **snapshot** (a restore point).
- **Keep rules**: after each run, older snapshots are removed with
  `restic forget --prune` (last N, hourly, daily, weekly, monthly, yearly). The default is
  7 daily, 4 weekly and 6 monthly. All zero keeps everything.
- **Apps to stop**: apps listed here are stopped while the backup runs, so databases are copied in a
  consistent state, and started again right after (only the ones that were running, and even if
  the backup fails or is canceled).

![New backup](screenshots/12-backup-form.png)

## Setting up

1. On the **Repositories** tab, click **Add repository**. Pick a type and a location. A strong
   encryption password is generated: **copy it somewhere safe**. Without it nobody can restore
   these backups, Procyon included. To reuse an existing restic repository, enter its password.
   Procyon opens the repository, or creates it if nothing is there yet.
2. On the **Backups** tab, click **New backup**. Add folders by hand, or pick an app under
   **Add an app's data** to add its host folders and mark it to be stopped during the backup.
3. Choose a schedule (hourly, daily, weekly, monthly, or a cron expression in the server's time
   zone) and the keep rules.

| Type | Location example | Notes |
|---|---|---|
| Local folder or disk | `/mnt/usb/procyon` | Created if missing. System folders are refused. |
| SMB / NAS share | `backups/procyon` | Share, then folder. Server, user and password are separate fields. Uses rclone's SMB backend. |
| Cloud via rclone | `dropbox:procyon` | Set the remote up once in the Terminal with `rclone config` (Procyon runs as root, so run it as root). |
| SFTP | `user@nas:/srv/backup` | Uses root's SSH key; the host must be in root's `known_hosts`. |
| S3 compatible | `s3.amazonaws.com/bucket/path` | Access key and secret. MinIO: `https://minio.lan:9000/bucket`. |
| Backblaze B2 | `bucket:path` | Key ID and application key. |
| REST server | `https://host:8000/repo` | Optional user and password. |

![Add repository](screenshots/14-backup-repository.png)

## Restoring

Open a backup's **⋯ → Snapshots and restore** (or **Snapshots** on a repository, which also lists
snapshots of deleted backups). **Browse** a snapshot, tick files or folders, and restore them:

- **Into a new folder** (default, `/srv/restore/<backup>-<date>`): the original paths are recreated
  inside it, so nothing current is touched.
- **Back to the original location**: changed files are overwritten with the snapshot's version.
  The backup's apps are stopped meanwhile and started again after.

Restoring never deletes files that aren't in the snapshot.

![Restore](screenshots/13-backup-restore.png)

## How it works

- State lives in `/var/lib/procyon/backups.json` (mode 0600, it holds repository passwords and
  credentials). The page only shows a password when you click the eye or copy icon. The
  assistant never sees passwords.
- Every restic call gets the repository and password through environment variables
  (`RESTIC_REPOSITORY`, `RESTIC_PASSWORD`), never on the command line. Folders are passed after `--`.
  SMB passwords are obscured with `rclone obscure` (read from stdin) before use.
- Snapshots are tagged `procyon` and `procyon:<backup id>`, so renaming a backup keeps its history
  and keep rules only touch that backup's snapshots. Folders containing a `CACHEDIR.TAG` are skipped.
- One restic operation runs per repository at a time; a scheduled run waits for a running one.
  Stale locks from a crash are cleared (`restic unlock`) before each backup.
- If Procyon stops in the middle of a backup or restore (an upgrade, a restart, a power cut), it cleans up at the next
  start: the run goes into the history and the event log as failed, and the apps it had stopped are started again. It
  keeps trying for 5 minutes per app while Docker comes up, then logs which apps you have to start yourself. The
  backup itself isn't retried; the next scheduled run or **Run now** makes a new one. An interrupted restore has to be
  run again. Running operations are kept in `/var/lib/procyon/backups/running.json`.
- The scheduler checks every minute. Runs missed while Procyon was stopped are not caught up.
- The last 20 runs are kept per backup, and the full log of the last run under
  `/var/lib/procyon/backups/logs/`. restic's cache is in `/var/lib/procyon/backups/cache`.
- Deleting a backup keeps its snapshots. Removing a repository only removes it from Procyon; the
  data stays and can be added again with the same password.
- The installer installs `restic` and `rclone` from apt. Skip with `PROCYON_BACKUPS=0`.
- Each finished backup and restore is logged to Monitoring's event log: an error when it fails, a warning when it
  finishes with warnings, info otherwise. Set up [Notifications](NOTIFICATIONS.md) to hear about failures.

## AI assistant tools

`backups_list`, `backups_snapshots` and `backups_log` are read-only. `backups_run`, `backups_save`,
`backups_pause`, `backups_delete`, `backups_add_repository` and `backups_restore` ask for approval
first.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/backups` | Jobs, repositories (no secrets), tool status |
| POST / PUT / DELETE | `/api/backups/repos[/{id}]` | Add (opens or creates it), edit, remove |
| GET | `/api/backups/repos/{id}/password` | Reveal the encryption password |
| GET | `/api/backups/repos/{id}/snapshots` | All snapshots |
| GET | `/api/backups/repos/{id}/snapshots/{snap}/ls?path=` | One folder of a snapshot |
| POST | `/api/backups/repos/{id}/restore` | `{snapshot, paths, target, job}` |
| POST / PUT / DELETE | `/api/backups/jobs[/{id}]` | Create, edit, delete a backup |
| POST | `/api/backups/jobs/{id}/run`, `/cancel`, `/pause` | Run now, cancel, pause or resume |
| GET | `/api/backups/jobs/{id}/log`, `/snapshots` | Last run log, this backup's snapshots |
