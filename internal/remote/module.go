// Package remote is the Remote access page: reach the server from outside
// the home network without exposing Procyon to the internet, through
// Tailscale (no ports to open) or a WireGuard server (one UDP port).
package remote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Runner runs a command and returns its combined output; tests replace it.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs a command with an argument list (never a shell).
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.Bytes(), err
}

// Module serves /api/remote/. It implements server.Module.
type Module struct {
	Dir           string // <data>/remote
	OSRelease     string // /etc/os-release
	Keyring       string // Tailscale's apt signing key
	AptList       string // Tailscale's apt source
	TailscaleRepo string // https://pkgs.tailscale.com/stable
	ProcRoute     string // /proc/net/route
	ProcForward   string // /proc/sys/net/ipv4/ip_forward
	SysctlFile    string // keeps forwarding on after a reboot
	PublicIPURL   string // answers with the caller's public IP, for the Detect button
	Run           Runner
	LookPath      func(string) (string, error)
	HTTP          *http.Client
	Now           func() time.Time
	Sleep         func(time.Duration)
	Interfaces    func() (LAN, error) // the home network; nil = detect from the default route

	mu       sync.Mutex // settings and applying them
	ts       TSSettings
	wg       WGSettings
	wgErr    string
	tsMu     sync.Mutex // the running tailscale up
	tsCancel context.CancelFunc
	tsBusy   bool
	tsErr    string
}

// New loads settings from <data>/remote.
func New(data string) *Module {
	m := &Module{
		Dir: filepath.Join(data, "remote"), OSRelease: "/etc/os-release",
		Keyring:       "/usr/share/keyrings/tailscale-archive-keyring.gpg",
		AptList:       "/etc/apt/sources.list.d/tailscale.list",
		TailscaleRepo: "https://pkgs.tailscale.com/stable",
		ProcRoute:     "/proc/net/route", ProcForward: "/proc/sys/net/ipv4/ip_forward",
		SysctlFile:  "/etc/sysctl.d/90-procyon-remote.conf",
		PublicIPURL: "https://api.ipify.org",
		Run:         ExecRunner, LookPath: exec.LookPath, HTTP: &http.Client{Timeout: 30 * time.Second},
		Now: time.Now, Sleep: time.Sleep, wg: DefaultWG(),
	}
	m.load()
	return m
}

type settingsFile struct {
	Tailscale TSSettings `json:"tailscale"`
	WireGuard WGSettings `json:"wireguard"`
}

func (m *Module) load() {
	b, err := os.ReadFile(filepath.Join(m.Dir, "settings.json"))
	if err != nil {
		return
	}
	f := settingsFile{WireGuard: DefaultWG()}
	if json.Unmarshal(b, &f) != nil {
		return
	}
	if f.Tailscale.Validate() == nil {
		m.ts = f.Tailscale
	}
	if f.WireGuard.Peers == nil {
		f.WireGuard.Peers = []Peer{}
	}
	if f.WireGuard.Validate(nil) == nil {
		m.wg = f.WireGuard
	}
}

// save writes both settings (0600: the file holds WireGuard private keys).
// The caller holds m.mu.
func (m *Module) save() error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(settingsFile{Tailscale: m.ts, WireGuard: m.wg}, "", "  ")
	return writeFileAtomic(filepath.Join(m.Dir, "settings.json"), b, 0o600)
}

// ---------- home network ----------

// LAN is the home network: the interface with the default route.
type LAN struct {
	Iface   string `json:"interface"`
	Address string `json:"address"` // the server's address on it
	Subnet  string `json:"subnet"`
}

func (m *Module) lan(override string) (LAN, error) {
	if m.Interfaces != nil {
		l, err := m.Interfaces()
		if err == nil && override != "" {
			l.Iface = override
		}
		return l, err
	}
	name := override
	if name == "" {
		name = defaultIface(m.ProcRoute)
	}
	if name == "" {
		return LAN{}, errors.New("this server has no default route")
	}
	ifc, err := net.InterfaceByName(name)
	if err != nil {
		return LAN{Iface: name}, err
	}
	addrs, _ := ifc.Addrs()
	for _, a := range addrs {
		ipn, ok := a.(*net.IPNet)
		if !ok || ipn.IP.To4() == nil {
			continue
		}
		p, err := netip.ParsePrefix(ipn.String())
		if err != nil {
			continue
		}
		return LAN{Iface: name, Address: p.Addr().String(), Subnet: p.Masked().String()}, nil
	}
	return LAN{Iface: name}, fmt.Errorf("%s has no IPv4 address", name)
}

