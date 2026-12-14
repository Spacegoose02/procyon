# Networking

Each app picks one network in its install/edit form, plus optional extra networks. The **Networks** page
(`/#/network`) lists every Docker network, shows which apps and IPs are on it, and creates or removes custom networks.

![Networks](screenshots/10-networks.png)

![Network section of the app form](screenshots/17-app-network.png)

## Network types

| Choice | What the app gets | Use it for |
|---|---|---|
| Bridge (default) | Its own private compose network (`procyon-<app>_default`). Reach it via published ports. | Most apps |
| Host | The server's network stack. Port mappings are ignored. | Apps that need discovery (Home Assistant, DLNA) |
| None | No network | Batch jobs |
| Custom bridge | A shared private network. Apps on it reach each other **by name** (`http://db:5432`). Static IPs need a subnet. | App + database, reverse proxy + backends |
| Macvlan | Its own IP **and MAC** on the LAN, like Unraid's `br0`. | Pi-hole, anything needing ports 53/80/443, per-app firewall rules |
| Ipvlan (l2/l3) | Its own LAN IP, sharing the server's MAC | Wi-Fi parents, switches that limit MACs per port |

Macvlan/ipvlan networks take a parent interface (`eth0`), or a VLAN like `eth0.20`, which Docker creates on demand.
Naming a macvlan network `br0` makes imported Unraid templates that use `br0` work unchanged.

## Per-app settings (app.json)

```json
{ "network": "br0", "ipv4": "192.168.1.200", "mac": "02:42:c0:a8:01:c8", "extraNetworks": ["proxy"] }
```

- `network`: `""` (bridge), `host`, `none`, or a custom network name. `"bridge"` is normalized to `""`.
- `ipv4`: static IP. Only on custom networks. The form offers the next free address and warns on conflicts.
- `mac`: fixed MAC (not with host/none/ipvlan), so a router reservation sticks.
- `extraNetworks`: more custom networks. The primary network gets `gw_priority: 100`, so the default route stays on it.

The compose output uses long-form `networks:` with `ipv4_address`, all custom networks marked `external: true`.
If an **edit** fails to start (for example, the IP is already taken), Procyon restores the previous app.json and
compose.yaml and starts the app again, so a typo doesn't leave the app down.

## Host access (macvlan)

Linux never lets a macvlan child talk to its parent interface. By default, the server (and its bridge apps) can't
reach macvlan apps, and the reverse is also true. This is the usual "it works from my laptop but not from Procyon" bug.
With **Host access** on (macvlan only; needs an IP range), Procyon:

1. reserves the last address of the IP range as `--aux-address procyon-host=<ip>`, so Docker never hands it out,
2. labels the network `io.procyon.host-access=<ip>`,
3. creates a host interface `pcy-<network id[:8]>` (`ip link add … type macvlan mode bridge`), gives it `<ip>/32`, and
   routes the IP range through it.

The shim doesn't survive a reboot, so Procyon rebuilds it at startup (`RestoreAtBoot`). **Repair host access**
on the Networks page, or `POST /api/network/restore`, rebuilds it on demand. Host access can only be chosen at creation,
because Docker can't add a reserved address to an existing network.

Pick an IP range outside your router's DHCP pool. The form suggests the 7th eighth of the subnet (`.192/27` on a /24).

## State

Docker stores the networks, and Procyon has no state file. Networks Procyon creates are labeled `io.procyon.network=1`.
Networks created outside Procyon are listed and usable, and they can be removed when unused.

## API

| Method | Path | Notes |
|---|---|---|
| GET | /api/network/networks | all networks with apps, attached containers, used IPs, next free IP, host access state |
| GET | /api/network/networks/{name} | one network |
| POST | /api/network/networks | `{name, driver: bridge\|macvlan\|ipvlan, subnet, gateway, ipRange, parent, mode, internal, hostAccess}`. Returns `{network, warning?}` |
| DELETE | /api/network/networks/{name} | refused for built-ins, apps' own networks, and networks any app is configured to use |
| GET | /api/network/interfaces | host NICs with suggested subnet, gateway and IP range |
| POST | /api/network/restore | rebuild host access shims |

## Verified

Checked in a dev container with Docker 29.9 and Compose 5.7:

- custom bridge and macvlan creation
- an app on macvlan with a static IP and MAC, plus an extra bridge network (the default route stayed on macvlan)
- host → macvlan app and bridge app → macvlan app through the shim
- name resolution across a custom bridge
- published ports on a custom bridge
- an IP conflict on edit rolling back to the working app
- remove refused while in use

Ipvlan creation works, but that sandbox kernel lacks the ipvlan module, so attaching to ipvlan is not yet verified.
Macvlan on a physical LAN with a real router is also not yet verified.

## Server network settings

