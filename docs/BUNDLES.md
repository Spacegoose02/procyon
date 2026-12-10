# App Bundles

**App Bundles** install a set of apps that work together in one step, wired up the way you would do it by hand
if you knew all the tricks. Open it from the menu, or from **App Bundles** on the App Store page.

![App Bundles](screenshots/66-bundles.png)

## The bundles

| Bundle | Apps (ticked by default in bold) |
|---|---|
| **Media server** | **Jellyfin**, **Sonarr**, **Radarr**, **Prowlarr**, **qBittorrent**, Bazarr, Lidarr |
| **Books and audiobooks** | **Bookbandit**, **Audiobookshelf** |

The linuxserver.io images (`lscr.io/linuxserver/...`) are used where there is one, because they all take the same
`PUID`, `PGID` and `TZ` settings.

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

## Rules the server enforces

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
| `bundles_list` | The bundles, their apps and default folders, and what is installed | No |
| `bundles_plan` | Checks an install and returns what it would do, without changing anything | No |
| `bundles_install` | Starts an install in the background and opens the Bundles page | Yes |
| `bundles_status` | Progress of the current or last install, and its finishing steps | No |
| `bundles_remove` | Removes a bundle's apps (data kept) | Yes |

## API

| Method and path | |
|---|---|
| `GET /api/bundles` | Bundles with defaults and install state, and the current job |
| `POST /api/bundles/{id}/plan` | Body: `{apps, paths: {DATA}, puid, pgid, gpu, ports: {app: port}, noShares}`. Returns the plan or the errors |
| `POST /api/bundles/{id}/install` | Same body. Starts the job (202). One install runs at a time (409 otherwise) |
| `GET /api/bundles/job` | Progress of the current or last job (kept in memory until Procyon restarts) |
| `DELETE /api/bundles/{id}` | Remove the bundle's apps |

## Adding a bundle

Bundles are JSON files in `internal/bundles/builtin/`. Each one has `paths` (folders the user picks, used as
`{{KEY}}` placeholders, with defaults that may use `{{POOL}}`), `folders` to create, `shares`, a `network`, and
`apps`: ordinary app definitions (see [TEMPLATES](TEMPLATES.md)) that may also use `{{APPDATA}}`, `{{TZ}}`,
`{{PUID}}` and `{{PGID}}`, plus `role`, `default`, `hwaccel` and `notes` (`{text, needs: [app, ...]}`; a note
shows only when every app it needs is installed too). `TestBuiltinBundlesAreValid` checks every bundle with all
its apps selected.

What the server keeps: `/var/lib/procyon/bundles.json` records which apps, folders, IDs and shares each bundle
installed. It is part of configuration backups.
