# Terminal

The **Terminal** page gives you a shell in the browser, like Unraid's web terminal.

![Terminal](screenshots/07-terminal.png)

- **Host shell.** A root login shell on the Procyon server. It uses root's shell from `/etc/passwd`, falling back to bash and then sh.
- **App consoles.** The **Console** button on a running app card, or the App consoles list, opens
  `docker exec -it <container>` with bash, falling back to sh. Stack apps list each container separately.
- **SSH hosts.** Save other machines (name, host, port, user) and connect to them with one click, or type
  `user@host:port` in Quick connect. Sessions run the system `ssh` client in a PTY, so host-key and password
  prompts work as usual. Passwords are never stored.
- **Procyon SSH key.** **Generate key** creates `/var/lib/procyon/ssh/id_ed25519` with `ssh-keygen` and shows the public key so you can copy it.
  Add the key to `~/.ssh/authorized_keys` on other machines (for example with `ssh-copy-id -i /var/lib/procyon/ssh/id_ed25519.pub user@host`
  from the host shell) to log in without a password. Root's own `~/.ssh/id_*` keys are also offered.

You can open several sessions as tabs. They keep running while you visit other pages, and they end when you close the terminal tab or the browser tab. Logging out does not end sessions that are already open. **Full screen** expands the terminal.
Ctrl+Shift+C copies the selection. Ctrl+V pastes.

## How it works

```
xterm.js ──websocket /api/terminal/ws?kind=…──▶ internal/terminal ──PTY──▶ bash -l | docker exec -it … | ssh …
```

- `internal/terminal` implements `server.Module`. It uses `github.com/creack/pty` for the PTY and `golang.org/x/net/websocket`.
- xterm.js 6.0.0 and addon-fit 0.11.0 (MIT) are vendored in `web/vendor/xterm/`. `web/terminal.js` loads them only when the Terminal page first opens.
- Wire protocol: the browser sends text frames `0<input>` or `1{"cols":n,"rows":n}`. The server sends binary
  frames of terminal output and one JSON text frame at the end, either `{"exit":code}` or `{"error":"…"}`.
- When the browser disconnects, the session's process group gets SIGHUP, then SIGKILL after 3 seconds.
  At most 32 sessions can be open at once.
- Saved hosts are stored in `/var/lib/procyon/ssh/hosts.json` (mode 0600). SSH known hosts are root's usual `~/.ssh/known_hosts`.

## Assistant tool

`terminal_run` lets the assistant run one command as root on the server, or inside an app's container. You see the exact
command and approve each one. It has no keyboard input, stops after 60 seconds (10 minutes at most) with everything it
started, and returns the last 10 KB of output. A command stopped inside a container may keep running there.

## Security

- The websocket requires the login cookie, and its `Origin` must match the Host header. Apps on other ports of the same
  host count as "same-site", so SameSite cookies alone would not stop them from opening a root shell.
- Hosts, users and ports are validated, and a host can never start with `-`. ssh is run with an argument list ending in `--`,
  never through a shell string.
- App consoles only attach to running containers that carry the `io.procyon.app=<app>` label.
- The Host shell is root. Anyone with the admin password can already run privileged containers, so this doesn't
  add access, but keep Procyon on your LAN or behind a VPN.

## API

| Method | Path | Notes |
|---|---|---|
| GET | /api/terminal/info | shell, whether ssh and ssh-keygen are installed, public key, open sessions |
| GET/POST | /api/terminal/hosts | list, add `{name,host,port,user}` |
| PUT/DELETE | /api/terminal/hosts/{id} | edit, delete |
| POST | /api/terminal/key | create the Procyon key if it's missing, then return `{publicKey}` |
| GET (websocket) | /api/terminal/ws | `kind=shell`, `kind=app&app=&container=`, `kind=ssh&id=`, or `kind=ssh&host=&user=&port=`, plus `cols` and `rows` |
