# Logs

The **Logs** page shows the server's logs and every container's logs in one place, with search,
level filters, a live tail and download. Backend: `internal/logs`. UI: `web/logs.js`.

![Logs](screenshots/09-logs.png)

## Sources

| Source | What it reads |
|---|---|
| `problems` | Overview (UI only): failed services, journal warnings and errors, containers that crashed, keep restarting or logged errors |
| `system` | The whole systemd journal (`journalctl`) |
| `kernel` | `journalctl -k`, falling back to `dmesg` when there is no journal |
| `procyon` | Procyon's own log: `journalctl -u procyon` under systemd, otherwise an in-memory buffer of the last 2,000 lines |
| `unit:<name>` | One systemd service, e.g. `unit:ssh.service` |
| `container:<name>` | One container (`docker logs`), any container on the host, not only Procyon apps |
| `containers` | Every container, merged by time, with the container name on each line |

Source names are validated before anything runs, and commands use argument lists (the container name
goes after `--`). Everything in this module is read-only.

Levels come from the journal priority where there is one (0–3 error, 4 warning). Container lines have
no level, so they are classified from their text (`error`, `fatal`, `panic`, `traceback`, `failed` → error;
`warn`, `deprecated`, `timeout` → warning). ANSI colours from TTY containers are stripped.

Set `PROCYON_UNIT` if Procyon's systemd unit isn't called `procyon`.

## API

All `GET`, so they work with plain links and `EventSource`. Query parameters: `source`, `lines`
(default 500, max 5,000; download max 50,000), `since` (`15m`, `1h`, `24h`, `7d`), `level` (`warn` = warnings
and errors, `err`), `q` (case-insensitive text).

| Path | Notes |
|---|---|
| `/api/logs/sources` | `{containers:[{name,state,status,image,app}], units:[{name,active,sub,description}]}` |
| `/api/logs/read` | `{source, lines:[{time,source,level,text}]}`, oldest first |
| `/api/logs/stream` | Server-Sent Events: one JSON line per `data:`; `event: end` when the source stops, `event: error` if it can't start. New lines only, so read first |
| `/api/logs/download` | Plain text attachment `procyon-<source>-<time>.log` |
| `/api/logs/problems?since=1h` | The Problems overview as JSON |

## AI assistant tools

`(*logs.Module).AITools()` (an `ai.ToolProvider`) exposes three read-only tools (no confirmation needed). Output is capped at
about 12 KB, keeping the newest lines.

- `logs_sources`: containers with state, failed and other systemd services.
- `logs_read`: `{source, lines ≤ 500, since, level, grep}` → plain text.
- `logs_problems`: `{since}` → a text summary to start from when the user asks "what's wrong?".

The UI also has a hook for other modules to add toolbar buttons (for example "Explain with AI"):

```js
Procyon.logsActions.push((source, getText) => h("button", { class: "btn", onclick: () => ask(getText()) }, "Explain"));
```

![Problems](screenshots/19-logs-problems.png)
