# CPU and memory limits

A limit keeps one app from slowing down or crashing the rest of the server. Set it in the **Resource limits** section
when you install an app, or later with **Edit** on its card. Leave a box empty for no limit, which is the default.
Backend: `internal/apps/limits.go`. UI: `web/limits.js`.

![Resource limits](screenshots/130-limits.png)

- **CPUs** is the number of cores the app may use: `1.5` is one and a half. An app that wants more runs slower.
- **Memory** is a hard ceiling. When an app goes over it, Linux kills a process in the container, usually the app
  itself. Docker then starts the app again unless its **Restart** setting says not to. The event shows in
  [Monitoring](MONITORING.md#events) as "ran out of memory and was killed", and goes out as a notification.

When you edit a running app, the form shows what it uses right now. Before you pick a memory limit, look at its use
over a day or a month on the Monitoring page and leave room above the peak.

**Apply** recreates the container, so the app is down for a moment. If Docker refuses the new limit, for example more
CPUs than the server has, the previous settings are put back.

## Apps with several containers

Each service has its own limits, because a database and a web server need different amounts.

![Limits per service](screenshots/131-limits-services.png)

The list follows the compose text above it. A limit already written there shows as `256 MB (compose)` and stays in
force until you type another one. A limit set here replaces the one in the text for that service; the text itself
isn't changed.

## Good to know

- **Swap:** if the server has swap, Docker lets a container use as much swap as its memory limit on top of it. Set
  `memswap_limit` in the compose text to change that.
- **Raspberry Pi and some other boards** turn memory limits off in the kernel. Docker then ignores the memory limit.
  `docker info` says "No memory limit support" when that is the case.
- **Imports:** a compose file's `cpus`, `mem_limit` or `deploy.resources.limits` fill in the form. The CasaOS migration
  drops a memory limit of 90% of the server's memory or more, because CasaOS adds one to apps you never limited.

## For developers

In `app.json`:

```json
{ "limits": {"cpus": 1.5, "memoryMiB": 512} }
{ "serviceLimits": {"db": {"cpus": 1, "memoryMiB": 2048}} }
```

`limits` is for one container and `serviceLimits` for a multi-container app, by service name. Zero or missing means no
limit. CPUs must be at least 0.01 and memory at least 6 MiB (Docker's minimums). Limits for services that are no longer
in the compose text are dropped on save.

They are rendered as `cpus` and `mem_limit`. If a service in a multi-container app has a `deploy.resources.limits`
block, they go in there instead, because Compose rejects a service that has both.

| Route | What |
|---|---|
| `POST /api/compose/services` | `{"compose": "..."}` returns the services with their image and the limits in the text. Saves nothing |

The assistant reads limits with `get_app` and changes them with `app_set_limits` (`name`, `service` for a
multi-container app, `cpus`, `memory_mib`; `0` removes a limit), which asks for approval first.
