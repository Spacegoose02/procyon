# Users

The **Users** page works the way accounts work on Unraid:

- **root** is the admin. It is the only account that signs in to the Procyon web UI, and it can do everything.
- **Every other user is for file sharing.** People type that name and password when they open a share from
  Windows, macOS, a phone or a TV. These users can't sign in to Procyon.

![Users](screenshots/23-users.png)

## The admin account (root)

- The first-run screen sets root's password. It asks for the one-time setup code that the installer printed; `sudo procyon
  setup-code` on the server prints it again. See [SECURITY](SECURITY.md#the-setup-code). The login screen asks for a user name, filled in as `root`. `admin` works
  too. Older API clients that send no user name still work.
- **Change password** is on the Users page and under **Settings → Admin account**. Changing it signs you out
  everywhere.
- After 5 wrong passwords from one address, sign-in from that address pauses for 30 seconds, doubling up to 15
  minutes. Other addresses can still sign in. See [SECURITY](SECURITY.md).
- root in Procyon is not the Linux root account. Procyon never changes the server's own root password.

### Two-factor sign-in

Turn it on with **Turn on two-factor** on the Users page or in Settings. After the password, Procyon then asks for a
6-digit code from an authenticator app on your phone, such as Google Authenticator, Aegis, 1Password or Bitwarden.

![Two-factor setup](screenshots/25-two-factor-setup.png)

1. Scan the QR code, or type the key into the app.
2. Enter the code the app shows. Two-factor stays off until a code matches, so a bad scan can't lock you out.
3. Save the 8 **recovery codes**. Each one works once instead of a code, if you lose your phone. They are shown only
   once and stored only as hashes. **New recovery codes** (needs the root password) replaces them all.

![Recovery codes](screenshots/26-recovery-codes.png) ![Sign-in with a code](screenshots/27-login-two-factor.png)

Details:

- Codes follow RFC 6238 (SHA-1, 6 digits, 30 seconds). A code from 30 seconds before or after is accepted for clock
  drift, and each code works only once.
- After 5 wrong codes in a row, sign-in with a code pauses for 5 minutes.
- **Turn off two-factor** needs the root password.
- **Lost your phone and your recovery codes?** On the server, run:

  ```bash
  sudo procyon reset-2fa
  sudo systemctl restart procyon
  ```

  Then sign in with the password only. (`-data` points it at another state folder, like `procyon serve`.)

The two-factor secret and the recovery code hashes are in `/var/lib/procyon/config.json`, so they are part of a
configuration backup. Keep backups private.

## File-sharing users

Each user has a name, an optional description, a password, and access to each share: **No access**, **Read-only** or
**Read/Write**. Set it all in one dialog when you add or edit a user.

![Edit user](screenshots/24-user-edit.png)

- Public shares are open to everyone, so they aren't set per user. Secure shares let guests read and the users you
  pick write. Private shares let in only the users you pick. Set a share's security on the **Shares** page.
- A user is a Samba user backed by a Linux account with no login shell. An existing regular account (UID 1000+) with
  the same name is reused instead, and Procyon never deletes an account it didn't create.
- Passwords go straight to Samba's database with `smbpasswd`. Procyon never stores them.
- Removing a user takes them off every share and out of Samba, and deletes the Linux account only if Procyon made it.
  Files are never deleted.
- Samba users that already exist on the server are listed under the table. Click one to manage it in Procyon without
  changing its password.
- `root`, `admin`, `nobody`, `guest`, `procyon` and other system names can't be share users.

State stays where the Shares feature keeps it: `/var/lib/procyon/shares.json` is the source of truth for users and
their access, and `/etc/samba/procyon.conf` is regenerated from it (see [SHARES](SHARES.md)). When a new user is added,
Samba's configuration is rebuilt right away, so secure shares refuse them until you give them access.

Only SMB uses these users today. Other services (NFS, FTP, ...) would sign in with the same users and add their own
column to the page.

## API

All under `/api/users`, authenticated, writes need `X-Procyon: 1`.

| Method and path | Body | Purpose |
|---|---|---|
| `GET /api/users` | | `{admin: {name, twoFactor: {enabled, recoveryLeft}}, users, shares, samba, unmanaged}` |
| `POST /api/users` | `{name, description, password, access}` | Add a user (an empty password adopts an existing Samba user) |
| `PUT /api/users/{name}` | `{description?, password?, access?}` | Change only the fields sent. `access` maps share to `none`, `read` or `write` |
| `DELETE /api/users/{name}` | | Remove a user (files kept) |
| `POST /api/users/root/2fa/setup` | | `{secret, uri}` for the authenticator app |
| `POST /api/users/root/2fa/enable` | `{code}` | Turn on two-factor; returns `{recoveryCodes}` |
| `POST /api/users/root/2fa/recovery` | `{password}` | New recovery codes |
| `POST /api/users/root/2fa/disable` | `{password}` | Turn off two-factor |
| `POST /api/password` | `{current, next}` | Change root's password |
| `POST /api/login` | `{username, password, code}` | Sign in. Without a needed code: 401 with `"twoFactor": true` |

A user looks like:

```json
{"name": "alice", "description": "Alice's laptop", "created": true, "access": {"Media": "write", "Documents": "read"}}
```

The older `/api/shares/users` endpoints still work.

## AI assistant tools

`users.Module` implements `ai.ToolProvider`. Read-only: `users_list`. Need your approval for each call: `users_create`,
`users_update` and `users_delete`. The assistant can't change root's password or two-factor sign-in.
These replace the earlier `shares_add_user`, `shares_set_password` and `shares_delete_user` tools.
