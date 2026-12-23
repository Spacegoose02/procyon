# UPS

The **UPS** page watches a battery backup and shuts the server down safely before the battery runs out, like
Unraid's UPS settings. Battery, runtime and load show on the page, on the dashboard and in Monitoring, and power
events go to the Monitoring event log and alerts, and out through [Notifications](NOTIFICATIONS.md). Backend: `internal/ups`. UI: `web/ups.js`.

![UPS](screenshots/34-ups.png)

## Connecting a UPS

| Connection | How Procyon reads it |
|---|---|
| **USB, plugged into this server** | Procyon lists UPS-like USB devices (by vendor id: APC, CyberPower, Eaton/MGE, Tripp Lite, Belkin, Liebert, Powercom, Megatec and others, or "UPS" in the product name) and picks the NUT driver that usually fits. On Save it installs NUT if needed (`apt install nut-server nut-client`), writes `/etc/nut`, starts the driver and `upsd` on 127.0.0.1, and reads the UPS from there. |
| **NUT server on the network** | Another machine runs NUT (a Synology or QNAP NAS, a Raspberry Pi, Unraid's NUT plugin, another Procyon box). Procyon speaks the NUT protocol on port 3493 directly, so nothing is installed. The UPS name may be left blank to use the first one the server lists. User and password are optional for reading. |
| **apcupsd on the network** | A machine runs apcupsd with its network server on (`NETSERVER on`, `NISIP 0.0.0.0`). Procyon speaks the NIS protocol on port 3551 directly, like `apcaccess`. |

**Test connection** reads the UPS once with the settings on screen, without saving. For a NUT server it also lists
the UPS names on that server.

### Sharing a USB UPS with other machines

Tick **Share this UPS with other machines** and set a user name and password. `upsd` then listens on every address
(port 3493), and other machines can monitor it as NUT secondaries with UPS name `ups`. Synology, for example,
expects user `monuser`, password `secret` and UPS name `ups`.

### Files Procyon writes for a USB UPS

`/etc/nut/nut.conf`, `ups.conf`, `upsd.conf`, `upsd.users` and `upsmon.conf`, each starting with a "Written by SGIU
Procyon" line. A file that was there before and didn't have that line is copied to `<file>.procyon-bak` once.
`nut-monitor` (upsmon) is disabled, because Procyon makes the shutdown decision itself. Switching away from USB sets
`MODE=none` and stops `nut-server`, and only if Procyon wrote `nut.conf`. After a configuration restore or a
reinstall, Procyon writes the NUT files again at start.

The UPS is called `ups` in NUT, so `upsc ups@localhost` works from the terminal.

## Shutdown rules

While the UPS is on battery, the server shuts down when any of these is reached. 0 turns a limit off.

| Rule | Default |
|---|---|
| Battery charge below | 10% |
| Runtime left below | 5 min |
| Time on battery | off |

These always count while automatic shutdown is on:
- The UPS's own **low battery** signal (`LB`).
- A **forced shutdown** (`FSD`) from the NUT server, for example when the server's own primary is going down.
- **Lost contact while on battery:** if the UPS was on battery and can't be read for 2 minutes, the UPS server is
  most likely going down with it, so Procyon shuts down too (as NUT's upsmon does).

Before powering off, Procyon:
1. shuts down running VMs (`virsh shutdown`, when libvirt is installed) and forces off any still running after the
   VM timeout (default 90 seconds),
2. stops every running container (`docker stop -t <container timeout>`, default 30 seconds),
3. stops Samba (`smbd`, `nmbd`) and unmounts the storage pool at `/mnt/user`, then runs `sync`,
4. saves the event log, waits up to 10 seconds for notifications to go out, and runs `systemctl poweroff`.

When the server is back, Procyon starts the containers it stopped again. Docker wouldn't do that by itself: an
`unless-stopped` container that was stopped with `docker stop` stays off at the next boot. Only containers that were
running and have a restart policy are started, so apps you had stopped yourself stay stopped. The list is kept in
`/var/lib/procyon/ups/stopped.json` until then, and Procyon waits up to 5 minutes for Docker.

Once it starts, the shutdown finishes even if power comes back. Each step shows on the UPS page.

Procyon doesn't tell the UPS to cut its own output after the shutdown, so if power returns before the battery runs
out, the server stays off until you power it on (or set "restore on AC power loss" to on in the BIOS and let the UPS
run out).

## Status, history and alerts

The UPS is read every 5 seconds. The page shows status, battery charge and voltage, runtime left, load (and watts,
reported or worked out from the nominal power), input and output voltage, and the model. Battery and load history
is kept like Monitoring's: the last hour at 10 seconds, 24 hours at 5 minutes and 30 days at 1 hour, in
`/var/lib/procyon/ups/history.json.gz` (left out of configuration backups).

When a UPS is set up, the dashboard shows its status, battery and load, and Monitoring → Resources has a
**UPS battery and load** chart.

![On battery](screenshots/35-ups-on-battery.png)

Events (Monitoring → Events, and **Power events** on the UPS page) and alerts (shown with the other alerts on the
dashboard and in Monitoring until resolved):

| Event | Level | Alert while it lasts |
|---|---|---|
| Power lost, running on battery | warning | yes |
| Power restored after N on battery | info | |
| UPS battery is low (`LB`) | warning | yes |
| UPS says its battery needs replacing (`RB`) | warning | yes |
| UPS is overloaded (`OVER`) | warning | yes |
| UPS is on bypass (`BYPASS`) | warning | yes |
| Lost contact with the UPS (after 30 seconds) / contact restored | warning / info | yes |
| Shutting the server down because ..., each failed step, powering off | error | |

## API

All routes need a session. Writes need the `X-Procyon: 1` header.

| Route | What |
|---|---|
| `GET /api/ups` | Settings (passwords shown as `********`), latest status, summary, last error, on-battery time, shutdown progress, driver list |
| `PUT /api/ups` | Save settings (validated). Sending `********` back keeps a saved password. A USB UPS is configured in NUT here |
| `POST /api/ups/test` | Read the UPS once with unsaved settings. Returns the status and, for NUT, the UPS names on the server |
| `GET /api/ups/usb` | UPS-like USB devices with vendor and product id and the suggested driver |
| `GET /api/ups/history?range=hour\|day\|month` | Battery, load, runtime, input voltage and share of time on battery |

Settings are in `/var/lib/procyon/ups/settings.json` (mode 600) and are part of configuration backups.

## AI tools

| Tool | What |
|---|---|
| `ups_status` | Read-only. Connection, status, charge, runtime, load, voltages, warnings, shutdown rules, lowest charge and minutes on battery in the last 24 hours, and USB UPS devices when none is set up |
| `ups_set_rules` | Asks first. Change the shutdown rules and timeouts |

## Development

`PROCYON_NUT_DIR` and `PROCYON_USB_ROOT` point `/etc/nut` and `/sys/bus/usb/devices` elsewhere. To try the page
without a UPS, run any NUT server (or a fake that answers `LIST UPS` and `LIST VAR ups`) and pick
**NUT server on the network** with address 127.0.0.1. Don't do this on a machine you mind powering off: a fake that
reports `OB LB` shuts it down.

## Not yet verified

The protocol clients, rules and shutdown sequence are unit-tested with fake NUT and apcupsd servers, and the page was
tried against a fake NUT server. Starting apps again after a shutdown is tested against real Docker, with a restart
of the Docker daemon standing in for the reboot (`TestResumeRealDocker`). Not yet tried with a real USB UPS, a real Synology NUT server or a real apcupsd.