// defaultIface reads the IPv4 default route's interface.
func defaultIface(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	best, bestMetric := "", uint64(1<<63)
	for i, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 8 || f[1] != "00000000" || f[7] != "00000000" {
			continue
		}
		if strings.HasPrefix(f[0], "wg") || strings.HasPrefix(f[0], "tailscale") {
			continue // a full tunnel on the server itself isn't the home network
		}
		metric, _ := strconv.ParseUint(f[6], 10, 64)
		if metric < bestMetric {
			best, bestMetric = f[0], metric
		}
	}
	return best
}

// enableForwarding turns IPv4 forwarding on now and after reboots. Docker
// usually has it on already; subnet routing and WireGuard need it.
func (m *Module) enableForwarding() error {
	if b, err := os.ReadFile(m.ProcForward); err != nil || strings.TrimSpace(string(b)) != "1" {
		if err := os.WriteFile(m.ProcForward, []byte("1\n"), 0o644); err != nil {
			return fmt.Errorf("turning on IP forwarding: %w", err)
		}
	}
	want := "# Added by Procyon (Remote access): routing for Tailscale and WireGuard\nnet.ipv4.ip_forward = 1\n"
	if b, err := os.ReadFile(m.SysctlFile); err == nil && string(b) == want {
		return nil
	}
	return writeFileAtomic(m.SysctlFile, []byte(want), 0o644)
}

// ---------- Tailscale ----------

func (m *Module) has(bins ...string) bool {
	for _, b := range bins {
		if _, err := m.LookPath(b); err != nil {
			return false
		}
	}
	return true
}

func (m *Module) tsStatus(ctx context.Context) (*tsStatus, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	out, err := m.Run(ctx, "tailscale", "status", "--json")
	if st, perr := parseTSStatus(out); perr == nil && st.BackendState != "" {
		return st, nil
	}
	if err != nil {
		return nil, fmt.Errorf("tailscale: %s", firstLine(out, err))
	}
	return nil, errors.New("tailscale status gave no answer")
}

func firstLine(out []byte, err error) string {
	s := strings.TrimSpace(string(out))
	if s == "" {
		return err.Error()
	}
	l, _, _ := strings.Cut(s, "\n")
	return l
}

// TailscaleState reads Tailscale's status.
func (m *Module) TailscaleState(ctx context.Context) TSState {
	m.mu.Lock()
	set := m.ts
	m.mu.Unlock()
	l, _ := m.lan("")
	res := TSState{Settings: set, Advertised: set.advertised(&l), ApprovedRoutes: []string{}, Peers: []TSPeer{}}
	if res.Settings.Routes == nil {
		res.Settings.Routes = []string{}
	}
	m.tsMu.Lock()
	res.Connecting, res.Error = m.tsBusy, m.tsErr
	m.tsMu.Unlock()
	if res.Installed = m.has("tailscale"); !res.Installed {
		return res
	}
	st, err := m.tsStatus(ctx)
	if err != nil {
		if res.Error == "" {
			res.Error = err.Error()
		}
		return res
	}
	st.fill(&res)
	return res
}

// SaveTailscale stores settings and applies them when Tailscale is running.
func (m *Module) SaveTailscale(ctx context.Context, s TSSettings) error {
	if err := s.Validate(); err != nil {
		return err
	}
	m.mu.Lock()
	m.ts = s
	err := m.save()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	if !m.has("tailscale") {
		return nil
	}
	if st, err := m.tsStatus(ctx); err != nil || st.BackendState != "Running" {
		return nil // applied by the next Connect
	}
	return m.tsSet(ctx, s)
}

func (m *Module) tsSet(ctx context.Context, s TSSettings) error {
	l, _ := m.lan("")
	if len(s.advertised(&l)) > 0 || s.ExitNode {
		if err := m.enableForwarding(); err != nil {
			return err
		}
	}
	out, err := m.Run(ctx, "tailscale", append([]string{"set"}, s.prefArgs(&l)...)...)
	if err != nil {
		return fmt.Errorf("tailscale set: %s", firstLine(out, err))
	}
	return nil
}

