# Files

The **Files** page is a web file manager for the server. It uses the same login as the dashboard.

![Files](screenshots/08-files.png)

![Editing a file](screenshots/18-files-editor.png)

## What it does

- **Browse** any folder. The sidebar has shortcuts for Root, the app data folder, `/mnt`, `/media`, `/srv`, `/home` and
  `/etc`, plus any mounted disks (ext4, xfs, btrfs, zfs, NTFS, exFAT, mergerfs, NFS, SMB). Click the ✎ next to the
  breadcrumbs to type a path. Sort by any column, filter by name, and show or hide dotfiles.
- **Folder picker:** other pages use the same browsing to choose a folder (for example a share's folder,
  see [SHARES](SHARES.md#adding-a-share)), through `Procyon.pickFolder(start)`.
- **Upload** files or whole folders with the buttons or by dragging them onto the list. If items already exist,
  you choose to skip or replace them. Each file streams straight to disk, so there's no size limit.
- **Download** a file, or a folder as a zip. Downloads support resume.
- **Edit** text files up to 5 MB in the browser. Save with Ctrl+S. If the file changed on disk after you opened it,
  Procyon asks before overwriting. Saves are atomic and keep the file's mode and owner. Editing through a symlink
  edits the target.
- **Preview** images.
- **Rename**, **New folder**, **New file**, **Copy** or **Cut**, then **Paste here** in another folder, and **Delete**
  (with confirmation).
- **Permissions:** chmod with checkboxes or octal, chown by name or id, optionally recursive.
- **Fix permissions** sets an owner (PUID and PGID, default 1000:1000), folders to 775 and files to 664
  (775 if executable). It's the usual fix when a container can't write to its app data.
- **App cards** get a **Files** button that opens the app's data folders.

Keyboard: Delete, F2 (rename), Enter (open), Backspace (up a folder), and Ctrl+A.

New files and folders get the owner of the folder they're created in, not root. That way containers running
as a normal user can still write to them.

## Safety

Procyon runs as root, so the module guards what it touches (`internal/files/guard.go`):

- Paths must be absolute and are cleaned. Names can't contain `/` and can't be `.` or `..`.
- **Read-only trees:** `/proc`, `/sys`, `/dev`, `/run`, `/usr`, `/boot`, `/bin`, `/sbin`, `/lib*`, `/var/lib/dpkg`,
  `/var/lib/apt`, `/var/lib/docker`, `/var/lib/containerd`, and Procyon's own data folder (`/var/lib/procyon`). Editing
  `app.json` by hand would skip validation, so use the app editor instead.
- **Can't be deleted, moved or chmodded:** `/`, every top-level folder (`/etc`, `/home`, `/srv`, `/mnt`, ...), `/var/lib`,
  `/var/log`, and key files and folders in `/etc` (`passwd`, `shadow`, `fstab`, `ssh`, `systemd`, ...). Files inside
  `/etc` can still be edited.
- **Symlinks:** each check also runs on the resolved path, so a link to `/usr` or `/` can't get around the guard.
  Delete, rename and chown act on the link itself, never its target.
- A delete is refused if a filesystem is mounted at or below the path, so a bind mount can't take a disk with it.
  Recursive permission changes stay on one filesystem, like `find -xdev`.
- A multi-item delete checks every path first. If any path is refused, nothing is deleted.
- Downloads are always sent as attachments with `Content-Security-Policy: sandbox`. An uploaded HTML file can't run
  scripts as the admin. Image previews are served inline only for raster image types.

## Assistant tools

The assistant can list folders (`files_list`), and after you approve each call read (`files_read`), edit (`files_edit`,
replaces one exact piece of text), write, move, copy and delete files, create folders and set permissions. The rules
above apply, and on top of them it can't read or copy Procyon's data folder, `/etc/procyon` or the password files
`/etc/shadow` and `/etc/gshadow`. Reading asks first because files can hold passwords, and with Claude as the model
their contents leave the server.

## API

All endpoints require the session cookie. Write requests also need the `X-Procyon: 1` header.
`path`, `from` and `to` are absolute paths.

| Method | Path | Notes |
|---|---|---|
| GET | /api/files/places | sidebar shortcuts and mounted disks |
| GET | /api/files/list?path= | `{path, real, self, entries[], writable, select}`. A file path lists its folder with `select` set |
| GET | /api/files/read?path= | `{content, modTime, writable}`. 415 if binary, 413 if over 5 MB |
| GET | /api/files/download?path= | a file (with Range support) or a folder as zip. `&inline=1` previews raster images |
| PUT | /api/files/write?path=[&overwrite=1][&modTime=] | raw body. Used for uploads and saves. 409 if it exists, or changed after `modTime` |
| POST | /api/files/mkdir | `{path}` |
| POST | /api/files/move | `{from, to}`. Renames or moves. 409 if `to` exists. Uses `mv` across filesystems |
| POST | /api/files/copy | `{from, to}`. Runs `cp -a` |
| POST | /api/files/delete | `{paths: []}` |
| POST | /api/files/perms | `{paths, mode?, owner?, group?, recursive}`. Empty fields stay unchanged |
| POST | /api/files/fixperms | `{paths, owner, group}` |

Errors: 400 for a bad path, 403 for a protected path, 404 if the path doesn't exist, and 409 if it already exists or changed.
