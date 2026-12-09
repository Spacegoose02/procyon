package remote

import (
	"crypto/ecdh"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"net/netip"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// WireGuard runs as a kernel interface that Procyon sets up itself with ip,
// wg and iptables (argument lists, no wg-quick and no shell hooks).
const (
	WGIface        = "wg-procyon"
	DefaultWGPort  = 51820
	DefaultWGNet   = "10.253.0.1/24"
	wgMTU          = "1420"
	chainForward   = "PROCYON-WG"
	chainInput     = "PROCYON-WG-IN"
	chainNAT       = "PROCYON-WG-NAT"
	maxPeers       = 250
	keepaliveSecs  = 25
	AccessServer   = "server" // this server and its apps only
	AccessLAN      = "lan"    // this server and the home network
	AccessFull     = "full"   // all traffic, internet included, through home
	defaultAccess  = AccessLAN
	maxDNSServers  = 3
	maxEndpointLen = 253
)

var (
	peerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,31}$`)
	hostLabel  = `[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?`
	hostnameRe = regexp.MustCompile(`^` + hostLabel + `(\.` + hostLabel + `)*$`)
	ifaceRe    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,14}$`)
)

// WGSettings is the WireGuard server. It is stored with the private keys in
// <data>/remote/wireguard.json (0600) and never sent to the browser whole.
type WGSettings struct {
	Enabled    bool   `json:"enabled"`
	ListenPort int    `json:"listenPort"`
	Address    string `json:"address"`  // server address in the tunnel, e.g. 10.253.0.1/24
	Endpoint   string `json:"endpoint"` // public name or IP that peers dial
	DNS        string `json:"dns"`      // optional DNS servers for peers, comma separated
	LANIface   string `json:"lanInterface,omitempty"`
	PrivateKey string `json:"privateKey,omitempty"`
	PublicKey  string `json:"publicKey,omitempty"`
	Peers      []Peer `json:"peers"`
}

// Peer is a phone or laptop that connects to the WireGuard server.
type Peer struct {
	Name         string    `json:"name"`
	Access       string    `json:"access"`
	Address      string    `json:"address"` // e.g. 10.253.0.2/32
	PublicKey    string    `json:"publicKey"`
	PrivateKey   string    `json:"privateKey,omitempty"` // empty when the device brought its own key
	PresharedKey string    `json:"presharedKey,omitempty"`
	Created      time.Time `json:"created"`
}

// DefaultWG is the WireGuard server before it is set up.
func DefaultWG() WGSettings {
	return WGSettings{ListenPort: DefaultWGPort, Address: DefaultWGNet, Peers: []Peer{}}
}

// GenerateKey returns a WireGuard private key and its public key (base64),
// the same as wg genkey | wg pubkey.
func GenerateKey() (priv, pub string, err error) {
	var k [32]byte
	if _, err := rand.Read(k[:]); err != nil {
		return "", "", err
	}
	k[0] &= 248
	k[31] = (k[31] & 127) | 64
	pk, err := ecdh.X25519().NewPrivateKey(k[:])
	if err != nil {
		return "", "", err
	}
	return base64.StdEncoding.EncodeToString(k[:]), base64.StdEncoding.EncodeToString(pk.PublicKey().Bytes()), nil
}

// PublicKeyOf derives the public key of a base64 private key.
func PublicKeyOf(priv string) (string, error) {
	b, err := decodeKey(priv)
	if err != nil {
		return "", err
	}
	pk, err := ecdh.X25519().NewPrivateKey(b)
	if err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(pk.PublicKey().Bytes()), nil
}

func generatePSK() (string, error) {
	var k [32]byte
	if _, err := rand.Read(k[:]); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(k[:]), nil
}

func decodeKey(s string) ([]byte, error) {
	b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(s))
	if err != nil || len(b) != 32 || base64.StdEncoding.EncodeToString(b) != strings.TrimSpace(s) {
		return nil, errors.New("a WireGuard key is 44 characters of base64 (32 bytes)")
	}
	return b, nil
}

