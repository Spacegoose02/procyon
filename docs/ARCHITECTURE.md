# Architecture

```
Browser ──HTTP──▶ procyon (Go, systemd, root)
                    ├─ web/ (embedded static UI)
                    ├─ /api/* JSON
                    │    ├─ apps.Manager ──▶ /var/lib/procyon/apps/<name>/{app.json,compose.yaml}
                    │    │                  └─▶ docker compose -p procyon-<name> -f compose.yaml …
                    │    ├─ config.Store ──▶ /var/lib/procyon/config.json (bcrypt hash, settings)
                    │    ├─ store ─────────▶ embedded templates (v0.2: community repo)
                    │    └─ upgrade ───────▶ GitHub Releases (checksummed)
                    └─ gpu.Detect()  (nvidia-smi, nvidia-ctk, /dev/dri, /dev/kfd)
```

## Why these choices

- **The docker CLI instead of the SDK.** Compose v2 is a CLI plugin, and its behavior is what users
  already know. Shelling out keeps the binary small and keeps Procyon's behavior identical to the command line.
- **One compose project per app.** Apps are isolated, so a failed update can't take down others. Users
  can run `docker compose -p procyon-jellyfin -f /var/lib/procyon/apps/jellyfin/compose.yaml logs`.
- **Running as root.** Procyon needs the Docker socket, host folders and later mergerfs, SnapRAID and libvirt.
  Access is limited to the admin password. Keep the web UI on the LAN or a VPN; the built-in reverse proxy
  ([PROXY](PROXY.md)) serves it over HTTPS, and only forwarded ports and routed hostnames are reachable from outside.
- **A built-in reverse proxy instead of a proxy container.** Procyon already owns port 80, so routing by hostname
  in the same process avoids a port handover and a second web server to configure. Certificates use
  `golang.org/x/crypto/acme`, which is part of an allowed dependency.
- **Sessions in a file.** Sign-ins are kept in `<data>/sessions.json` (mode 0600), so a restart or an upgrade doesn't
  sign anyone out. The file holds the SHA-256 of each token and its expiry, never the token, so reading it doesn't let
  anyone sign in. Changing the password clears it. Configuration backups leave it out.

- **One lock per app.** Installs, edits and removals of the same app take turns; different apps don't wait for each other,
  so a slow image download holds up nothing else.
- **A fresh `#view` per page visit.** The router (`route()` in `web/app.js`) gives every page its own element to draw into.
  A slow page that finishes after you've moved on draws into an element that's no longer shown. A module that gets
  data later must draw into the view of the latest visit (see `web/ai.js`), or check `view.isConnected`.

## API

All endpoints except `/api/status`, `/api/setup`, `/api/login` and `/api/logout` require the session
cookie. Every non-GET request, including those four public ones, requires the `X-Procyon: 1` header. See
[SECURITY](SECURITY.md).

| Method | Path | Notes |
|---|---|---|
| GET | /api/status | version, hostname, needsSetup, setupCode (true when setup needs the code; never the code itself), loggedIn, docker health |
| POST | /api/setup | `{password, setupCode}`. Only works before a password exists. 403 for a missing or wrong setup code, 429 after repeated wrong ones |
| POST | /api/login, /api/logout | Login: 429 after repeated wrong passwords from one address (see [SECURITY](SECURITY.md)) |
| GET | /api/apps | apps plus live state |
| POST | /api/apps | create, then pull and start. Rolled back on failure |
| GET/PUT/DELETE | /api/apps/{name} | read, edit and recreate, remove (data kept) |
| POST | /api/apps/{name}/{start,stop,restart,update} | update = pull + up -d |
| GET | /api/apps/{name}/logs | last 300 lines |
| GET | /api/apps/{name}/compose | generated YAML |
| GET | /api/templates | store templates with placeholders filled |
| POST | /api/compose/services | services and limits in a compose text, see [LIMITS.md](LIMITS.md) |
| GET | /api/system | CPU count, memory, disks, load, uptime, GPU |
| GET/PUT | /api/settings | app data root, timezone |
| POST | /api/password | `{current,next}` |
| GET | /api/logs/{sources,read,stream,download,problems} | server and container logs, see [LOGS.md](LOGS.md) |
| GET/PUT | /api/monitor/{now,history,events,alerts} | resource history, events and alerts, see [MONITORING.md](MONITORING.md) |
| GET/PUT/POST | /api/notify/{settings,test} | notification channels (ntfy, email, Discord, webhook), see [NOTIFICATIONS.md](NOTIFICATIONS.md) |
| GET/POST | /api/upgrade | check, then apply. The service exits and systemd restarts it |
