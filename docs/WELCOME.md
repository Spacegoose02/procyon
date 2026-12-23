# Welcome wizard

A new server shows a short wizard right after the admin password is set (the first screen asks for the
[setup code](SECURITY.md#the-setup-code) the installer printed, then the password). It covers the choices people otherwise
hunt for in Settings, in six steps. Every step is optional, **Skip setup** at the top skips the whole thing, and
**Settings → Welcome wizard → Run the wizard** brings it back later.

| Step | What it does |
|---|---|
| Server | Server name (host name) and timezone. The timezone list comes from the browser, with a one-click "use this device's timezone". |
| Network | The server's IPv4 addresses and whether each is DHCP or static, the router (default gateway), and checks that DNS, Docker Hub and ghcr.io answer. A DHCP address gets a tip to reserve it in the router. |
| Storage | Lists the disks (the system disk is marked), then: use the system disk for now, keep app data on the pool (when a pool is mounted), or set up data disks next, which opens Storage when the wizard ends. Also sets the default app data folder. |
| Assistant | Off, a local model (Ollama URL) or Claude (API key), with **Test connection**. Same settings as Settings → AI assistant. |
| Apps | The Procyon Community apps as a checklist. Picked apps are installed with their template defaults. |
| Done | Installs the picked apps one at a time and shows each result. Failed apps can be retried from the App Store. |

![Server step](screenshots/50-welcome-server.png)

| | |
|---|---|
| ![Network](screenshots/51-welcome-network.png) | ![Storage](screenshots/52-welcome-storage.png) |
| ![Assistant](screenshots/53-welcome-assistant.png) | ![Apps](screenshots/54-welcome-apps.png) |

## Who sees it

- **A fresh install** (no password yet when Procyon starts) gets the wizard after the password is set.
- **An existing server** that upgrades to a version with the wizard does not: it already has a password, so the
  wizard is marked done on the first start.
- **A server set up from a configuration backup** (the "Restore a configuration backup" link on the password
  screen) does not either. A restore that happens after the wizard became pending finishes it.

The state is `firstrun.json` in the Procyon state folder and is part of configuration backups.

## What it changes on the server

- **Server name:** `hostnamectl set-hostname <name>`, and the `127.0.1.1` line in `/etc/hosts` is pointed at the new
  name (the Debian installer's layout), so `sudo` and local lookups keep working. Names are one DNS label: letters,
  digits and hyphens, up to 63 characters. Nothing runs if the name is unchanged.
- **Timezone:** `timedatectl set-timezone <zone>` after checking the name against `/usr/share/zoneinfo`, and Procyon's
  own timezone setting, which fills `{{TZ}}` in templates.
- **App data folder:** Procyon's default app data folder (Settings → General).

Changing the IP address is not part of the wizard, because a wrong value cuts the browser off. Reserve the address
in the router instead.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/firstrun` | `{pending, hostname, timezone, appDataRoot}` |
| GET | `/api/firstrun/network` | Interfaces, gateway and reachability checks (takes up to 8 seconds) |
| PUT | `/api/firstrun/system` | `{hostname, timezone, appDataRoot}`; empty fields are left alone, everything is validated before anything runs |
| POST | `/api/firstrun/done` | `{skipped}` marks the wizard done |
| POST | `/api/firstrun/reopen` | Makes it pending again |

The web UI opens the wizard from a `Procyon.onLogin` hook (see `web/app.js`), which modules can use to run code once
the shell shows.

## AI tools

| Tool | Confirm | |
|---|---|---|
| `setup_network_check` | no | Addresses, DHCP or static, gateway, DNS and registry reachability |
| `setup_set_server_name` | yes | Rename the server |
| `setup_set_timezone` | yes | Set the timezone |
| `setup_open_wizard` | no | Open the wizard in the browser |