// tunnel returns the server address and the tunnel subnet.
func (s WGSettings) tunnel() (netip.Prefix, error) {
	p, err := netip.ParsePrefix(strings.TrimSpace(s.Address))
	if err != nil || !p.Addr().Is4() {
		return netip.Prefix{}, errors.New("tunnel address must be an IPv4 address with a prefix, like 10.253.0.1/24")
	}
	if p.Bits() < 16 || p.Bits() > 29 {
		return netip.Prefix{}, errors.New("tunnel subnet must be between /16 and /29")
	}
	net := p.Masked()
	if p.Addr() == net.Addr() || p.Addr() == lastAddr(net) {
		return netip.Prefix{}, errors.New("the server's tunnel address can't be the subnet's first or last address")
	}
	if !p.Addr().IsPrivate() && !isCGNAT(p.Addr()) {
		return netip.Prefix{}, errors.New("use a private range for the tunnel (10.x, 172.16–31.x or 192.168.x)")
	}
	if isCGNAT(p.Addr()) {
		return netip.Prefix{}, errors.New("100.64.0.0/10 is used by Tailscale; pick another range for WireGuard")
	}
	return p, nil
}

func isCGNAT(a netip.Addr) bool { return netip.MustParsePrefix("100.64.0.0/10").Contains(a) }

func lastAddr(p netip.Prefix) netip.Addr {
	b := p.Masked().Addr().As4()
	n := uint32(b[0])<<24 | uint32(b[1])<<16 | uint32(b[2])<<8 | uint32(b[3])
	n |= (1 << (32 - p.Bits())) - 1
	return netip.AddrFrom4([4]byte{byte(n >> 24), byte(n >> 16), byte(n >> 8), byte(n)})
}

// dnsList parses the DNS field.
func (s WGSettings) dnsList() ([]string, error) {
	var res []string
	for _, f := range strings.Split(s.DNS, ",") {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		a, err := netip.ParseAddr(f)
		if err != nil || a.Zone() != "" {
			return nil, fmt.Errorf("DNS server %q isn't an IP address", f)
		}
		res = append(res, a.String())
	}
	if len(res) > maxDNSServers {
		return nil, fmt.Errorf("at most %d DNS servers", maxDNSServers)
	}
	return res, nil
}

// endpoint is host:port for a peer config (IPv6 in brackets).
func (s WGSettings) endpoint() string {
	h := strings.TrimSpace(s.Endpoint)
	if a, err := netip.ParseAddr(h); err == nil && a.Is6() {
		h = "[" + a.String() + "]"
	}
	return h + ":" + strconv.Itoa(s.ListenPort)
}

func validEndpoint(h string) error {
	if h == "" {
		return errors.New("enter the public address peers connect to (your home's public IP or a DNS name for it)")
	}
	if len(h) > maxEndpointLen {
		return errors.New("public address is too long")
	}
	if a, err := netip.ParseAddr(h); err == nil {
		if a.Zone() != "" || a.IsUnspecified() || a.IsLoopback() || a.IsMulticast() {
			return fmt.Errorf("%s can't be reached by peers", h)
		}
		return nil
	}
	if !hostnameRe.MatchString(h) || !strings.Contains(h, ".") {
		return fmt.Errorf("%q isn't an IP address or a full DNS name", h)
	}
	return nil
}

// Validate checks everything that reaches ip, wg and iptables or a peer
// config. lan is the home network, used to catch overlapping ranges.
func (s *WGSettings) Validate(lan *LAN) error {
	s.Endpoint, s.DNS, s.Address = strings.TrimSpace(s.Endpoint), strings.TrimSpace(s.DNS), strings.TrimSpace(s.Address)
	if s.ListenPort < 1 || s.ListenPort > 65535 {
		return errors.New("port must be between 1 and 65535")
	}
	tun, err := s.tunnel()
	if err != nil {
		return err
	}
	if lan != nil && lan.Subnet != "" {
		if l, err := netip.ParsePrefix(lan.Subnet); err == nil && l.Overlaps(tun.Masked()) {
			return fmt.Errorf("the tunnel range %s overlaps the home network %s; pick another one", tun.Masked(), l)
		}
	}
	if s.Enabled || s.Endpoint != "" {
		if err := validEndpoint(s.Endpoint); err != nil {
			return err
		}
	}
	if _, err := s.dnsList(); err != nil {
		return err
	}
	if s.LANIface != "" && !ifaceRe.MatchString(s.LANIface) {
		return fmt.Errorf("bad interface name %q", s.LANIface)
	}
	if s.PrivateKey != "" {
		pub, err := PublicKeyOf(s.PrivateKey)
		if err != nil {
			return fmt.Errorf("server key: %w", err)
		}
		s.PublicKey = pub
	}
	if len(s.Peers) > maxPeers {
		return fmt.Errorf("at most %d peers", maxPeers)
	}
	names, addrs, keys := map[string]bool{}, map[netip.Addr]bool{tun.Addr(): true}, map[string]bool{}
	for i := range s.Peers {
		p := &s.Peers[i]
		if err := p.validate(tun); err != nil {
			return fmt.Errorf("peer %s: %w", p.Name, err)
		}
		lower := strings.ToLower(p.Name)
		a := netip.MustParsePrefix(p.Address).Addr()
		if names[lower] {
			return fmt.Errorf("two peers are named %s", p.Name)
		}
		if addrs[a] {
			return fmt.Errorf("peer %s: address %s is already used", p.Name, a)
		}
		if keys[p.PublicKey] || p.PublicKey == s.PublicKey {
			return fmt.Errorf("peer %s: its key is already used", p.Name)
		}
		names[lower], addrs[a], keys[p.PublicKey] = true, true, true
	}
	return nil
}

