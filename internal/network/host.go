package network

// Server (host) network settings: show interfaces, IP, gateway and DNS, and
// change an interface between DHCP and a static address, or change DNS.
//
// Debian and Ubuntu servers use one of three network stacks, and Procyon
// edits whichever one owns the interface:
//
//   - NetworkManager (nmcli)                 Ubuntu desktop, some Debian installs
//   - netplan (/etc/netplan/*.yaml)          Ubuntu Server, cloud images
//   - ifupdown (/etc/network/interfaces)     Debian's default
//
// Changing the server's own address can lock you out, so IP changes use
// confirm-or-revert: Procyon backs up every file it touches, applies the
// change, and puts everything back after RevertAfter unless the change is
// confirmed from the new address. The pending change is saved to disk, so a
// restart in the middle still reverts.

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// RevertAfter is how long an IP change waits for confirmation.
const RevertAfter = 180 // seconds

// Backends.
const (
	BackendNM       = "networkmanager"
	BackendNetplan  = "netplan"
	BackendIfupdown = "ifupdown"
	BackendNone     = ""
)

// IPv4Config is an interface's IPv4 setup.
type IPv4Config struct {
	Method  string `json:"method"`            // dhcp or static
	Address string `json:"address,omitempty"` // static: CIDR, e.g. 192.168.1.10/24
	Gateway string `json:"gateway,omitempty"` // static: e.g. 192.168.1.1
}

// HostChange is a request to change the server's network settings.
// Nil fields are left as they are.
type HostChange struct {
	Interface string      `json:"interface"`
	IPv4      *IPv4Config `json:"ipv4,omitempty"`
	// DNS servers. An empty list means "automatic" (from DHCP).
	DNS *[]string `json:"dns,omitempty"`
}

// HostInterface is a NIC as the server settings panel shows it.
type HostInterface struct {
	Name    string   `json:"name"`
	MAC     string   `json:"mac,omitempty"`
	State   string   `json:"state"` // up, down, unknown
	SpeedMb int      `json:"speedMbps,omitempty"`
	IPv4    []string `json:"ipv4"`
	IPv6    []string `json:"ipv6"`
	Gateway string   `json:"gateway,omitempty"`
	// Method is dhcp, static, or "" when Procyon can't tell.
	Method string `json:"method,omitempty"`
	// Backend is the network stack that owns this interface; "" means
	// Procyon can't change it (BackendReason says why).
	Backend       string `json:"backend,omitempty"`
	BackendReason string `json:"backendReason,omitempty"`
	// Current is true for the interface this browser is connected through.
	Current bool `json:"current,omitempty"`
}

// HostState is everything the settings panel shows.
type HostState struct {
	Hostname   string          `json:"hostname"`
	Interfaces []HostInterface `json:"interfaces"`
	DNS        []string        `json:"dns"`
	DNSSource  string          `json:"dnsSource"` // where DNS was read from
	Pending    *PendingInfo    `json:"pending,omitempty"`
}

// hostEnv is the outside world, swappable in tests.
type hostEnv struct {
	root     string // "/" normally; a temp dir in tests
	run      func(ctx context.Context, name string, args ...string) (string, error)
	lookPath func(name string) bool
}

func (e *hostEnv) path(p string) string { return filepath.Join(e.root, p) }

func (e *hostEnv) has(bin string) bool { return e.lookPath(bin) }

var defaultEnv = &hostEnv{
	root: "/",
	run: func(ctx context.Context, name string, args ...string) (string, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		var out bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &out
		err := cmd.Run()
		s := strings.TrimSpace(out.String())
		if err != nil {
			if s == "" {
				s = err.Error()
			}
			return s, fmt.Errorf("%s %s: %s", name, strings.Join(args, " "), lastLine(s, err))
		}
		return s, nil
	},
	lookPath: func(name string) bool { _, err := exec.LookPath(name); return err == nil },
}

