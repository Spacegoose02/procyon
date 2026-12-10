# App Bundles

**App Bundles** install a set of apps that work together in one step, wired up the way you would do it by hand
if you knew all the tricks. Open it from the menu, or from **App Bundles** on the App Store page.

![App Bundles](screenshots/66-bundles.png)

## The bundles

| Bundle | Apps (ticked by default in bold) | Wiring |
|---|---|---|
| **Media server** | **Jellyfin**, **Sonarr**, **Radarr**, **Prowlarr**, **qBittorrent**, Bazarr, Lidarr | One `/data` folder (hardlinks), `media` network, `media` share, GPU for Jellyfin |
| **Books and audiobooks** | **Bookbandit**, **Audiobookshelf** | `media/books`, `media/audiobooks`, `media/podcasts`, `media` share |
| **Photos** | **Immich** (server, machine learning, Postgres, Valkey) | Phone uploads in `photos/`, existing photos in `media/photos` as an external library, `media` share |
| **Home automation** | **Home Assistant**, **Mosquitto**, Node-RED, ESPHome | Home Assistant and ESPHome on the host network (device discovery), Mosquitto and Node-RED on a `smarthome` network |
| **Password manager** | **Vaultwarden** | Finishing steps give it an HTTPS address on the Proxy page |
| **Private cloud** | **Nextcloud** (app, cron, MariaDB, Redis) | Files in `nextcloud/` in the data folder, database set up for you |

