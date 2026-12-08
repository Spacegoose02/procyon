# Migrate from CasaOS

Install Procyon on the machine that runs CasaOS, then open **Settings → Migrate from CasaOS**. The dashboard also shows a
"CasaOS detected" banner while there are apps left to move.

![Migrate](screenshots/13-migrate-casaos.png)

## What it does

Procyon reads every installed CasaOS app from `/var/lib/casaos/apps/<name>/docker-compose.yml` and lists it with its
CasaOS state. Pick the apps to move and click **Migrate selected**. For each app, Procyon:

1. Runs `docker compose down` on the CasaOS project. Named volumes are kept, because it never passes `-v`. If compose
   rejects the file, Procyon removes the project's containers with `docker rm -f` instead.
2. Creates the Procyon app with `apps.Manager.Save`, using the same host paths, ports, environment and Docker volumes.
3. If that fails, it brings the CasaOS copy back with `compose up -d`, or with `compose create` if the app was stopped,
   and shows the log.
4. If the app was stopped in CasaOS, it stops the Procyon app too.
5. Writes `/var/lib/procyon/migrate/<name>.json`, so the app shows as **Migrated**.

Procyon copies and deletes nothing, and it leaves CasaOS's own files alone. Don't start a migrated app from CasaOS again,
because both copies would want the same ports and container names.

## How apps are converted

CasaOS saves each installed compose file with the variables already filled in, so the values are used exactly as they are.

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

Use **Preview** on a card to see the exact app or compose file before migrating.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/migrate/casaos` | `{found, dir, apps: [Candidate]}`. `status` is one of `ready`, `migrated`, `conflict` or `error` |
| POST | `/api/migrate/casaos/{name}` | Migrates one app. Returns `{output}`, or `{error, output}` after a rollback |

## Testing on a real CasaOS box

Take a VM snapshot first. Then install Procyon with `PROCYON_LISTEN=:8080` so it doesn't clash with CasaOS on port 80,
open Settings → Migrate from CasaOS, and move one app at a time. Check that the app opens and that its data is still there.
