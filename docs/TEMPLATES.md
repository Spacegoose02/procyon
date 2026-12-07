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
