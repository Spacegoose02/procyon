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
