package remote

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Tailscale is installed from Tailscale's own apt repository and driven with
// the tailscale CLI. Its state (login, keys) lives in /var/lib/tailscale.

const maxRoutes = 16

var (
	tsHostnameRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	codenameRe   = regexp.MustCompile(`^[a-z]{2,20}$`)
	authKeyRe    = regexp.MustCompile(`^tskey-[A-Za-z0-9_-]{8,200}$`)
)

// TSSettings are the choices Procyon passes to tailscale up / set.
type TSSettings struct {
	Hostname     string   `json:"hostname"`     // name on the tailnet; empty = the server's name
	AdvertiseLAN bool     `json:"advertiseLan"` // share the home network (subnet router)
	Routes       []string `json:"routes"`       // more subnets to share
	ExitNode     bool     `json:"exitNode"`     // let devices send all their traffic through home
	AcceptDNS    bool     `json:"acceptDns"`    // use the tailnet's DNS (MagicDNS) on this server
}

// Validate normalizes and checks the settings.
func (s *TSSettings) Validate() error {
	s.Hostname = strings.ToLower(strings.TrimSpace(s.Hostname))
	if s.Hostname != "" && !tsHostnameRe.MatchString(s.Hostname) {
		return errors.New("the Tailscale name may use a to z, 0 to 9 and -, up to 63 characters")
	}
	if len(s.Routes) > maxRoutes {
		return fmt.Errorf("at most %d extra subnets", maxRoutes)
	}
	seen := map[string]bool{}
	out := []string{}
	for _, r := range s.Routes {
		r = strings.TrimSpace(r)
		if r == "" {
			continue
		}
		p, err := netip.ParsePrefix(r)
		if err != nil || p.Addr().Zone() != "" {
			return fmt.Errorf("%q isn't a subnet like 192.168.10.0/24", r)
		}
		if p != p.Masked() {
			return fmt.Errorf("%s has host bits set; did you mean %s?", r, p.Masked())
		}
		if p.Bits() == 0 {
			return errors.New("use the exit node option to share all traffic, not a 0.0.0.0/0 route")
		}
		if !seen[p.String()] {
			seen[p.String()] = true
			out = append(out, p.String())
		}
	}
	s.Routes = out
	return nil
}

// advertised is the routes passed to --advertise-routes.
func (s TSSettings) advertised(lan *LAN) []string {
	res := append([]string{}, s.Routes...)
	if s.AdvertiseLAN && lan != nil && lan.Subnet != "" && !contains(res, lan.Subnet) {
		res = append([]string{lan.Subnet}, res...)
	}
	return res
}

func contains(l []string, s string) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

// prefArgs are the flags shared by tailscale up and tailscale set.
func (s TSSettings) prefArgs(lan *LAN) []string {
	return []string{
		"--hostname=" + s.Hostname,
		"--advertise-routes=" + strings.Join(s.advertised(lan), ","),
		fmt.Sprintf("--advertise-exit-node=%t", s.ExitNode),
		fmt.Sprintf("--accept-dns=%t", s.AcceptDNS),
	}
}

// upArgs logs in (or reconnects) with these settings. --reset makes the
// settings exactly these, so leftovers from an earlier run don't block it.
// The auth key, when given, is read from a file so it doesn't show in ps.
func (s TSSettings) upArgs(lan *LAN, keyFile string) []string {
	args := append([]string{"up", "--reset"}, s.prefArgs(lan)...)
	if keyFile != "" {
		args = append(args, "--auth-key=file:"+keyFile)
	}
	return args
}

// tsStatus is the part of tailscale status --json Procyon reads.
type tsStatus struct {
	Version        string
	BackendState   string
	AuthURL        string
	Health         []string
	MagicDNSSuffix string
	CurrentTailnet *struct {
		Name            string
		MagicDNSEnabled bool
	}
	Self *tsPeer
	Peer map[string]*tsPeer
}

type tsPeer struct {
	HostName       string
	DNSName        string
	OS             string
	TailscaleIPs   []string
	Online         bool
	Active         bool
	ExitNode       bool
	ExitNodeOption bool
	Relay          string
	CurAddr        string
	RxBytes        int64
	TxBytes        int64
	LastSeen       time.Time
	KeyExpiry      *time.Time
	PrimaryRoutes  []string
}

// TSPeer is a device on the tailnet, as the page shows it.
type TSPeer struct {
	Name     string     `json:"name"`
	DNSName  string     `json:"dnsName,omitempty"`
	OS       string     `json:"os,omitempty"`
	IPs      []string   `json:"ips"`
	Online   bool       `json:"online"`
	Direct   bool       `json:"direct"`          // a direct connection rather than a relay
	Relay    string     `json:"relay,omitempty"` // DERP region when relayed
	ExitNode bool       `json:"exitNode,omitempty"`
	LastSeen *time.Time `json:"lastSeen,omitempty"`
	Rx       int64      `json:"rx"`
	Tx       int64      `json:"tx"`
}

// TSState is the Tailscale half of GET /api/remote.
type TSState struct {
	Installed      bool       `json:"installed"`
	Daemon         bool       `json:"daemon"` // tailscaled answers
	Version        string     `json:"version,omitempty"`
	BackendState   string     `json:"backendState,omitempty"` // NeedsLogin, Running, Stopped, Starting, NeedsMachineAuth
	AuthURL        string     `json:"authUrl,omitempty"`
	Connecting     bool       `json:"connecting,omitempty"`
	Error          string     `json:"error,omitempty"`
	Name           string     `json:"name,omitempty"`
	DNSName        string     `json:"dnsName,omitempty"`
	IPs            []string   `json:"ips,omitempty"`
	Tailnet        string     `json:"tailnet,omitempty"`
	KeyExpiry      *time.Time `json:"keyExpiry,omitempty"`
	Advertised     []string   `json:"advertisedRoutes"`
	ApprovedRoutes []string   `json:"approvedRoutes"`
	Health         []string   `json:"health,omitempty"`
	Peers          []TSPeer   `json:"peers"`
	Settings       TSSettings `json:"settings"`
}

