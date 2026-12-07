// Package network manages Docker networks for Procyon: the built-in bridge,
// host and none modes plus custom bridge, macvlan and ipvlan networks (the
// Unraid "br0" style, where each app gets its own IP on the LAN).
//
// Docker itself stores the networks; Procyon keeps no state file. Networks
// Procyon creates carry the label io.procyon.network=1, and macvlan networks
// with host access also carry io.procyon.host-access=<shim IP>, so the host
// shim can be rebuilt after a reboot.
package network

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"regexp"
	"strings"
)

// Labels Procyon puts on networks it creates.
const (
	LabelManaged    = "io.procyon.network"
	LabelHostAccess = "io.procyon.host-access"
	auxHostName     = "procyon-host" // aux-address key reserving the shim IP
)

// Drivers Procyon can create.
const (
	DriverBridge  = "bridge"
	DriverMacvlan = "macvlan"
	DriverIpvlan  = "ipvlan"
)

// Spec is a request to create a network.
type Spec struct {
	Name    string `json:"name"`
	Driver  string `json:"driver"`            // bridge, macvlan or ipvlan
	Subnet  string `json:"subnet,omitempty"`  // CIDR, e.g. 192.168.1.0/24
	Gateway string `json:"gateway,omitempty"` // e.g. 192.168.1.1
	IPRange string `json:"ipRange,omitempty"` // CIDR inside Subnet that Docker hands out
	Parent  string `json:"parent,omitempty"`  // host interface for macvlan/ipvlan, e.g. eth0 or eth0.20 (VLAN)
	Mode    string `json:"mode,omitempty"`    // ipvlan: l2 (default) or l3
	// Internal blocks outside access (no gateway out of the network).
	Internal bool `json:"internal,omitempty"`
	// HostAccess (macvlan only) adds a host shim interface so the server
	// itself can reach the apps on this network, which macvlan normally blocks.
	HostAccess bool `json:"hostAccess,omitempty"`
}

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	ifnameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.@-]{0,14}$`)
)

// Builtin reports whether name is one of Docker's built-in networks.
func Builtin(name string) bool { return name == "bridge" || name == "host" || name == "none" }

// Normalize trims the spec and fills defaults.
func (s *Spec) Normalize() {
	s.Name = strings.TrimSpace(s.Name)
	s.Driver = strings.ToLower(strings.TrimSpace(s.Driver))
	if s.Driver == "" {
		s.Driver = DriverBridge
	}
	s.Subnet = strings.TrimSpace(s.Subnet)
	s.Gateway = strings.TrimSpace(s.Gateway)
	s.IPRange = strings.TrimSpace(s.IPRange)
	s.Parent = strings.TrimSpace(s.Parent)
	s.Mode = strings.ToLower(strings.TrimSpace(s.Mode))
	if s.Driver == DriverIpvlan && s.Mode == "" {
		s.Mode = "l2"
	}
	if s.Driver != DriverIpvlan {
		s.Mode = ""
	}
}

// Validate checks everything that reaches the docker CLI.
func (s *Spec) Validate() error {
	var errs []string
	add := func(f string, args ...any) { errs = append(errs, fmt.Sprintf(f, args...)) }

	if !nameRe.MatchString(s.Name) {
		add("name must start with a letter or number and use only letters, numbers, . _ or - (max 63)")
	} else if Builtin(s.Name) || s.Name == "default" {
		add("%q is reserved by Docker", s.Name)
	}
	switch s.Driver {
	case DriverBridge, DriverMacvlan, DriverIpvlan:
	default:
		add("type must be bridge, macvlan or ipvlan")
	}
	lan := s.Driver == DriverMacvlan || s.Driver == DriverIpvlan

	var subnet *net.IPNet
	if s.Subnet != "" {
		var err error
		subnet, err = parseCIDR4(s.Subnet)
		if err != nil {
			add("subnet: %v", err)
		} else if ones, _ := subnet.Mask.Size(); ones > 30 {
			add("subnet %s is too small (use /30 or larger)", s.Subnet)
		}
	} else if lan {
		add("%s networks need a subnet (your LAN, e.g. 192.168.1.0/24)", s.Driver)
	}
	if s.Gateway != "" {
		gw := parseIP4(s.Gateway)
		switch {
		case gw == nil:
			add("gateway %q is not an IPv4 address", s.Gateway)
		case subnet == nil:
			add("a gateway needs a subnet")
		case !subnet.Contains(gw):
			add("gateway %s is outside subnet %s", s.Gateway, s.Subnet)
		}
	} else if lan && s.Mode != "l3" {
		add("%s networks need a gateway (your router, e.g. 192.168.1.1)", s.Driver)
	}
	if s.IPRange != "" {
		r, err := parseCIDR4(s.IPRange)
		switch {
		case err != nil:
			add("IP range: %v", err)
		case subnet == nil:
			add("an IP range needs a subnet")
		case !cidrWithin(r, subnet):
			add("IP range %s is outside subnet %s", s.IPRange, s.Subnet)
		}
	}
	if lan {
		if !ifnameRe.MatchString(s.Parent) {
			add("parent interface %q is not valid", s.Parent)
		}
	} else if s.Parent != "" {
		add("only macvlan and ipvlan networks use a parent interface")
	}
	if s.Driver == DriverIpvlan && s.Mode != "l2" && s.Mode != "l3" {
		add("ipvlan mode must be l2 or l3")
	}
	if s.HostAccess {
		if s.Driver != DriverMacvlan {
			add("host access is only for macvlan networks")
		} else if s.IPRange == "" {
			add("host access needs an IP range so Procyon can reserve an address for the server")
		} else if s.Internal {
			add("host access can't be used with an internal network")
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// Args returns the `docker network create` arguments (without "docker").
// Call Normalize and Validate first.
func (s *Spec) Args() ([]string, string, error) {
	args := []string{"network", "create", "--driver", s.Driver, "--label", LabelManaged + "=1"}
	if s.Subnet != "" {
		args = append(args, "--subnet", s.Subnet)
	}
	if s.Gateway != "" {
		args = append(args, "--gateway", s.Gateway)
	}
	if s.IPRange != "" {
		args = append(args, "--ip-range", s.IPRange)
	}
	shim := ""
	if s.HostAccess {
		r, _ := parseCIDR4(s.IPRange)
		ip := lastUsable(r)
		if ip == nil {
			return nil, "", fmt.Errorf("IP range %s is too small for host access", s.IPRange)
		}
		shim = ip.String()
		args = append(args, "--aux-address", auxHostName+"="+shim, "--label", LabelHostAccess+"="+shim)
	}
	switch s.Driver {
	case DriverMacvlan:
		args = append(args, "--opt", "parent="+s.Parent, "--opt", "macvlan_mode=bridge")
	case DriverIpvlan:
		args = append(args, "--opt", "parent="+s.Parent, "--opt", "ipvlan_mode="+s.Mode)
	}
	if s.Internal {
		args = append(args, "--internal")
	}
	// "--" ends flags so a name can never be read as an option.
	args = append(args, "--", s.Name)
	return args, shim, nil
}

// --- IPv4 helpers ---

func parseIP4(s string) net.IP {
	if strings.Contains(s, ":") {
		return nil
	}
	ip := net.ParseIP(s)
	if ip == nil {
		return nil
	}
	return ip.To4()
}

func parseCIDR4(s string) (*net.IPNet, error) {
	ip, n, err := net.ParseCIDR(s)
	if err != nil || ip.To4() == nil || strings.Contains(s, ":") {
		return nil, fmt.Errorf("%q is not an IPv4 CIDR like 192.168.1.0/24", s)
	}
	if !ip.Equal(n.IP) {
		return nil, fmt.Errorf("%q has host bits set; did you mean %s?", s, n.String())
	}
	n.IP = n.IP.To4()
	return n, nil
}

func cidrWithin(inner, outer *net.IPNet) bool {
	io, _ := inner.Mask.Size()
	oo, _ := outer.Mask.Size()
	return io >= oo && outer.Contains(inner.IP)
}

func ipToU32(ip net.IP) uint32 { return binary.BigEndian.Uint32(ip.To4()) }
func u32ToIP(v uint32) net.IP {
	ip := make(net.IP, 4)
	binary.BigEndian.PutUint32(ip, v)
	return ip
}

// bounds returns the first and last usable host addresses of n.
func bounds(n *net.IPNet) (uint32, uint32) {
	ones, bits := n.Mask.Size()
	base := ipToU32(n.IP)
	size := uint32(1) << uint(bits-ones)
	if size <= 2 {
		return base, base + size - 1
	}
	return base + 1, base + size - 2
}

func lastUsable(n *net.IPNet) net.IP {
	if n == nil {
		return nil
	}
	lo, hi := bounds(n)
	if hi < lo {
		return nil
	}
	return u32ToIP(hi)
}

// FirstFree returns the first address in pool (or subnet when pool is
// empty) that isn't in used, or "" if none is left.
func FirstFree(subnet, pool string, used map[string]bool) string {
	n, err := parseCIDR4(subnet)
	if err != nil {
		return ""
	}
	if pool != "" {
		if r, err := parseCIDR4(pool); err == nil {
			n = r
		}
	}
	lo, hi := bounds(n)
	for v := lo; v <= hi && v >= lo; v++ {
		if s := u32ToIP(v).String(); !used[s] {
			return s
		}
	}
	return ""
}

// SuggestRange proposes a block of addresses for containers inside subnet:
// the seventh eighth (192-223 on a /24), away from the router at .1 and the
// usual DHCP pool. Exclude it from your router's DHCP range.
func SuggestRange(subnet string) string {
	n, err := parseCIDR4(subnet)
	if err != nil {
		return ""
	}
	ones, _ := n.Mask.Size()
	if ones > 27 {
		return ""
	}
	size := uint32(1) << uint(32-ones)
	start := ipToU32(n.IP) + size/8*6
	return fmt.Sprintf("%s/%d", u32ToIP(start), ones+3)
}
