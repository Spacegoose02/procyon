# Handoff

_Last updated: 2026-12-23 (v0.6.0, v0.6.1 and v0.6.2 released: setup code, AI agents over MCP with a start and stop token level, Assistant overhaul, disk rebuilds, CPU and memory limits, apps coming back after interruptions, the Claude thinking-block fix, and Ringtail in the store)_

Read [AGENTS.md](../AGENTS.md) first. This file says where things stand and what to do next. Keep it short:

| What | Where |
|---|---|
| What shipped so far | [HISTORY](HISTORY.md) |
| How each feature was tested, and what never ran on real hardware | [TESTING](TESTING.md#what-has-been-tested-and-how) |
| What is planned | [ROADMAP](ROADMAP.md) |
| How to retake screenshots | [SCREENSHOTS](SCREENSHOTS.md) |
| Adding an app to the store | [STORE](STORE.md#adding-an-app-to-procyon-community) |

## Status

**Released:** v0.6.2 (2026-12-23) with `procyon-linux-amd64`, `procyon-linux-arm64`, `install.sh` and
`checksums.txt`. Servers update from **Settings → Updates**, `sudo procyon upgrade`, or by re-running the installer.

**Docs site:** [notes.sgiu.net/procyon](https://notes.sgiu.net/procyon) is built from `docs/` on GitHub (README.md
is its Overview page, and every `docs/*.md` becomes a page). The web UI links to it from the sidebar (**Help and
docs**) and **Settings → Help**; the address is `DOCS_URL` in `web/app.js` (also `Procyon.docsURL` for modules).
New users start at [GETTING-STARTED](GETTING-STARTED.md).

**On main, not yet released** (one line each, newest first):
- Outside agents and the Assistant can list the server's own package updates, and Procyon refreshes apt's lists once a day
  (see [UPDATES](UPDATES.md#updates-for-the-server-itself)).

## Not yet verified

- GPU passthrough on real NVIDIA, Intel or AMD hardware. An NVIDIA server is being set up next.
- VM GPU passthrough (vfio-pci at boot, `update-grub` for the IOMMU) and `scripts/proxmox.sh` on a real Proxmox host.
- The Racky image (`git.sgiu.net/underwood02/racky`), which the sandbox can't reach.
- Migrating a real CasaOS box end to end. A first real run (Big Bear Immich, copied from another server) found the
  `$AppID` bug, now fixed; re-run it on a fresh copy to confirm.

## Next actions

- **Installer ISO:** it is released separately from Procyon (tags `iso-v*`; a Procyon `v*` tag doesn't rebuild it).
  `iso-v2026.1` is out and installs the latest Procyon release on first boot, so it picks up v0.6.2 without a rebuild.
  Push a new `iso-v*` tag only when the ISO itself changes (see docs/ISO.md).
1. On the CasaOS-migrated server: run Settings → App data → Tidy up into `/srv/appdata`, check each app afterwards,
   and add the admin's login under Access for server users. Fix owner should clear Trailmark's PermissionError.
2. Help set up the NVIDIA server: install Procyon, check that the dashboard detects the GPU, and install
   Trailmark (NVIDIA) and an app using the NVIDIA option in the GPU picker.
3. Check that the docs site picked up v0.6's pages (the new MCP and LIMITS pages, disk rebuilds in STORAGE, and the
   setup code in GETTING-STARTED) and its version badge says v0.6.2.
4. Widget endpoints inside the Spacegoose02 apps, then add `widget` blocks to their store templates.
5. Try the reverse proxy on a real server: a public name with the HTTP challenge (port 80 forwarded), a name with
   the Cloudflare DNS challenge, and a `.lan` name with the CA trusted on a phone.
6. On the NVIDIA server: install VM support, bind the card to vfio-pci at boot, and boot a Windows 11 VM with it
   (see [VMS](VMS.md)). Try `scripts/proxmox.sh` on a Proxmox host, LXC with `--gpu` and `--vm`.
7. Try the UPS page with a real USB UPS (check the driver starts and `upsc ups@localhost` reads it) and a Synology
   NUT server. Pull the plug once with a short "time on battery" rule to watch the whole shutdown.
8. v0.3 storage: try the Storage page on real disks (format, pool, a parity sync, a cache with Move now). Then unplug a data disk that holds only copies and rebuild it onto a spare, then per-share cache settings (see [ROADMAP](ROADMAP.md)).
9. Security open items in [SECURITY](SECURITY.md), first sign-out everywhere when two-factor is turned on, and refusing
   root as a share's write-as user.
10. Set up a real ntfy topic, a Gmail app password and a Discord webhook on a server, and press Test on each
   (see [NOTIFICATIONS](NOTIFICATIONS.md)). Unplug the UPS once to check the "on battery" message arrives.
11. Publish a first plugin with a service (a small image on ghcr.io) to try the plugin service path on a real server.
12. Turn on automatic updates on a real server for a few apps and watch a week of nightly runs (Monitoring → Events,
   kind `updates`). Check an lscr.io and a ghcr.io app show the right status, and that **Check for updates** shows
   their version change (for example a linuxserver image, which carries a version label).
13. Try the Media server bundle on a real server with the pool mounted (`/mnt/user/data`), then automate the
   finishing steps (see [BUNDLES](BUNDLES.md#what-is-not-automatic-yet)). Install the Photos, Home automation and
   Paperwork bundles there too (their images are on ghcr.io, which the sandbox can't pull), and check the phone apps
   connect to Immich and Vaultwarden (behind the proxy with HTTPS).
14. Watch Baxter on a real server for a week: a nightly backup should bring confetti once the next morning, and a
   crashing app should reset the streak (Monitoring → Events shows the crash). Themes threads: recolor Baxter with the
   `--pip-*` variables (see [FUN](FUN.md#themes)). Chat with the assistant on a real model and check Baxter's moods
   follow along (worried after a failed tool, curious on approval) and that he answers to a custom name.
15. Try Remote access on a real server: install Tailscale, log in with the link, approve the subnet route and the
   exit node, and open Procyon from a phone on mobile data. Then turn on WireGuard, forward the UDP port, scan a
   peer's QR code, and check that a "server only" peer can't reach the router.
16. Themes: open Procyon on a real phone and a TV browser in Phosphor, 8-Bit Arcade and Light, and check the effects
   (scanlines, grain) don't slow scrolling on a low-end device. Publish a second community theme to Procyon Community.
17. Network shares on a real server: mount a share from a Synology or TrueNAS over SMB (with a login) and NFS, reboot
   with the NAS off and check Monitoring logs the failure and the share mounts within 5 minutes of the NAS coming back.
   Check Find servers lists the NAS (see [NETMOUNTS](NETMOUNTS.md)).
18. Try the assistant on a real server with a real local model (`qwen3` 8B or larger): ask it to install an app, change a
   port and find a crash, watch `ollama ps` for the 16K context and whether it stays on the GPU, and see if it calls
   `find_tools` when it should. Questions it lacks a tool for belong in `internal/ai/select_test.go`.
19. AI agents: on a real server, make a read-only token, connect Claude Code and ask it what is running and why an app
   crashed. Then try a full-access token with an app update that takes over a minute (see [MCP](MCP.md)).

## Known limitations and decisions

- The Unraid Community Applications feed is not used, because it has no license (see [STORE](STORE.md)).
- Sessions survive restarts and upgrades (token hashes in `sessions.json`). Only root signs in to the web UI (by
  design, like Unraid); other users are for file sharing.
- HTTPS is off until turned on in the Proxy page. LAN names and IP access use a local CA that each device must
  trust once. The DNS challenge supports Cloudflare only, and there are no wildcard certificates.
- Image pulls run synchronously, and the UI shows a spinner without progress.
- The GPU picker covers single-container apps. Multi-container apps set GPUs in their compose text.
- No license has been chosen for Procyon itself yet.
