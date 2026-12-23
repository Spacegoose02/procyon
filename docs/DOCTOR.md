# Doctor

The **Doctor** page runs health checks across the whole server and lists what needs attention, worst first. Each
problem says what is wrong in plain words, links to the page that deals with it, and has up to three buttons:

- **Fix** (when Procyon can fix it safely), such as *Start photos* or *Sync parity now*. The page asks before running it.
- **Diagnose** opens the AI assistant with the problem, its details and a request to find the cause. The assistant can
  read logs, monitoring, storage and so on with its tools, and run Doctor itself (see [AI tools](#ai-tools)).
- **Open …** goes to the page for it (Apps, Storage, Backups, Proxy, ...).

On the right, **Remind me later** and **Ignore** hide a problem or warning you don't want to see (see
[Snoozing and ignoring](#snoozing-and-ignoring)).

Backend: `internal/doctor`. UI: `web/doctor.js`. Wiring to the other modules: `cmd/procyon/doctor.go`.

![Doctor](screenshots/61-doctor.png)

On a phone the cards stack (see [MOBILE](MOBILE.md)):

![Doctor on a phone](screenshots/62-phone-doctor.png)

## Checks

| Group | Check | Problem when | Fix |
|---|---|---|---|
| System | Memory | 90% in use (warning), 97% (problem) | |
| System | Clock | `timedatectl` says the clock isn't synchronized | Turn on time sync (`timedatectl set-ntp true`) |
| System | Services | a systemd service has failed | Restart service (`systemctl restart -- <unit>`) |
| System | Procyon updates | a newer release exists (a note, not a problem) | Link to Settings |
| Docker | Docker | the daemon doesn't answer | Restart Docker (`systemctl restart docker`) |
| Apps | each app | crash loop (restarting, also one container of a multi-container app), exited with an error code, dead, some containers stopped, no container. A clean stop (exit 0, 137, 143) is only a note | Start the app (`compose up -d`). Not offered for a crash loop: use Diagnose |
| Apps | App data folder owner | an app's container runs as another user but root owns a folder it mounts read-write inside an app data folder ([APPDATA](APPDATA.md#folder-owners)) | Fix owner (`chown -R` to the app's user, then restart it) |
| Network | Ports | two apps want the same host port, a stopped app's port is taken by another program (`/proc/net/tcp`), or Procyon/the proxy can't listen on its port | |
| Network | DNS | `github.com`, `ghcr.io` or `registry-1.docker.io` don't resolve. Details list the DNS servers in `/etc/resolv.conf` | |
| Network | Internet | `https://ghcr.io/v2/` doesn't answer | |
| Network | Certificates | with HTTPS on: a certificate expired, failed to issue, or expires within 14 days | Try again now (renew) |
| Storage | Disk space | a filesystem is 85% full (warning) or 95% (problem) | On the filesystem with Docker's data root: remove unused image layers (`docker image prune --force`, dangling layers only, apps and data untouched). App Updates also removes unused images weekly and after updates ([UPDATES](UPDATES.md#image-cleanup)) |
| Storage | App data folders | some apps keep data outside the current app data folder, such as CasaOS's `/DATA/AppData` (a note) | Link to Settings → App data → Tidy up |
| Storage | Disk health | S.M.A.R.T. says warning or failing; an HDD at 50 °C (60 °C problem) or an SSD at 70 °C. A note when no disk reports S.M.A.R.T. | |
| Storage | Pool disks and rebuilds | a pool disk isn't connected or mounted; a disk rebuild stopped before it finished | Link to the Pool tab ([rebuilding](STORAGE.md#rebuilding-a-failed-disk)) |
| Storage | Pool and parity | the pool has data disks but isn't mounted; parity never synced, last sync failed, or older than 8 days | Sync parity now |
| Backups | Backups | no backup jobs (warning), restic missing, a job's last run failed, warned or was canceled | Run backup now |
| Power | UPS | a UPS is set up and Procyon can't read it, or it's on battery | |

Checks for features that aren't set up (no pool, no HTTPS, no UPS, no systemd) are left out rather than shown as
problems. Every check has 20 seconds; one that takes longer shows as *Skipped*.

## Snoozing and ignoring

**Remind me later** opens a row of choices: 1 hour, 1 day, 1 week or 1 month. **Ignore** hides the finding until you
restore it. Either way it moves into **Snoozed and ignored (N)**, a collapsed section under the problem list. Each
row there says whether the finding is still a problem, a warning, or passing now, when a snooze ends, and has a
**Restore** button.

![Remind me later](screenshots/105-doctor-snooze.png)

![Snoozed and ignored](screenshots/106-doctor-snoozed-ignored.png)

A snoozed or ignored finding:

- doesn't count in the Problems and Warnings totals, the dashboard banner or Baxter's mood (it's counted under
  `dismissed` instead), and logs no events in Monitoring (so no notifications either);
- still shows in **All checks**, marked *snoozed* or *ignored*, and its Fix still works;
- **comes back when it gets worse:** a warning you snoozed or ignored returns, and is logged, if it turns into a
  problem. Smaller changes, such as a disk going from 86% to 89% full, stay hidden.

A snooze also ends early when the check passes, so the next time it fails you hear about it. An ignore stays until
you restore it, even while the check passes. Snoozes and ignores are per finding (the result ID, such as `app:plex`
or `disk-space:/`), so ignoring one app's crash doesn't hide another's. They are kept in `doctor-dismissed.json` in
the state folder, which configuration backups include.

## When checks run

- Opening the page shows the last report if it is under 10 minutes old, and runs the checks otherwise.
  **Run checks** always runs them. Two runs at the same time share one.
- In the background 3 minutes after Procyon starts, then every 6 hours. A problem that is new or got worse is logged
  under **Monitoring → Events** (kind `doctor`), and so is a problem that cleared.
- The dashboard shows a banner when the last report has problems or warnings. It never starts a run itself.

## How fixes are kept safe

A fix runs only if the latest report offers it: the server looks up the check by id and runs the fix only when the
action and target match what that check offered, and the check isn't passing. So the API and the assistant can't
use a fix to restart an arbitrary service or start an arbitrary app, only the ones Doctor found broken. Commands
run with argument lists (no shell), service names are checked against a pattern and passed after `--`, and after a
fix the checks run again so the page shows the new state. Fixes and their failures are logged in Monitoring → Events.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/doctor` | `{report}`: the latest report, running the checks if it is older than 10 minutes. `?cached=1` never runs them (`report` is `null` before the first run) |
| POST | `/api/doctor/run` | run every check now, `{report}` |
| POST | `/api/doctor/fix` | `{id, action, target}` → `{output, report}`. 409 if the latest report doesn't offer that fix, 502 with `output` if it failed |
| POST | `/api/doctor/dismiss` | `{id, hours}`: snooze a current warning or problem for `hours` (1 to 2160), or ignore it with `hours` 0 → `{report}`. 409 if the latest report has no such warning or problem |
| POST | `/api/doctor/restore` | `{id}` → `{report}`. 404 if it isn't snoozed or ignored |

A report is `{time, duration, counts: {ok, info, skip, warn, fail, dismissed}, results: [...], dismissals: [...]}`. Each result has `id` (stable,
like `app:plex` or `disk-space:/`), `group`, `title`, `status` (`ok`, `info`, `skip`, `warn`, `fail`), `summary`,
optional `details`, `link` (a page hash), `fix` (`{action, target, label, confirm}`) and `dismissed` when it is snoozed or
ignored. `dismissals` lists every snoozed and ignored finding as `{id, title, status, at, until}` (`status` is what it
was when dismissed; no `until` means ignored), including ones whose check passes now.

## AI tools

| Tool | Confirm | |
|---|---|---|
| `doctor_check` | no | runs the checks (or uses a report under 10 minutes old) and returns the problems and notes with their fixes. `all: true` includes passing checks, `refresh: true` forces a run |
| `doctor_fix` | yes | applies the fix a check offers, with the same rule as the API, and returns the new problems |
| `doctor_dismiss` | yes | `{id, mode: snooze\|ignore\|restore, hours}` snoozes (default 24 hours), ignores or restores a finding. `doctor_check` marks hidden findings with `dismissed` |

## Adding a check

Add a `check…` method in `internal/doctor/checks.go` that returns `[]Result` (nil when the feature isn't set up),
add it to `checkers()`, and give it a source field on `Module` that `cmd/procyon/doctor.go` fills in from the
owning module. Keep IDs stable, since events compare runs by ID. For a fix, add the action to `fixes()`; a fix whose
source isn't wired is dropped from the report automatically. Add a case to `doctor_test.go`.