func (p *Peer) validate(tun netip.Prefix) error {
	if !peerNameRe.MatchString(p.Name) {
		return errors.New("use 1 to 32 letters, digits, - or _ for the name, starting with a letter or digit")
	}
	switch p.Access {
	case AccessServer, AccessLAN, AccessFull:
	default:
		return fmt.Errorf("access must be %s, %s or %s", AccessServer, AccessLAN, AccessFull)
	}
	a, err := netip.ParsePrefix(p.Address)
	if err != nil || a.Bits() != 32 || !a.Addr().Is4() {
		return errors.New("address must be a single IPv4 address like 10.253.0.2/32")
	}
	if !tun.Masked().Contains(a.Addr()) || a.Addr() == tun.Masked().Addr() || a.Addr() == lastAddr(tun) {
		return fmt.Errorf("address %s is outside the tunnel range %s", a.Addr(), tun.Masked())
	}
	if _, err := decodeKey(p.PublicKey); err != nil {
		return fmt.Errorf("public key: %w", err)
	}
	if p.PrivateKey != "" {
		pub, err := PublicKeyOf(p.PrivateKey)
		if err != nil {
			return fmt.Errorf("private key: %w", err)
		}
		if pub != p.PublicKey {
			return errors.New("private and public keys don't match")
		}
	}
	if p.PresharedKey != "" {
		if _, err := decodeKey(p.PresharedKey); err != nil {
			return fmt.Errorf("preshared key: %w", err)
		}
	}
	return nil
}

// nextAddress is the first free address in the tunnel for a new peer.
func (s WGSettings) nextAddress() (string, error) {
	tun, err := s.tunnel()
	if err != nil {
		return "", err
	}
	used := map[netip.Addr]bool{tun.Addr(): true}
	for _, p := range s.Peers {
		if a, err := netip.ParsePrefix(p.Address); err == nil {
			used[a.Addr()] = true
		}
	}
	last := lastAddr(tun)
	for a := tun.Masked().Addr().Next(); a.IsValid() && a != last; a = a.Next() {
		if !used[a] {
			return netip.PrefixFrom(a, 32).String(), nil
		}
	}
	return "", errors.New("the tunnel range is full")
}

// NewPeer makes a peer with a fresh key pair, or with the device's own
// public key when pub is set (then Procyon can't show its config).
func (s WGSettings) NewPeer(name, access, pub string, now time.Time) (Peer, error) {
	if access == "" {
		access = defaultAccess
	}
	addr, err := s.nextAddress()
	if err != nil {
		return Peer{}, err
	}
	psk, err := generatePSK()
	if err != nil {
		return Peer{}, err
	}
	p := Peer{Name: strings.TrimSpace(name), Access: access, Address: addr, PresharedKey: psk, Created: now.UTC()}
	if pub = strings.TrimSpace(pub); pub != "" {
		p.PublicKey = pub
	} else if p.PrivateKey, p.PublicKey, err = GenerateKey(); err != nil {
		return Peer{}, err
	}
	tun, _ := s.tunnel()
	return p, p.validate(tun)
}

// serverConf is the wg setconf file: the server key, port and peers. It
// holds no wg-quick fields (Address, DNS, PostUp), which wg rejects.
func (s WGSettings) serverConf() string {
	var b strings.Builder
	fmt.Fprintf(&b, "[Interface]\nPrivateKey = %s\nListenPort = %d\n", s.PrivateKey, s.ListenPort)
	for _, p := range s.Peers {
		fmt.Fprintf(&b, "\n# %s\n[Peer]\nPublicKey = %s\n", p.Name, p.PublicKey)
		if p.PresharedKey != "" {
			fmt.Fprintf(&b, "PresharedKey = %s\n", p.PresharedKey)
		}
		fmt.Fprintf(&b, "AllowedIPs = %s\n", p.Address)
	}
	return b.String()
}