The top of the Networks page shows the server's own network: hostname, DNS servers, and every interface with its link
state and speed, IPv4 and IPv6 addresses, DHCP or static, gateway, and the network stack that manages it. The
interface your browser is connected through is marked **this connection**. **Edit** switches an interface between
DHCP and a static address, and sets the DNS servers (Don't change, From DHCP, or Custom, with Cloudflare, Quad9 and Google presets).

![Server network](screenshots/12-server-network.png)

### Which files Procyon edits

Procyon finds the stack that owns the interface and edits only that:

| Stack | Detected by | Change | Applied with |
|---|---|---|---|
| NetworkManager | `nmcli device status` shows the interface connected | `nmcli connection modify` (ipv4.method/addresses/gateway/dns, ignore-auto-dns) | `nmcli connection up` |
| netplan | a file in `/etc/netplan/` defines the interface | edits that file in place (dhcp4, addresses, default route, nameservers, `dhcp4-overrides.use-dns`). IPv6 addresses and other routes are kept. The file is written with mode 0600. For `50-cloud-init.yaml` it also writes `/etc/cloud/cloud.cfg.d/99-procyon-disable-network-config.cfg`, so cloud-init doesn't undo the change at boot | `netplan generate && netplan apply` |
| ifupdown | an `iface <name> inet` stanza in `/etc/network/interfaces` or `interfaces.d/` | rewrites just that stanza (`address`, `gateway`), keeping options such as `mtu`, `metric` and `bridge_ports` | `ifdown --force`, then `ifup` |

DNS with ifupdown follows `/etc/resolv.conf`:
- If it's a systemd-resolved link, Procyon writes `/etc/systemd/resolved.conf.d/90-procyon-dns.conf` and restarts resolved.
- If `resolvconf` is installed, Procyon sets `dns-nameservers` in the stanza.
- Otherwise Procyon rewrites the nameserver lines and adds `supersede domain-name-servers` to `/etc/dhcp/dhclient.conf`, so DHCP renewals don't overwrite them.

Interfaces no stack claims are shown read-only. Only the programs `nmcli`, `netplan`, `ifup`, `ifdown` and `systemctl` are ever run.

### Confirm or revert

Changing the IP can cut off the browser, so every IPv4 change is provisional:

1. Procyon backs up every file it will touch (or the old NetworkManager values) to `/var/lib/procyon/network-pending.json`.
2. It answers the browser, then applies the change a second later.
3. The page shows a countdown with **Keep new settings** and **Undo now**, plus an **Open <new address>** button. That opens
   `http://<new ip>/api/network/host/confirm?token=…`, a small page with a Keep button that works without logging in again.
   The one-time token authorizes it, and it still needs the `X-Procyon` header.
4. If nobody keeps the change within **3 minutes**, Procyon restores the backups and re-applies the old settings. If Procyon
   restarts in the meantime, it reverts at startup.

If applying fails, for example because `ifup` errors, Procyon restores the old settings at once. DNS-only changes apply
immediately without a countdown, because they can't cut off the browser. Switching to DHCP gives an address Procyon can't know in advance.
Look it up in your router, open it, log in and click Keep.

Changing the server's subnet doesn't move macvlan networks. Recreate those with the new subnet.

## Web UI port

**Web UI port** in the Server network section shows the port Procyon's own web UI answers on. **Change** moves it,
for example back to port 80 once CasaOS is gone, so you open Procyon at `http://<server>` with no port number.
**80 (standard)** fills in port 80.

![Web UI port](screenshots/115-web-port.png)

1. Procyon checks the port: it must be free (port 80 is fine while Procyon's own reverse proxy holds it) and not the
   proxy's HTTPS port (443 by default; HTTPS itself is set on the [Proxy](PROXY.md) page).
2. It saves `PROCYON_LISTEN=:<port>` in `/etc/procyon/procyon.env`, keeping the rest of the file. The installer
   reads that file, so re-running it or updating keeps the port.
3. A second later Procyon restarts on the new port (systemd starts it again within a few seconds). Apps keep running.
4. The page waits for Procyon to answer on the new port and opens it there. You stay signed in. If you came in over
   HTTPS or an app hostname, the address doesn't change and the page just reloads.

This needs Procyon installed with the installer. Without `/etc/procyon/procyon.env` (`make run`, a custom service),
the page says so; start Procyon with `-listen` or `PROCYON_LISTEN` instead.

**If the port is taken at startup** (CasaOS came back, or another program grabbed it), Procyon doesn't fail and
restart over and over. It opens the first free port from 8080 up (8080 to 8099, then 18080 to 18099, the installer's
list), logs a warning to Monitoring → Events (also sent as a notification), and the Networks page explains it.
Free the port and restart Procyon, or pick another port.

From a shell, the same change is:

```bash
sudo sed -i 's/^PROCYON_LISTEN=.*/PROCYON_LISTEN=:80/' /etc/procyon/procyon.env
sudo systemctl restart procyon
```

## AI tools

`network_list` and `network_host_get` (read-only), plus `network_create`, `network_remove`, `network_host_set_dns` and
`network_host_set_ipv4`, which need approval in the chat. `network_host_set_ipv4` uses the same confirm-or-revert.
`network_web_port_get` (read-only) shows the web UI port, and `network_web_port_set` (asks first) moves it; Procyon
restarts, which ends the chat.

## API

| Method | Path | Notes |
|---|---|---|
| GET | /api/network/host | `{state: {hostname, interfaces, dns, dnsSource, pending}, lastRevert}` |
| PUT | /api/network/host | `{interface, ipv4?: {method: dhcp\|static, address, gateway}, dns?: [..]}`. `dns: []` means from DHCP. Returns `{pending}` for IP changes |
| POST | /api/network/host/revert | undo the pending change now |
| GET/POST | /api/network/host/confirm | no session needed. The page, then `{token}` with `X-Procyon: 1` |
| GET | /api/network/webport | `{port, saved, fallback, canChange, reason, envFile}`. `port` is the port Procyon answers on now, `saved` the one in the settings file |
| PUT | /api/network/webport | `{port}`. Checks the port, saves it and restarts Procyon a second later. Returns `{state, restarting: true}`; 400 `{error}` when the port is taken or reserved |

## Verified

Checked in a dev container with real ifupdown on a veth interface:

- static → static, kept from the new address with the token page
- **Undo now**
- DHCP with no DHCP server, reverted automatically by the 3-minute timer (dhclient was stopped)
- DNS changing together with the IP, reverted with it

NetworkManager and netplan are covered by unit tests against sample configs. Neither has been tried on a real machine yet.
