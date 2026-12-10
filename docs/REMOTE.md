# Remote access: Tailscale and WireGuard

The **Remote access** page lets you reach the server and its apps from outside the home network without putting
Procyon on the internet. It sets up two VPNs, like Unraid's VPN manager. Use either or both:

| | Tailscale | WireGuard server |
|---|---|---|
| Router changes | None, works behind CGNAT | Forward one UDP port (51820) to the server |
| Account | A free Tailscale account | None |
| On the phone or laptop | The Tailscale app, same login | The WireGuard app, scan a QR code |
| Best for | Getting in quickly, sharing with family | Running everything yourself |

![Remote access page](screenshots/36-remote-access.png)

Procyon's web UI listens on every interface, so once a device is connected it opens Procyon at the server's
Tailscale name or tunnel address, and apps at their usual ports.

## Tailscale

1. **Install Tailscale.** Procyon adds Tailscale's apt repository (`pkgs.tailscale.com/stable/<debian|ubuntu|raspbian>`)
   with its signing key in `/usr/share/keyrings/tailscale-archive-keyring.gpg`, installs `tailscale` and starts
   `tailscaled`. Updates then come with the normal `apt upgrade`.
2. **Choose the settings** (they can be changed later):
   - **Name on your tailnet.** Blank uses the server's hostname.
   - **Share the home network.** This makes the server a *subnet router* for the network it's on (the subnet of the
     default route's interface), so devices on the tailnet can reach the router, printers and other machines at home.
   - **Offer this server as an exit node.** Devices can send all their traffic through home.
   - **More options:** extra subnets to share, and whether this server uses the tailnet's DNS (off by default so
     containers keep resolving names as before).
3. **Log in and connect.** Procyon runs `tailscale up` and shows the login link with a QR code. Open it, log in, and
   the page switches to *Connected* by itself. Or paste an **auth key** (admin console → Settings → Keys); it's
   written to a 0600 file for `tailscale up --auth-key=file:…` and deleted right after, so it never shows in `ps`
   and is never stored.

![Tailscale login](screenshots/37-remote-tailscale-login.png)

Once connected the page shows the server's tailnet name and addresses, links to open Procyon over Tailscale, which
shared subnets are approved, the key expiry, and the devices on the tailnet (online, direct or relayed).

Shared subnets and the exit node have to be **approved once in the Tailscale admin console** (open the machine, then
*Edit route settings*), unless your tailnet's ACLs auto-approve them. Turning off **key expiry** for the server there
stops it from dropping off the tailnet after a few months.

**Save** applies changed settings with `tailscale set`. **Disconnect** runs `tailscale down` (the login is kept);
**Log out** runs `tailscale logout`. Procyon passes `--reset` to `tailscale up`, so settings made by hand with the
CLI (Tailscale SSH, say) are replaced by the page's settings when you connect from it.

Subnet routing and the exit node need IPv4 forwarding: Procyon turns it on and keeps it on with
`/etc/sysctl.d/90-procyon-remote.conf` (Docker normally has it on already). IPv6 forwarding is left alone, because
turning it on can stop the server from getting its own IPv6 address from router advertisements; the exit node then
carries IPv4 only, and Tailscale may show a health warning about it.

## WireGuard server

1. **Install WireGuard.** This installs `wireguard-tools` (plus `iproute2` and `iptables` if missing). WireGuard itself
   is in the Linux kernel.
