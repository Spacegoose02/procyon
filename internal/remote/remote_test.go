package remote

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// fake records commands and answers them.
type fake struct {
	mu     sync.Mutex
	calls  []string
	answer func(cmd string, args []string) ([]byte, error)
}

func (f *fake) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	a := f.answer
	f.mu.Unlock()
	if a != nil {
		return a(name, args)
	}
	return nil, nil
}

func (f *fake) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func (f *fake) reset() {
	f.mu.Lock()
	f.calls = nil
	f.mu.Unlock()
}

var homeLAN = LAN{Iface: "eth0", Address: "192.168.1.20", Subnet: "192.168.1.0/24"}

func testModule(t *testing.T) (*Module, *fake) {
	t.Helper()
	dir := t.TempDir()
	m := New(dir)
	f := &fake{}
	m.Run = f.run
	m.LookPath = func(s string) (string, error) { return "/usr/bin/" + s, nil }
	m.Interfaces = func() (LAN, error) { return homeLAN, nil }
	m.ProcForward = filepath.Join(dir, "ip_forward")
	m.SysctlFile = filepath.Join(dir, "sysctl.d", "90-procyon-remote.conf")
	m.Sleep = func(time.Duration) {}
	return m, f
}

func TestKeysRFC7748(t *testing.T) {
	priv, _ := hex.DecodeString("77076d0a7318a57d3c16c17251b26645df4c2f87ebc0992ab177fba51db92c2a")
	want, _ := hex.DecodeString("8520f0098930a754748b7ddcb43ef75a0dbf3a0d26381af4eba4a98eaa9b4e6a")
	got, err := PublicKeyOf(base64.StdEncoding.EncodeToString(priv))
	if err != nil || got != base64.StdEncoding.EncodeToString(want) {
		t.Fatalf("PublicKeyOf = %q, %v", got, err)
	}
	p1, pub1, err := GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	p2, _, _ := GenerateKey()
	if p1 == p2 || len(p1) != 44 || len(pub1) != 44 {
		t.Fatalf("keys %q %q %q", p1, p2, pub1)
	}
	b, _ := base64.StdEncoding.DecodeString(p1)
	if b[0]&7 != 0 || b[31]&128 != 0 || b[31]&64 == 0 {
		t.Fatalf("private key isn't clamped: %x", b)
	}
	if again, _ := PublicKeyOf(p1); again != pub1 {
		t.Fatal("public key doesn't match")
	}
	// Same answer as wg pubkey, when wg is installed.
	if wg, err := exec.LookPath("wg"); err == nil {
		cmd := exec.Command(wg, "pubkey")
		cmd.Stdin = strings.NewReader(p1 + "\n")
		out, err := cmd.Output()
		if err != nil || strings.TrimSpace(string(out)) != pub1 {
			t.Fatalf("wg pubkey = %q, %v; want %q", out, err, pub1)
		}
	}
	for _, bad := range []string{"", "abc", base64.StdEncoding.EncodeToString(make([]byte, 31))} {
		if _, err := PublicKeyOf(bad); err == nil {
			t.Errorf("PublicKeyOf(%q) worked", bad)
		}
	}
}

func validWG(t *testing.T) WGSettings {
	t.Helper()
	s := DefaultWG()
	s.Enabled, s.Endpoint = true, "home.example.com"
	var err error
	if s.PrivateKey, s.PublicKey, err = GenerateKey(); err != nil {
		t.Fatal(err)
	}
	return s
}

