# Migrate from CasaOS

Install Procyon on the machine that runs CasaOS, then open **Settings → Migrate from CasaOS**. The dashboard also shows a
"CasaOS detected" banner while there are apps left to move.

![Migrate](screenshots/13-migrate-casaos.png)

## What it does

Procyon reads every installed CasaOS app from `/var/lib/casaos/apps/<name>/docker-compose.yml` and lists it with its
CasaOS state. Pick the apps to move and click **Migrate selected**. For each app, Procyon:

0. Downloads every image the app needs that isn't on the server yet (usually none, because CasaOS already pulled them),
   with three tries 3 and 10 seconds apart. If a download still fails, the app is **skipped**: CasaOS is left exactly as
   it was, the other selected apps carry on, and the card shows the error with a **Retry** button. Private images need a
   login in **Settings → Registry logins** (see [REGISTRIES](REGISTRIES.md)).
1. Runs `docker compose down` on the CasaOS project. Named volumes are kept, because it never passes `-v`. If compose
   rejects the file, Procyon removes the project's containers with `docker rm -f` instead.
2. Creates the Procyon app with `apps.Manager.Save`, using the same host paths, ports, environment and Docker volumes.
3. If that fails, it brings the CasaOS copy back with `compose up -d`, or with `compose create` if the app was stopped,
   and shows the log.
4. If the app was stopped in CasaOS, it stops the Procyon app too.
5. Writes `/var/lib/procyon/migrate/<name>.json`, so the app shows as **Migrated**.

A failed attempt is saved in `/var/lib/procyon/migrate/attempts/<name>.json` (where it failed, the error and when), so
the card keeps showing it and the Retry button after a reload. The app stays **ready**: retry it, or pick it again with
Migrate selected. A success removes the file.

Procyon copies and deletes nothing, and it leaves CasaOS's own files alone. Don't start a migrated app from CasaOS again,
because both copies would want the same ports and container names.

## How apps are converted

CasaOS saves each installed compose file with most values filled in, but it keeps `$AppID`, `$PUID`, `$PGID` and `$TZ`
and sets them only when it runs the app. Procyon fills them in when it reads the file, so a path such as
`/DATA/AppData/$AppID/pgdata` keeps pointing at the same folder:

- `$AppID` is normally the compose project name. If the app's data folders exist under another name CasaOS knows (its
  store app id, like `big-bear-immich`, or its folder name), that name is used, because the folders on disk decide.
- `$PUID` and `$PGID` become `1000`, CasaOS's defaults, and `$TZ` becomes this server's time zone.

Every other value is used exactly as it is.

Each app is named after its title in the CasaOS dashboard (Immich becomes `immich`), because CasaOS gives some apps
generated project names such as `excellent_tanthep`. If two apps share a title, or the title has no usable letters, the
project name is used instead. An app that was already migrated keeps the name it was migrated under.

- **Single-container apps** go through `store.ParseCompose` and become normal apps that you edit in the form. First,
  Procyon drops the keys CasaOS adds that have no effect: `cpu_shares`, the `icon` label, an empty `command` or
  `entrypoint`, and a `hostname` equal to the app name. `{{APPDATA}}` is put back to `/DATA/AppData`, and the original
  environment values, including `TZ`, are restored. `/dev/dri` becomes the Intel GPU option, which renders the same device.
- **Everything else** becomes a stack app holding the raw compose. That covers several services, named volumes, and keys
  the form can't express such as `command`, `cap_add` and `user`. In a stack:
  - `x-casaos` metadata and the project `name` are removed. Procyon names the project `procyon-<name>`.
  - Named volumes are pinned to the volume CasaOS created (`<project>_<key>`, or its explicit `name`), and marked
    `external: true` when that volume exists. Data in Docker volumes therefore carries over.
  - Network names like `<project>_default` are unpinned, so the new project creates its own.
  - Relative bind paths are made absolute against the CasaOS app folder.

Migrated apps keep using their folders in `/DATA/AppData`, so after a migration app data is in two places: CasaOS's
folder and Procyon's `/srv/appdata`. **Settings → App data → Tidy up** gathers it in one folder afterwards (see
[APPDATA](APPDATA.md)).

Use **Preview** on a card to see the exact app or compose file before migrating.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/migrate/casaos` | `{found, dir, apps: [Candidate]}`. `status` is one of `ready`, `migrated`, `conflict` or `error`. `lastError`, `lastStage` (`pull` or `start`) and `lastAttempt` describe a failed attempt |
| POST | `/api/migrate/casaos/{name}` | Migrates (or retries) one app. Returns `{output}`; 502 `{error, output, stage: "pull", image}` when an image couldn't be downloaded (nothing changed); 500 `{error, output, stage: "start"}` after a rollback |

## Assistant tools

- `migrate_casaos_scan`: the CasaOS apps, their status and any failed last attempt.
- `migrate_casaos_app` (asks first): migrate or retry one app.

## Testing on a real CasaOS box

Take a VM snapshot first. Then install Procyon. CasaOS holds port 80, so the installer picks the first free port from
8080 up and prints the address. Open Settings → Migrate from CasaOS, and move one app at a time. Check that the app opens and that its data is still there.

## After the last app

Once every app shows as migrated, turn CasaOS off and give Procyon port 80:

1. Stop CasaOS and keep it from starting at boot. `casaos-gateway` is the service that holds port 80:

   ```bash
   sudo systemctl disable --now casaos casaos-gateway casaos-app-management casaos-user-service casaos-local-storage casaos-message-bus
   ```

   This can be undone with `systemctl enable --now`. Leave `casaos-uninstall` for later: depending on the answers to
   its questions it can delete app data.
2. In Procyon, open **Networks**, click **Change** next to **Web UI port** and choose **80 (standard)**. Procyon
   restarts on port 80 and the page moves there. See [Web UI port](NETWORKING.md#web-ui-port).
3. For HTTPS on port 443, turn on **HTTPS** on the [Proxy](PROXY.md) page.
