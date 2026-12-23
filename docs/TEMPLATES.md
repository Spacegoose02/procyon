# App template format

Templates are JSON files with the same shape as `app.json`, plus store metadata. Built-in
templates live in `internal/store/templates/`. In v0.2, the community store will use this same format.

```json
{
  "name": "jellyfin",
  "title": "Jellyfin",
  "category": "Media",
  "image": "jellyfin/jellyfin:latest",
  "icon": "https://cdn.jsdelivr.net/gh/homarr-labs/dashboard-icons/png/jellyfin.png",
  "description": "Free media server.",
  "project": "https://jellyfin.org",
  "webuiPort": 8096,
  "webuiPath": "",
  "network": "",
  "privileged": false,
  "restart": "unless-stopped",
  "gpu": "",
  "ports":   [{"host": 8096, "container": 8096, "protocol": "tcp", "label": "Web UI"}],
  "volumes": [{"host": "{{APPDATA}}/jellyfin/config", "container": "/config", "readOnly": false, "label": "Config"}],
  "env":     [{"key": "TZ", "value": "{{TZ}}", "label": "Timezone"}],
  "devices": ["/dev/ttyUSB0"]
}
```

| Field | Notes |
|---|---|
| `name` | Lowercase `[a-z0-9_-]`. Used as the container name and in the compose project `procyon-<name>` |
| `network` | `""` for bridge, `host`, `none`, or the name of an existing Docker network |
| `ports[].host` | `0` means the port is not published |
| `gpu` | `""`, `nvidia`, `intel` or `amd`. Users pick this in the form, and templates should leave it empty |
| `{{APPDATA}}` | Replaced with Settings → Default app data folder |
| `{{TZ}}` | Replaced with Settings → Timezone |

## Extra fields

| Field | Notes |
|---|---|
| `ports[].desc`, `volumes[].desc`, `env[].desc` | Help text, shown as a tooltip in the form |
| `env[].secret` | The value is shown as a password field |
| `compose` | Raw compose YAML for a multi-container app. When it's set, `image`, `ports`, `volumes`, `env`, `devices`, `gpu` and `network` are ignored. Use absolute host paths or `{{APPDATA}}`, and only prebuilt images |
| `limits` | `{"cpus": 1.5, "memoryMiB": 512}`. Most templates should leave it out and let users decide. See [LIMITS.md](LIMITS.md) |
| `serviceLimits` | The same per service for a `compose` app: `{"db": {"memoryMiB": 1024}}` |
| `widget` | Dashboard widget. See [WIDGETS.md](WIDGETS.md) |
