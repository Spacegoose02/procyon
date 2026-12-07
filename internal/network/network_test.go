package network

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestSpecValidate(t *testing.T) {
	ok := []Spec{
		{Name: "apps"},
		{Name: "apps", Subnet: "172.30.0.0/24", Gateway: "172.30.0.1"},
		{Name: "br0", Driver: "macvlan", Parent: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1", IPRange: "192.168.1.192/27", HostAccess: true},
		{Name: "vlan20", Driver: "macvlan", Parent: "eth0.20", Subnet: "10.0.20.0/24", Gateway: "10.0.20.1"},
		{Name: "ipv", Driver: "ipvlan", Parent: "enp3s0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1"},
		{Name: "l3", Driver: "ipvlan", Mode: "l3", Parent: "enp3s0", Subnet: "10.9.0.0/24"},
	}
	for i, s := range ok {
		s.Normalize()
		if err := s.Validate(); err != nil {
			t.Errorf("ok %d: %v", i, err)
		}
	}
	bad := []Spec{
		{Name: "host"},
		{Name: "-x"},
		{Name: "a b"},
		{Name: "n", Driver: "overlay"},
		{Name: "n", Driver: "macvlan", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1"},                                   // no parent
		{Name: "n", Driver: "macvlan", Parent: "eth0", Gateway: "192.168.1.1"},                                             // no subnet
		{Name: "n", Driver: "macvlan", Parent: "eth0", Subnet: "192.168.1.0/24"},                                           // no gateway
		{Name: "n", Driver: "macvlan", Parent: "eth0;rm", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1"},                // bad parent
		{Name: "n", Subnet: "192.168.1.5/24"},                                                                              // host bits
		{Name: "n", Subnet: "192.168.1.0/24", Gateway: "10.0.0.1"},                                                         // gw outside
		{Name: "n", Subnet: "192.168.1.0/24", IPRange: "192.168.2.0/27"},                                                   // range outside
		{Name: "n", Subnet: "192.168.1.0/27", IPRange: "192.168.1.0/24"},                                                   // range bigger
		{Name: "n", Subnet: "fd00::/64"},                                                                                   // IPv6
		{Name: "n", Parent: "eth0"},                                                                                        // parent on bridge
		{Name: "n", Subnet: "172.30.0.0/24", IPRange: "172.30.0.0/28", HostAccess: true},                                   // host access on bridge
		{Name: "n", Driver: "macvlan", Parent: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1", HostAccess: true}, // no range
		{Name: "n", Driver: "ipvlan", Mode: "l9", Parent: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1"},
	}
	for i, s := range bad {
		s.Normalize()
		if err := s.Validate(); err == nil {
			t.Errorf("bad %d: expected error for %+v", i, s)
		}
	}
}

func TestSpecArgs(t *testing.T) {
	s := Spec{Name: "br0", Driver: "macvlan", Parent: "eth0", Subnet: "192.168.1.0/24", Gateway: "192.168.1.1", IPRange: "192.168.1.192/27", HostAccess: true}
	s.Normalize()
	args, shim, err := s.Args()
	if err != nil {
		t.Fatal(err)
	}
	if shim != "192.168.1.222" {
		t.Errorf("shim = %s", shim)
	}
	got := strings.Join(args, " ")
	for _, want := range []string{"--driver macvlan", "--subnet 192.168.1.0/24", "--gateway 192.168.1.1", "--ip-range 192.168.1.192/27",
		"--aux-address procyon-host=192.168.1.222", "--label io.procyon.host-access=192.168.1.222", "--label io.procyon.network=1",
		"--opt parent=eth0", "--opt macvlan_mode=bridge"} {
		if !strings.Contains(got, want) {
			t.Errorf("args missing %q: %s", want, got)
		}
	}
	if !strings.HasSuffix(got, "-- br0") {
		t.Errorf("name must follow --: %s", got)
	}

	s = Spec{Name: "ipv", Driver: "ipvlan", Parent: "eth0", Subnet: "10.0.0.0/24", Gateway: "10.0.0.1", Internal: true}
	s.Normalize()
	args, _, _ = s.Args()
	got = strings.Join(args, " ")
	if !strings.Contains(got, "ipvlan_mode=l2") || !strings.Contains(got, "--internal") {
		t.Errorf("ipvlan args: %s", got)
	}
}

func TestIPHelpers(t *testing.T) {
	used := map[string]bool{"192.168.1.193": true}
	if got := FirstFree("192.168.1.0/24", "192.168.1.192/27", used); got != "192.168.1.194" {
		t.Errorf("FirstFree = %s", got)
	}
	if got := FirstFree("10.0.0.0/30", "", map[string]bool{"10.0.0.1": true, "10.0.0.2": true}); got != "" {
		t.Errorf("full /30 FirstFree = %q", got)
	}
	for in, want := range map[string]string{"192.168.1.0/24": "192.168.1.192/27", "10.0.0.0/16": "10.0.192.0/19", "10.0.0.0/28": ""} {
		if got := SuggestRange(in); got != want {
			t.Errorf("SuggestRange(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestParseInspect(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "inspect.json"))
	if err != nil {
		t.Fatal(err)
	}
	nets, err := parseInspect(raw, map[string]map[string]string{
		"br0":                      {"pihole": "192.168.1.200", "homeassistant": "192.168.1.201"},
		"procyon-jellyfin_default": {"jellyfin": ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, n := range nets {
		names = append(names, n.Name)
	}
	if want := []string{"bridge", "host", "br0", "procyon-jellyfin_default"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("order = %v, want %v", names, want)
	}
	br0 := nets[2]
	if br0.Driver != "macvlan" || br0.Parent != "eth0" || br0.Mode != "bridge" || !br0.Managed || br0.HostAccess != "192.168.1.222" {
		t.Errorf("br0 = %+v", br0)
	}
	if !reflect.DeepEqual(br0.Apps, []string{"homeassistant", "pihole"}) {
		t.Errorf("apps = %v", br0.Apps)
	}
	if len(br0.Containers) != 1 || br0.Containers[0].IPv4 != "192.168.1.200" {
		t.Errorf("containers = %+v", br0.Containers)
	}
	// .192 is the network address of the range; .193 is first usable, but
	// pihole holds .200, homeassistant .201 (stopped) and the shim .222.
	if br0.NextIP != "192.168.1.193" {
		t.Errorf("NextIP = %s", br0.NextIP)
	}
	var ips []string
	for _, u := range br0.Used {
		ips = append(ips, u.IP)
	}
	if want := []string{"192.168.1.1", "192.168.1.200", "192.168.1.201", "192.168.1.222"}; !reflect.DeepEqual(ips, want) {
		t.Errorf("used = %v", ips)
	}
	if nets[3].AppDefault != "jellyfin" || !nets[0].Builtin || nets[2].Builtin {
		t.Errorf("flags wrong: %+v", nets)
	}
}

func TestDefaultGateways(t *testing.T) {
	p := filepath.Join(t.TempDir(), "route")
	os.WriteFile(p, []byte("Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"+
		"eth0\t00000000\t0101A8C0\t0003\t0\t0\t100\t00000000\t0\t0\t0\n"+
		"eth0\t0001A8C0\t00000000\t0001\t0\t0\t100\t00FFFFFF\t0\t0\t0\n"), 0o644)
	if got := defaultGateways(p); got["eth0"] != "192.168.1.1" || len(got) != 1 {
		t.Errorf("gateways = %v", got)
	}
}

func TestShimCommands(t *testing.T) {
	n := Network{Name: "br0", ID: "0123456789abcdef", Parent: "eth0", IPRange: "192.168.1.192/27", HostAccess: "192.168.1.222"}
	cmds, err := shimCommands(n)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]string{
		{"link", "add", "pcy-01234567", "link", "eth0", "type", "macvlan", "mode", "bridge"},
		{"addr", "add", "192.168.1.222/32", "dev", "pcy-01234567"},
		{"link", "set", "pcy-01234567", "up"},
		{"route", "replace", "192.168.1.192/27", "dev", "pcy-01234567"},
	}
	if !reflect.DeepEqual(cmds, want) {
		t.Errorf("cmds = %v", cmds)
	}
	n.Parent = "eth0 type"
	if _, err := shimCommands(n); err == nil {
		t.Error("bad parent accepted")
	}
}
