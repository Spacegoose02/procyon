# Plugins

Plugins extend Procyon without changing its code. A plugin can add **pages**, **dashboard sections**, **settings**,
a **backend service** (a Docker container) and **assistant tools**. You install, update, turn off and remove plugins
on the **Plugins** page, from plugin sources or a URL.

![Plugins](screenshots/43-plugins.png)

## Using plugins

- **Available** lists the plugins your sources offer. **Install** shows what the plugin will be allowed to do
  before anything is downloaded for real. Procyon then downloads its files, checks each one against the SHA-256 in
  `plugin.json` (and `plugin.json` against the hash in the source's index), and reloads the page.
- **Installed** shows each plugin's permissions, settings and service state. **Enabled** turns a plugin off without
  removing it: its scripts aren't loaded, its tools disappear and its service stops.
- **Update** appears when a source offers a newer version. If the update asks for more permissions than the
  installed version, the new ones are highlighted.
- **Remove** stops the service and deletes the plugin. Its data folder (`<appdata>/plugins/<id>`) and saved data
  are kept, so reinstalling picks up where it left off.
- **Sources** is the list of plugin indexes. The default is the Procyon Plugins index in this repository
  (`plugins/index.json` on main). Add your own to publish plugins.
- **Install from a URL** takes a `plugin.json` URL (or the folder that holds it). Plugins installed this way are
  marked as not from a source.

![Review before install](screenshots/44-plugin-review.png)

**Trust.** Plugins have the same power as Unraid plugins: a plugin's JavaScript runs in the Procyon page with your
login, and its container runs whatever the image does with the access the manifest asks for. Install plugins only
from sources you trust. The review screen lists exactly what a plugin can do, and the install refuses any file that
doesn't match the manifest you reviewed.

**Safe mode.** If a plugin breaks the page, open `http://<server>/?safemode` (the `?safemode` goes before any `#`).
Plugin scripts are not loaded, and you can turn the plugin off on the Plugins page.

The assistant can list plugins and, after you approve each call, install from your sources, turn plugins on or off
and remove them (`plugins_list`, `plugins_catalog`, `plugins_install`, `plugins_set_enabled`, `plugins_remove`).
It can't install from a URL.

## Writing a plugin

A plugin is a folder with a `plugin.json` and the files it lists, served over http(s). The smallest plugin is a
manifest and one script. [plugins/quick-links](../plugins/quick-links) is a complete example: a dashboard section
and a page, with settings and saved data, and no service.

![Quick Links on the dashboard](screenshots/45-plugin-dashboard.png)

### plugin.json

```json
{
  "id": "media-report",
  "name": "Media Report",
  "version": "1.2.0",
  "description": "Weekly report of what was added to your media library.",
  "author": "you",
  "homepage": "https://github.com/you/media-report",
  "files": {
    "ui/report.js": "<sha256 of the file, 64 hex characters>",
    "ui/icon.svg": "<sha256>"
  },
  "web": ["ui/report.js"],
  "settings": [
    { "key": "library", "label": "Library folder", "default": "/mnt/user/media" },
    { "key": "api_key", "label": "Jellyfin API key", "type": "secret", "required": true },
    { "key": "day", "label": "Report day", "type": "select", "options": ["Monday", "Friday"], "default": "Monday" }
  ],
  "service": {
    "image": "ghcr.io/you/media-report:1.2.0",
    "port": 8080,
    "env": { "LOG_LEVEL": "info" },
    "volumes": [
      { "host": "{{DATA}}", "container": "/data" },
      { "host": "/mnt/user/media", "container": "/media", "readOnly": true }
    ]
  },
  "tools": [
    {
      "name": "latest",
      "description": "List media added in the last N days.",
      "path": "/tools/latest",
      "schema": { "type": "object", "properties": { "days": { "type": "integer", "minimum": 1 } } }
    },
    { "name": "rescan", "description": "Rescan the library now.", "path": "/tools/rescan", "confirm": true }
  ]
}
```

| Field | Rules |
|---|---|
| `id` | 1-40 lowercase letters, digits and dashes. Unique: it names the plugin's folder, container and API paths |
| `name`, `version` | Required. Versions compare by number per dot (`1.10.0` is newer than `1.9.2`) |
| `files` | Every file to download, path relative to `plugin.json`, with its SHA-256. Up to 64 files, 5 MB each, 20 MB total. Allowed types: `.js .css .json .png .svg .webp .txt .md`. No `..` or absolute paths |
| `web` | Scripts (from `files`) the UI loads after login, in order |
| `settings` | Up to 32. `type` is `text` (default), `number`, `bool`, `secret` or `select` (with `options`). `key` is lowercase letters, digits and `_` |
| `service` | Optional. One container, described below |
| `tools` | Optional, needs a service. Up to 32 |

Unknown fields are refused, so typos show up at install time instead of being ignored.

### Web scripts

Scripts are plain browser JavaScript (no build step), loaded after login with the same `window.Procyon` object the
built-in pages use. Read [web/app.js](../web/app.js) for the full list; the main hooks are:

```js
(() => {
  const P = window.Procyon;
  const plugin = P.plugin(document.currentScript.dataset.plugin); // this plugin's helpers
  const h = P.h; // h(tag, attrs, ...children): builds DOM with textContent. Never use innerHTML with data.

  P.pages["media-report"] = async (view) => { view.replaceChildren(h("h2", {}, "Media Report")); };
  P.nav.push({ page: "media-report", label: "Media Report", order: 90 }); // built-in pages use 10-70
  P.dashboardSections.push(async (sys, apps) => h("div", {}, "…"));      // return a Node or null; add { id, title } with
                                                                         // Object.assign to make it a movable widget (docs/LAYOUT.md)
  P.settingsSections.push(() => h("div", { class: "section" }, "…"));
  P.appActions.push((app) => null);                                      // extra buttons on app cards
})();
```

`P.plugin(id)` gives you:

| Helper | Does |
|---|---|
| `plugin.api(method, path, body)` | Calls your service through Procyon: `/api/plugins/<id>/api/<path>` |
| `plugin.settings()` | `{key: value}` of your settings (secrets come back empty) |
| `plugin.getData()` / `plugin.setData(value)` | Load or save up to 1 MB of JSON, kept by Procyon. Lets a plugin without a service keep state |
| `plugin.file(path)` | URL of one of your files, for images and stylesheets |

`P.api`, `P.toast`, `P.modal`, `P.route` and `P.fmtBytes` work as in the built-in modules. Use your own CSS class
prefix, and don't change other pages' DOM. Files are served with `?v=<version>`, so browsers pick up updates.

### Service

The service is one container, managed with docker compose as project `procyon-plugin-<id>` and labeled
`io.procyon.plugin=<id>`. It doesn't show up as an app.

- `image` is pulled at install. Pin a version tag so updates are deliberate.
- `port` is the HTTP port inside the container. Procyon publishes it on `127.0.0.1` only, on a free port it picks,
  and proxies `/api/plugins/<id>/api/*` to it for logged-in users. With `"network": "host"` the container uses
  the host network and Procyon calls `127.0.0.1:<port>` directly.
- `volumes` may use `{{DATA}}`, the plugin's data folder `<appdata>/plugins/<id>`, which survives removal.
  `devices` and `privileged` are allowed but listed as permissions on the review screen.
- Settings arrive as environment variables `PROCYON_SETTING_<KEY>` (uppercased). Saving settings recreates the
  container. Procyon also sets `PROCYON_PLUGIN_ID`, `PROCYON_PLUGIN_PORT` and `PROCYON_PLUGIN_TOKEN`.
- Every request from Procyon (proxied or a tool call) carries `X-Procyon-Plugin-Token`. Check it to refuse anything
  else that reaches the port. The browser's session cookie is never passed on, and `Set-Cookie` from the service is
  dropped. `X-Forwarded-Prefix` tells the service the public path prefix.

Image, port, volumes, devices, privileged and network are checked with the same rules as apps (`App.Validate`).

### Assistant tools

Each tool becomes `plugin_<id>_<name>` (dashes in the id become `_`). When the assistant calls it, Procyon POSTs the
model's input as JSON to `path` on your service and gives the model your response: JSON if it is valid JSON,
otherwise text, cut at 16 KB. Return a non-2xx status to report an error. Set `"confirm": true` on any tool that
changes something, so the user approves each call. Calls time out after 2 minutes.

### Publishing

A source is an `index.json` anywhere on http(s):

```json
{
  "name": "My plugins",
  "plugins": [
    { "id": "media-report", "name": "Media Report", "version": "1.2.0", "description": "…", "author": "you",
      "manifest": "media-report/plugin.json", "sha256": "<sha256 of plugin.json>" }
  ]
}
```

`manifest` may be relative to the index URL. When you change a file, update its hash in `plugin.json`, then the
`plugin.json` hash and version in the index. `sha256sum` prints them. Servers re-read sources every hour, or right
away with **Check for updates**.

For the Procyon Plugins source in this repository, edit the files under `plugins/`, then run
`go test ./internal/plugins -run TestRepoIndex -update` to rewrite the hashes. CI checks them.

## Where things live

| Path | What |
|---|---|
| `/var/lib/procyon/plugins.json` | Sources and installed plugins, with their settings (mode 0600) |
| `/var/lib/procyon/plugins/<id>/` | `plugin.json`, `files/` and the service's `compose.yaml` |
| `/var/lib/procyon/plugin-data/<id>.json` | Data saved with `plugin.setData`. Kept on removal |
| `<appdata>/plugins/<id>/` | The service's `{{DATA}}` folder. Kept on removal |

All of these are in configuration backups. After a restore, Procyon starts the services of enabled plugins.

## API

All under `/api/plugins`, logged in, writes with `X-Procyon: 1`.

| Method and path | Does |
|---|---|
| `GET /api/plugins` | Installed plugins with permissions, settings and service state |
| `GET /api/plugins/catalog?refresh=1` | What the sources offer, with installed versions and updates |
| `GET`, `PUT /api/plugins/sources` | The source list: `[{name, url, enabled}]` |
| `POST /api/plugins/review` | `{source, id}` or `{url}`: the manifest, permissions and its `sha256`, without installing |
| `POST /api/plugins/install` | The same body plus the reviewed `sha256`. Installs or updates. 409 if the manifest changed |
| `GET /api/plugins/{id}/review-update` | Review the version the plugin's source (or URL) offers now |
| `POST /api/plugins/{id}/enable` | `{enabled: true}` or `false` |
| `DELETE /api/plugins/{id}` | Remove (data kept) |
| `GET`, `PUT /api/plugins/{id}/settings` | Settings; `PUT` takes `{key: value}`. An empty secret keeps the stored one |
| `GET`, `PUT /api/plugins/{id}/data` | The plugin's saved JSON |
| `GET /api/plugins/{id}/files/{path}` | One of the plugin's listed files |
| `GET /api/plugins/ui` | Scripts of enabled plugins, for the UI |
| `* /api/plugins/{id}/api/{path}` | Proxy to the plugin's service |

## Not yet

- Signed plugins. Integrity comes from the hashes in the index you chose to trust; there is no publisher signature.
- Services that call back into the Procyon API. A service gets its settings and its token, not your session.
- Plugin-defined User Scripts and multi-container services.
