# Retaking screenshots

Screenshots live in `docs/screenshots/`, numbered by page. Retake the ones a change affects.

1. Start Docker, then `rm -rf .dev && make run VERSION=vX.Y.Z` (the version shows in the sidebar).
2. Set a password with `POST /api/setup` (`setupCode` comes from `./bin/procyon setup-code -data .dev/data`). Then, through the API, install a single-container app, a multi-container
   app and an app with a data folder, and create one custom network, so the pages have content.
3. To show every store source offline, copy the source zips into `.dev/data/store-cache/` under their cache names.
4. Capture with Playwright and headless Chromium at a 1360×860 viewport. Use full-page captures for the install form,
   the multi-container form and Settings.

| File | Page |
|---|---|
| 01, 135 | first-run setup with the setup code, on a desktop and on a phone (a fresh `.dev`, before step 2) |
| 02–06 | dashboard, App Store, install form, multi-container form, import |
| 07–14 | terminal, files, logs, networks, shares, assistant, migrate, settings |
| 15–20 | widgets, add widget, app network section, file editor, logs Problems, share access |
| 21–22 | reverse proxy, add a hostname |
| 23–27 | users, edit user, two-factor setup, recovery codes, sign-in with a code |
| 28–33 | VMs, VM console, create VM, VM passthrough and pinning, ISO library, system devices |
| 34–35 | UPS page, dashboard on battery (seed `.dev/data/ups/history.json.gz` and run a fake NUT server, see [UPS](UPS.md#development)) |
| 36–39 | Remote access (Tailscale connected, WireGuard with peers), Tailscale login link, WireGuard QR code, add a device. Run the dev server with stub `tailscale`, `wg`, `ip` and `iptables` first on `PATH` (see [REMOTE](REMOTE.md#development)) |
| 40–42 | User Scripts list, script editor, live script output |
| 50–55 `welcome-*` | welcome wizard: server, network, storage, assistant, apps, done (log in on a fresh `.dev` and the wizard opens) |
| 43–45 | Plugins (installed), plugin review before install, Quick Links plugin on the dashboard |
| 61–62 | Doctor (with the Snoozed and ignored section open), Doctor on a phone, full page with Remind me later open (install an app, stop it with `docker kill -s SIGSEGV <name>` and set `"restart":"no"` so it shows a Fix; nginx ignores that signal, so mounting a broken config over `/etc/nginx/conf.d` also works). Snooze one finding with `POST /api/doctor/dismiss` |
| 107–112 | Apps header with Start all, Stop all and Update all (scrolled to Apps), Start all running and finished (one app made to fail), Stop all confirm, Update all running, the Apps header on a phone. Seven apps where `immich` names `postgres` and `homeassistant` names `mosquitto` in their environment; a fake `docker` on `PATH` with a 1.2 s delay per start or stop, and `/api/updates` stubbed in Playwright for 111 |
| 113–114 | Baxter in the Assistant chat: thinking, asking for approval, worried after a failed tool and dizzy on an error (a 2×2 sheet cropped from four captures), and a phone chat (390×844, cropped to 780 wide). Stub `POST /api/ai/chat` in Playwright (never answer for thinking; 502 for the error) and seed `procyon.ai.chat` in sessionStorage. 12 is the approval state |
| 115 | Networks → Web UI port with Change open (element capture of the Server network section). Write `/etc/procyon/procyon.env` with `PROCYON_LISTEN=:8080` and run the dev server on `:8080`; to show a LAN address in the hint, point Chromium at the server with `--proxy-server=http://127.0.0.1:8080` and open `http://192.168.1.10:8080`. 12 shows the port too |
| 116–117 | Shares folder picker (Browse… in Add share) on a desktop and on a phone. `/api/shares` and `/api/files/places` stubbed in Playwright (three shares, `user`, `disk1`, `disk2` as disks), with real folders under `/mnt/disk1/media`. 11 and 20 use the same stub |
| 121 | A partly running multi-container app on the dashboard: `trailmark` crash looping beside a running `trailmark-ollama` and an exited `trailmark-ollama-pull` beside a running Jellyfin and a crash-looping Sonarr (element capture of `.grid`). `GET /api/apps` stubbed in Playwright |
| 130–134 | Storage → Pool: a missing disk, the Rebuild dialog, a rebuild running, a partial one with Details open, a missing disk on a phone. `GET /api/storage/pool` stubbed in Playwright (three 12 TB data disks with `disk2` missing, one 14 TB parity disk) |
| 118–120 | Storage → Network shares with three remotes (mounted SMB, mounted read-only NFS, an unmounted guest share), Add a network share after Find servers and List shares, and the list on a phone. `GET /api/netmounts`, `/api/netmounts/scan` and `/api/netmounts/browse` stubbed in Playwright. 11 was retaken for the Shares page's new hint |
| 122–125 | Settings → App data (element capture of `#appdata`), the Tidy up preview, Tidy up finished with one group rolled back, and the section on a phone. `/api/appdata`, `/api/appdata/owners`, `/api/appdata/plan` and `/api/appdata/tidy` stubbed in Playwright: `/srv/appdata` with three apps, `/DATA/AppData` with four, Trailmark's data folder owned by root |
| 130–131 | Resource limits in the form: one container (with "Using now"), and per service for a multi-container app (element captures of the section). 04, 05 and 58 show it too |
| 105–106 | Doctor: Remind me later choices (element capture of the first `.doc-list`), the Snoozed and ignored section (element capture of `.doc-hidden`) |
| 46–47 | Settings → Notifications with channels and recent deliveries, the add-channel dialog (email). Element captures of `#notifications` and `.nt-dlg`; see [NOTIFICATIONS](NOTIFICATIONS.md) |
| 66–71 | App Bundles list, media server setup with Review, install in progress, installed with finishing steps, phone, a community bundle (Paperwork) with Review (Docker images present locally; run `smbd` for the share step; for 71, serve `store/` with `python3 -m http.server` and add it as a Procyon source) |
| 60 | Settings → Registry logins |
| 140–142 | Settings → AI agents (element captures of `#agents`): three tokens (one per access level), a new token with the Claude Desktop snippet open, and the section on a phone (make `.topbar` static first, or it lands in the capture). `/api/mcp/tokens` stubbed in Playwright so no real token is shown |
| 48 | App Updates → Image cleanup (element capture of `#image-cleanup`, after an update so it shows a last run) |
| 100–104 | Update dialog: downloading (100, the progress response stubbed in Playwright because a local pull is too quick to catch), health check, finished with old → new, rolled back, and downloading on a phone. Run `registry:2` on port 5000, install an app from `localhost:5000/demo:latest`, and push images labeled `org.opencontainers.image.version` (1.4.2, 1.5.0, then a 1.6.0 whose command exits 1) to that tag before each update |
| 12, 132, 133 | Assistant with three actions to approve, the action log, the Ollama settings (element capture of `#ai-settings`). Point the assistant at a small script that answers `POST /api/chat` like Ollama with the tool calls you want |
| 126–129 | Check for updates: the dashboard dialog, one app with an update (element capture of `.up-dlg`), one app up to date, the dashboard dialog on a phone. Same seven apps as 107 with `GET /api/apps`, `/api/bulk`, `/api/updates`, `POST /api/updates/check` and `.../apps/*/check` stubbed in Playwright (images with `version` and `latest`). 107, 112, 63 and 64 were retaken from the same stubs |
| 63–65 | App Updates page, update badges on the dashboard, App Updates on a phone (install an app whose tag is retagged to an older image, e.g. `docker tag nginx:1.27-alpine nginx:alpine`, then Check now) |
| 73–78 | Dashboard layouts: custom layout, Customize mode, Compact with the top bar, TV mode at 1920×1080, Settings → Dashboard layout (element capture of `#layout`), Customize on a phone. Seed the layout with `PUT /api/layout`, two custom JSON widgets and three apps |
| 91–99 | Baxter: dashboard (worried), celebration, Settings → Fun touches (element capture of `#fun`), error page, welcome wizard first and last step, phone dashboard, alarmed after a crash, the mood sheet (every mood in `Procyon.pipMoods` at 76 px, reduced motion). Seed `.dev/data/fun/state.json` (streak, counts and a celebration from the last minutes) with the server stopped; crash an app with `docker kill -s SIGSEGV <name>` for 98. Celebration shots need `reducedMotion: 'no-preference'` and a capture about 1.5 s after load |
| 71–72 | Help and docs link: Settings with the sidebar link, the phone menu scrolled to the bottom |
| 79–90 | Settings → Appearance (element capture of `#appearance`, Procyon theme), theme editor (Customize Phosphor), dashboards in Phosphor, Wasteland, Reactor, Civil Defense, 8-Bit Arcade, Atomic Age, Modern and Light, the login page in Wasteland, and 8-Bit Arcade on a phone. Serve `store/` with `python3 -m http.server` and add it as the Procyon Community source so Synthwave shows |
| 56–59 `phone-*` | dashboard, open menu, install form and Remote access at 390×844 (deviceScaleFactor 2, `isMobile: true`) |

For the VM screenshots, run the dev server with `PROCYON_VM_SYS`, `PROCYON_VM_ETC` and `PROCYON_VM_DEV` pointing at a
fixture tree (fake PCI devices, IOMMU groups and CPU topology), and a stub `lspci` first on `PATH` for device names.