func TestWGValidate(t *testing.T) {
	lan := homeLAN
	cases := map[string]func(*WGSettings){
		"overlaps LAN":    func(s *WGSettings) { s.Address = "192.168.1.250/24" },
		"public range":    func(s *WGSettings) { s.Address = "8.8.8.1/24" },
		"tailscale range": func(s *WGSettings) { s.Address = "100.100.0.1/24" },
		"network address": func(s *WGSettings) { s.Address = "10.253.0.0/24" },
		"too big":         func(s *WGSettings) { s.Address = "10.0.0.1/8" },
		"ipv6 tunnel":     func(s *WGSettings) { s.Address = "fd00::1/64" },
		"port":            func(s *WGSettings) { s.ListenPort = 70000 },
		"no endpoint":     func(s *WGSettings) { s.Endpoint = "" },
		"endpoint shell":  func(s *WGSettings) { s.Endpoint = "a.com;reboot" },
		"endpoint no dot": func(s *WGSettings) { s.Endpoint = "router" },
		"endpoint local":  func(s *WGSettings) { s.Endpoint = "127.0.0.1" },
		"dns":             func(s *WGSettings) { s.DNS = "1.1.1.1, pihole" },
		"too many dns":    func(s *WGSettings) { s.DNS = "1.1.1.1,1.0.0.1,8.8.8.8,9.9.9.9" },
		"iface":           func(s *WGSettings) { s.LANIface = "eth0 -j ACCEPT" },
		"server key":      func(s *WGSettings) { s.PrivateKey = "nope" },
		"peer name":       func(s *WGSettings) { s.Peers = []Peer{{Name: "-x", Access: AccessLAN, Address: "10.253.0.2/32"}} },
		"peer access": func(s *WGSettings) {
			p, _ := s.NewPeer("a", "", "", time.Now())
			p.Access = "root"
			s.Peers = []Peer{p}
		},
		"peer outside": func(s *WGSettings) {
			p, _ := s.NewPeer("a", "", "", time.Now())
			p.Address = "10.9.0.2/32"
			s.Peers = []Peer{p}
		},
		"peer /24": func(s *WGSettings) {
			p, _ := s.NewPeer("a", "", "", time.Now())
			p.Address = "10.253.0.2/24"
			s.Peers = []Peer{p}
		},
		"peer key pair": func(s *WGSettings) {
			p, _ := s.NewPeer("a", "", "", time.Now())
			_, p.PublicKey, _ = GenerateKey()
			s.Peers = []Peer{p}
		},
		"peer psk": func(s *WGSettings) {
			p, _ := s.NewPeer("a", "", "", time.Now())
			p.PresharedKey = "x"
			s.Peers = []Peer{p}
		},
		"peer server addr": func(s *WGSettings) {
			p, _ := s.NewPeer("a", "", "", time.Now())
			p.Address = "10.253.0.1/32"
			s.Peers = []Peer{p}
		},
		"duplicate name": func(s *WGSettings) {
			a, _ := s.NewPeer("Phone", "", "", time.Now())
			s.Peers = []Peer{a}
			b, _ := s.NewPeer("phone", "", "", time.Now())
			s.Peers = append(s.Peers, b)
		},
		"duplicate key": func(s *WGSettings) {
			a, _ := s.NewPeer("a", "", "", time.Now())
			s.Peers = []Peer{a}
			b, _ := s.NewPeer("b", "", a.PublicKey, time.Now())
			s.Peers = append(s.Peers, b)
		},
	}
	for name, mod := range cases {
		s := validWG(t)
		mod(&s)
		if err := s.Validate(&lan); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
	s := validWG(t)
	s.DNS, s.Endpoint = " 192.168.1.1 ", "203.0.113.5"
	if err := s.Validate(&lan); err != nil {
		t.Fatal(err)
	}
	s.Endpoint = "2001:db8::5"
	if err := s.Validate(&lan); err != nil || s.endpoint() != "[2001:db8::5]:51820" {
		t.Fatalf("ipv6 endpoint: %v %s", err, s.endpoint())
	}
	off := DefaultWG() // a disabled server needs no endpoint yet
	if err := off.Validate(&lan); err != nil {
		t.Fatal(err)
	}
}

func TestPeersAndConfigs(t *testing.T) {
	s := validWG(t)
	s.DNS = "192.168.1.1"
	now := time.Date(2026, 12, 9, 0, 0, 0, 0, time.UTC)
	add := func(name, access, pub string) Peer {
		p, err := s.NewPeer(name, access, pub, now)
		if err != nil {
			t.Fatal(err)
		}
		s.Peers = append(s.Peers, p)
		return p
	}
	phone := add("phone", "", "")
	_, ownPub, _ := GenerateKey()
	laptop := add("laptop", AccessFull, ownPub)
	tv := add("tv", AccessServer, "")
	if phone.Address != "10.253.0.2/32" || laptop.Address != "10.253.0.3/32" || tv.Address != "10.253.0.4/32" || phone.Access != AccessLAN {
		t.Fatalf("addresses %s %s %s access %s", phone.Address, laptop.Address, tv.Address, phone.Access)
	}
	if laptop.PrivateKey != "" || phone.PrivateKey == "" || phone.PresharedKey == "" {
		t.Fatal("keys")
	}
	if err := s.Validate(&homeLAN); err != nil {
		t.Fatal(err)
	}
	s.Peers = append(s.Peers[:0:0], phone, tv) // laptop removed: .3 is free again
	if p, _ := s.NewPeer("x", "", "", now); p.Address != "10.253.0.3/32" {
		t.Fatalf("reuse: %s", p.Address)
	}

	conf := s.serverConf()
	for _, want := range []string{"PrivateKey = " + s.PrivateKey, "ListenPort = 51820", "PublicKey = " + phone.PublicKey,
		"PresharedKey = " + phone.PresharedKey, "AllowedIPs = 10.253.0.2/32", "AllowedIPs = 10.253.0.4/32"} {
		if !strings.Contains(conf, want) {
			t.Errorf("server conf lacks %q:\n%s", want, conf)
		}
	}
	if strings.Contains(conf, "Address") || strings.Contains(conf, "PostUp") || strings.Contains(conf, phone.PrivateKey) {
		t.Errorf("server conf has wg-quick fields or a peer key:\n%s", conf)
	}

	pc, err := s.PeerConf(phone, &homeLAN)
	if err != nil {
		t.Fatal(err)
	}
	want := "# phone on Procyon\n[Interface]\nPrivateKey = " + phone.PrivateKey + "\nAddress = 10.253.0.2/32\nDNS = 192.168.1.1\n\n[Peer]\nPublicKey = " +
		s.PublicKey + "\nPresharedKey = " + phone.PresharedKey + "\nEndpoint = home.example.com:51820\nAllowedIPs = 10.253.0.0/24, 192.168.1.0/24\nPersistentKeepalive = 25\n"
	if pc != want {
		t.Fatalf("peer conf:\n%s\nwant:\n%s", pc, want)
	}
	if got := s.peerAllowedIPs(tv, &homeLAN); !reflect.DeepEqual(got, []string{"10.253.0.0/24"}) {
		t.Fatal(got)
	}
	if got := s.peerAllowedIPs(laptop, &homeLAN); !reflect.DeepEqual(got, []string{"0.0.0.0/0", "::/0"}) {
		t.Fatal(got)
	}
	if _, err := s.PeerConf(laptop, &homeLAN); err == nil {
		t.Fatal("config for a peer with its own key")
	}
}

func TestFirewall(t *testing.T) {
	s := validWG(t)
	for _, p := range []struct{ n, a string }{{"phone", AccessLAN}, {"laptop", AccessFull}, {"tv", AccessServer}} {
		peer, _ := s.NewPeer(p.n, p.a, "", time.Now())
		s.Peers = append(s.Peers, peer)
	}
	in, fwd, nat := s.firewall(homeLAN)
	join := func(rs [][]string) string {
		var l []string
		for _, r := range rs {
			l = append(l, strings.Join(r, " "))
		}
		return strings.Join(l, "\n")
	}
	if got := join(in); got != "-A PROCYON-WG-IN -p udp --dport 51820 -j ACCEPT" {
		t.Fatal(got)
	}
	wantFwd := `-A PROCYON-WG -o wg-procyon -m conntrack --ctstate RELATED,ESTABLISHED -j ACCEPT
-A PROCYON-WG -i wg-procyon -o wg-procyon -j DROP
-A PROCYON-WG -i wg-procyon -s 10.253.0.2/32 -d 192.168.1.0/24 -j ACCEPT
-A PROCYON-WG -i wg-procyon -s 10.253.0.3/32 -j ACCEPT
-A PROCYON-WG -i wg-procyon -o eth0 -j DROP
-A PROCYON-WG -i wg-procyon -j RETURN`
	if got := join(fwd); got != wantFwd {
		t.Fatalf("forward:\n%s\nwant:\n%s", got, wantFwd)
	}
	if got := join(nat); got != "-A PROCYON-WG-NAT -s 10.253.0.0/24 -o eth0 -j MASQUERADE" {
		t.Fatal(got)
	}
}

func TestParseDump(t *testing.T) {
	out := "PRIV\tPUB\t51820\toff\n" +
		"peerA=\tPSK\t203.0.113.9:4500\t10.253.0.2/32\t1765238400\t1024\t2048\t25\n" +
		"peerB=\t(none)\t(none)\t10.253.0.3/32\t0\t0\t0\toff\n"
	got := parseDump(out)
	a := got["peerA="]
	if a.Endpoint != "203.0.113.9:4500" || a.Rx != 1024 || a.Tx != 2048 || a.LastHandshake.Unix() != 1765238400 {
		t.Fatalf("%+v", a)
	}
	if b := got["peerB="]; b.Endpoint != "" || !b.LastHandshake.IsZero() {
		t.Fatalf("%+v", b)
	}
	if _, ok := got["PRIV"]; ok {
		t.Fatal("interface line parsed as a peer")
	}
}

func TestTSSettings(t *testing.T) {
	s := TSSettings{Hostname: " Procyon ", AdvertiseLAN: true, Routes: []string{"10.10.0.0/16", " ", "10.10.0.0/16"}, ExitNode: true}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.Hostname != "procyon" || !reflect.DeepEqual(s.Routes, []string{"10.10.0.0/16"}) {
		t.Fatalf("%+v", s)
	}
	got := s.upArgs(&homeLAN, "/var/lib/procyon/remote/tskey-1.tmp")
	want := []string{"up", "--reset", "--hostname=procyon", "--advertise-routes=192.168.1.0/24,10.10.0.0/16",
		"--advertise-exit-node=true", "--accept-dns=false", "--auth-key=file:/var/lib/procyon/remote/tskey-1.tmp"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	for _, bad := range []TSSettings{
		{Hostname: "my server"}, {Hostname: "--accept-routes"}, {Routes: []string{"10.0.0.1/8"}},
		{Routes: []string{"0.0.0.0/0"}}, {Routes: []string{"10.0.0.0/8,1.1.1.0/24"}}, {Routes: make([]string, 17)},
	} {
		if bad.Routes != nil && len(bad.Routes) == 17 {
			for i := range bad.Routes {
				bad.Routes[i] = "10.0.0.0/8"
			}
		}
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}

func TestTailscaleStatus(t *testing.T) {
	b, err := os.ReadFile("testdata/tailscale-status.json")
	if err != nil {
		t.Fatal(err)
	}
	st, err := parseTSStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	var res TSState
	st.fill(&res)
	if res.BackendState != "Running" || res.DNSName != "procyon.tail1234.ts.net" || res.Tailnet != "dana@example.com" ||
		!reflect.DeepEqual(res.ApprovedRoutes, []string{"192.168.1.0/24"}) || res.KeyExpiry == nil || res.AuthURL != "" {
		t.Fatalf("%+v", res)
	}
	if len(res.Peers) != 3 || res.Peers[0].Name != "android-tv" || res.Peers[1].Name != "Pixel-9" || res.Peers[2].Online {
		t.Fatalf("peers %+v", res.Peers)
	}
	if res.Peers[0].Direct || !res.Peers[1].Direct || res.Peers[1].LastSeen != nil || res.Peers[2].LastSeen == nil {
		t.Fatalf("peers %+v", res.Peers)
	}

	login := []byte(`{"BackendState":"NeedsLogin","AuthURL":"https://login.tailscale.com/a/abc123","Self":{"HostName":"localhost"}}`)
	st, _ = parseTSStatus(login)
	res = TSState{}
	st.fill(&res)
	if res.AuthURL != "https://login.tailscale.com/a/abc123" || res.Name != "" {
		t.Fatalf("%+v", res)
	}
}

func TestOSRelease(t *testing.T) {
	dir := t.TempDir()
	cases := map[string][2]string{
		"ID=debian\nVERSION_CODENAME=bookworm\n":                                                 {"debian", "bookworm"},
		"ID=ubuntu\nVERSION_CODENAME=noble\nUBUNTU_CODENAME=noble\n":                             {"ubuntu", "noble"},
		"ID=linuxmint\nID_LIKE=\"ubuntu debian\"\nVERSION_CODENAME=wilma\nUBUNTU_CODENAME=noble": {"ubuntu", "noble"},
		"ID=raspbian\nID_LIKE=debian\nVERSION_CODENAME=bookworm":                                 {"raspbian", "bookworm"},
		"ID=fedora\nVERSION_CODENAME=\"\"":                                                       {"", ""},
		"ID=debian\nVERSION_CODENAME=\"../../x\"":                                                {"", ""},
	}
	for text, want := range cases {
		p := filepath.Join(dir, "os-release")
		os.WriteFile(p, []byte(text), 0o644)
		d, c, err := osRelease(p)
		if want[0] == "" {
			if err == nil {
				t.Errorf("%q: no error", text)
			}
			continue
		}
		if err != nil || d != want[0] || c != want[1] {
			t.Errorf("%q: %s %s %v", text, d, c, err)
		}
	}
}

func TestInstallTailscale(t *testing.T) {
	key := append([]byte{0x99, 0x01, 0x0d}, make([]byte, 100)...)
	var path string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		if r.URL.Path == "/stable/debian/bookworm.noarmor.gpg" {
			w.Write(key)
			return
		}
		http.Error(w, "<html>nope</html>", 200)
	}))
	defer srv.Close()
	m, f := testModule(t)
	dir := t.TempDir()
	m.OSRelease, m.Keyring, m.AptList = filepath.Join(dir, "os-release"), filepath.Join(dir, "keyring.gpg"), filepath.Join(dir, "tailscale.list")
	m.TailscaleRepo, m.HTTP = srv.URL+"/stable", srv.Client()
	os.WriteFile(m.OSRelease, []byte("ID=debian\nVERSION_CODENAME=bookworm\n"), 0o644)
	if _, err := m.InstallTailscale(context.Background()); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(m.Keyring); string(b) != string(key) || path != "/stable/debian/bookworm.noarmor.gpg" {
		t.Fatal("keyring not written")
	}
	list, _ := os.ReadFile(m.AptList)
	if !strings.Contains(string(list), "deb [signed-by="+m.Keyring+"] "+srv.URL+"/stable/debian bookworm main\n") {
		t.Fatalf("list: %s", list)
	}
	want := []string{"apt-get update -q", "apt-get install -y -q tailscale", "systemctl enable --now tailscaled"}
	if got := f.list(); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	// Something that isn't a key (a captive portal page, say) is refused.
	os.WriteFile(m.OSRelease, []byte("ID=ubuntu\nVERSION_CODENAME=noble\n"), 0o644)
	if _, err := m.InstallTailscale(context.Background()); err == nil || !strings.Contains(err.Error(), "isn't a key") {
		t.Fatalf("err = %v", err)
	}
}

