# Network shares (mounting a NAS or another PC)

**Storage → Network shares** mounts shared folders from other machines on this server: a Synology or QNAP NAS, a
TrueNAS box, a Windows PC, or another Procyon. Each one appears as a normal folder under `/mnt/remotes/<name>`, so
apps, Files, Backups and the [Shares](SHARES.md) page can use it like a local disk. This is the other direction from
Shares, which publishes this server's folders to the network.

![Network shares](screenshots/118-network-shares.png)

## Adding one

Press **Add network share**:

1. Pick **SMB** (Windows, Samba and almost every NAS) or **NFS**.
2. Type the server's name or address, or press **Find servers**. Procyon checks every address on this server's
   local network (up to a /24, Docker and VPN interfaces skipped) for the SMB port (445) and the NFS port (2049)
   and lists the machines that answer, with their names when your router knows them.
3. For SMB, type the user name and password the other machine knows. Leave the user name blank to connect as a guest.
4. Press **List shares** to see what the server offers (SMB shares, or NFS exports with the clients they allow),
   and click one. You can also type the share name or export path yourself.
5. The **Folder name** is filled in from the server and share (`nas-media`); change it if you like.
6. Leave **Mount at boot** on to bring it back after a restart. **Read-only** mounts it so nothing here can change it.

**Mount** saves it and mounts it straight away. If the server can't be reached, the share is still saved, shows
*Not mounted*, and you can press **Mount** later.

![Adding a network share](screenshots/119-add-network-share.png)

Each row has **Files** (open it in the file manager), **Mount** or **Unmount**, **Edit** and **Remove**. Remove
unmounts it and forgets it. Nothing on the other machine is touched, and the local mount folder is only removed when
it's empty.

<img src="screenshots/120-phone-network-shares.png" alt="Network shares on a phone" width="300">

## How it works

- State lives in `/var/lib/procyon/netmounts.json`: name, type, server, share, user name, read-only and at-boot.
  It's included in configuration backups.
- **Passwords never go there.** Each SMB login is a credentials file, `/etc/procyon/netmounts/<name>.cred`
  (mode 0600, folder 0700), passed to `mount.cifs` as `credentials=`. Listing shares writes the login to a 0600
  temporary file for `smbclient -A` and deletes it right after, so passwords never appear on a command line.
  Editing a share without typing a password keeps the saved one. After restoring a configuration backup, edit each
  SMB share and type its password again.
- SMB mounts use `iocharset=utf8,file_mode=0777,dir_mode=0777,noperm`, so every app container can read and write
  whatever user it runs as. The other machine still checks the login's own permissions. Guest mounts use `guest`.
- NFS mounts use the system defaults (`mount -t nfs host:/export`). The NFS server must allow this server's address.
- **At boot:** a line in `/etc/fstab` tagged `# procyon-remote <name>`, with `_netdev,nofail,x-systemd.mount-timeout=30`,
  so boot never hangs on a server that's off. Lines without the tag are never changed. Procyon also checks every
  5 minutes (and 30 seconds after it starts) and mounts any at-boot share that isn't mounted, so a NAS that boots after
  this server still shows up. A failed mount is logged once in Monitoring → Events (and sent as a notification), and
  again when it's back.
- A new share's folder must be empty or missing, so a mount never hides files that are already there.
- Mount errors are put in plain words: wrong password, no such share, server unreachable, NFS client not allowed.
- **Proxmox LXC:** an unprivileged container can't mount network shares (the kernel refuses). Mount the share on the
  Proxmox host and pass the folder in as a mount point instead (see [PROXMOX](PROXMOX.md)).

## Tools

The installer adds `cifs-utils`, `nfs-common` and `smbclient` (skip with `PROCYON_NETMOUNTS=0`). If any are
missing, the page shows a banner with **Install tools**, which runs `apt-get install cifs-utils nfs-common smbclient`.

## API

All under `/api/netmounts`, authenticated, writes need `X-Procyon: 1`.

| Method and path | Body | Purpose |
|---|---|---|
| `GET /api/netmounts` | | `{remotes, tools, mountRoot}` with each remote's `mounted`, `path`, `source`, `usage` and `hasPassword` |
| `POST /api/netmounts` | Remote + `password` | Save and mount. A mount failure still saves and returns `{remote, warning}` |
| `PUT /api/netmounts/{name}` | Remote + `password` (`null` keeps the saved one) | Change or rename, then mount again |
| `DELETE /api/netmounts/{name}` | | Unmount and forget |
| `POST /api/netmounts/{name}/mount`, `/unmount` | | Mount or unmount now (fstab unchanged) |
| `POST /api/netmounts/scan` | | Find SMB and NFS servers on the LAN: `[{host, name, smb, nfs}]` |
| `POST /api/netmounts/browse` | `{type, host, username, password, domain, name}` | List a server's shares or exports. `name` reuses that remote's saved password |
| `POST /api/netmounts/tools/install` | | Install the client packages |

A remote looks like:

```json
{"name": "nas-media", "type": "smb", "host": "nas", "share": "Media", "username": "alice",
 "domain": "", "readOnly": false, "atBoot": true}
```

Names are letters, digits, `_ . -` (max 64). Servers are host names or IPv4 addresses. SMB share names can have
spaces but no slashes or commas; NFS exports are absolute paths without spaces or commas. Everything is checked in
`Remote.Validate()` before it reaches `mount`, fstab or a credentials file.

## AI assistant tools

`netmounts.Module` implements `ai.ToolProvider`. Read-only: `netmounts_list`, `netmounts_scan` and
`netmounts_browse`. Need the user's approval for each call: `netmounts_add`, `netmounts_remove`, `netmounts_mount`
and `netmounts_unmount`. They call the same Go methods as the HTTP API.
