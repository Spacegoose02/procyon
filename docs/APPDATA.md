# App data

Every app keeps its settings and data in folders on the server, and Procyon gives each app its own folder in the **app
data folder** (`/srv/appdata` unless you chose another). **Settings → App data** shows where app data lives, gathers
it into one folder, fixes folders an app can't write to, and lets your own login account open all of it.

![App data in Settings](screenshots/122-app-data-settings.png)

The section lists each app data folder with the apps that use it. **New apps** marks the one new installs use; you
change it under **Settings → General** or by picking it in Tidy up.

## Tidy up: one folder for all app data

Apps moved over from CasaOS keep their data in CasaOS's `/DATA/AppData`, while apps installed in Procyon use
`/srv/appdata`, so a migrated server ends up with two app data folders. When that happens the section says
**Your app data is in more than one folder**, and Doctor mentions it too. **Tidy up** gathers everything in one place.

1. Pick the folder to keep app data in. The current one is chosen; `/srv/appdata` is a good choice, because it's
   Procyon's default and what the docs, backups and examples use. **Another folder…** takes any absolute path, such as
   a folder on the storage pool.
2. Procyon shows a preview: each app, the folders that move and where they go. Nothing has changed yet.
3. **Move** runs it on the server, one app at a time, and the dialog follows along. You can close it; it keeps going.

![Tidy up preview](screenshots/123-app-data-tidy-preview.png)

For each app, Procyon:

1. stops the app,
2. moves its folders (on the same disk this is a rename: instant, and the data never exists twice), or copies them
   to another disk with their owners, permissions, ACLs and hard links (`cp -a`), to a temporary name first,
3. points the app at the new folders (its volumes, or every mention of the folder in a multi-container app's compose
   file),
4. starts the app again, and
5. runs the same health check as an update: the containers must come up, stay up for 30 seconds and pass their own
   health check.

If any of that fails, Procyon puts everything back as it was: the folders return to where they were, the app's old
settings are restored and it starts again. The dialog says what went wrong, and so does **Monitoring → Events**.
Apps that were stopped stay stopped; their container is recreated so it doesn't point at the old folder.

If Procyon itself stops during the move (an upgrade, a restart, a power cut), it cleans up at the next start: an app that
was still being moved is put back as it was, and one whose move was complete is started in its new place. It waits up to
5 minutes for Docker and for the folders' disks, so an app never starts on empty folders. The result is in
**Monitoring → Events**; the apps that were still to come are left as they are, so run the tidy-up again for those.

![Tidy up finished](screenshots/124-app-data-tidy-done.png)

What moves is each app's folder directly inside an app data folder, such as `/DATA/AppData/jellyfin` →
`/srv/appdata/jellyfin`, with everything in it. Folders elsewhere (`/mnt/media`, `/DATA/Media`) are left alone. Apps
that share a folder (Sonarr and Radarr with one `downloads` folder) move together.

The preview skips an app, with the reason, when:

- a folder of the same name already exists in the target and isn't empty,
- two apps' folders would end up with the same name,
- the app mounts the whole app data folder (move it by hand), or
- the app is being updated.

**Nothing is deleted.** A copy to another disk leaves the original behind. Those originals are listed under
**Originals kept after copying**; check the app, then **Remove original**. Procyon refuses if any app still uses it.

**Other settings that name a moved folder are not changed.** The preview lists them: a backup job whose sources
include `/DATA/AppData/immich`, a share, a user script. Update those afterwards.

When the run starts, the folder you picked becomes the app data folder for new apps.

## Folder owners

Docker creates a missing host folder as root. An app whose container runs as another user (Trailmark runs as 1000,
for example) then can't write to it and fails with `PermissionError` or `permission denied`.

- **New installs** give the folders Procyon creates to the user the app runs as: `PUID`/`PGID` when the app sets
  them, otherwise the user its image runs as. If the owner changed, the app restarts once so it can write.
- **Folder owners** in the section lists app data folders that root owns while the app runs as someone else.
  **Fix owner** gives the folder and everything in it to that user (`chown -R`) and restarts the app. Doctor shows
  the same problem under **Apps** with the same fix.

Only folders inside an app data folder are checked, and only ones the app mounts read-write.

## Access for server users

Files in app data belong to whichever user each app runs as, so your own login account (the one you use for SSH or
SFTP) often can't open folders that apps create later, even if you gave it access to what was there before.

Name those accounts under **Access for server users** and choose **Read only** or **Read and write**. Procyon adds an
ACL entry for each user on every app data folder and everything in it, plus a default entry that every new file and
folder inherits, whoever creates it: an app, Docker or Procyon. It reapplies them at startup, after a tidy-up and once
a day, because a new file's permissions can narrow what it inherits (a file an app creates as `0644` gives read access
until the next pass).

Some things are left alone on purpose:

- **Private files and folders** (mode `0600` or `0700`, such as SSH keys and most database folders) stay private.
  Programs like sshd refuse to use a key that anyone else can read.
- **PostgreSQL data folders** (they contain `PG_VERSION`) only ever get read access: PostgreSQL won't start if its
  folder is group-writable, and a write entry shows as group write.

These are users that exist on the server (in `/etc/passwd`), not Procyon users or share users. Root is refused
because it can already open everything. Removing a user takes their entries off again. ACLs need the `acl` package,
which the installer adds; on an older install run `sudo apt install acl`.

## Assistant tools

| Tool | What it does |
|---|---|
| `appdata_overview` | App data folders, the apps in each, leftovers and the access list |
| `appdata_plan` | Preview a tidy-up into a folder |
| `appdata_tidy` | Run the tidy-up (asks first) |
| `appdata_status` | Progress of the last tidy-up |
| `appdata_owner_problems` | Folders an app can't write to because root owns them |
| `appdata_fix_owner` | Give such a folder to the app's user and restart the app (asks first) |
| `appdata_set_access` | Set the server users who can open all app data (asks first) |

## API

| Method and path | Body | What it does |
|---|---|---|
| `GET /api/appdata` | | `{overview, job}` |
| `GET /api/appdata/plan?target=` | | The plan for a tidy-up into `target` (default: the current folder) |
| `POST /api/appdata/tidy` | `{"target": "/srv/appdata"}` | Start a tidy-up (202), 409 while one runs |
| `GET /api/appdata/tidy` | | `{job}`: the last tidy-up, step by step |
| `POST /api/appdata/leftovers/remove` | `{"path": "..."}` | Delete an original left behind by a copy |
| `GET /api/appdata/owners` | | `{problems}` |
| `POST /api/appdata/owners/fix` | `{"path": "..."}` | Fix one reported folder |
| `PUT /api/appdata/access` | `{"users": ["alex"], "write": true}` | Save and apply the access list |
| `POST /api/appdata/access/apply` | | Apply the access list again now |

The access list is in `appdata/settings.json` and is part of configuration backups. Leftovers (`appdata/state.json`)
and the last apply result belong to this server and are left out.
