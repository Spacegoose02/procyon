# Dashboard widgets

A widget is a live tile on the dashboard. Any app (or any server on your network) can provide one by
serving a small JSON document. Procyon fetches it **server-side**, cleans it up and caches it, so apps
don't need CORS headers and can't inject markup into the dashboard.

![Widgets on the dashboard](screenshots/15-widgets.png)

![Add widget](screenshots/16-add-widget.png)

The Widgets section is itself a dashboard widget: move it, resize it or hide it with **Customize** (see
[LAYOUT](LAYOUT.md)).

There are three ways to get a tile:

1. **App widget.** Add a `widget` block to the app (in `app.json` or a store template). Procyon fetches
   `http://127.0.0.1:<port><path>` from the host, where `port` is the app's Web UI port unless the widget sets its own.
2. **Custom JSON widget.** On the dashboard, click **Add widget**, choose *Widget JSON*, and enter any `http(s)` URL that
   serves the format below. Use this for servers that aren't Procyon apps.
3. **Custom iframe widget.** Choose *Web page* to embed any page as-is (a clock, a Grafana panel). The browser loads it
   directly, so the page must allow being framed.

## App setting

```json
"widget": { "path": "/procyon-widget.json", "port": 0, "refresh": 60 }
```

| Field | Notes |
|---|---|
| `path` | Required. Starts with `/`. May include a query string, e.g. `/api/widget?league=nfl` |
| `port` | Optional host port. `0` (default) uses the app's `webuiPort` |
| `refresh` | Optional seconds between updates. Overrides the widget's own `refresh`. Minimum 15, default 60 |

## Widget JSON (version 1)

```json
{
  "version": 1,
  "type": "scoreboard",
  "title": "NFL",
  "link": "/games",
  "refresh": 30,
  "updated": "2026-12-07T21:30:00Z",
  "items": [
    {
      "away": { "name": "BUF", "score": 21, "logo": "/logos/buf.png" },
      "home": { "name": "KC",  "score": 24, "logo": "/logos/kc.png" },
      "sub": "Q4 2:13",
      "status": "live",
      "link": "/games/123"
    }
  ]
}
```

### Top level

| Field | Type | Notes |
|---|---|---|
| `version` | number | `1`. Omit it or send 1. Higher versions are rejected |
| `type` | string | `list` (default), `stat`, `scoreboard`, `forecast` or `media`. See below |
| `title` | string | Shown in the tile header. Defaults to the app's title |
| `link` | URL | The tile header links here |
| `refresh` | number | Suggested seconds between updates (15 to 86400, default 60) |
| `updated` | string | Shown as small text, e.g. an ISO time or "5 min ago" |
| `items` | array | Up to 50 items. Extra items are dropped |

### Items

Every field is optional, but an item needs at least a `label`, `value`, `image`, `home` or `away`.

| Field | Type | Used for |
|---|---|---|
| `label` | string | Main text: row name, stat name, day, or poster caption |
| `value` | string or number | Row value, the big stat number, or a forecast high |
| `sub` | string | Smaller text: detail line, game clock, forecast low or summary |
| `icon` | URL | Small icon (row icon, weather icon, stat icon) |
| `image` | URL | Poster or thumbnail (`media`) |
| `link` | URL | Clicking the item opens this in a new tab |
| `status` | string | `ok` (green), `warn` (amber), `error` (red), `live` (pulsing red dot), `info` (accent) |
| `home`, `away` | object | `scoreboard` only: `{ "name", "score", "logo" }` |

Text is trimmed to 200 characters, and numbers are shown as sent (`72.5`, `3`).

**URLs** may be absolute (`https://…`) or relative to the widget URL (`/posters/1.jpg`). For app widgets, relative URLs
point to the host name you opened Procyon with and the app's port, so they work from your browser, not just from the server.
Anything that isn't `http` or `https` is dropped.

### Types

- **`list`**: rows with an optional icon, `label` and `sub` on the left, and `value` on the right (colored by `status`).
  Good for server status, downloads, recent activity, or upcoming releases.
- **`stat`**: a grid of big numbers. `value` is big, `label` is above it and `sub` is below. Good for counters and current weather.
- **`scoreboard`**: one game per item. `away` is on top and `home` below, with scores, then `sub` (clock or "Final") and a `status`
  badge (`live` pulses). The higher score is bold when both are numbers. Items without `home`/`away` render as a list row.
- **`forecast`**: columns of `label` (day), `icon`, `value` (high) and `sub` (low or summary).
- **`media`**: a poster grid. `image` is the poster, `label` the caption and `sub` the year or detail.

## Examples

Weather (two widgets from one app: serve two paths, or use `stat` for now and `forecast` for the week):

```json
{ "type": "stat", "title": "Weather", "items": [
  { "label": "Now", "value": "41°F", "sub": "Light rain", "icon": "/icons/rain.png" },
  { "label": "Wind", "value": "12 mph", "sub": "NW" },
  { "label": "Humidity", "value": "86%" } ] }
```

```json
{ "type": "forecast", "title": "This week", "items": [
  { "label": "Mon", "icon": "/icons/sun.png", "value": "48°", "sub": "31°" },
  { "label": "Tue", "icon": "/icons/cloud.png", "value": "44°", "sub": "35°" } ] }
```

Movies:

```json
{ "type": "media", "title": "Recently added", "items": [
  { "label": "Dune: Part Two", "sub": "2024", "image": "/posters/dune2.jpg", "link": "/movie/42" } ] }
```

Games or server status:

```json
{ "type": "list", "title": "Game servers", "items": [
  { "label": "Minecraft", "sub": "survival", "value": "4 / 20", "status": "ok" },
  { "label": "Valheim", "value": "offline", "status": "error" } ] }
```

## Serving it from your app

Any route that returns the JSON works. Keep it fast (Procyon waits up to 8 seconds), under 256 KB, and
make it work without a login when called from the server itself (Procyon sends no credentials). Procyon
caches each widget for half its refresh interval, so many open dashboards don't multiply the load.

Minimal Node/Express example:

```js
app.get("/procyon-widget.json", (req, res) => res.json({
  type: "stat", title: "Visitors", items: [{ label: "Today", value: stats.today }]
}));
```

## API

| Method | Path | Notes |
|---|---|---|
| GET | /api/widgets | All tiles: app widgets, then custom ones (`id`, `source`, `kind`, `title`, `refresh`, …) |
| GET | /api/widgets/{id} | Cleaned widget JSON for a `json` tile. App tiles have the id `app.<name>` |
| POST | /api/widgets/preview | `{url}`. Fetches any URL once, uncached, for the add form |
| POST | /api/widgets/custom | `{title, kind: json\|iframe, url, refresh, height}` |
| PUT/DELETE | /api/widgets/custom/{id} | Edit or remove a custom widget |

Custom widgets are stored in `/var/lib/procyon/widgets.json`.
