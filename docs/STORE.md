# App Store

The store merges three kinds of catalogs, which you manage in **Settings → App Store sources**:

| Kind | What it reads | Default source |
|---|---|---|
| `procyon` | A Procyon `index.json` (`{"version":1,"apps":[template, ...]}`) | **Procyon Community**: `store/index.json` in this repo |
| `casaos` | A CasaOS app store zip (`Apps/<name>/docker-compose.yml`) | **CasaOS App Store**: IceWhaleTech/_appstore (about 160 apps) |
| `unraid` | A single Unraid Community Applications XML template | none |

Downloads are cached in `/var/lib/procyon/store-cache` for 6 hours. If a download fails, the last good copy is used.
The **Refresh** button forces a new download.

## Install from anywhere

**App Store → Install from an Unraid template, compose file or URL** opens the install form from any of these:
- an Unraid XML template (Procyon maps `/mnt/user/appdata/...` to your app data folder and moves `/dev/dri` to the GPU picker)
- a `docker-compose.yml`. A single service becomes form fields. Anything more complex becomes a multi-container app.
- a URL to either of those. GitHub `blob` links work too.

## Adding an app to Procyon Community

1. Start from an existing template:
   `go run ./cmd/storegen -convert https://github.com/<you>/<app>/blob/main/unraid/<app>.xml > store/apps/<app>.json`
2. Edit the file. `name` must match the file name. Use `{{APPDATA}}` and `{{TZ}}` placeholders, and point `icon` at a PNG.
3. Run `go run ./cmd/storegen` to rebuild `store/index.json`. CI checks it's up to date and that every template is valid.
4. Open a pull request.

The template format is described in [TEMPLATES.md](TEMPLATES.md). Multi-container apps set `compose` instead of `image`, `ports` and so on.

## Your apps (Spacegoose02)

All 19 server apps under github.com/Spacegoose02 are in the store. Seventeen came from their Unraid templates.
WatchMask (app + Redis) and LootDen were written from their compose files. Each image is published on ghcr.io.
Racky's image and icon are hosted on git.sgiu.net, so that server must be reachable from the Procyon box.
