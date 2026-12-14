# Shares (SMB)

The **Shares** page shares folders on your network over SMB (Samba), the way Unraid does.
Windows, macOS, Linux, phones and TVs can all open them.

![Shares](screenshots/11-shares.png)

## Adding a share

**Add share** asks for a name, a folder, security and who can use it. Type the folder's path, or press **Browse…** to
pick it: the picker lists your disks and pool (`/mnt/user`, `/mnt/disk1`, any mounted NFS or SMB share), the app data
folder and the usual places (`/mnt`, `/srv`, `/home`), and you click through folders until you reach the one you want.
You can also type a path in the picker and press **Go**. Hidden folders (starting with `.`) aren't listed. A folder
that doesn't exist yet is created when you save, so type the new name after picking its parent.

![Choosing a share's folder](screenshots/116-share-folder-picker.png)

The picker on a phone:

<img src="screenshots/117-phone-share-folder-picker.png" alt="Folder picker on a phone" width="300">

Share names are letters, digits, `_ . -` with no spaces, starting with a letter or digit. If the name doesn't fit,
the form says why and suggests one that does (`My Media` → `My-Media`).

To share a folder that lives on a NAS or another PC, mount it first under **Storage → Network shares**
([NETMOUNTS](NETMOUNTS.md)), then pick it here under `/mnt/remotes`.

The picker is `Procyon.pickFolder(start)` in `web/files.js`, built on the Files API (`/api/files/places` and
`/api/files/list`), so other pages that take a folder can use it too.

## Connecting to a share

Each share shows its Windows address (`\\server\Media`) with copy buttons for that address and the
`smb://server/Media` link:

- **Windows:** paste the `\\server\Media` address into File Explorer's address bar, or right-click **This PC** →
  **Map network drive** to keep it as a drive letter.
- **macOS:** Finder → **Go** → **Connect to Server**, then paste the `smb://` link.
- **Linux, Android and iOS:** paste the `smb://` link into the file manager (Files on iOS: **Connect to Server**).

Sign in with a share user's name and password, or as a guest for secure and public shares.

## Concepts

- **Share**: a folder (for example `/srv/media`) published under a name (`\\server\Media`).
- **Share user**: a name and password people type when connecting. It is a Samba user backed by a
  Linux account with no login shell. An existing regular account (UID 1000+) with the same name is
  reused instead, and Procyon never deletes an account it didn't create. Users are managed on the
  **Users** page, where you can also set each user's access to every share at once (see [USERS](USERS.md)).
- **Security** (per share, same as Unraid):

  | Mode | Guests (no password) | Users |
  |---|---|---|
  | Private | No access | Only the users you pick, read-only or read/write |
  | Secure | Read-only | Users you pick get read/write; users set to *No access* are refused |
  | Public | Read and write | Everyone can read and write |

- **User access** (per user, per share): *No access*, *Read-only* or *Read/Write*.

![Share access](screenshots/20-share-access.png)

## How it works

- State lives in `/var/lib/procyon/shares.json`. It's the source of truth.
- `/etc/samba/procyon.conf` is regenerated from it on every change. `smb.conf` pulls it in with one
  line at the end (`include = /etc/samba/procyon.conf`). The rest of `smb.conf` is never changed.
- Each change is checked with `testparm` before Samba reloads (`smbcontrol smbd reload-config`).
  If Samba rejects it, both files are rolled back.
- Passwords go straight to Samba's database through `smbpasswd -s` on stdin. Procyon never stores them.
- New folders are created as `nobody:nogroup`, mode 0775. Existing folders are not changed.
- Files are written as the folder's owner (`force user`), so every user with write access can
  write no matter who they are. A folder owned by root gets no forced user; then normal Linux
  permissions decide. Change this under **Advanced → Write files as**.
- Removing a share only stops sharing. Removing a user removes them from every share and from
  Samba, and deletes the Linux account only if Procyon created it. Files are never deleted.
- Samba users that already exist on the host are listed under the Users table and can be added to
  Procyon without changing their password.

Paths under `/etc`, `/usr`, `/boot`, `/proc`, `/sys`, `/dev`, `/root`, `/run`, `/var/lib/procyon`,
`/var/lib/samba` and `/` itself can't be shared.

## Installer

`scripts/install.sh` installs `samba` (and `wsdd`, for Windows network discovery, when available),
adds the include line to `smb.conf` if it's missing and enables `smbd`. Skip it with
`PROCYON_SAMBA=0`.

## API

All under `/api/shares`, authenticated, writes need `X-Procyon: 1`.

| Method and path | Body | Purpose |
|---|---|---|
| `GET /api/shares` | | `{status, shares, users, unmanaged}` |
| `POST /api/shares/shares` | Share | Create a share |
| `PUT /api/shares/shares/{name}` | Share | Update (or rename) a share |
| `DELETE /api/shares/shares/{name}` | | Stop sharing (folder kept) |
| `PUT /api/shares/shares/{name}/access/{user}` | `{"access":"none\|read\|write"}` | Set one user's access |
| `POST /api/shares/users` | `{"name","description","password"}` | Add a share user (empty password adopts an existing Samba user). The Users page uses `/api/users` instead ([USERS](USERS.md)) |
| `PUT /api/shares/users/{name}` | `{"password"}` | Change password |
| `DELETE /api/shares/users/{name}` | | Remove a share user |

A share looks like:

```json
{"name": "Media", "path": "/srv/media", "comment": "Movies", "security": "private",
 "hidden": false, "access": {"alice": "write", "bob": "read"}, "forceUser": "nobody"}
```

## AI assistant tools

`shares.Module` implements `ai.ToolProvider`. Read-only: `shares_list`. Need the user's approval for each
call: `shares_create`, `shares_update`, `shares_delete` and `shares_set_access`. They call the same Go methods as
the HTTP API (`List`, `SaveShare`, `DeleteShare`, `SetAccess`), so they get the same validation. Users have their own
tools (`users_list`, `users_create`, `users_update`, `users_delete`), see [USERS](USERS.md).
