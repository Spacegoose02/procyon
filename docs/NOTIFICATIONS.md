# Notifications

Procyon can tell you when something needs attention, on your phone, by email, in Discord or through any webhook:
a backup failed, a disk is failing its S.M.A.R.T. checks, the power went out, an app crashed or ran out of memory, a
threshold alert fired, or a new Procyon release is out. Set it up in **Settings → Notifications**.
Backend: `internal/notify`. UI: `web/notify.js`.

![Notifications](screenshots/46-notifications.png)

## Channels

A channel is one place notifications go. Add as many as you like (up to 20), each with its own filter.

| Type | What you enter | Notes |
|---|---|---|
| **ntfy** | Server (default `https://ntfy.sh`), topic, optional access token | Install the ntfy app and subscribe to the topic. Procyon suggests a random topic, because anyone who knows a topic on ntfy.sh can read it. Self-hosted ntfy works too (install it from the App Store and use a token). Warnings are sent as high priority and errors as urgent. |
| **Email** | SMTP server, port, security (STARTTLS, TLS or none), user name, password, From, To | Gmail and Outlook need an app password. Certificates are always checked. Without encryption a password is only sent to this server itself (a local relay). |
| **Discord** | The webhook URL (Server Settings → Integrations → Webhooks) | Only `discord.com` webhook URLs are accepted. Messages are embeds coloured by level, and they never ping anyone (`allowed_mentions` is empty), even if an event's text has `@everyone` in it. |
| **Webhook** | A URL, optional signing secret | Procyon POSTs JSON (below). Works with Home Assistant, Gotify via a bridge, n8n, Node-RED and similar. |

![Add a channel](screenshots/47-notification-channel.png)

Each channel picks:

- **Send:** *Problems* (warnings and errors, the default), *Errors only*, or *Everything*, which adds recoveries,
  finished backups, updates and "Procyon started".
- **About:** which kinds of events. With every box ticked the channel also gets kinds added later by new features.

**Send test** in the dialog (or **Test** on the list) sends a test message right away and shows the service's answer
if it fails. The list shows when each channel last sent, its last error, and how many messages were held back by the
hourly limit. **Recent deliveries** lists the last 50 attempts.

## What gets sent

Every event in Monitoring's event log is offered to the channels, except containers starting and stopping cleanly.

| Kind | Events | Level |
|---|---|---|
| `alert` | A threshold alert fires (CPU, memory, disk space, GPU, a container), and resolves | warning, info |
| `container` | An app exits with a non-zero code or turns unhealthy; runs out of memory | warning; error |
| `backup` | A backup or restore fails; finishes with warnings; finishes (with new files and size); is canceled | error; warning; info |
| `storage` | A disk starts failing S.M.A.R.T. checks, gets new warnings (such as more reallocated sectors), or passes again; a parity sync, scrub, disk rebuild or the mover fails, is skipped (for example because a pool disk is missing) or finishes | error, warning, info |
| `ups` | On battery, power restored, low or worn-out battery, overload, lost contact, shutting down on battery | see [UPS](UPS.md) |
| `update` | A new Procyon release is out (checked every 12 hours, reported once per release) | info |
| `system` | Procyon started | info |
| `script` | `procyon notify` from a User Script or cron job | as given |
| `assistant` | The assistant sent you a message (`notify_send`, which you approve) | as given |
| `agent` | An access token was created or revoked, or an outside AI agent changed something (see [MCP](MCP.md)) | info |

Disk health is checked every 30 minutes without waking spun-down disks. What was last reported for each disk is kept
in `storage-health.json`, so a restart doesn't report the same warning again.

### Limits

- A repeat of the same event (same kind, subject and text) within **15 minutes** is skipped, so an app in a crash
  loop sends one message, not hundreds.
- Each channel sends at most **30 messages an hour**. More are dropped and counted on the channel.
- A failed delivery is retried after 30 seconds and again after 2 minutes.
- Before a shutdown on UPS battery, Procyon waits up to 10 seconds for queued notifications to go out.

## From scripts

```bash
procyon notify "Nightly sync finished"
procyon notify -level warn -title "Disk check" "sdb has 8 reallocated sectors"
```

`-level` is `info`, `warn` or `err` (default `info`); the kind is `script`. It reads the channels from the state folder
(`-data`, default `/var/lib/procyon`) and sends directly, so it needs root (User Scripts run as root) and works while
the service is stopped. The dedupe and hourly limits don't apply. It exits 1 if any channel failed.

## Webhook format

```http
POST /your/path HTTP/1.1
Content-Type: application/json
User-Agent: SGIU-Procyon/v0.2.2
X-Procyon-Event: backup
X-Procyon-Signature: sha256=5d1f…   (only with a signing secret)

{"server":"nas","level":"err","kind":"backup","subject":"Photos","title":"Backup: Photos",
 "text":"Backup Photos failed: repository is locked","time":"2026-12-09T04:10:05Z"}
```

The signature is the hex HMAC-SHA256 of the raw body with the signing secret as key. Compare it in constant time
before trusting the request.

## For module authors: sending a notification

Don't call `internal/notify`. Log an event to Monitoring and it becomes a notification:

```go
// In your module, take an interface (monitor.Module implements it):
type EventLog interface{ Notify(level, kind, subject, text string) }

m.Events.Notify("err", "backup", job.Name, "Backup "+job.Name+" failed: "+err.Error())
```

- `level` is `info`, `warn` or `err`. Use `warn` or `err` only for things the user should act on: channels default
  to warnings and errors.
- `kind` is a short lowercase word (`[a-z0-9-]`). Reuse a kind from the table above, or add a new one and add it to
  `notify.Kinds` so it gets a checkbox. Channels with every box ticked get new kinds automatically.
- `subject` is what it's about (an app, disk or job name). It goes in the title and is part of the dedupe key.
- `text` is a full sentence that makes sense on a lock screen. Don't put secrets in it.
- Wire it in `cmd/procyon/main.go` with `yourModule.Events = mon` before starting its goroutines.

The event shows in Monitoring's event log and goes to every channel that wants its level and kind.

## Settings and secrets

Channels are saved in `/var/lib/procyon/notify/settings.json` (mode 0600, folder 0700) and are included in
configuration backups. The API and the assistant never return tokens, passwords, signing secrets or Discord webhook
URLs: they come back as `••••••••`, and sending that value back keeps the saved one. A masked value is only filled in
from the saved channel with the same id and type. Error messages never include a webhook URL.

## API

All routes need a session. Writes need the `X-Procyon: 1` header.

| Route | What |
|---|---|
| `GET /api/notify/settings` | Channels (secrets masked), per-channel status, recent deliveries, the kinds and the limits |
| `PUT /api/notify/settings` | Replace the channels: `{"channels": [...]}`. Validated: type, URL scheme (http/https, no user info), Discord host, topic, ports, email addresses, no line breaks |
| `POST /api/notify/test` | Send a test to the channel in the body (saved or not) and return the error, if any |

## AI tools

| Tool | What | Approval |
|---|---|---|
| `notify_channels` | Channels (no secrets), status, last errors and recent deliveries | no |
| `notify_test` | Send a test to one channel | yes |
| `notify_send` | Send the user a message through their channels | yes |

So "why didn't I get a notification about last night's backup?" calls `notify_channels` and then `backups_list`.