// Validate checks a change before anything touches the system.
func (c *HostChange) Validate() error {
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }
	c.Interface = strings.TrimSpace(c.Interface)
	if !ifnameRe.MatchString(c.Interface) {
		add("interface %q is not valid", c.Interface)
	}
	if c.IPv4 == nil && c.DNS == nil {
		add("nothing to change")
	}
	if v := c.IPv4; v != nil {
		v.Method = strings.ToLower(strings.TrimSpace(v.Method))
		v.Address, v.Gateway = strings.TrimSpace(v.Address), strings.TrimSpace(v.Gateway)
		switch v.Method {
		case "dhcp":
			v.Address, v.Gateway = "", ""
		case "static":
			ip, n, err := net.ParseCIDR(v.Address)
			if err != nil || ip.To4() == nil || strings.Contains(v.Address, ":") {
				add("address must be IPv4 with a prefix, e.g. 192.168.1.10/24")
				break
			}
			ones, _ := n.Mask.Size()
			if ones < 8 || ones > 30 {
				add("prefix /%d is unusual for a LAN; use /8 to /30 (most home networks are /24)", ones)
			}
			lo, hi := bounds(&net.IPNet{IP: n.IP.To4(), Mask: n.Mask})
			if v4 := ipToU32(ip); v4 < lo || v4 > hi {
				add("%s is the network or broadcast address of %s", ip, n)
			}
			if v.Gateway != "" {
				gw := parseIP4(v.Gateway)
				switch {
				case gw == nil:
					add("gateway %q is not an IPv4 address", v.Gateway)
				case !n.Contains(gw):
					add("gateway %s is not in %s", v.Gateway, n)
				case gw.Equal(ip):
					add("the gateway can't be the server's own address")
				}
			}
		default:
			add("method must be dhcp or static")
		}
	}
	if c.DNS != nil {
		var clean []string
		for _, s := range *c.DNS {
			if s = strings.TrimSpace(s); s == "" {
				continue
			}
			if ip := net.ParseIP(s); ip == nil {
				add("DNS server %q is not an IP address", s)
			} else if !contains(clean, ip.String()) {
				clean = append(clean, ip.String())
			}
		}
		if len(clean) > 3 {
			add("use at most 3 DNS servers")
		}
		*c.DNS = clean
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// ReadHost gathers the server's network state. localIP is the address the
// browser connected to (marks the "current" interface), may be "".
func (e *hostEnv) ReadHost(ctx context.Context, localIP string) HostState {
	st := HostState{Interfaces: []HostInterface{}}
	st.Hostname, _ = os.Hostname()
	gws := defaultGateways(e.path("/proc/net/route"))
	ifs, _ := net.Interfaces()
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagLoopback != 0 || skipIface(ifc.Name) {
			continue
		}
		hi := HostInterface{Name: ifc.Name, MAC: ifc.HardwareAddr.String(), IPv4: []string{}, IPv6: []string{}, Gateway: gws[ifc.Name]}
		hi.State = readTrim(e.path("/sys/class/net/" + ifc.Name + "/operstate"))
		if hi.State == "" {
			hi.State = "unknown"
		}
		fmt.Sscan(readTrim(e.path("/sys/class/net/"+ifc.Name+"/speed")), &hi.SpeedMb)
		if hi.SpeedMb < 0 {
			hi.SpeedMb = 0
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			if ipn.IP.To4() != nil {
				hi.IPv4 = append(hi.IPv4, ipn.String())
				if localIP != "" && ipn.IP.String() == localIP {
					hi.Current = true
				}
			} else if !ipn.IP.IsLinkLocalUnicast() {
				hi.IPv6 = append(hi.IPv6, ipn.String())
			}
		}
		b := e.detect(ctx, ifc.Name)
		hi.Backend, hi.BackendReason = b.name, b.reason
		if b.name != "" {
			hi.Method = b.method(e, ctx)
		}
		st.Interfaces = append(st.Interfaces, hi)
	}
	sort.SliceStable(st.Interfaces, func(i, j int) bool {
		a, b := st.Interfaces[i], st.Interfaces[j]
		if a.Current != b.Current {
			return a.Current
		}
		if (a.Gateway != "") != (b.Gateway != "") {
			return a.Gateway != ""
		}
		if (len(a.IPv4) > 0) != (len(b.IPv4) > 0) {
			return len(a.IPv4) > 0
		}
		return a.Name < b.Name
	})
	st.DNS, st.DNSSource = e.readDNS()
	return st
}

func readTrim(p string) string {
	b, _ := os.ReadFile(p)
	return strings.TrimSpace(string(b))
}

// readDNS returns the upstream DNS servers. With systemd-resolved the
// stub (127.0.0.53) is skipped in favour of the real upstream list.
func (e *hostEnv) readDNS() ([]string, string) {
	src := "/etc/resolv.conf"
	list := nameservers(e.path(src))
	if len(list) == 1 && strings.HasPrefix(list[0], "127.0.0.5") {
		if up := nameservers(e.path("/run/systemd/resolve/resolv.conf")); len(up) > 0 {
			return up, "systemd-resolved"
		}
	}
	if list == nil {
		list = []string{}
	}
	return list, src
}

func nameservers(p string) []string {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	var res []string
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) >= 2 && f[0] == "nameserver" {
			res = append(res, f[1])
		}
	}
	return res
}

func newToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
