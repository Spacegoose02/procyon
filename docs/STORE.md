# App Store

The store merges four kinds of catalogs, which you manage in **Settings → App Store sources**:

![App Store](screenshots/03-app-store.png)


| Kind | What it reads | Default source |
|---|---|---|
| `procyon` | A Procyon `index.json` (`{"version":1,"apps":[template, ...],"bundles":[bundle, ...],"themes":[theme, ...]}`) | **Procyon Community**: `store/index.json` in this repo |
| `casaos` | A CasaOS app store zip (`Apps/<name>/docker-compose.yml`) | **CasaOS App Store**: IceWhaleTech/_appstore (about 160 apps) |
| `unraid-repo` | A zip of a repo of Unraid XML templates (GitHub's `archive/refs/heads/<branch>.zip`) | **linuxserver.io**: linuxserver/templates (about 200 apps, GPL-3.0) and **binhex**: binhex/docker-templates (about 65 apps, GPL-3.0) |
| `unraid` | A single Unraid XML template | none |

Procyon catalogs (the Spacegoose02 apps) are featured: they sort first in every view and the store opens on them.
Each app card shows its source and the source's license.

`unraid-repo` sources skip templates in `deprecated/` folders, files starting with `_`, templates marked
`<Deprecated>` or `<Blacklist>`, and templates that fail validation.

### Why not the Unraid Community Applications feed?

The single feed every Unraid server downloads (Squidly271/AppFeed) has no license, and Unraid's website terms forbid
scraping or aggregating its content into a database. So Procyon doesn't use it. Instead, each Procyon server downloads
templates straight from open-source template repos, the same repos that feed is built from. Nothing is re-hosted.
Add any other licensed template repo as an `unraid-repo` source in Settings.

Downloads are cached in `/var/lib/procyon/store-cache` for 6 hours. If a download fails, the last good copy is used.
The **Refresh** button forces a new download.

## Install from anywhere

**App Store → Install from an Unraid template, compose file or URL** opens the install form from any of these:
- an Unraid XML template (Procyon maps `/mnt/user/appdata/...` to your app data folder and moves `/dev/dri` to the GPU picker)
- a `docker-compose.yml`. A single service becomes form fields. Anything more complex becomes a multi-container app.
- a URL to either of those. GitHub `blob` links work too.

## Community bundles

A Procyon `index.json` can also carry `bundles`: sets of apps installed together on the
[App Bundles](BUNDLES.md#community-bundles) page. Every enabled Procyon source adds its bundles there, marked with
the source's name, after Procyon checks that each one stays inside the folders the user picks. To add one to
Procyon Community, put it in `store/bundles/<id>.json` and run `go run ./cmd/storegen`, which validates it and adds
it to `store/index.json`.

## Community themes

A Procyon `index.json` can also carry `themes`: color themes for **Settings → Appearance** (see
[THEMES](THEMES.md#share-a-theme)). Each is validated when it loads (hex colors, known fonts and effects, readable
text); one that fails, or whose id is taken, is skipped and listed under the picker. A source can publish up to 200.
To add one to Procyon Community, put it in `store/themes/<id>.json` and run `go run ./cmd/storegen`.

## Adding an app to Procyon Community

The app needs a public image. If the repo only builds from source, add a workflow that pushes
`ghcr.io/spacegoose02/<app>` (see Spacegoose02/trailmark `.github/workflows/image.yml`), then make the package public once
(GitHub → Packages → the package → Package settings → Change visibility).

1. Start from an existing template:
   `go run ./cmd/storegen -convert https://github.com/<you>/<app>/blob/main/unraid/<app>.xml > store/apps/<app>.json`
2. Edit the file. `name` must match the file name. Use `{{APPDATA}}` and `{{TZ}}` placeholders, and point `icon` at a PNG.
3. Run `go run ./cmd/storegen` to rebuild `store/index.json`. CI checks it's up to date and that every template is valid.
4. Open a pull request. Servers see the app within 6 hours of the merge, or right away with **Refresh** in the App Store.

The template format is described in [TEMPLATES.md](TEMPLATES.md). Multi-container apps set `compose` instead of `image`, `ports` and so on.

## Your apps (Spacegoose02)

All 20 server apps under github.com/Spacegoose02 are in the store (Trailmark has an NVIDIA and a no-GPU version). Seventeen came from their Unraid templates.
WatchMask (app + Redis) and LootDen were written from their compose files. Each image is published on ghcr.io.
Racky's image and icon are hosted on git.sgiu.net, so that server must be reachable from the Procyon box.
