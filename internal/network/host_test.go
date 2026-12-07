package network

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeRun struct {
	mu    sync.Mutex
	calls []string
	out   map[string]string // command prefix -> output
}

func (f *fakeRun) run(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := strings.Join(append([]string{name}, args...), " ")
	f.calls = append(f.calls, cmd)
	for k, v := range f.out {
		if strings.HasPrefix(cmd, k) {
			return v, nil
		}
	}
	return "", nil
}

func (f *fakeRun) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

func testEnv(t *testing.T, bins ...string) (*hostEnv, *fakeRun) {
	t.Helper()
	f := &fakeRun{out: map[string]string{}}
	have := map[string]bool{}
	for _, b := range bins {
		have[b] = true
	}
	return &hostEnv{root: t.TempDir(), run: f.run, lookPath: func(n string) bool { return have[n] }}, f
}

func write(t *testing.T, e *hostEnv, p, data string) {
	t.Helper()
	full := e.path(p)
	os.MkdirAll(filepath.Dir(full), 0o755)
	if err := os.WriteFile(full, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, e *hostEnv, p string) string {
	t.Helper()
	b, _ := os.ReadFile(e.path(p))
	return string(b)
}

func dns(s ...string) *[]string { return &s }

func TestHostChangeValidate(t *testing.T) {
	ok := []HostChange{
		{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "192.168.1.1"}},
		{Interface: "enp3s0", IPv4: &IPv4Config{Method: "DHCP", Address: "ignored"}},
		{Interface: "eth0", DNS: dns("1.1.1.1", " 2606:4700:4700::1111 ", "1.1.1.1")},
		{Interface: "eth0", DNS: dns()},
	}
	for i, c := range ok {
		if err := c.Validate(); err != nil {
			t.Errorf("ok %d: %v", i, err)
		}
	}
	if len(*ok[2].DNS) != 2 || ok[1].IPv4.Address != "" {
		t.Errorf("normalize: %v %+v", *ok[2].DNS, ok[1].IPv4)
	}
	bad := []HostChange{
		{Interface: "eth0"},
		{Interface: "eth0; reboot", DNS: dns("1.1.1.1")},
		{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10"}},
		{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.0/24"}},
		{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.255/24"}},
		{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "10.0.0.1"}},
		{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "192.168.1.10"}},
		{Interface: "eth0", IPv4: &IPv4Config{Method: "bootp"}},
		{Interface: "eth0", DNS: dns("dns.google")},
		{Interface: "eth0", DNS: dns("1.1.1.1", "1.0.0.1", "8.8.8.8", "9.9.9.9")},
	}
	for i, c := range bad {
		if err := c.Validate(); err == nil {
			t.Errorf("bad %d: expected error", i)
		}
	}
}

func TestSplitNM(t *testing.T) {
	got := splitNM(`eth0:connected:Wired connection 1`)
	if len(got) != 3 || got[2] != "Wired connection 1" {
		t.Errorf("%q", got)
	}
	if got := splitNM(`a\:b:c`); got[0] != "a:b" {
		t.Errorf("%q", got)
	}
}

const debianInterfaces = `# This file describes the network interfaces
source /etc/network/interfaces.d/*

auto lo
iface lo inet loopback

# The primary network interface
allow-hotplug ens18
iface ens18 inet dhcp
	mtu 1500

iface ens18 inet6 auto
`

func TestIfupdownStaticAndBack(t *testing.T) {
	e, f := testEnv(t, "ifup")
	write(t, e, "/etc/network/interfaces", debianInterfaces)
	write(t, e, "/etc/resolv.conf", "domain lan\nsearch lan\nnameserver 192.168.1.1\n")
	write(t, e, "/etc/dhcp/dhclient.conf", "request subnet-mask;\n")
	b := e.detect(context.Background(), "ens18")
	if b.name != BackendIfupdown || b.method(e, context.Background()) != "dhcp" {
		t.Fatalf("detect: %+v", b)
	}
	c := HostChange{Interface: "ens18", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "192.168.1.1"}, DNS: dns("1.1.1.1", "9.9.9.9")}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	do, undo, err := e.plan(context.Background(), b, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.exec(context.Background(), do); err != nil {
		t.Fatal(err)
	}
	got := read(t, e, "/etc/network/interfaces")
	for _, want := range []string{"iface ens18 inet static\n\taddress 192.168.1.10/24\n\tgateway 192.168.1.1\n\tmtu 1500\n\niface ens18 inet6 auto", "allow-hotplug ens18", "iface lo inet loopback"} {
		if !strings.Contains(got, want) {
			t.Errorf("interfaces missing %q:\n%s", want, got)
		}
	}
	if r := read(t, e, "/etc/resolv.conf"); r != "domain lan\nsearch lan\nnameserver 1.1.1.1\nnameserver 9.9.9.9\n" {
		t.Errorf("resolv.conf:\n%s", r)
	}
	calls := strings.Join(f.list(), "|")
	if calls != "ifdown --force ens18|ifup ens18" {
		t.Errorf("calls: %s", calls)
	}
	if ifupdownMethod(e.path("/etc/network/interfaces"), "ens18") != "static" {
		t.Error("method after change")
	}

	// Undo restores every file byte for byte.
	if err := e.exec(context.Background(), undo); err != nil {
		t.Fatal(err)
	}
	if read(t, e, "/etc/network/interfaces") != debianInterfaces {
		t.Errorf("revert:\n%s", read(t, e, "/etc/network/interfaces"))
	}
	if !strings.Contains(read(t, e, "/etc/resolv.conf"), "nameserver 192.168.1.1") {
		t.Error("resolv.conf not reverted")
	}
}

func TestIfupdownDHCPKeepsDNS(t *testing.T) {
	e, _ := testEnv(t, "ifup")
	write(t, e, "/etc/network/interfaces", debianInterfaces)
	write(t, e, "/etc/dhcp/dhclient.conf", "request subnet-mask;\n")
	b := e.detect(context.Background(), "ens18")
	c := HostChange{Interface: "ens18", DNS: dns("1.1.1.1")}
	c.Validate()
	do, _, err := e.plan(context.Background(), b, c)
	if err != nil {
		t.Fatal(err)
	}
	e.exec(context.Background(), do)
	if got := read(t, e, "/etc/dhcp/dhclient.conf"); !strings.Contains(got, "supersede domain-name-servers 1.1.1.1; # procyon-dns") {
		t.Errorf("dhclient.conf:\n%s", got)
	}
	c = HostChange{Interface: "ens18", DNS: dns()}
	c.Validate()
	do, _, _ = e.plan(context.Background(), b, c)
	e.exec(context.Background(), do)
	if got := read(t, e, "/etc/dhcp/dhclient.conf"); strings.Contains(got, "procyon") {
		t.Errorf("supersede not removed:\n%s", got)
	}
}

func TestResolvedDropIn(t *testing.T) {
	e, f := testEnv(t, "ifup")
	write(t, e, "/etc/network/interfaces", debianInterfaces)
	os.MkdirAll(e.path("/etc"), 0o755)
	os.Symlink("../run/systemd/resolve/stub-resolv.conf", e.path("/etc/resolv.conf"))
	b := e.detect(context.Background(), "ens18")
	c := HostChange{Interface: "ens18", DNS: dns("1.1.1.1", "2606:4700:4700::1111")}
	c.Validate()
	do, _, _ := e.plan(context.Background(), b, c)
	if err := e.exec(context.Background(), do); err != nil {
		t.Fatal(err)
	}
	if got := read(t, e, "/etc/systemd/resolved.conf.d/90-procyon-dns.conf"); !strings.Contains(got, "DNS=1.1.1.1 2606:4700:4700::1111") {
		t.Errorf("drop-in:\n%s", got)
	}
	if !strings.Contains(strings.Join(f.list(), "|"), "systemctl restart systemd-resolved") {
		t.Error("resolved not restarted")
	}
}

const ubuntuNetplan = `network:
  version: 2
  ethernets:
    enp1s0:
      dhcp4: true
      dhcp6: true
`

const ubuntuStatic = `network:
  version: 2
  ethernets:
    enp1s0:
      addresses: [192.168.1.5/24, "2001:db8::5/64"]
      routes:
        - to: default
          via: 192.168.1.1
        - to: 10.0.0.0/8
          via: 192.168.1.254
      nameservers:
        addresses: [192.168.1.1]
`

func TestNetplan(t *testing.T) {
	e, f := testEnv(t, "netplan")
	write(t, e, "/etc/netplan/50-cloud-init.yaml", ubuntuNetplan)
	b := e.detect(context.Background(), "enp1s0")
	if b.name != BackendNetplan || b.method(e, context.Background()) != "dhcp" {
		t.Fatalf("detect: %+v", b)
	}
	c := HostChange{Interface: "enp1s0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "192.168.1.1"}, DNS: dns("1.1.1.1")}
	c.Validate()
	do, undo, err := e.plan(context.Background(), b, c)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.exec(context.Background(), do); err != nil {
		t.Fatal(err)
	}
	doc, err := readYAML(e.path("/etc/netplan/50-cloud-init.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	d := netplanIface(doc, "enp1s0")
	if d["dhcp4"] != false || d["dhcp6"] != true || d["addresses"].([]any)[0] != "192.168.1.10/24" {
		t.Errorf("netplan: %v", d)
	}
	if r := d["routes"].([]any)[0].(map[string]any); r["via"] != "192.168.1.1" || r["to"] != "default" {
		t.Errorf("routes: %v", d["routes"])
	}
	if st, _ := os.Stat(e.path("/etc/netplan/50-cloud-init.yaml")); st.Mode().Perm() != 0o600 {
		t.Errorf("mode %v", st.Mode())
	}
	if !strings.Contains(read(t, e, "/etc/cloud/cloud.cfg.d/99-procyon-disable-network-config.cfg"), "config: disabled") {
		t.Error("cloud-init not disabled")
	}
	if b.method(e, context.Background()) != "static" {
		t.Error("method after")
	}
	if strings.Join(f.list(), "|") != "netplan generate|netplan apply" {
		t.Errorf("calls %v", f.list())
	}
	e.exec(context.Background(), undo)
	if read(t, e, "/etc/netplan/50-cloud-init.yaml") != ubuntuNetplan {
		t.Error("netplan not reverted")
	}
	if _, err := os.Stat(e.path("/etc/cloud/cloud.cfg.d/99-procyon-disable-network-config.cfg")); err == nil {
		t.Error("cloud-init drop-in not removed on revert")
	}
}

func TestNetplanStaticToDHCP(t *testing.T) {
	e, _ := testEnv(t, "netplan")
	write(t, e, "/etc/netplan/01-netcfg.yaml", ubuntuStatic)
	b := e.detect(context.Background(), "enp1s0")
	c := HostChange{Interface: "enp1s0", IPv4: &IPv4Config{Method: "dhcp"}, DNS: dns()}
	c.Validate()
	do, _, _ := e.plan(context.Background(), b, c)
	e.exec(context.Background(), do)
	doc, _ := readYAML(e.path("/etc/netplan/01-netcfg.yaml"))
	d := netplanIface(doc, "enp1s0")
	if d["dhcp4"] != true || d["nameservers"] != nil {
		t.Errorf("dhcp: %v", d)
	}
	if a := d["addresses"].([]any); len(a) != 1 || a[0] != "2001:db8::5/64" {
		t.Errorf("IPv6 address should stay: %v", a)
	}
	if r := d["routes"].([]any); len(r) != 1 || r[0].(map[string]any)["to"] != "10.0.0.0/8" {
		t.Errorf("non-default routes should stay: %v", r)
	}
}

func TestNetworkManager(t *testing.T) {
	e, f := testEnv(t, "nmcli")
	f.out["nmcli -t -f DEVICE,STATE,CONNECTION device status"] = "eth0:connected:Wired connection 1\nlo:connected (externally):lo"
	f.out["nmcli -t -f ipv4.method"] = "ipv4.method:auto\nipv4.addresses:\nipv4.gateway:\nipv4.dns:\nipv4.ignore-auto-dns:no\nipv6.dns:\nipv6.ignore-auto-dns:no"
	b := e.detect(context.Background(), "eth0")
	if b.name != BackendNM || b.conn != "Wired connection 1" {
		t.Fatalf("detect %+v", b)
	}
	c := HostChange{Interface: "eth0", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "192.168.1.1"}, DNS: dns("1.1.1.1")}
	c.Validate()
	do, undo, err := e.plan(context.Background(), b, c)
	if err != nil {
		t.Fatal(err)
	}
	set := strings.Join(do.After[0], " ")
	if !strings.Contains(set, "ipv4.method manual ipv4.addresses 192.168.1.10/24 ipv4.gateway 192.168.1.1") || !strings.Contains(set, "ipv4.dns 1.1.1.1 ipv4.ignore-auto-dns yes") {
		t.Errorf("set: %s", set)
	}
	if strings.Join(do.After[1], " ") != "nmcli connection up Wired connection 1" {
		t.Errorf("up: %v", do.After[1])
	}
	if r := strings.Join(undo.After[0], " "); !strings.Contains(r, "ipv4.method auto") || !strings.Contains(r, "ipv4.ignore-auto-dns no") {
		t.Errorf("undo: %s", r)
	}
}

func TestApplyConfirmRevert(t *testing.T) {
	e, f := testEnv(t, "ifup")
	write(t, e, "/etc/network/interfaces", debianInterfaces)
	m := &Module{Dir: t.TempDir(), env: e}
	ctx := context.Background()
	static := func() HostChange {
		return HostChange{Interface: "ens18", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24", Gateway: "192.168.1.1"}}
	}

	// Confirmed change stays.
	p, err := m.ApplyHost(ctx, static(), "80")
	if err != nil {
		t.Fatal(err)
	}
	if p.SecondsLeft < RevertAfter-2 || p.ConfirmURL != "http://192.168.1.10/api/network/host/confirm?token="+p.Token {
		t.Errorf("pending %+v", p)
	}
	if _, err := os.Stat(m.pendingPath()); err != nil {
		t.Error("pending not saved")
	}
	if _, err := m.ApplyHost(ctx, static(), "80"); err == nil {
		t.Error("second change while pending should fail")
	}
	waitFor(t, func() bool { return strings.Contains(read(t, e, "/etc/network/interfaces"), "inet static") })
	if err := m.ConfirmHost("wrong"); err == nil {
		t.Error("wrong token accepted")
	}
	if err := m.ConfirmHost(p.Token); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.pendingPath()); err == nil {
		t.Error("pending file left after confirm")
	}

	// Unconfirmed change reverts when the timer fires.
	write(t, e, "/etc/network/interfaces", debianInterfaces)
	p, err = m.ApplyHost(ctx, static(), "8080")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(p.ConfirmURL, "192.168.1.10:8080") {
		t.Errorf("confirm url %s", p.ConfirmURL)
	}
	waitFor(t, func() bool { return strings.Contains(read(t, e, "/etc/network/interfaces"), "inet static") })
	m.hmu.Lock()
	m.pending.Deadline = time.Now()
	m.armRevert(m.pending)
	m.hmu.Unlock()
	waitFor(t, func() bool { return read(t, e, "/etc/network/interfaces") == debianInterfaces })
	m.hmu.Lock()
	if m.pending != nil || !strings.Contains(m.lastRevert, "not confirmed") {
		t.Errorf("after revert: %+v %q", m.pending, m.lastRevert)
	}
	m.hmu.Unlock()
	if n := strings.Count(strings.Join(f.list(), "|"), "ifup ens18"); n != 3 {
		t.Errorf("ifup calls = %d: %v", n, f.list())
	}

	// A restart with an expired pending change reverts at startup.
	_, err = m.ApplyHost(ctx, static(), "80")
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool { return strings.Contains(read(t, e, "/etc/network/interfaces"), "inet static") })
	m.hmu.Lock()
	m.timer.Stop()
	m.pending.Deadline = time.Now().Add(-time.Second)
	m.savePending(m.pending)
	m.hmu.Unlock()
	m2 := &Module{Dir: m.Dir, env: e}
	m2.resumePending()
	if read(t, e, "/etc/network/interfaces") != debianInterfaces {
		t.Error("restart did not revert")
	}

	// DNS-only change applies without a pending step.
	if p, err := m2.ApplyHost(ctx, HostChange{Interface: "ens18", DNS: dns("9.9.9.9")}, "80"); err != nil || p != nil {
		t.Errorf("dns only: %v %v", p, err)
	}
	// Static without gateway is refused.
	if _, err := m2.ApplyHost(ctx, HostChange{Interface: "ens18", IPv4: &IPv4Config{Method: "static", Address: "192.168.1.10/24"}}, "80"); err == nil {
		t.Error("static without gateway accepted")
	}
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	for i := 0; i < 50; i++ {
		if cond() {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("timed out")
}

func TestExecRefusesUnknownBinary(t *testing.T) {
	e, _ := testEnv(t)
	if err := e.exec(context.Background(), hostSteps{After: [][]string{{"sh", "-c", "reboot"}}}); err == nil {
		t.Error("ran sh")
	}
}