// Connect runs tailscale up with the saved settings (and settings s when
// not nil). Without an auth key it waits for the login link and returns;
// tailscale up keeps waiting in the background until the login is done.
func (m *Module) Connect(ctx context.Context, s *TSSettings, authKey string) (TSState, error) {
	if !m.has("tailscale") {
		return TSState{}, errors.New("install Tailscale first")
	}
	authKey = strings.TrimSpace(authKey)
	if authKey != "" && !authKeyRe.MatchString(authKey) {
		return TSState{}, errors.New("an auth key starts with tskey- (create one under Settings → Keys in the Tailscale admin console)")
	}
	if s != nil {
		if err := s.Validate(); err != nil {
			return TSState{}, err
		}
		m.mu.Lock()
		m.ts = *s
		err := m.save()
		m.mu.Unlock()
		if err != nil {
			return TSState{}, err
		}
	}
	m.mu.Lock()
	set := m.ts
	m.mu.Unlock()
	l, _ := m.lan("")
	if len(set.advertised(&l)) > 0 || set.ExitNode {
		if err := m.enableForwarding(); err != nil {
			return TSState{}, err
		}
	}
	keyFile := ""
	if authKey != "" {
		if err := os.MkdirAll(m.Dir, 0o700); err != nil {
			return TSState{}, err
		}
		f, err := os.CreateTemp(m.Dir, "tskey-*.tmp")
		if err != nil {
			return TSState{}, err
		}
		_, err = f.WriteString(authKey)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		if err != nil {
			os.Remove(f.Name())
			return TSState{}, err
		}
		keyFile = f.Name() // CreateTemp makes it 0600
	}

	// A login link from before this run doesn't count as an answer.
	before := ""
	if st, err := m.tsStatus(ctx); err == nil {
		before = st.AuthURL
	}
	m.tsMu.Lock()
	if m.tsCancel != nil {
		m.tsCancel() // a login that was never finished
	}
	upCtx, cancel := context.WithTimeout(context.Background(), 15*time.Minute)
	done := make(chan struct{})
	m.tsCancel, m.tsBusy, m.tsErr = cancel, true, ""
	m.tsMu.Unlock()
	go func() {
		defer close(done)
		defer cancel()
		out, err := m.Run(upCtx, "tailscale", set.upArgs(&l, keyFile)...)
		if keyFile != "" {
			os.Remove(keyFile)
		}
		m.tsMu.Lock()
		defer m.tsMu.Unlock()
		if upCtx.Err() == nil || errors.Is(upCtx.Err(), context.DeadlineExceeded) {
			m.tsBusy = false
			m.tsCancel = nil
			if err != nil {
				m.tsErr = "tailscale up: " + firstLine(out, err)
			}
		}
	}()

	// Wait for the connection, or for a new login link (not with an auth
	// key, which needs no link).
	deadline := m.Now().Add(25 * time.Second)
	if authKey != "" {
		deadline = m.Now().Add(60 * time.Second)
	}
	for m.Now().Before(deadline) {
		select {
		case <-done:
			return m.TailscaleState(ctx), nil
		case <-ctx.Done():
			return TSState{}, ctx.Err()
		default:
		}
		if st, err := m.tsStatus(ctx); err == nil && (st.BackendState == "Running" || authKey == "" && st.AuthURL != "" && st.AuthURL != before) {
			break
		}
		m.Sleep(500 * time.Millisecond)
	}
	return m.TailscaleState(ctx), nil
}

// Disconnect stops Tailscale (tailscale down) or signs this server out of
// the tailnet (tailscale logout).
func (m *Module) Disconnect(ctx context.Context, logout bool) error {
	if !m.has("tailscale") {
		return errors.New("Tailscale isn't installed")
	}
	m.tsMu.Lock()
	if m.tsCancel != nil {
		m.tsCancel()
		m.tsCancel = nil
	}
	m.tsBusy, m.tsErr = false, ""
	m.tsMu.Unlock()
	cmd := "down"
	if logout {
		cmd = "logout"
	}
	out, err := m.Run(ctx, "tailscale", cmd)
	if err != nil {
		return fmt.Errorf("tailscale %s: %s", cmd, firstLine(out, err))
	}
	return nil
}

// ---------- WireGuard ----------