func wgAnswers(linkExists *bool) func(string, []string) ([]byte, error) {
	return func(name string, args []string) ([]byte, error) {
		cmd := name + " " + strings.Join(args, " ")
		switch {
		case cmd == "ip link show dev wg-procyon":
			if !*linkExists {
				return []byte("Device \"wg-procyon\" does not exist."), errors.New("exit status 1")
			}
		case cmd == "ip link add dev wg-procyon type wireguard":
			*linkExists = true
		case cmd == "ip link del dev wg-procyon":
			*linkExists = false
		case strings.HasPrefix(cmd, "iptables -w -t filter -C") || strings.HasPrefix(cmd, "iptables -w -t nat -C"):
			return []byte("iptables: Bad rule"), errors.New("exit status 1")
		case cmd == "wg show wg-procyon dump":
			return []byte("PRIV\tPUB\t51820\toff\n"), nil
		}
		return nil, nil
	}
}

func TestWireGuardFlow(t *testing.T) {
	m, f := testModule(t)
	link := false
	f.answer = wgAnswers(&link)
	ctx := context.Background()
	var synced string
	m.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if name == "wg" && args[0] == "syncconf" {
			b, err := os.ReadFile(args[2])
			if err != nil {
				t.Errorf("syncconf file: %v", err)
			}
			fi, _ := os.Stat(args[2])
			if fi.Mode().Perm() != 0o600 {
				t.Errorf("syncconf file mode %v", fi.Mode())
			}
			synced = string(b)
		}
		return f.run(ctx, name, args...)
	}

	if err := m.SaveWireGuard(ctx, WGPublic{Enabled: true, ListenPort: 51820, Address: DefaultWGNet}); err == nil {
		t.Fatal("enabled without a public address")
	}
	if err := m.SaveWireGuard(ctx, WGPublic{Enabled: true, ListenPort: 51820, Address: DefaultWGNet, Endpoint: "home.example.com", DNS: "192.168.1.1"}); err != nil {
		t.Fatal(err)
	}
	calls := strings.Join(f.list(), "\n")
	for _, want := range []string{
		"ip link add dev wg-procyon type wireguard",
		"wg syncconf wg-procyon ",
		"ip -4 address flush dev wg-procyon",
		"ip address add 10.253.0.1/24 dev wg-procyon",
		"ip link set dev wg-procyon mtu 1420 up",
		"iptables -w -t filter -N PROCYON-WG-IN",
		"iptables -w -t filter -A PROCYON-WG-IN -p udp --dport 51820 -j ACCEPT",
		"iptables -w -t filter -I INPUT 1 -j PROCYON-WG-IN",
		"iptables -w -t filter -I FORWARD 1 -j PROCYON-WG",
		"iptables -w -t nat -A PROCYON-WG-NAT -s 10.253.0.0/24 -o eth0 -j MASQUERADE",
		"iptables -w -t nat -I POSTROUTING 1 -j PROCYON-WG-NAT",
	} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q in\n%s", want, calls)
		}
	}
	if b, _ := os.ReadFile(m.ProcForward); strings.TrimSpace(string(b)) != "1" {
		t.Error("forwarding not on")
	}
	if b, _ := os.ReadFile(m.SysctlFile); !strings.Contains(string(b), "net.ipv4.ip_forward = 1") {
		t.Error("sysctl file")
	}
	if !strings.Contains(synced, "ListenPort = 51820") {
		t.Fatalf("synced %q", synced)
	}
	if left, _ := filepath.Glob(filepath.Join(m.Dir, "*.tmp")); len(left) > 0 {
		t.Fatalf("temp files left: %v", left)
	}

	p, err := m.AddPeer(ctx, "phone", "", "")
	if err != nil || p.Address != "10.253.0.2/32" || !p.HasConfig {
		t.Fatalf("%+v %v", p, err)
	}
	if !strings.Contains(synced, "AllowedIPs = 10.253.0.2/32") {
		t.Fatalf("peer not synced: %s", synced)
	}
	if _, err := m.AddPeer(ctx, "PHONE", "", ""); err == nil {
		t.Fatal("duplicate name")
	}
	if err := m.SaveWireGuard(ctx, WGPublic{Enabled: true, ListenPort: 51820, Address: "10.99.0.1/24", Endpoint: "home.example.com"}); err == nil {
		t.Fatal("tunnel range changed with peers")
	}

	// Settings are on disk, 0600, and reload.
	fi, err := os.Stat(filepath.Join(m.Dir, "settings.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("settings file %v %v", fi, err)
	}
	again := New(filepath.Dir(m.Dir))
	if len(again.wg.Peers) != 1 || again.wg.PrivateKey != m.wg.PrivateKey || !again.wg.Enabled {
		t.Fatalf("reloaded %+v", again.wg)
	}

	// The HTTP API never sends private keys, except the one config.
	mux := http.NewServeMux()
	m.Routes(mux, func(h http.HandlerFunc) http.Handler { return h })
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/remote", nil))
	body := rec.Body.String()
	if rec.Code != 200 || strings.Contains(body, m.wg.PrivateKey) || strings.Contains(body, m.wg.Peers[0].PrivateKey) ||
		strings.Contains(body, m.wg.Peers[0].PresharedKey) || strings.Contains(strings.ToLower(body), "privatekey") {
		t.Fatalf("GET /api/remote leaks keys: %s", body)
	}
	var st State
	json.Unmarshal(rec.Body.Bytes(), &st)
	if !st.WireGuard.Up || len(st.WireGuard.Peers) != 1 || st.LAN.Subnet != "192.168.1.0/24" {
		t.Fatalf("%+v", st)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/remote/wireguard/peers/phone/config", nil))
	var conf map[string]string
	json.Unmarshal(rec.Body.Bytes(), &conf)
	if rec.Code != 200 || !strings.Contains(conf["config"], m.wg.Peers[0].PrivateKey) || conf["filename"] != "phone.conf" ||
		rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("config %d %v", rec.Code, conf)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/api/remote/wireguard/peers", strings.NewReader(`{"name":"x","access":"lan","privateKey":"k"}`)))
	if rec.Code != 400 {
		t.Fatal("unknown field accepted")
	}

	// Access change and removal.
	if err := m.SetPeerAccess(ctx, "phone", "admin"); err == nil {
		t.Fatal("bad access accepted")
	}
	if err := m.SetPeerAccess(ctx, "phone", AccessServer); err != nil || m.wg.Peers[0].Access != AccessServer {
		t.Fatal(err)
	}
	if err := m.RemovePeer(ctx, "phone"); err != nil || len(m.wg.Peers) != 0 || strings.Contains(synced, "[Peer]") {
		t.Fatalf("%v %s", err, synced)
	}

	// Turning it off removes the interface and the chains.
	f.reset()
	if err := m.SaveWireGuard(ctx, WGPublic{Enabled: false, ListenPort: 51820, Address: DefaultWGNet, Endpoint: "home.example.com"}); err != nil {
		t.Fatal(err)
	}
	calls = strings.Join(f.list(), "\n")
	for _, want := range []string{"ip link del dev wg-procyon", "iptables -w -t filter -X PROCYON-WG", "iptables -w -t nat -X PROCYON-WG-NAT", "iptables -w -t filter -X PROCYON-WG-IN"} {
		if !strings.Contains(calls, want) {
			t.Errorf("missing %q in\n%s", want, calls)
		}
	}
}

func TestWireGuardNotInstalled(t *testing.T) {
	m, _ := testModule(t)
	m.LookPath = func(s string) (string, error) { return "", errors.New("not found") }
	err := m.SaveWireGuard(context.Background(), WGPublic{Enabled: true, ListenPort: 51820, Address: DefaultWGNet, Endpoint: "1.2.3.4"})
	if err == nil || !strings.Contains(err.Error(), "install") {
		t.Fatal(err)
	}
	if st := m.State(context.Background()); st.WireGuard.Installed || st.Tailscale.Installed {
		t.Fatalf("%+v", st)
	}
}

func TestTailscaleConnect(t *testing.T) {
	m, f := testModule(t)
	status, _ := os.ReadFile("testdata/tailscale-status.json")
	var keySeen, keyMode string
	var running atomic.Bool
	f.answer = func(name string, args []string) ([]byte, error) {
		if name != "tailscale" {
			return nil, nil
		}
		switch args[0] {
		case "status":
			if running.Load() {
				return status, nil
			}
			return []byte(`{"BackendState":"NeedsLogin","AuthURL":"https://login.tailscale.com/a/xyz"}`), nil
		case "up":
			for _, a := range args {
				if p, ok := strings.CutPrefix(a, "--auth-key=file:"); ok {
					b, err := os.ReadFile(p)
					fi, err2 := os.Stat(p)
					if err != nil || err2 != nil {
						t.Errorf("key file: %v %v", err, err2)
						return nil, err
					}
					keySeen, keyMode = string(b), fi.Mode().Perm().String()
				}
			}
			running.Store(true)
		}
		return nil, nil
	}
	ctx := context.Background()
	if _, err := m.Connect(ctx, nil, "not-a-key"); err == nil {
		t.Fatal("bad auth key accepted")
	}
	if _, err := m.Connect(ctx, &TSSettings{Hostname: "bad name"}, ""); err == nil {
		t.Fatal("bad settings accepted")
	}
	st, err := m.Connect(ctx, &TSSettings{AdvertiseLAN: true}, "tskey-auth-kABC123CNTRL-secretsecret")
	if err != nil {
		t.Fatal(err)
	}
	if keySeen != "tskey-auth-kABC123CNTRL-secretsecret" || keyMode != "-rw-------" {
		t.Fatalf("key file %q %s", keySeen, keyMode)
	}
	if left, _ := filepath.Glob(filepath.Join(m.Dir, "tskey-*")); len(left) > 0 {
		t.Fatalf("auth key left on disk: %v", left)
	}
	for _, c := range f.list() {
		if strings.Contains(c, "secretsecret") && !strings.Contains(c, "file:") {
			t.Fatalf("auth key on a command line: %s", c)
		}
	}
	if st.BackendState != "Running" || st.DNSName != "procyon.tail1234.ts.net" || !reflect.DeepEqual(st.Advertised, []string{"192.168.1.0/24"}) {
		t.Fatalf("%+v", st)
	}
	if b, _ := os.ReadFile(m.ProcForward); strings.TrimSpace(string(b)) != "1" {
		t.Fatal("forwarding not turned on for a subnet router")
	}

	// Saving while running applies with tailscale set.
	f.reset()
	if err := m.SaveTailscale(ctx, TSSettings{ExitNode: true, Hostname: "nas"}); err != nil {
		t.Fatal(err)
	}
	if got := f.list(); got[len(got)-1] != "tailscale set --hostname=nas --advertise-routes= --advertise-exit-node=true --accept-dns=false" {
		t.Fatalf("%q", got)
	}

	// Login without a key: the link comes back while tailscale up waits.
	m2, f2 := testModule(t)
	release := make(chan struct{})
	var started sync.Once
	upRunning := make(chan struct{})
	f2.answer = func(name string, args []string) ([]byte, error) {
		if args[0] == "status" {
			select {
			case <-upRunning:
				return []byte(`{"BackendState":"NeedsLogin","AuthURL":"https://login.tailscale.com/a/new"}`), nil
			default: // an old link from an earlier try
				return []byte(`{"BackendState":"NeedsLogin","AuthURL":"https://login.tailscale.com/a/old"}`), nil
			}
		}
		if args[0] == "up" {
			started.Do(func() { close(upRunning) })
			<-release
			return []byte("context canceled"), errors.New("killed")
		}
		return nil, nil
	}
	st, err = m2.Connect(ctx, nil, "")
	if err != nil || st.AuthURL != "https://login.tailscale.com/a/new" || !st.Connecting {
		t.Fatalf("%+v %v", st, err)
	}
	if err := m2.Disconnect(ctx, false); err != nil {
		t.Fatal(err)
	}
	close(release)
	if st := m2.TailscaleState(ctx); st.Connecting || st.Error != "" {
		t.Fatalf("after disconnect: %+v", st)
	}
}

func TestDefaultIface(t *testing.T) {
	p := filepath.Join(t.TempDir(), "route")
	os.WriteFile(p, []byte(`Iface	Destination	Gateway 	Flags	RefCnt	Use	Metric	Mask		MTU	Window	IRTT
wg-procyon	00000000	00000000	0001	0	0	0	00000000	0	0	0
enp3s0	00000000	0101A8C0	0003	0	0	100	00000000	0	0	0
wlan0	00000000	0101A8C0	0003	0	0	600	00000000	0	0	0
enp3s0	0001A8C0	00000000	0001	0	0	100	00FFFFFF	0	0	0
`), 0o644)
	if got := defaultIface(p); got != "enp3s0" {
		t.Fatal(got)
	}
}

func TestAIToolsNoSecrets(t *testing.T) {
	m, f := testModule(t)
	link := false
	f.answer = wgAnswers(&link)
	ctx := context.Background()
	if err := m.SaveWireGuard(ctx, WGPublic{Enabled: true, ListenPort: 51820, Address: DefaultWGNet, Endpoint: "203.0.113.5"}); err != nil {
		t.Fatal(err)
	}
	tools := map[string]func(context.Context, json.RawMessage) (any, error){}
	for _, tl := range m.AITools() {
		tools[tl.Name] = tl.Run
		if tl.Name != "remote_status" && !tl.Confirm {
			t.Errorf("%s changes state without Confirm", tl.Name)
		}
	}
	out, err := tools["remote_wireguard_add_peer"](ctx, json.RawMessage(`{"name":"phone"}`))
	if err != nil {
		t.Fatal(err)
	}
	st, _ := tools["remote_status"](ctx, nil)
	b, _ := json.Marshal([]any{out, st})
	for _, secret := range []string{m.wg.PrivateKey, m.wg.Peers[0].PrivateKey, m.wg.Peers[0].PresharedKey} {
		if strings.Contains(string(b), secret) {
			t.Fatalf("tool output has a key: %s", b)
		}
	}
	if !strings.Contains(string(b), "UDP port 51820") {
		t.Fatalf("%s", b)
	}
}
