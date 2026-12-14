# Reverse proxy and HTTPS

Procyon has a reverse proxy built in. Give an app a hostname such as `jellyfin.example.com` or `jellyfin.lan`,
and Procyon sends requests for that name to the app and gets a certificate for it. Procyon itself is served over
HTTPS too, on its IP address and on its own hostname if you set one. There is no separate proxy container to run.

![Proxy page](screenshots/21-proxy.png)

## How it works

- **Port 80** is the port Procyon's web UI already uses. Requests are sorted by the name in the address bar:
  a name that has a route goes to its app, and everything else (the server's IP, an unknown name) reaches Procyon
  as before. Nothing changes until you add a hostname.
- **Port 443** opens when you turn on **HTTPS** on the **Proxy** page. The same routing applies.
- **Port handover.** If port 80 was taken when Procyon was installed (CasaOS, say), the installer put Procyon on
  the first free port from 8080 up. Once you add a hostname or turn on HTTPS, the proxy opens port 80 on its own, and if something else
  still holds it, the Proxy page says so and Procyon retries every minute. After you remove CasaOS, port 80 is
  picked up without a restart. Procyon's web UI stays on its port as well. To move it back to port 80 for good, use
  **Networks → Server network → Web UI port → Change** (see [Web UI port](NETWORKING.md#web-ui-port)).
- An app that publishes host port 80 or 443 itself can't run next to the proxy. Give it another host port and a
  hostname instead.

Requests to apps keep the original `Host` header and get `X-Forwarded-For`, `X-Forwarded-Proto` and
`X-Forwarded-Host`. Websockets, streaming and large uploads work.

## Hostnames for apps

Set a hostname in three places:

- **Install and edit form → Web address** (single-container apps): hostname, port (empty means the Web UI port)
  and certificate.
- **Proxy page → Add hostname** for any app, including multi-container apps, or for a URL that isn't a Procyon app
  (your router at `http://192.168.1.1`, a Home Assistant box, another server). `#/proxy/<app>` opens the form for an
  app.
- **The assistant:** "give jellyfin the name movies.example.com".

![Add hostname](screenshots/22-proxy-add-hostname.png)

The app card then shows a link with the hostname next to **Open**.

**Where the proxy sends traffic.** The port is normally the app's published host port, so the proxy connects to
`127.0.0.1:<port>`. For an app on host networking it does the same. An app with its own LAN IP (macvlan) is reached at
that IP, and an app that publishes no ports is reached at its container's IP on the app's bridge network (use the
container port then). Tick **App speaks HTTPS** for apps that only serve HTTPS on that port, such as UniFi or
Portainer's 9443. Their own certificate isn't checked.

**DNS.** Every name must point at the server:

- Public names (`*.example.com`): an A record for your public IP, with the router forwarding ports to the server.
  Behind CGNAT or without port forwarding, use the Cloudflare DNS challenge and a local DNS entry instead.
- LAN names (`*.lan`, `*.home.arpa`, `*.local`): a DNS entry in your router, Pi-hole or AdGuard Home pointing at
  the server's LAN IP. A wildcard entry (`*.lan → 192.168.1.10`) covers every app at once.

## Certificates

Each hostname has a certificate mode:

| Mode | What it does |
|---|---|
| **Automatic** (default) | Let's Encrypt for public domains, the local certificate for `.lan`, `.local`, `.home.arpa`, `.internal` and single-word names |
| **Let's Encrypt** | A publicly trusted certificate. Renewed 30 days before it expires |
| **Local certificate** | Signed by the server's own certificate authority (CA). Valid for 397 days and renewed automatically |
| **HTTP only** | No certificate; the name is served on port 80 only |

Until a Let's Encrypt certificate arrives, the name is served with a local certificate so it keeps working.
**Redirect** sends `http://` visits to `https://` once a name has a certificate. The server's IP address is never
redirected, so you can always reach Procyon over plain HTTP on the LAN.

### Let's Encrypt challenges

Let's Encrypt has to check that you control each name. Pick one way on the Proxy page:

- **HTTP challenge (port 80).** Let's Encrypt connects to `http://<name>/.well-known/acme-challenge/…`. Forward
  port 80 on your router to the server's HTTP port.
- **TLS challenge (port 443).** The same over port 443, for ISPs that block port 80. Forward port 443 to the
  server's HTTPS port.
- **DNS challenge (Cloudflare).** Procyon adds a `_acme-challenge` TXT record through the Cloudflare API, waits
  until 1.1.1.1 sees it, and removes it afterwards. Nothing has to be reachable from the internet, so it also works
  for names that only resolve on your LAN. Create a token at dash.cloudflare.com → My Profile → API Tokens with the
  **Edit zone DNS** template for your domain's zone. The token is stored on the server and never sent back to the
  browser.

A failed attempt is shown under the name with the reason and a hint, and retried after 1, 2, 4, 8, then 16 hours
(Let's Encrypt limits failures). **Renew** retries immediately. **Staging** under Advanced uses Let's Encrypt's test
server, whose certificates browsers don't trust, for trying out a setup without hitting rate limits. **ACME
directory** points at another ACME CA (ZeroSSL, step-ca, Pebble).

The email address is optional; Let's Encrypt uses it for account notices.

### The local certificate authority

On first use Procyon creates **Procyon Local CA (<server name>)**, valid for 20 years. It signs certificates for LAN
names and a default certificate that covers the server's name, `<name>.local`, `localhost` and its LAN IP addresses
(Docker bridges are left out). The default certificate is reissued when the server's addresses change.

Browsers warn about these certificates until you trust the CA once on each device. **Download CA certificate** on
the Proxy page (or `http://<server>/api/proxy/ca.crt`, which works without logging in) and import it:

- **Windows:** open the file → Install Certificate → Local Machine → Trusted Root Certification Authorities.
- **macOS:** open it in Keychain Access (System keychain) and set it to Always Trust.
- **iPhone and iPad:** install the downloaded profile in Settings, then turn on full trust in General → About →
  Certificate Trust Settings.
- **Android:** Settings → Security → Encryption & credentials → Install a certificate → CA certificate.
- **Linux:** copy it to `/usr/local/share/ca-certificates/procyon.crt` and run `sudo update-ca-certificates`.
  Firefox keeps its own list (Settings → Privacy & Security → Certificates).

Compare the SHA-256 fingerprint shown on the Proxy page with the one your device displays.

## Files

Everything lives in `/var/lib/procyon/proxy/`:

| File | What |
|---|---|
| `config.json` | Settings and routes (including the Cloudflare token) |
| `ca.crt`, `ca.key` | The local CA |
| `local/<name>.crt/.key` | Certificates signed by the local CA (`_default` is the IP certificate) |
| `acme/<name>.crt/.key` | Let's Encrypt certificates |
| `account.key` | The ACME account key |

Configuration backups include this folder, so a restored server keeps its certificates and devices keep trusting
its CA.

## API

| Method | Path | Notes |
|---|---|---|
| GET | `/api/proxy` | Settings (without the token), Procyon's hostname, routes with upstream, certificate and status, ports |
| PUT | `/api/proxy/settings` | `{https, httpPort, httpsPort, redirectHttp, hostname, hostnameTls, email, challenge, staging, directory, cloudflareToken}`. An empty token keeps the saved one |
| POST | `/api/proxy/routes` | `{hostname, app, port, url, tls, upstreamTls}`: either `app` and `port`, or `url` |
| PUT | `/api/proxy/routes/{host}` | Replace (or rename) the route for `host` |
| DELETE | `/api/proxy/routes/{host}` | Remove a route. The app is not touched |
| POST | `/api/proxy/renew/{host}` | Request a Let's Encrypt certificate now. Answers 202 while it's still running |
| GET | `/api/proxy/ca.crt` | The local CA certificate. Public |

## AI tools

`proxy_status` (read-only), and `proxy_route_set`, `proxy_route_remove`, `proxy_settings_set` and `proxy_renew`,
which ask before they run.

## Testing

`go test ./internal/proxy` covers validation, routing, redirects, the local CA, the HTTPS listener, port takeover and
the Cloudflare client. `TestPebble` gets real certificates over all three challenges from
[Pebble](https://github.com/letsencrypt/pebble), Let's Encrypt's test server. CI runs it in the `acme` job; to run
it locally:

```bash
go install github.com/letsencrypt/pebble/v2/cmd/pebble@v2.10.3 github.com/letsencrypt/pebble/v2/cmd/pebble-challtestsrv@v2.10.3
pebble-challtestsrv -defaultIPv4 127.0.0.1 -dnsserver 127.0.0.1:8053 -http01 "" -https01 "" -tlsalpn01 "" -doh "" &
PEBBLE_VA_NOSLEEP=1 pebble -config pebble.json -dnsserver 127.0.0.1:8053 &   # config as in .github/workflows/ci.yml
PROCYON_TEST_ACME=https://127.0.0.1:14000/dir PROCYON_TEST_CHALLTESTSRV=http://127.0.0.1:8055 go test -run Pebble ./internal/proxy
```

## Limits

- No wildcard certificates; each name gets its own.
- The DNS challenge supports Cloudflare only.
- No login gate in front of apps (forward auth). Apps use their own logins.
- Only HTTP and HTTPS. Other TCP or UDP ports (game servers, MQTT) still use port mappings.