// WGPeerState is a peer as the page shows it (no keys but the public one).
type WGPeerState struct {
	Name          string     `json:"name"`
	Access        string     `json:"access"`
	Address       string     `json:"address"`
	PublicKey     string     `json:"publicKey"`
	HasConfig     bool       `json:"hasConfig"`
	Created       time.Time  `json:"created"`
	Endpoint      string     `json:"endpoint,omitempty"`
	LastHandshake *time.Time `json:"lastHandshake,omitempty"`
	Rx            int64      `json:"rx"`
	Tx            int64      `json:"tx"`
}

// WGPublic is the WireGuard settings without keys.
type WGPublic struct {
	Enabled    bool   `json:"enabled"`
	ListenPort int    `json:"listenPort"`
	Address    string `json:"address"`
	Endpoint   string `json:"endpoint"`
	DNS        string `json:"dns"`
	LANIface   string `json:"lanInterface"`
	PublicKey  string `json:"publicKey,omitempty"`
}

// WGState is the WireGuard half of GET /api/remote.
type WGState struct {
	Installed bool          `json:"installed"`
	Up        bool          `json:"up"`
	Error     string        `json:"error,omitempty"`
	Settings  WGPublic      `json:"settings"`
	Peers     []WGPeerState `json:"peers"`
}

func (s WGSettings) public() WGPublic {
	return WGPublic{Enabled: s.Enabled, ListenPort: s.ListenPort, Address: s.Address, Endpoint: s.Endpoint,
		DNS: s.DNS, LANIface: s.LANIface, PublicKey: s.PublicKey}
}

func (m *Module) wgInstalled() bool { return m.has("wg", "ip", "iptables") }

func (m *Module) linkUp(ctx context.Context) bool {
	_, err := m.Run(ctx, "ip", "link", "show", "dev", WGIface)
	return err == nil
}

// WireGuardState reads the settings and the live peer status.
func (m *Module) WireGuardState(ctx context.Context) WGState {
	m.mu.Lock()
	s, errText := m.wg, m.wgErr
	m.mu.Unlock()
	res := WGState{Installed: m.wgInstalled(), Error: errText, Settings: s.public(), Peers: []WGPeerState{}}
	live := map[string]PeerStatus{}
	if res.Installed {
		res.Up = m.linkUp(ctx)
		if res.Up {
			if out, err := m.Run(ctx, "wg", "show", WGIface, "dump"); err == nil {
				live = parseDump(string(out))
			}
		}
	}
	for _, p := range s.Peers {
		ps := WGPeerState{Name: p.Name, Access: p.Access, Address: p.Address, PublicKey: p.PublicKey,
			HasConfig: p.PrivateKey != "", Created: p.Created}
		if l, ok := live[p.PublicKey]; ok {
			ps.Endpoint, ps.Rx, ps.Tx = l.Endpoint, l.Rx, l.Tx
			if !l.LastHandshake.IsZero() {
				t := l.LastHandshake
				ps.LastHandshake = &t
			}
		}
		res.Peers = append(res.Peers, ps)
	}
	return res
}

// InstallWireGuard installs wg (the kernel already has WireGuard).
func (m *Module) InstallWireGuard(ctx context.Context) (string, error) {
	out, err := m.Run(ctx, "apt-get", "install", "-y", "-q", "--no-install-recommends", "wireguard-tools", "iproute2", "iptables")
	if err != nil {
		return tail(string(out), 15), fmt.Errorf("installing wireguard-tools failed: %w", err)
	}
	return tail(string(out), 15), nil
}

func (m *Module) ipt(ctx context.Context, table string, args ...string) error {
	out, err := m.Run(ctx, "iptables", append([]string{"-w", "-t", table}, args...)...)
	if err != nil {
		return fmt.Errorf("iptables %s: %s", strings.Join(args, " "), firstLine(out, err))
	}
	return nil
}

// fillChain makes chain hold exactly rules, and jumps to it first thing
// from parent.
func (m *Module) fillChain(ctx context.Context, table, chain, parent string, rules [][]string) error {
	_ = m.ipt(ctx, table, "-N", chain) // fails when it exists
	if err := m.ipt(ctx, table, "-F", chain); err != nil {
		return err
	}
	for _, r := range rules {
		if err := m.ipt(ctx, table, r...); err != nil {
			return err
		}
	}
	if m.ipt(ctx, table, "-C", parent, "-j", chain) != nil {
		return m.ipt(ctx, table, "-I", parent, "1", "-j", chain)
	}
	return nil
}

