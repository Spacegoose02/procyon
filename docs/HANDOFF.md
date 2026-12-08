# Handoff

_Last updated: 2026-12-07 (v0.2 in progress)_

## v0.2 status (parallel threads, one PR each into main)

| Piece | Status |
|---|---|
| Groundwork: modules, stack apps, Unraid parser (PR 3) | merged |
| Compose and CasaOS parser (PR 4) | merged |
| Widgets (PR 5) | merged. Endpoints inside the Spacegoose02 apps are still to do |
| Migrate from CasaOS (PR 6) | merged |
| Web terminal and SSH hosts (PR 7) | merged |
| Store sources, Procyon Community with 19 Spacegoose02 apps, CasaOS store, import, multi-container form, Windows build | this PR |
| Files page, Docker networking, AI assistant | open in their own threads |
| SMB shares, share users and per-user read/write access (docs/SHARES.md) | its own PR. Verified against real Samba 4 with smbclient; not yet on a real Debian VM |
| Monitoring: CPU, memory, network, disk I/O and space, GPU and per-container history (hour, 24 hours, 30 days), events, threshold alerts, AI tools (docs/MONITORING.md) | its own PR. Verified in a dev container with Docker 29 and live containers; NVIDIA and AMD GPU readers are unit-tested only |

Verified for the store PR in a dev container: 162 of 162 CasaOS store apps parse and validate. The 19 community templates
validate, and their ghcr.io images exist. Install from the Procyon index works, and so does a two-container stack.
Import from a GitHub blob URL of an Unraid XML works. Every page loads with no JavaScript errors.
The sandbox can't pull from ghcr.io's blob CDN, so pulling the Spacegoose02 images was not tested here.

---


## Status

Step 1 (Docker app manager) is complete and tested locally. No release has been tagged yet.

**Verified in a dev container (Docker 29, Compose v5):**
- `go vet` and `go test ./...` pass (validation, compose rendering, GPU blocks, version compare).
- First-run setup, login, and logout work.
- Installing an app pulls the image, starts it, and serves it on the mapped port.
- Stop, start, logs and the generated compose output all work.
- A failed install (bad image) rolls back cleanly.
- Write requests without the `X-Procyon` header are rejected.
- UI screenshots were taken with headless Chrome. The pages logged no JavaScript errors.

**Not yet verified:**
- `scripts/install.sh` on a real Debian VM with systemd. It passes `bash -n`, and the release-asset parsing was tested against sample JSON.
- Self-upgrade end to end. This needs a published release.
- GPU passthrough on real NVIDIA, Intel or AMD hardware. The compose output is unit-tested.
- App icons from the CDN. They didn't load in the sandbox, so the screenshots show blank icon tiles.

## Next actions

1. **Releases:** push a `v*` tag, or create the release in the GitHub UI. The Release workflow builds `procyon-linux-{amd64,arm64}` and `checksums.txt` and attaches them, including to a release that already exists. To rebuild a tag, run the Release workflow manually (Actions → Release → Run workflow) and enter the tag.
2. **Test the installer on a fresh Debian 12 VM.** Not the CasaOS VM, because both use port 80 and that VM is the Step 2 migration test bed.
   While the repo is private, pass a token:
   `curl -fsSL -H "Authorization: Bearer $TOKEN" https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/install.sh | sudo PROCYON_GITHUB_TOKEN=$TOKEN bash`
   Alternatively, build locally (`make build`) and run `sudo ./scripts/install.sh --binary bin/procyon`.
3. Make the repo public when ready. After that, the plain one-liner works and no token is needed.
4. Start v0.2 (see ROADMAP.md).

## Known limitations and decisions

- Sessions are in memory, so restarting the service logs you out.
- Image pulls run synchronously, and the UI shows a spinner without progress.
- No HTTPS yet. Keep Procyon on the LAN, or put it behind a VPN or reverse proxy.
- Only one admin user.
- No license has been chosen yet. Pick one before making the repo public.

## Retaking screenshots

Run the dev server (`make run`), install a few apps, then use Playwright with headless Chrome to capture
`docs/screenshots/0N-*.png` at a 1360×860 viewport: setup, dashboard, store, the install form for jellyfin (full page), logs, and settings.