// peerAllowedIPs is what a peer sends through the tunnel.
func (s WGSettings) peerAllowedIPs(p Peer, lan *LAN) []string {
	tun, _ := s.tunnel()
	switch p.Access {
	case AccessFull:
		return []string{"0.0.0.0/0", "::/0"}
	case AccessLAN:
		if lan != nil && lan.Subnet != "" {
			return []string{tun.Masked().String(), lan.Subnet}
		}
	}
	return []string{tun.Masked().String()}
}

// PeerConf is the config file a peer imports (wg-quick format, which the
// WireGuard apps read and show as a QR code).
func (s WGSettings) PeerConf(p Peer, lan *LAN) (string, error) {
	if p.PrivateKey == "" {
		return "", errors.New("this peer brought its own key, so Procyon doesn't have its config")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "# %s on Procyon\n[Interface]\nPrivateKey = %s\nAddress = %s\n", p.Name, p.PrivateKey, p.Address)
	if dns, _ := s.dnsList(); len(dns) > 0 {
		fmt.Fprintf(&b, "DNS = %s\n", strings.Join(dns, ", "))
	}
	fmt.Fprintf(&b, "\n[Peer]\nPublicKey = %s\n", s.PublicKey)
	if p.PresharedKey != "" {
		fmt.Fprintf(&b, "PresharedKey = %s\n", p.PresharedKey)
	}
	fmt.Fprintf(&b, "Endpoint = %s\nAllowedIPs = %s\nPersistentKeepalive = %d\n", s.endpoint(), strings.Join(s.peerAllowedIPs(p, lan), ", "), keepaliveSecs)
	return b.String(), nil
}

// firewall returns the iptables argument lists that fill Procyon's chains:
// the WireGuard port is open, peers with "server" access can only reach
// this server (and its apps), "lan" peers the home network too, and "full"
// peers anything. Peers can't reach each other.
func (s WGSettings) firewall(lan LAN) (input, forward, nat [][]string) {
	tun, _ := s.tunnel()
	input = [][]string{{"-A", chainInput, "-p", "udp", "--dport", strconv.Itoa(s.ListenPort), "-j", "ACCEPT"}}
	forward = [][]string{
		{"-A", chainForward, "-o", WGIface, "-m", "conntrack", "--ctstate", "RELATED,ESTABLISHED", "-j", "ACCEPT"},
		{"-A", chainForward, "-i", WGIface, "-o", WGIface, "-j", "DROP"},
	}
	peers := append([]Peer(nil), s.Peers...)
	sort.SliceStable(peers, func(i, j int) bool { return peers[i].Address < peers[j].Address })
	for _, p := range peers {
		switch p.Access {
		case AccessFull:
			forward = append(forward, []string{"-A", chainForward, "-i", WGIface, "-s", p.Address, "-j", "ACCEPT"})
		case AccessLAN:
			if lan.Subnet != "" {
				forward = append(forward, []string{"-A", chainForward, "-i", WGIface, "-s", p.Address, "-d", lan.Subnet, "-j", "ACCEPT"})
			}
		}
	}
	// Anything else from the tunnel that leaves through the home network
	// interface is dropped. Traffic to the server's own apps (Docker
	// published ports) goes to Docker's bridges and isn't affected.
	if lan.Iface != "" {
		forward = append(forward, []string{"-A", chainForward, "-i", WGIface, "-o", lan.Iface, "-j", "DROP"})
		nat = [][]string{{"-A", chainNAT, "-s", tun.Masked().String(), "-o", lan.Iface, "-j", "MASQUERADE"}}
	}
	forward = append(forward, []string{"-A", chainForward, "-i", WGIface, "-j", "RETURN"})
	return input, forward, nat
}

// PeerStatus is one line of wg show <iface> dump.
type PeerStatus struct {
	Endpoint      string
	LastHandshake time.Time
	Rx, Tx        int64
}

// parseDump reads wg show <iface> dump into a map by public key. Private
// and preshared keys in the dump are skipped.
func parseDump(out string) map[string]PeerStatus {
	res := map[string]PeerStatus{}
	for i, line := range strings.Split(strings.TrimSpace(out), "\n") {
		f := strings.Split(line, "\t")
		if i == 0 || len(f) < 8 {
			continue
		}
		ps := PeerStatus{}
		if f[2] != "(none)" {
			ps.Endpoint = f[2]
		}
		if t, err := strconv.ParseInt(f[4], 10, 64); err == nil && t > 0 {
			ps.LastHandshake = time.Unix(t, 0).UTC()
		}
		ps.Rx, _ = strconv.ParseInt(f[5], 10, 64)
		ps.Tx, _ = strconv.ParseInt(f[6], 10, 64)
		res[f[0]] = ps
	}
	return res
}
