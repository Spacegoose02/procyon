# App Updates

Procyon checks whether newer images exist for your apps, shows an **update available** badge on their dashboard cards,
and updates them by hand or on a schedule. After an update it watches the app; if the new version doesn't come up
healthy, Procyon puts the previous version back on its own.

![App Updates](screenshots/63-app-updates.png)

## Where to find it

- **Dashboard:** a banner says how many apps have updates, and each app card has an **update available** pill (or
  **update rolled back** after a failed update). The card's **Update** button opens the update dialog (below) and uses
  the same health check and rollback. While an app updates, its card shows an **updating…** pill; click it to open
  the dialog again. **Check for updates** on a card checks that app now (below).
- **Dashboard → Apps → Check for updates:** checks every app now and lists the ones with a newer version, with the
  version change and an **Update** button each (see [BULK](BULK.md#check-for-updates)).
- **Dashboard → Apps → Update all:** updates every app with an update in one dialog, with **Show progress** for the
  app being updated (see [BULK](BULK.md)).
- **App Updates** in the menu: every app with its status, an **Auto** switch per app, **Update**, **Roll back**,
  **Check** (one app), **Check now** (every app), **Update all**, the settings, the image cleanup, and a history of the last updates.
  The **Status** column shows one badge per app: **up to date** (green), **update available** (with the version
  change under it), **updating…** or **rolling back…**, **skipped** (the new version failed its health check before),
  **can't check** or **not pulled**, **pinned**, or **not checked** yet. On a phone the badge moves under the app's name.
- **Monitoring → Events:** every "update available", update, rollback and failure is logged with kind `updates`, so
  outside notifications built on Monitoring events pick them up too.

![Dashboard badges](screenshots/64-update-badges.png)

## Check one app

**Check for updates** on an app card (or **Check** on the App Updates page) asks the app's registry now and shows the
answer in a small dialog:

- **Update available** with the version change, such as `2026.11.3 → 2026.12.1`, and an **Update** button that opens
  the update dialog below.
- **Up to date** with the version the app runs.
- **Couldn't check every image** with the registry's answer (a private image, a registry that can't be reached, or
  Docker Hub's rate limit).
- **The newer version failed its health check before**, with **Try again**, or **Pinned** for an image pinned by digest.

A multi-container app gets one line per image. Closing the dialog refreshes the dashboard, so the card's badge
follows the answer.

| Update available | Up to date |
|---|---|
| ![Update available](screenshots/127-app-check-update.png) | ![Up to date](screenshots/128-app-check-current.png) |

## The update dialog

Clicking **Update** on an app card, or on the App Updates page, opens a dialog that follows the update live:

1. **Download the new version:** a progress bar per image with the percent, the size downloaded and the layers done.
2. **Recreate the containers:** which container compose is recreating or starting.
3. **Health check:** how many containers are up, and how long Procyon keeps watching them.
4. **Go back to the previous version:** shown only when the health check fails and Procyon rolls back.

When it finishes the dialog says what happened, with the versions: **Update finished** with `old → new`, **Already on
the latest version**, **The new version failed, so Procyon went back** (back on the old version, and which version
failed), or **The update failed** with the reason. **Details** lists what compose did.

The update runs on the server, so closing the dialog or the browser tab doesn't stop it. A version is the image's
`org.opencontainers.image.version` label when it has one, and otherwise the image's short ID. When a tag is rebuilt
without a new label, the short IDs are added so the two versions differ.

![Update in progress](screenshots/100-update-progress.png)

| Health check | Finished | Rolled back |
|---|---|---|
| ![Health check](screenshots/101-update-health-check.png) | ![Update finished](screenshots/102-update-done.png) | ![Rolled back](screenshots/103-update-rolled-back.png) |

Download progress comes from `docker compose --progress json`, which recent Docker Compose releases support. With an older Compose
the dialog still shows the steps and the result, without the per-image bars.

## How a check works

For each image an app uses (one for a single-container app, one per service for a multi-container app), Procyon asks
the image's registry for the digest of the tag, and compares it with the image the app's containers are running.
It uses the Docker Registry HTTP API directly (`HEAD /v2/<repo>/manifests/<tag>`), with an anonymous pull token when
the registry asks for one (Docker Hub, ghcr.io, lscr.io, quay.io and most others). Nothing is downloaded during a
check, and Docker Hub doesn't count these requests against its pull limit.

**Versions.** A check also names the versions: the `org.opencontainers.image.version` label of the image the app
runs, and, when there is a newer image, the same label of the registry's image. For the newer one Procyon reads its
manifest (the one for this server's platform, from a multi-platform list) and its small config file, without
downloading any layer. That happens once per new image: the answer is kept with the check results, so later checks
don't ask again. Docker Hub counts those manifest reads as one pull. When an image has no version label, or the
label didn't change on a rebuilt tag, the short digests are shown instead (`16.10 (3f1c9a2be004) → 16.10 (8d02e7c1a95b)`).
The App Updates page shows the version change under **update available**, and so does the badge's tooltip on the
dashboard.

| Status | Meaning |
|---|---|
| up to date | The registry has the same image the app runs. |
| update available | The registry has a newer image for the tag. |
| skipped | The newer image failed its health check before. Automatic updates skip it until the registry has a newer one; **Try again** updates by hand. |
| pinned | The image is pinned by digest (`image@sha256:…`), so it never changes. |
| not pulled | The image isn't on the server yet. |
| can't check | The registry needs a sign-in (a private image), can't be reached, or the image name uses compose variables. |

Checks run every 12 hours by default (**Look for updates**: by hand, 6 or 12 hours, daily or weekly). Procyon
never sends registry credentials: private images show "can't check", and you can still update them by hand.

## Updates for the server itself

The Assistant and outside agents (such as a dashboard with a read-only token, see [MCP](MCP.md)) can also ask what the
server itself could update, with the `updates_system` tool:

- **Debian packages:** what `apt-get -s dist-upgrade` would change, security updates first, and whether a restart is
  needed. This only simulates. Procyon doesn't install package updates: run `sudo apt full-upgrade` for that.
- **Procyon:** the installed version and the latest release.

Debian doesn't refresh its package lists by itself on a plain install, so Procyon runs `apt-get update` once a day,
unless **Look for updates** is set to by hand. That fetches the lists and installs nothing.

## How an update works

1. Procyon notes the image each container runs and runs `docker compose pull`. If nothing changed, it stops there.
2. The old images are tagged `procyon-rollback:<app>.<n>` so Docker keeps them.
3. `docker compose up -d` recreates the containers. A stopped app is recreated without starting (`up --no-start`)
   and stays stopped, with no health check.
4. **Health check:** for up to the health check time (90 seconds by default), Procyon samples every container of the
   app. It fails as soon as a container is `unhealthy`, restarts, or exits with a non-zero code. It passes once every
   container has been running for a settle time (up to 30 seconds, half the health check time when that is shorter)
   and those with a Docker `HEALTHCHECK` report `healthy`. Containers that finish with exit code 0 (one-shot
   jobs in a stack) are fine. Still `starting` at the end of the time counts as a failure.
5. **Rollback:** on a failure the image tags are pointed back at the old images and the containers are recreated
   again. The digests that failed are remembered, so automatic updates don't retry the same version every night.

After a successful update the old images stay tagged, and **Roll back** goes back to them by hand. The next update
replaces them. `app.json` and `compose.yaml` are never changed by updates or rollbacks: they point at the same tags.

**Images shared by apps.** If two apps use the same image tag, updating one pulls the tag for both. The other app
keeps running its version and shows **update available** until it is updated too (with its own health check). Rolling
an app back points the shared tag at the old image, so other apps on that tag get the old version the next time
their containers are recreated.

## Automatic updates

**Automatic updates** is off by default. Choose **Every day** or **Every week** at a time, or a **Custom (cron)**
expression in the server's time zone (the same format as Backups and User Scripts). At that time Procyon checks every
app, then updates the apps with the **Auto** switch on (or every app, with **Update every app**) one at a time, with the
health check and rollback above.

## Image cleanup

Every update leaves the old image on the disk, so a server that updates often fills up with images nothing uses.
Procyon removes them on its own. The **Image cleanup** card on the App Updates page has the settings and the last run.

![Image cleanup](screenshots/48-image-cleanup.png)

- **After an update** (on by default): when an update puts an app on a new version and passes its health check,
  Procyon removes unused images right after. A failed or rolled-back update leaves everything alone. **Update all** and
  automatic updates run the cleanup once, after the last app.
- **Scheduled cleanup** (every Sunday at 03:30 by default): **Never**, **Every day** or **Every week** at a time, or a
  **Custom (cron)** expression in the server's time zone.
- **Clean up now** runs it by hand.

What it removes: every image that no container uses, running or stopped, like `docker image prune -a`, including
untagged leftovers. What it keeps:

- Images any container uses, including stopped apps (Procyon stops apps with `docker compose stop`, so their
  containers stay).
- Images kept for **Roll back** (`procyon-rollback:<app>.<n>`), until the app's next update replaces them.
- Volumes, containers, networks, the build cache and app folders. It never touches them.

If Docker can't list the containers, nothing is removed. Images are removed by name without `--force`, so Docker
refuses one that a container started using in the meantime; those are listed as not removed. A cleanup waits for a
running update or rollback to finish first.

The card shows the last run: when, why (on schedule, after an update, by hand or by the assistant), how many images
were removed, which ones, and how much space Docker's disk gained (measured as free space before and after, so other
writes at the same time can change it a little). A cleanup that removed something or failed is logged in
**Monitoring → Events** with kind `updates` and subject `images`.

Doctor's **Remove unused image layers** fix is separate: it only appears when Docker's disk is 85% full and only
removes dangling layers.

## API

All under the usual session and `X-Procyon: 1` header.

| Method and path | What |
|---|---|
| `GET /api/updates` | Settings, last check, next automatic run, last and next image cleanup, and every app with its images and status |
| `POST /api/updates/check` | Check every app now |
| `POST /api/updates/apps/{name}/check` | Check one app; returns the app with its `images`, each with `status`, `version` (what runs) and, when there is a newer one, `latest` |
| `POST /api/updates/apps/{name}/update` | Update one app with the health check and rollback; waits for the result |
| `POST /api/updates/apps/{name}/start` | Start an update in the background and return its progress (202). A busy app answers 409 with the running update's `progress` |
| `GET /api/updates/apps/{name}/progress` | The app's latest update since Procyon started: `steps` (`pull`, `recreate`, `health`, `rollback`, each `pending`, `active`, `done`, `failed` or `skipped` with a `detail`), `images` (percent, bytes, layers), `versions` (`from`, `to`), the last `log` lines, `done` and `result`. 404 when none has run |
| `POST /api/updates/apps/{name}/rollback` | Go back to the images from before the last update |
| `POST /api/updates/update-all` | Update every app that has an update, one at a time, in the background (202) |
| `PUT /api/updates/settings` | `checkHours` (0 to 168), `autoSchedule` (cron or ""), `autoAll`, `autoApps`, `healthSeconds` (10 to 900), `cleanupSchedule` (cron or ""), `cleanupAfterUpdate` |
| `POST /api/updates/cleanup` | Remove unused images now; waits and returns the result (409 while one is running) |
| `GET /api/updates/history` | The last 100 updates and rollbacks |

`POST /api/apps/{name}/update` (the card's Update button and the assistant's `app_action`) runs the same update.

## Assistant tools

| Tool | Approval |
|---|---|
| `updates_list`: every app's update status and the settings | no |
| `updates_system`: the server's own package updates, whether it needs a restart, and whether a newer Procyon is out | no |
| `updates_check`: ask the registries, for one app or all; each image says its version change (`1.4.2 → 1.5.0`) | no |
| `updates_update`: update one app with the health check and rollback | yes |
| `updates_progress`: the steps, downloads, versions and result of an app's latest update | no |
| `updates_rollback`: go back to the version before the last update | yes |
| `updates_cleanup`: remove unused images now (keeps rollback images) | yes |
| `updates_settings`: check interval, automatic schedule and apps, health check time, image cleanup | yes |

## Files

- `/var/lib/procyon/updates/settings.json`: the settings. Included in configuration backups.
- Update progress is kept in memory only (the latest update per app); the result also goes to the history.
- `/var/lib/procyon/updates/state.json`: check results, kept rollback images, failed digests, history and the last
  image cleanup. Left out of
  configuration backups, because the images it names are on this server only.

## Limits

- Only images with a tag are checked; `build:` isn't supported by Procyon anyway.
- A tag that moves between major versions (`latest`) can bring breaking changes that still pass a health check (a
  database that migrated its files). The rollback puts the old image back but can't undo changes the new version made
  to the app's data. Pin a major version tag (`postgres:16`) for databases, and keep Backups on.
- The image cleanup removes images for containers that come and go: an image only used by `docker run --rm` in a User
  Script, or by a disabled plugin (disabling runs `compose down`), is downloaded again the next time it is needed.
  Turn the scheduled cleanup off if that matters, or pull such images by hand.
- An app without a Docker `HEALTHCHECK` passes when its containers stay up through the settle time; Procyon doesn't
  open the app's web page.
