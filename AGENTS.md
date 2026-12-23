# AGENTS.md

This is a guide for AI coding agents (Claude Code, Codex, and others) and human contributors working on SGIU Procyon.
Read [docs/HANDOFF.md](docs/HANDOFF.md) first for current status and next steps.

## What this is

Procyon is a single Go binary that serves a web UI and JSON API for managing Docker apps on
Debian or Ubuntu. It aims to make home servers feel like Unraid and replaces CasaOS.

## Layout

```
cmd/procyon/          entrypoint: serve | upgrade | version
internal/apps/        App model, validation, compose rendering, Manager (disk + docker compose)
internal/docker/      thin wrapper around the docker CLI (no SDK on purpose)
internal/gpu/         GPU detection (nvidia-smi, /dev/dri, /dev/kfd)
internal/config/      settings.json, bcrypt password, in-memory sessions
internal/store/       templates: built-in set, Catalog (remote sources + cache), Unraid/compose/CasaOS parsers
internal/<module>/    feature modules (terminal, files, widgets, migrate, network, notify, ai, ...) implementing server.Module
cmd/storegen/         builds and validates store/index.json from store/apps/*.json
store/                the Procyon Community store: apps/<name>.json + generated index.json
plugins/              the Procyon Plugins source: index.json + one folder per plugin (docs/PLUGINS.md)
internal/upgrade/     GitHub Releases check, download, checksum verification, binary swap
internal/server/      HTTP routes, auth middleware, /proc readers
web/                  static UI: app.js core plus one <module>.js per feature (auto-loaded), embedded with go:embed
scripts/install.sh    installer and upgrader (Debian/Ubuntu, systemd)
scripts/proxmox.sh    creates a Procyon LXC or VM on a Proxmox host (docs/PROXMOX.md)
e2e/                  browser tests: Playwright against a real Procyon with a fake docker (docs/TESTING.md)
iso/                  installer ISO: build.sh, preseed, first-boot setup, QEMU install test (docs/ISO.md)
docs/                 one doc per feature (STORE, TERMINAL, FILES, ...), plus architecture, templates, roadmap, handoff, screenshots
```

## Commands

```bash
make test                 # go vet ./... && go test ./...
make e2e                  # browser tests (needs Node 20 or newer), see docs/TESTING.md
make run                  # dev server on 127.0.0.1:8899, state in ./.dev
bash -n scripts/install.sh
node --check web/app.js
```

The dev server needs a running Docker daemon. Without one, the UI loads and shows "Docker unavailable".

## Rules

1. **app.json is the source of truth.** `compose.yaml` is always regenerated from it. Never parse
   compose back into an App.
2. **Validate everything that reaches the docker CLI** in `App.Validate()`. Commands use
   `exec.Command` with argument lists. Never build shell strings.
3. **Never delete user data.** Removing an app runs `compose down` and deletes `/var/lib/procyon/apps/<name>`
   only. Host volume folders are left alone.
4. **UI text goes through `textContent`.** Use the `h()` helper in `app.js`. Don't use `innerHTML` with data.
5. **Write requests need the `X-Procyon: 1` header.** This is the CSRF guard. `api()` in app.js adds it.
6. **Keep dependencies minimal.** The allowed Go dependencies are `yaml.v3`, `x/crypto/bcrypt`, `creack/pty` and `x/net/websocket`.
   Ask before adding anything else. The UI has no build step, and browser libraries are vendored under `web/vendor/`.
7. **Keep the installer idempotent.** Re-running it is the upgrade path, and it must keep `/etc/procyon/procyon.env`.
   The ISO's first boot runs the latest release's copy too, so it must also work unattended on a fresh Debian. The ISO
   install test only runs automatically for `iso/` changes: run the ISO workflow by hand when you change `install.sh`.
   New state files in the Procyon state folder are included in configuration backups automatically; add
   transient ones to `excluded` in `internal/configbackup/archive.go`.
8. Add or adjust tests in `internal/*/..._test.go` for logic changes, and in `e2e/` for UI flows
   ([docs/TESTING.md](docs/TESTING.md)). A new page is covered by `e2e/pages.spec.mjs` as soon as it's in the menu.
9. **Every feature PR updates the docs and screenshots in the same PR.** That means the feature's `docs/<MODULE>.md`
   (create it for a new module, and link it from README's feature list and Docs section), README when what users see
   changes, `docs/HANDOFF.md` (one line under "On main, not yet released", and next actions), the
   feature's row in `docs/TESTING.md` (how it was tested), and `docs/ROADMAP.md` when an item is done. Retake the
   screenshots in `docs/screenshots/` that the change affects, and add one for a new page (see "Retaking screenshots"
   in docs/SCREENSHOTS.md, and add new ones to its table). A PR that changes behavior without updating the docs is not finished.
10. **Every feature exposes AI tools.** The assistant (`internal/ai`, see [docs/AI.md](docs/AI.md)) can only use what is
    registered with it. When you add a module, implement `AITools() []ai.Tool` on it (main.go collects them
    automatically). Expose read-only lookups freely; set `Confirm: true` on anything that changes state so the user
    approves each call. Validate tool input like any other API input, and keep outputs small (tail long logs).

## Modules

New features are modules, so they don't collide with each other:
- **Go:** a package under `internal/<module>/` implementing `server.Module` (`Routes(mux, authed)`), with API paths under `/api/<module>/`,
  wired into `Modules:` in `cmd/procyon/main.go`.
- **Web:** `web/<module>.js` registers on `window.Procyon` (`pages`, `nav`, `appActions`, `dashboardSections`, `appFormSections`, `settingsSections`).
  Give your `nav` entry an `order` (lower is higher in the menu; existing ones use 10 to 70) so the menu stays stable.
  The server lists every `web/*.js` except `app.js` in `/api/status`, and `app.js` loads them, so you never need to edit `index.html`.

## Conventions

- `docs/HANDOFF.md` stays short: status and next steps only. When a release goes out, its lines move to `docs/HISTORY.md`.
- Go: standard library first, `gofmt`, small packages, errors returned not logged.
- Containers are labeled `io.procyon.app=<name>`. The compose project is `procyon-<name>`, and the container name is `<name>`.
- Template placeholders: `{{APPDATA}}` and `{{TZ}}` are filled in by `store.Fill` (in `GET /api/templates` and imports).
- Stack apps (`App.Compose` set) are raw compose. Procyon pins `name: procyon-<app>` and labels every service.
- Pages must work on a phone: check them at 390 × 844 as well as on a desktop, with no sideways scrolling (see docs/MOBILE.md).
- Store templates: add `store/apps/<name>.json`, then run `go run ./cmd/storegen` (CI runs `-check`).
- Plugins in `plugins/`: after editing, run `go test ./internal/plugins -run TestRepoIndex -update` to refresh hashes.
- Events users should hear about (failures, things that need action) go to Monitoring's event log with
  `Notify(level, kind, subject, text)`; that is also how they become notifications (docs/NOTIFICATIONS.md). Don't call `internal/notify` directly.
- Use `Procyon.onLogin` hooks for anything that must wait for a session; plugin scripts load there, and the menu is rebuilt after.
