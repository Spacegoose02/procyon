# Registry logins

Some images live in a private registry: a GitHub package that isn't public, a self-hosted registry, or a paid Docker Hub
repository. Pulls of those fail with `unauthorized` or `denied` until the server signs in. Open
**Settings → Registry logins**, enter the registry, a user name and a password or access token, and click **Sign in**.

![Registry logins](screenshots/59-registry-logins.png)

- **Registry** is a host name such as `ghcr.io`, `registry.example.com:5000` or `quay.io`. Leave it empty (or type
  `docker.io`) for Docker Hub. `https://` and a trailing `/` are ignored.
- For **GitHub** (`ghcr.io`), use a personal access token with the `read:packages` scope as the password.
- The registry checks the login before it is saved, so a wrong password shows an error straight away.
- **Remove** signs out (`docker logout`).

Logins apply to everything that downloads images: installing and updating apps, multi-container apps, and the CasaOS
migration.

## How it works

Procyon runs `docker login --username=<user> --password-stdin <registry>`. The password goes to docker on standard
input, so it never shows up in the process list, and Procyon keeps no copy of it. Docker saves the login where it
always does for root: `~/.docker/config.json` (or `$DOCKER_CONFIG`), or a credential helper if one is set there. The
list in Settings is read from that file, so logins you made with `docker login` on the command line show up too.

Without a credential helper, docker stores logins base64-encoded, not encrypted, in that file (mode 0600, root only).
Prefer access tokens with read-only scopes over account passwords. Configuration backups don't include docker's
config folder, so sign in again after restoring onto a new server.

## API

| Method | Path | |
|---|---|---|
| GET | `/api/registries` | `{logins: [{server, label, username, helper}], configPath}`. Never returns a password |
| POST | `/api/registries` | `{server, username, password}`. Signs in; 400 with the registry's message on failure |
| DELETE | `/api/registries?server=<host>` | Signs out. Empty `server` means Docker Hub |

## Assistant tools

- `registries_list`: the saved logins (no secrets).
- `registries_remove` (asks first): sign out of one registry.

The assistant can't add a login, because that would mean typing the password into the chat. It points you to Settings.