2. **Turn the server on** with:
   - **Public address:** your home's public IP or a DNS name for it (use dynamic DNS if the IP changes). **Detect** asks
     `api.ipify.org` for the public IP; nothing is sent there unless you press it.
   - **UDP port** (51820) and optional **DNS for devices** (your router or Pi-hole, so `.lan` names work over the VPN).
   - **Advanced:** the tunnel range (default `10.253.0.1/24`; it must be private, must not overlap the home network or
     Tailscale's `100.64.0.0/10`, and can only change while there are no devices) and the home network interface
     (detected from the default route).
3. **Forward the UDP port** on your router to the server's LAN address. The page shows the exact port and address.
4. **Add a device.** Give it a name and choose what it can reach, then scan the QR code in the WireGuard app
   (+ → *Scan from QR code*) or download the `.conf` file for a computer.

![Add a device](screenshots/39-remote-add-device.png)
![WireGuard QR code](screenshots/38-remote-wireguard-qr.png)

| Access | The device's config routes | The server allows |
|---|---|---|
| **This server only** | the tunnel range | the server and its apps (published ports) |
| **Server and home network** (default) | the tunnel range and the home subnet | also the home subnet |
| **All traffic** | `0.0.0.0/0, ::/0` | everything, internet included (NAT through home) |

The access level is **enforced on the server**, not just written in the device's config: editing the config on the
phone doesn't get a "server only" device onto the home network. Devices can't reach each other through the tunnel.
After changing a device's access, import its config again so its routes match.

Each device gets its own key pair and a preshared key. Procyon keeps the private key so the QR code can be shown
again later; the QR code and file are the device's credentials, so remove a device whose config leaked. A device can
also bring its own key (*Use the device's own key*); Procyon then never has its private key and can't show a config.

The device table shows each device's last handshake and traffic. A green dot means a handshake in the last three
minutes.

### How it's set up

Procyon does not use `wg-quick` or its shell hooks. Everything runs as argument lists:

- `ip link add dev wg-procyon type wireguard`, `wg syncconf wg-procyon <0600 temp file>` (so changing devices doesn't
  drop the others), `ip address add`, `ip link set … mtu 1420 up`.
- Three iptables chains, each jumped to first thing from its parent chain:
  - `PROCYON-WG-IN` (from `INPUT`): accept the WireGuard UDP port.
  - `PROCYON-WG` (from `FORWARD`): return traffic, the per-device access rules above, then drop anything else from the
    tunnel that would leave through the home network interface. Traffic to Docker's published ports goes to Docker's
    own rules as before.
  - `PROCYON-WG-NAT` (from `nat POSTROUTING`): masquerade the tunnel range out of the home network interface.
- Turning the server off deletes the interface and the three chains.

Settings, including the server and device keys, are in `<state>/remote/settings.json` (0600) and are part of
configuration backups. At start, and every two minutes, Procyon brings the interface and the chains back if they're
missing (after a reboot, a firewall reload or a configuration restore, installing `wireguard-tools` first if needed).

## Assistant tools

| Tool | Confirm | What it does |
|---|---|---|
| `remote_status` | | Tailscale state, name, addresses, shared and approved subnets, devices online; WireGuard state, port, peers and handshakes |
| `remote_tailscale_connect` | yes | Connect or apply settings; returns the login link when one is needed |
| `remote_tailscale_disconnect` | yes | `tailscale down`, or `logout` |
| `remote_wireguard_add_peer` | yes | Add a device; the user scans its QR code on the page |
| `remote_wireguard_set_access` | yes | Change what a device can reach |
| `remote_wireguard_remove_peer` | yes | Remove a device |

Keys and peer configs are never given to the assistant.

## API

| Method and path | |
|---|---|
| `GET /api/remote` | Both services and the detected home network. No private or preshared keys |
| `POST /api/remote/tailscale/install` | Add the repository and install |
| `PUT /api/remote/tailscale` | Save settings (applied with `tailscale set` when connected) |
| `POST /api/remote/tailscale/up` | `{settings, authKey}`: connect; waits up to 25 s for the login link |
| `POST /api/remote/tailscale/down`, `…/logout` | Disconnect, or sign out |
| `POST /api/remote/wireguard/install` | Install `wireguard-tools` |
| `PUT /api/remote/wireguard` | `{enabled, listenPort, address, endpoint, dns, lanInterface}` |
| `POST /api/remote/wireguard/peers` | `{name, access, publicKey}` (`publicKey` empty: Procyon makes the keys) |
| `PUT /api/remote/wireguard/peers/{name}` | `{access}` |
| `DELETE /api/remote/wireguard/peers/{name}` | Remove |
| `GET /api/remote/wireguard/peers/{name}/config` | The device config as JSON (`Cache-Control: no-store`) |
| `GET /api/remote/public-ip` | Ask `api.ipify.org` for the public IP |

## Limits

- IPv4 inside the WireGuard tunnel only. IPv6 isn't forwarded for the Tailscale exit node.
- No UPnP: the WireGuard port must be forwarded by hand. Tailscale needs no forwarding.
- Inside a Proxmox LXC, WireGuard needs the module loaded on the host, and Tailscale needs `/dev/net/tun` passed in
  (`scripts/proxmox.sh` doesn't add it yet).
- Access levels are enforced on the home network interface (the default route's, or the one set under Advanced). On a
  server with a second network card, a "server only" device could still reach the network on that card.
- If `ufw` or `firewalld` manage the firewall, their rules are left alone; Procyon's chains are inserted first.

## Development

The page can be tried without Tailscale or a WireGuard kernel module. Put the stubs in
`internal/remote/testdata/devstubs` first on `PATH` (they keep their state in `$STUB_STATE`, default
`/tmp/procyon-remote-stubs`), and point forwarding somewhere harmless:

```bash
PATH=$PWD/internal/remote/testdata/devstubs:$PATH \
PROCYON_IP_FORWARD=/tmp/ip_forward PROCYON_SYSCTL_FILE=/tmp/sysctl.conf make run
echo running > /tmp/procyon-remote-stubs/ts   # show Tailscale as connected
```

`PROCYON_TEST_IPTABLES=1 unshare -n go test ./internal/remote -run RealIptables` (as root) loads the firewall
chains into real iptables in a throwaway network namespace and removes them again.
