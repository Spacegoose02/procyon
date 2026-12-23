# Getting started

This page takes you from a spare machine to your first running apps in about fifteen minutes. Each step links to the
page with the details.

## 1. Pick a machine

Procyon runs on any 64-bit machine that can run **Debian 12+** or **Ubuntu 22.04+**: an old PC, a mini PC, a NAS
box, a VM, or a Proxmox LXC. The one-line installer supports Intel/AMD (amd64) and ARM (arm64); the installer ISO is
amd64 only. Media servers and VMs want more memory than a few small apps do. Use a wired network connection if you can.

## 2. Install

Choose one:

- **A blank machine:** download the newest installer ISO (the `iso-v…` releases on the
  [releases page](https://github.com/Spacegoose02/procyon/releases)), write it to a USB stick with a tool such as
  balenaEtcher or Rufus, and boot from it. It asks for the disk, a user and a server name, and installs everything
  else by itself. See [Installer ISO](ISO.md).
- **A machine that already runs Debian or Ubuntu:** run this as a user with `sudo`:

  ```bash
  curl -fsSL https://raw.githubusercontent.com/Spacegoose02/procyon/main/scripts/install.sh | sudo bash
  ```

- **Proxmox:** run the helper script on the Proxmox host to create a Procyon LXC or VM. See [Proxmox](PROXMOX.md).
- **Moving from CasaOS:** install Procyon on the CasaOS machine with the command above, then follow
  [Migrate from CasaOS](MIGRATE.md). Procyon picks a free port (8080 and up) if CasaOS still holds port 80. Once
  CasaOS is off, move Procyon to port 80 from **Networks → Web UI port** ([after the last app](MIGRATE.md#after-the-last-app)).

At the end, the installer prints the address to open, such as `http://192.168.1.20`, and a one-time **setup code**, such
as `ABCD-2345`.

## 3. Sign in and run the welcome wizard

Open that address in a browser. The first screen asks for the setup code, which proves the server is yours, and for a
new password for `root`, the admin account.

![First-run setup](screenshots/01-first-run-setup.png)

Can't find the code? It is also above the login prompt on the server's own screen, or run this on the server:

```bash
sudo procyon setup-code
```

On a Proxmox LXC, run `pct exec <id> -- /usr/local/bin/procyon setup-code` on the Proxmox host. The code stops working once the password
is set. (Procyon v0.5.3 and older don't ask for one.)

Then a short [welcome wizard](WELCOME.md) names the server, sets the timezone, checks the network, picks where app data
lives, can turn on the [AI assistant](AI.md), and installs a few starter apps. Every step can be skipped and run
again later from **Settings**.

Moving to new hardware instead? Enter the setup code and click **Restore a configuration backup** on the first screen. See
[configuration backup and restore](ISO.md#configuration-backup-and-restore).

Tip: reserve the server's address in your router so it doesn't change.

## 4. Set up storage (optional)

If the server has extra disks, open **Storage** to check their health, format new ones, and join them into one pool at
`/mnt/user` with optional parity and a cache, like Unraid. With parity, a disk that dies can be
[rebuilt onto a new one](STORAGE.md#rebuilding-a-failed-disk). The system disk is never formatted. See [Storage](STORAGE.md).
You can skip this and keep everything on the system disk to start.

## 5. Install apps

- **App Store:** search about 450 apps and click **Install**. The form is filled in for you; check the ports and
  folders and press **Install**. See [App Store](STORE.md).
- **App Bundles:** set up a whole media server (Jellyfin, Sonarr, Radarr, Prowlarr, qBittorrent) or a books and
  audiobooks library in one step, already wired together. See [App Bundles](BUNDLES.md).
- **Any Docker image:** **Add Container** opens an Unraid-style form for ports, folders, variables and a GPU.
  See [App template format](TEMPLATES.md).

To keep one app from taking over the server, give it a CPU or memory limit in the form's **Resource limits** section.
See [CPU and memory limits](LIMITS.md).

Each app gets a card on the dashboard with buttons to open, stop, update, edit and see its logs. Removing an app never
deletes its data folders.

The pill on the card shows the app's state. An app with several containers shows **partly running** when only some
of them run, and the status text names any container that keeps crashing and restarting (**crash looping**). The card
offers **Stop** whenever any of the app's containers runs, crash loops or is paused, so a half-broken app can always
be stopped.

![A partly running app with a crash-looping container](screenshots/121-partly-running-app.png)

## 6. Share folders on your network

Open **Shares** to share folders over SMB (Windows, macOS and Linux file sharing), and **Users** to add people with
their own passwords and access per share. See [Shares](SHARES.md) and [Users](USERS.md).

## 7. Keep it safe and healthy

These take a few minutes each and save a lot of trouble later:

- **Backups:** back up app data and important folders to a USB disk, a NAS or the cloud, encrypted and on a schedule.
  See [Backups](BACKUPS.md).
- **Notifications:** get a message on your phone (ntfy), by email, or on Discord when a backup fails, a disk is
  failing or an app crashes. Press **Test** to check each channel. See [Notifications](NOTIFICATIONS.md).
- **App updates:** turn on scheduled updates. If an updated app doesn't come up healthy, Procyon rolls it back.
  See [App updates](UPDATES.md).
- **Two-factor sign-in** for `root` under **Users**. See [Users](USERS.md).
- **Doctor:** one page that checks Docker, apps, ports, disks, backups, DNS, the clock and more, with a **Fix** button
  where Procyon can fix it. Open it whenever something seems wrong. See [Doctor](DOCTOR.md).

## 8. Reach it from outside your home (optional)

Don't forward ports to Procyon. Use **Remote access** instead: sign in to Tailscale from the page, or run a WireGuard
server and scan a QR code with your phone. See [Remote access](REMOTE.md). To give apps names like
`jellyfin.example.com` with HTTPS, see [Reverse proxy and HTTPS](PROXY.md).

## Keeping Procyon up to date

Procyon checks for new releases. Upgrade from **Settings → Updates**, with `sudo procyon upgrade`, or by running the
install command again (it keeps your settings).

## If something goes wrong

1. Open **Doctor** and press **Run checks**.
2. Look at the app's logs, or the **Logs** page's Problems view. See [Logs](LOGS.md).
3. Ask the assistant: "why is Sonarr crashing?" It reads the logs and asks before changing anything.
4. Lost your two-factor device? Run `sudo procyon reset-2fa` on the server. See [Users](USERS.md).
5. Still stuck? [Open an issue on GitHub](https://github.com/Spacegoose02/procyon/issues) with what you see in Doctor.

The web UI links back to these docs from the sidebar (**Help and docs**) and from **Settings → Help**.

![Help and docs link](screenshots/71-help-link.png)