func parseTSStatus(b []byte) (*tsStatus, error) {
	var st tsStatus
	if err := json.Unmarshal(b, &st); err != nil {
		return nil, fmt.Errorf("reading tailscale status: %w", err)
	}
	return &st, nil
}

// fill copies a status into the page state.
func (st *tsStatus) fill(res *TSState) {
	res.Daemon = true
	res.Version, res.BackendState, res.Health = st.Version, st.BackendState, st.Health
	if st.BackendState == "NeedsLogin" || st.BackendState == "NeedsMachineAuth" {
		res.AuthURL = st.AuthURL
	}
	if st.CurrentTailnet != nil {
		res.Tailnet = st.CurrentTailnet.Name
	}
	if s := st.Self; s != nil && st.BackendState != "NeedsLogin" {
		res.Name, res.DNSName, res.IPs = s.HostName, strings.TrimSuffix(s.DNSName, "."), s.TailscaleIPs
		res.KeyExpiry = s.KeyExpiry
		res.ApprovedRoutes = append(res.ApprovedRoutes, s.PrimaryRoutes...)
	}
	for _, p := range st.Peer {
		tp := TSPeer{Name: p.HostName, DNSName: strings.TrimSuffix(p.DNSName, "."), OS: p.OS, IPs: p.TailscaleIPs,
			Online: p.Online, Direct: p.CurAddr != "", Relay: p.Relay, ExitNode: p.ExitNodeOption, Rx: p.RxBytes, Tx: p.TxBytes}
		if tp.IPs == nil {
			tp.IPs = []string{}
		}
		if !p.LastSeen.IsZero() && p.LastSeen.Year() > 2000 {
			t := p.LastSeen
			tp.LastSeen = &t
		}
		res.Peers = append(res.Peers, tp)
	}
	sort.Slice(res.Peers, func(i, j int) bool {
		if res.Peers[i].Online != res.Peers[j].Online {
			return res.Peers[i].Online
		}
		return strings.ToLower(res.Peers[i].Name) < strings.ToLower(res.Peers[j].Name)
	})
}

// osRelease reads the distribution and codename for Tailscale's repository.
func osRelease(path string) (distro, codename string, err error) {
	f, err := os.Open(path)
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	kv := map[string]string{}
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if ok {
			kv[k] = strings.Trim(v, `"'`)
		}
	}
	id, like := kv["ID"], " "+kv["ID_LIKE"]+" "
	switch {
	case id == "debian" || id == "ubuntu" || id == "raspbian":
		distro = id
	case strings.Contains(like, " ubuntu "):
		distro = "ubuntu"
	case strings.Contains(like, " debian "):
		distro = "debian"
	default:
		return "", "", fmt.Errorf("Tailscale can only be installed here on Debian, Ubuntu or Raspberry Pi OS (this is %q)", id)
	}
	codename = kv["VERSION_CODENAME"]
	if distro == "ubuntu" && kv["UBUNTU_CODENAME"] != "" {
		codename = kv["UBUNTU_CODENAME"]
	}
	if !codenameRe.MatchString(codename) {
		return "", "", fmt.Errorf("can't tell the release codename from %s", path)
	}
	return distro, codename, nil
}

// fetchKeyring downloads Tailscale's repository signing key (a binary
// OpenPGP keyring) over HTTPS and checks that it looks like one.
func fetchKeyring(ctx context.Context, client *http.Client, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downloading Tailscale's signing key: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downloading Tailscale's signing key: %s", resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10+1))
	if err != nil {
		return nil, err
	}
	// A binary key starts with a public-key packet: old format tag 6
	// (0x98-0x9b) or new format (0xc6).
	if len(b) < 32 || len(b) > 64<<10 || !(b[0] >= 0x98 && b[0] <= 0x9b || b[0] == 0xc6) {
		return nil, errors.New("Tailscale's signing key download isn't a key")
	}
	return b, nil
}

// InstallTailscale adds Tailscale's apt repository and installs it.
func (m *Module) InstallTailscale(ctx context.Context) (string, error) {
	distro, code, err := osRelease(m.OSRelease)
	if err != nil {
		return "", err
	}
	base := strings.TrimSuffix(m.TailscaleRepo, "/") + "/" + distro
	key, err := fetchKeyring(ctx, m.HTTP, base+"/"+code+".noarmor.gpg")
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(m.Keyring, key, 0o644); err != nil {
		return "", err
	}
	list := fmt.Sprintf("# Added by Procyon (Remote access)\ndeb [signed-by=%s] %s %s main\n", m.Keyring, base, code)
	if err := writeFileAtomic(m.AptList, []byte(list), 0o644); err != nil {
		return "", err
	}
	out, err := m.Run(ctx, "apt-get", "update", "-q")
	if err != nil {
		return tail(string(out), 15), fmt.Errorf("apt-get update failed: %w", err)
	}
	out2, err := m.Run(ctx, "apt-get", "install", "-y", "-q", "tailscale")
	out = append(out, out2...)
	if err != nil {
		return tail(string(out), 15), fmt.Errorf("installing tailscale failed: %w", err)
	}
	if o, err := m.Run(ctx, "systemctl", "enable", "--now", "tailscaled"); err != nil {
		return tail(string(o), 10), fmt.Errorf("starting tailscaled: %w", err)
	}
	return tail(string(out), 15), nil
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	if err := os.Chmod(tmp, mode); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func tail(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