func (m *Module) dropChain(ctx context.Context, table, chain, parent string) {
	for i := 0; i < 10 && m.ipt(ctx, table, "-D", parent, "-j", chain) == nil; i++ {
	}
	_ = m.ipt(ctx, table, "-F", chain)
	_ = m.ipt(ctx, table, "-X", chain)
}

// applyWG brings the interface up with s, or takes it down when disabled.
// The caller holds m.mu.
func (m *Module) applyWG(ctx context.Context, s WGSettings) error {
	if !s.Enabled {
		return m.downWG(ctx)
	}
	if !m.wgInstalled() {
		return errors.New("WireGuard tools aren't installed")
	}
	lan, lerr := m.lan(s.LANIface)
	if lerr != nil && lan.Iface == "" {
		lan = LAN{}
	}
	if !m.linkUp(ctx) {
		if out, err := m.Run(ctx, "ip", "link", "add", "dev", WGIface, "type", "wireguard"); err != nil {
			return fmt.Errorf("creating %s: %s (the kernel needs WireGuard; in a Proxmox LXC, load it on the host)", WGIface, firstLine(out, err))
		}
	}
	f, err := os.CreateTemp(m.Dir, "wg-*.tmp") // 0600
	if err != nil {
		return err
	}
	_, err = f.WriteString(s.serverConf())
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	defer os.Remove(f.Name())
	if err != nil {
		return err
	}
	if out, err := m.Run(ctx, "wg", "syncconf", WGIface, f.Name()); err != nil {
		return fmt.Errorf("wg syncconf: %s", firstLine(out, err))
	}
	steps := [][]string{
		{"-4", "address", "flush", "dev", WGIface},
		{"address", "add", s.Address, "dev", WGIface},
		{"link", "set", "dev", WGIface, "mtu", wgMTU, "up"},
	}
	for _, a := range steps {
		if out, err := m.Run(ctx, "ip", a...); err != nil {
			return fmt.Errorf("ip %s: %s", strings.Join(a, " "), firstLine(out, err))
		}
	}
	if err := m.enableForwarding(); err != nil {
		return err
	}
	in, fwd, nat := s.firewall(lan)
	if err := m.fillChain(ctx, "filter", chainInput, "INPUT", in); err != nil {
		return err
	}
	if err := m.fillChain(ctx, "filter", chainForward, "FORWARD", fwd); err != nil {
		return err
	}
	return m.fillChain(ctx, "nat", chainNAT, "POSTROUTING", nat)
}

func (m *Module) downWG(ctx context.Context) error {
	if !m.has("ip") {
		return nil
	}
	if m.linkUp(ctx) {
		if out, err := m.Run(ctx, "ip", "link", "del", "dev", WGIface); err != nil {
			return fmt.Errorf("removing %s: %s", WGIface, firstLine(out, err))
		}
	}
	if m.has("iptables") {
		m.dropChain(ctx, "filter", chainInput, "INPUT")
		m.dropChain(ctx, "filter", chainForward, "FORWARD")
		m.dropChain(ctx, "nat", chainNAT, "POSTROUTING")
	}
	return nil
}

