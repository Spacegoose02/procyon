# Monitoring

The **Monitoring** page shows how busy the server is now and over time: CPU, memory, network, disk I/O,
disk space, GPUs, and what each container uses. It also keeps an event log and raises threshold alerts.
Backend: `internal/monitor`. UI: `web/monitor.js`.

![Monitoring](screenshots/11-monitoring.png)

## What is collected

Every 10 seconds Procyon takes one sample:

| Value | Source |
|---|---|
| CPU % and load | `/proc/stat`, `/proc/loadavg` |
| Memory used (total minus available) | `/proc/meminfo` |
| Network received / sent | `/proc/net/dev`, physical interfaces only (those with a `/sys/class/net/<if>/device`, plus bonds), so container and bridge traffic isn't counted twice |
| Disk read / write | `/proc/diskstats`, whole disks only (no partitions, loop, RAM or device-mapper devices) |
| Disk space | `statfs` on every mounted data filesystem in `/proc/mounts` (ext4, xfs, btrfs, zfs, mergerfs, NFS, SMB, ...) and the app data root, one entry per filesystem |
| NVIDIA GPUs | `nvidia-smi --query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu` |
| AMD GPUs | amdgpu sysfs: `gpu_busy_percent`, `mem_info_vram_*`, hwmon `temp1_input` |
| Containers | `docker stats --no-stream`: CPU (percent of one core), memory, and network (turned into rates) for every running container on the host |

Intel iGPUs have no utilization counter without `intel_gpu_top`, so they aren't charted yet.

## History

History is three ring buffers. Older tiers average the samples into buckets:

| Range | Resolution | Points |
|---|---|---|
| Last hour (`hour`) | 10 seconds | 360 |
| 24 hours (`day`) | 5 minutes | 288 |
| 30 days (`month`) | 1 hour | 720 |

Container CPU and memory are averaged over the time the container was running. Container network rates are
averaged over the whole bucket, so `rate x step` adds up to the real bytes moved. Charts break the line where
Procyon was not running rather than drawing across the gap.

The history is written to `/var/lib/procyon/monitor/history.json.gz` every 5 minutes and read back at start,
so a restart loses at most 5 minutes. It is a few hundred KB. No database is needed.

## Events

`/var/lib/procyon/monitor/events.json.gz` keeps the last 1,000 events:

- Alerts firing (warning) and resolving (info)
- Containers starting, stopping, exiting with a non-zero code (warning), running out of memory (error; see
  [LIMITS](LIMITS.md) for memory limits) and turning unhealthy (warning), from `docker events`
- Procyon starting
- Backups and restores finishing, failing or finishing with warnings (see [BACKUPS](BACKUPS.md))
- Disk health changes from S.M.A.R.T., and parity sync, scrub and mover results (see [STORAGE](STORAGE.md))
- A new Procyon release being available
- UPS events: power lost and restored, low or worn-out battery, overload, lost contact, and a shutdown on battery
  (see [UPS](UPS.md))

Every new event except containers starting and stopping cleanly is offered to the notification channels, which pick
the levels and kinds they want. Other modules log events with `monitor.Module.Notify(level, kind, subject, text)`;
see [NOTIFICATIONS](NOTIFICATIONS.md#for-module-authors-sending-a-notification).

## Alerts

A rule fires when a value stays above its threshold for the given number of minutes, and resolves when it
drops back. Rules live in `/var/lib/procyon/monitor/alerts.json` and are edited on the Alerts tab.

| Metric | Threshold unit | Target |
|---|---|---|
| `cpu` | % | whole server |
| `memory` | % | whole server |
| `disk` | % used | mount path, blank = every filesystem |
| `gpu` | % utilization | every GPU |
| `gpu_temp` | °C | every GPU |
| `container_cpu` | % of one core | container name, blank = every container |
| `container_memory` | MB | container name, blank = every container |

Other modules can raise alerts too: the UPS raises one while the server is on battery, the battery is low or
worn out, the UPS is overloaded or can't be reached. These show with the rule alerts and aren't edited here.
A UPS battery and load chart joins the Resources tab when a UPS is set up.

Defaults: CPU above 90% for 5 minutes, memory above 90% for 5 minutes, any disk above 90%, GPU above 85°C for
5 minutes. Firing alerts show at the top of the Monitoring page and on the dashboard, and go out through
[Notifications](NOTIFICATIONS.md) (ntfy, email, Discord, webhooks) if you set any up.

## API

All routes need a session. Writes need the `X-Procyon: 1` header.

| Route | What |
|---|---|
| `GET /api/monitor/now` | Latest sample (with per-container values), disks, firing alerts, docker error if any |
| `GET /api/monitor/history?range=hour\|day\|month` | Samples (host values only) plus per-container average CPU, peak CPU, average memory, bytes sent and received over the range |
| `GET /api/monitor/events?limit=200&level=warn` | Events, newest first. `level` is the minimum level |
| `GET /api/monitor/alerts` | Rules, firing alerts and the metric list with units |
| `PUT /api/monitor/alerts` | Replace the rules (JSON array). Validated: known metric, id `[a-z0-9-]`, sane threshold and minutes |

## AI tools

All read-only:

| Tool | What |
|---|---|
| `monitor_now` | Current CPU, memory, network, disk I/O, disk space, GPUs, top 10 containers by CPU and by memory, firing alerts |
| `monitor_history` | Average and peak (with time) of each host value over `hour`, `day` or `month`, GPU averages, and the busiest containers by CPU, memory and network |
| `monitor_events` | The event log, filtered by level and age |
| `monitor_alerts` | Alert rules and firing alerts |

So "what's using my CPU?" calls `monitor_now`, and "what was slow last night?" calls `monitor_history` with
`range: day` and then `monitor_events`.
