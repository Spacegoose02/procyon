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
internal/store/       built-in app templates (templates/*.json, embedded)
internal/ai/          AI assistant: tool registry, Ollama and Claude providers, approval loop
internal/upgrade/     GitHub Releases check, download, checksum verification, binary swap
internal/server/      HTTP routes, auth middleware, /proc readers
web/                  static UI (index.html, app.js, style.css), embedded with go:embed
scripts/install.sh    installer and upgrader (Debian/Ubuntu, systemd)
docs/                 architecture, templates, roadmap, handoff, screenshots
```

## Commands

```bash
make test                 # go vet ./... && go test ./...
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
6. **Keep dependencies minimal.** The only Go dependencies are `yaml.v3` and `x/crypto/bcrypt`. The UI has no build step.
7. **Keep the installer idempotent.** Re-running it is the upgrade path, and it must keep `/etc/procyon/procyon.env`.
8. Add or adjust tests in `internal/*/..._test.go` for logic changes, and update the docs when behavior changes.
9. Retake the screenshots in `docs/screenshots/` when the UI changes visibly (see docs/HANDOFF.md).
10. **Every feature exposes AI tools.** The assistant (`internal/ai`, see [docs/AI.md](docs/AI.md)) can only use what is
    registered with it. When you add a module, implement `AITools() []ai.Tool` on it (main.go collects them
    automatically). Expose read-only lookups freely; set `Confirm: true` on anything that changes state so the user
    approves each call. Validate tool input like any other API input, and keep outputs small (tail long logs).

## Conventions

- Go: standard library first, `gofmt`, small packages, errors returned not logged.
- Containers are labeled `io.procyon.app=<name>`. The compose project is `procyon-<name>`, and the container name is `<name>`.
- Template placeholders: `{{APPDATA}}` and `{{TZ}}` are filled in by `GET /api/templates`.