// commitWG validates next, applies it and stores it. On an apply error the
// settings are kept (so the page shows them) and the error is returned.
// The caller holds m.mu.
func (m *Module) commitWG(ctx context.Context, next WGSettings) error {
	lan, _ := m.lan(next.LANIface)
	if err := next.Validate(&lan); err != nil {
		return err
	}
	if next.Enabled && next.PrivateKey == "" {
		var err error
		if next.PrivateKey, next.PublicKey, err = GenerateKey(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	prev := m.wg
	m.wg = next
	if err := m.save(); err != nil {
		m.wg = prev
		return err
	}
	err := m.applyWG(ctx, next)
	m.wgErr = ""
	if err != nil {
		m.wgErr = err.Error()
	}
	return err
}

// SaveWireGuard changes the server settings. Keys and peers are kept.
func (m *Module) SaveWireGuard(ctx context.Context, in WGPublic) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	next := m.wg
	next.Peers = append([]Peer(nil), m.wg.Peers...)
	if in.Enabled && !m.wgInstalled() {
		return errors.New("install WireGuard first")
	}
	if len(next.Peers) > 0 {
		oldNet, _ := next.tunnel()
		probe := next
		probe.Address = in.Address
		if newNet, err := probe.tunnel(); err == nil && newNet.Masked() != oldNet.Masked() {
			return errors.New("remove the peers before changing the tunnel range")
		}
	}
	next.Enabled, next.ListenPort, next.Address, next.Endpoint, next.DNS, next.LANIface =
		in.Enabled, in.ListenPort, in.Address, in.Endpoint, in.DNS, strings.TrimSpace(in.LANIface)
	return m.commitWG(ctx, next)
}

// AddPeer creates a peer. pub is the device's own public key, or empty to
// generate a key pair (then the config and QR code can be shown).
func (m *Module) AddPeer(ctx context.Context, name, access, pub string) (WGPeerState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.wg.PrivateKey == "" {
		return WGPeerState{}, errors.New("turn the WireGuard server on first")
	}
	p, err := m.wg.NewPeer(name, access, pub, m.Now())
	if err != nil {
		return WGPeerState{}, err
	}
	next := m.wg
	next.Peers = append(append([]Peer(nil), m.wg.Peers...), p)
	if err := m.commitWG(ctx, next); err != nil {
		return WGPeerState{}, err
	}
	return WGPeerState{Name: p.Name, Access: p.Access, Address: p.Address, PublicKey: p.PublicKey, HasConfig: p.PrivateKey != "", Created: p.Created}, nil
}

func (m *Module) findPeer(name string) int {
	for i, p := range m.wg.Peers {
		if strings.EqualFold(p.Name, name) {
			return i
		}
	}
	return -1
}

// SetPeerAccess changes what a peer can reach.
func (m *Module) SetPeerAccess(ctx context.Context, name, access string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.findPeer(name)
	if i < 0 {
		return fmt.Errorf("no peer named %s", name)
	}
	next := m.wg
	next.Peers = append([]Peer(nil), m.wg.Peers...)
	next.Peers[i].Access = access
	return m.commitWG(ctx, next)
}

// RemovePeer deletes a peer; its device can no longer connect.
func (m *Module) RemovePeer(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.findPeer(name)
	if i < 0 {
		return fmt.Errorf("no peer named %s", name)
	}
	next := m.wg
	next.Peers = append(append([]Peer(nil), m.wg.Peers[:i]...), m.wg.Peers[i+1:]...)
	return m.commitWG(ctx, next)
}

// PeerConfig is the config file text for a peer.
func (m *Module) PeerConfig(name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	i := m.findPeer(name)
	if i < 0 {
		return "", fmt.Errorf("no peer named %s", name)
	}
	lan, _ := m.lan(m.wg.LANIface)
	return m.wg.PeerConf(m.wg.Peers[i], &lan)
}

// RunLoop brings WireGuard up at start (installing the tools after a
// configuration restore) and puts it back if the interface or the firewall
// jumps disappear, e.g. after a firewall reload.
func (m *Module) RunLoop(ctx context.Context) {
	check := func(first bool) {
		m.mu.Lock()
		defer m.mu.Unlock()
		s := m.wg
		if !s.Enabled {
			return
		}
		if first && !m.wgInstalled() {
			if _, err := m.InstallWireGuard(ctx); err != nil {
				m.wgErr = err.Error()
				return
			}
		}
		if !first && m.linkUp(ctx) && m.ipt(ctx, "filter", "-C", "FORWARD", "-j", chainForward) == nil &&
			m.ipt(ctx, "nat", "-C", "POSTROUTING", "-j", chainNAT) == nil {
			return
		}
		m.wgErr = ""
		if err := m.applyWG(ctx, s); err != nil {
			m.wgErr = err.Error()
		}
	}
	check(true)
	t := time.NewTicker(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			check(false)
		}
	}
}

// PublicIP asks PublicIPURL for this network's public IP (the Detect button).
func (m *Module) PublicIP(ctx context.Context) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, m.PublicIPURL, nil)
	if err != nil {
		return "", err
	}
	resp, err := m.HTTP.Do(req)
	if err != nil {
		return "", fmt.Errorf("couldn't look up the public IP: %w", err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 100))
	a, err := netip.ParseAddr(strings.TrimSpace(string(b)))
	if resp.StatusCode != http.StatusOK || err != nil {
		return "", errors.New("couldn't look up the public IP")
	}
	return a.String(), nil
}
