# Start all, Stop all, Check for updates and Update all

The **Apps** section of the dashboard has **Start all**, **Stop all**, **Check for updates** and **Update all** next to
**Install app**. Each one opens a dialog. Start, stop and update follow the run live. The run happens on the server, one app at a time, so you can close the dialog
or the page and it keeps going.

![Apps header](screenshots/107-apps-bulk.png)

## Start all

**Start all** starts every app that isn't running (stopped, exited, partly running, or not created yet) straight away.
Apps start in dependency order: an app starts after the apps it uses, so a database comes up before the app that
stores data in it and an MQTT broker before Home Assistant. When an app has to wait, its row in the dialog says
**After PostgreSQL** (or whichever app it waits for).

| Starting | Finished |
|---|---|
| ![Start all in progress](screenshots/108-start-all.png) | ![Start all finished](screenshots/109-start-all-done.png) |

If an app fails to start, the dialog shows Docker's error under it (a port that is already taken, say) and moves on
to the next app. Each failure is also logged in **Monitoring → Events** with kind `apps`, so your notification
channels pick it up.

## Stop all

**Stop all** asks first. It lists every running app, ticked, including apps that are only partly running or crash
looping, in the order they will stop. Untick the apps you want to
keep running (Pi-hole or a VPN, say). Procyon remembers the apps you unticked, in this browser, and leaves them
unticked next time.

![Stop all](screenshots/110-stop-all.png)

Apps stop in the reverse of the start order, so an app stops before the database it uses. Stopping keeps every app's
data and containers. Procyon itself, its reverse proxy and plugin services are not apps, so Stop all never touches
them and the web UI stays up.

Apps set to restart **unless stopped** (the default) stay stopped after a reboot until you start them again. An app set
to restart **always** comes back when Docker restarts.

## Check for updates

**Check for updates** asks every app's registry whether a newer version exists, right away, instead of waiting for
the next scheduled check. It is the same check as **Check now** on [App Updates](UPDATES.md). The dialog lists the apps
with a newer version first, with the version change (`2026.11.3 → 2026.12.1`) and an **Update** button each, then the
apps that couldn't be checked (with the registry's answer), then the apps that are up to date with the version they
run. **Update all (N)** in the dialog goes straight on to Update all.

![Check for updates](screenshots/126-check-for-updates.png)

Each app card also has **Check for updates**, which checks only that app (see
[App Updates](UPDATES.md#check-one-app)).

## Update all

**Update all** uses [App Updates](UPDATES.md). Its button shows how many apps have an update. When none are known, it
looks for updates first. The dialog lists the apps with a newer version and updates them when you click
**Update N apps**. Each one gets the usual health check and goes back to its previous version if the new one doesn't
come up healthy. While an app updates, **Show progress** opens its update dialog with the download, recreate and health
check steps. The result line under each app says what changed, or why it was rolled back.

![Update all](screenshots/111-update-all.png)

This is the same run as **Update all** on the App Updates page, so starting it in one place and following it in the
other works.

## Dependency order

Procyon has no explicit "depends on" setting. It works the order out from each app's settings: app B waits for app A
when A's name appears as a host name in B's environment values, network setting or compose file. Examples:

- `DB_HOSTNAME=postgres` makes the app wait for an app named `postgres`.
- `MQTT_URL=mqtt://mosquitto:1883` makes it wait for `mosquitto`.
- `network_mode: container:gluetun` (in a compose app) makes it wait for `gluetun`.

A name only counts as a whole word, so `postgres-db` doesn't refer to an app named `db`. Apps that refer to each other
in a loop, and apps with no references, go in alphabetical order. Services inside one multi-container app are ordered
by Docker Compose itself (`depends_on`), as before.

## Rules

- One run at a time. While one is going, its button reads **Starting…** or **Stopping…** and opens that run.
- Apps that are updating are skipped, with **an update is running** on their row.
- The runs are not saved: after Procyon restarts, the dialog has nothing to show until the next run.

## On a phone

The four buttons and **Install app** fill the width above the app cards, and the dialogs fit the screen.

![Apps header on a phone](screenshots/112-phone-apps-bulk.png)

![Check for updates on a phone](screenshots/129-phone-check-for-updates.png)

## API

| Method and path | What it does |
|---|---|
| `GET /api/bulk` | The last run: `{"job": {action, started, finished, done, items: [{name, title, icon, state, after, detail}]}}`, or `{"job": null}` |
| `GET /api/bulk/plan/{start\|stop}` | What a run would do, in order, without doing it |
| `POST /api/bulk/{start\|stop}` | Starts a run. Body `{"apps": [...]}` limits it to those apps; empty means every app. 202 with the job, 409 when a run is going (with that job) or there is nothing to do |

Item states are `pending`, `working`, `done`, `failed` (with Docker's error in `detail`) and `skipped`. Check for updates
uses `POST /api/updates/check`, and Update all `POST /api/updates/update-all` and `GET /api/updates` (see
[UPDATES](UPDATES.md)).

## Assistant tools

- `apps_start_all` and `apps_stop_all` (you approve each call) take optional `apps` and `except` lists, so "stop
  everything except Plex" works.
- `apps_bulk_status` shows the last run.
- Checking for updates is `updates_check` (see [UPDATES](UPDATES.md#assistant-tools)); its answer includes the version
  change.

## Code

`internal/bulk` (planning, the dependency order, the background run, routes and tools) and `web/bulk.js` (the buttons
and dialogs, registered through `Procyon.appsTools`).