Community bundles from App Store sources are listed after these (see [Community bundles](#community-bundles)). The
Procyon Community store has **Paperwork**: Paperless-ngx with a `scans` share it imports from, and Stirling PDF.

The linuxserver.io images (`lscr.io/linuxserver/...`) are used where there is one, because they all take the same
`PUID`, `PGID` and `TZ` settings.

### About each bundle

- **Photos.** Immich is a multi-container app with its own database, so it runs as one stack. Its database
  password is generated for the install (see [Generated passwords](#generated-passwords)). The database and the
  machine learning model cache stay in app data (Immich doesn't support its database on a network share); uploads
  go to `photos/` in the data folder. Hardware acceleration for Immich isn't set up by the bundle.
- **Home automation.** Home Assistant uses host networking so it can discover devices, use Bluetooth (through
  `/run/dbus`) and be reached by devices on the LAN. Mosquitto listens only on the server (`127.0.0.1:1883`) and on
  the `smarthome` network as `mosquitto:1883`, without a password; the finishing steps say how to open it to Wi-Fi
  devices. Node-RED runs as the bundle's user ID and reaches Home Assistant at `http://host.docker.internal:8123`.
  Zigbee2MQTT isn't included yet, because it needs the path of your Zigbee adapter.
- **Password manager.** Browsers only open the Vaultwarden web vault over HTTPS, so the finishing steps add a
  hostname with HTTPS on the [Proxy](PROXY.md) page, then turn off new sign-ups once everyone has an account.
- **Private cloud.** Nextcloud's database, Redis and its background job (`cron.sh` every 5 minutes) are set up
  for you, so the setup page only asks for an admin account. The data folder is owned by Nextcloud (`www-data`); add
  files through Nextcloud, not over SMB.

## What "wired up" means

- **One data folder.** You pick one folder (default `/mnt/user/data` when the storage pool is mounted, `/srv/data`
  otherwise). Procyon creates `media/movies`, `media/tv`, `media/music` and `torrents/movies`, `torrents/tv`,
  `torrents/music` inside it.
- **The same container paths in every app.** Sonarr, Radarr and Lidarr see the whole folder at `/data`,
  qBittorrent sees `torrents/` at `/data/torrents`, and Jellyfin and Bazarr see `media/` at `/data/media`. A
  download at `/data/torrents/tv` in qBittorrent is at the same path in Sonarr, so there are no remote path
  mappings to set up, and because media and downloads are on one file system, finished downloads are
  **hardlinked** into the library instead of copied (no double disk use, seeding keeps working).
- **A shared network.** Every app joins a Docker bridge network called `media` (created if missing), so the apps
  reach each other by name: `http://sonarr:8989`, `qbittorrent:8080`, `http://prowlarr:9696`. Each app also keeps
  its web UI on a host port as usual.
- **The right owner.** New folders belong to the user and group you choose (default 1000:1000, the first account on
  Debian and Ubuntu), and the apps run as that user, so they can write there. Folders that already exist are never
  changed; the review warns when one belongs to someone else.
- **An SMB share.** `media` is shared over SMB so you can add files from other computers. It starts **private**:
  give users access on the Shares or Users page. An existing share with the same name is left alone.
- **GPU.** The hardware transcoding choice is passed to Jellyfin (NVIDIA, Intel QuickSync or AMD).

## Setting one up

Click **Set up**. Untick apps you don't want, change a web UI port if another app already uses it, and check the
data folder and IDs. **Review** shows exactly what will happen: each app's ports and paths, the folders to
create, the network and the share, plus warnings (a port in use outside Procyon, a folder owned by someone
else). Nothing changes until you press **Install**.

![Set up the media server](screenshots/67-bundle-setup.png)

The install runs in the background, because pulling images takes a while. The page shows each step as it runs,
and you can leave and come back.

![Installing](screenshots/68-bundle-installing.png)

A community bundle shows where it came from, and a warning to look at its apps before installing:

![A community bundle](screenshots/71-bundle-community.png)

When it is done, **Finish setting up** lists the few things each app still asks for, with the exact values to
type (root folders, download client host and port, Prowlarr's app links). They stay on the bundle's card under
**Finishing steps**.

![Installed](screenshots/69-bundle-installed.png)

## Afterwards

Each app is an ordinary Procyon app: edit, update, stop or remove it from the dashboard like any other. On the
bundle's card:

- **Add apps** opens the form again with the installed apps greyed out, to add Bazarr or Lidarr later.
- **Remove apps** removes the bundle's apps. Their data, the data folder, the network and the share are kept.

If an install stops part way (an image that won't download, say), the apps that did install are kept. Fix the
problem and set the bundle up again: installed apps are skipped.

## What is not automatic yet

The apps' own settings (Sonarr's root folder, its download client, Prowlarr's links to Sonarr and Radarr) are
listed as finishing steps rather than set for you. Doing that automatically means pre-seeding each app's API key
and calling its API after the first start, and qBittorrent generates its password on first start. That is the
next step for bundles (see [ROADMAP](ROADMAP.md)).

## Generated passwords

Apps with their own database need a password for it. A bundle writes `{{SECRET_<NAME>}}` (for example
`{{SECRET_DB}}`) in an app's compose or env, and each install fills it with a new random password (26 letters and
digits, 128 bits). Every use of the same name in one app gets the same password, so the app and its database
match. The password is saved in the app's settings like anything you type in the install form, and the Review
screen shows `(generated)` instead of it. Because an app added later would get a new password, a secret can only
be used inside one app.

## Community bundles

Anyone can publish bundles. A Procyon store source (an `index.json`, see [STORE](STORE.md)) may have a `bundles`
list next to `apps`, and every enabled Procyon source in **Settings → App Store sources** adds its bundles to this
page, marked **Community · <source>**. They are downloaded and cached with the store (6 hours), so a new bundle
reaches servers without a Procyon release.

Each community bundle is checked when it loads, with the same rules as the built-in ones (below), and is left out
if it fails or if its id is already taken by a built-in bundle or an earlier source. The page lists what was left
out and why under **community bundles were skipped**. If a source is removed after a bundle was installed, the
bundle's card stays with only **Remove apps**.

To add one to the Procyon Community store, add `store/bundles/<id>.json` (the same format as the built-in bundles,
see [Adding a bundle](#adding-a-bundle)) and run `go run ./cmd/storegen`. It checks the bundle with every app
selected, rejects unknown keys, and writes it into `store/index.json`. CI runs `go run ./cmd/storegen -check`.

## Rules the server enforces

- Folders and shares must be inside a folder the user picks: each one starts with a path placeholder such as
  `{{DATA}}/`. Folders may also be under `{{APPDATA}}/` (for an image that doesn't run as root and needs its app
  data folder to exist with the right owner). `..` isn't allowed.
- Path defaults, the network name (a custom bridge, not `host`), share names and the number of apps (20) and
  folders (60) are checked. Every app, filled with sample values, must pass `App.Validate`, and placeholders other
  than the ones listed in [Adding a bundle](#adding-a-bundle) are refused.
- The data folder must be an absolute, clean path at least two levels deep (`/srv/data`, not `/srv`), without
  `:`, `%`, `\`, `{` or `}`, and not inside a system folder (`/etc`, `/usr`, `/var/lib/procyon`,
  `/var/lib/docker`, `/tmp`, ...). Symlinks are followed and the real path is checked the same way.
- Only folders the install creates get their owner changed.
- An app name that is already taken by an app the bundle did not install is an error; untick it or rename the
  other app. Host ports are checked against every installed app.
- Every app is validated and saved by the same code as the install form (`App.Validate`, `apps.Manager.Save`).

## Assistant tools

| Tool | What it does | Asks first |
|---|---|---|
| `bundles_list` | The bundles (built-in and community, with their source), their apps and default folders, and what is installed | No |
| `bundles_plan` | Checks an install and returns what it would do, without changing anything | No |
| `bundles_install` | Starts an install in the background and opens the Bundles page | Yes |
| `bundles_status` | Progress of the current or last install, and its finishing steps | No |
| `bundles_remove` | Removes a bundle's apps (data kept) | Yes |

## API

| Method and path | |
|---|---|
| `GET /api/bundles` | Bundles (built-in and community, each with `source` if it is a community one) with defaults and install state, `problems` (community bundles left out), and the current job |
| `POST /api/bundles/{id}/plan` | Body: `{apps, paths: {DATA}, puid, pgid, gpu, ports: {app: port}, noShares}`. Returns the plan or the errors. Generated passwords show as `(generated)` |
| `POST /api/bundles/{id}/install` | Same body. Starts the job (202). One install runs at a time (409 otherwise) |
| `GET /api/bundles/job` | Progress of the current or last job (kept in memory until Procyon restarts) |
| `DELETE /api/bundles/{id}` | Remove the bundle's apps |

## Adding a bundle

Built-in bundles are JSON files in `internal/bundles/builtin/`; community ones go in `store/bundles/`. Each one
has `paths` (folders the user picks, used as `{{KEY}}` placeholders, with defaults that may use `{{POOL}}`),
`folders` to create, `shares`, a `network`, and `apps`: ordinary app definitions (see [TEMPLATES](TEMPLATES.md)),
single-container or multi-container (`compose`), that may also use `{{APPDATA}}`, `{{TZ}}`, `{{PUID}}`, `{{PGID}}`
and `{{SECRET_<NAME>}}`, plus `role`, `default`, `hwaccel`, `folders` (created only when that app is installed) and
`notes` (`{text, needs: [app, ...]}`; a note shows only when every app it needs is installed too).

Single-container apps join the bundle's network unless they set their own (`"network": "host"`). Multi-container
apps keep their own networks; to join the bundle's network, list it in the compose file as `external: true` (see
the Home automation bundle). Their ports can't be changed in the form. `TestBuiltinBundlesAreValid` checks every
built-in bundle with all its apps selected.

What the server keeps: `/var/lib/procyon/bundles.json` records which apps, folders, IDs and shares each bundle
installed. It is part of configuration backups.
