package network

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/docker"
)

// Network is one Docker network as the UI shows it.
type Network struct {
	Name     string `json:"name"`
	ID       string `json:"id"`
	Driver   string `json:"driver"`
	Scope    string `json:"scope"`
	Internal bool   `json:"internal,omitempty"`
	Subnet   string `json:"subnet,omitempty"`
	Gateway  string `json:"gateway,omitempty"`
	IPRange  string `json:"ipRange,omitempty"`
	Parent   string `json:"parent,omitempty"`
	Mode     string `json:"mode,omitempty"`
	// Builtin is true for Docker's bridge, host and none.
	Builtin bool `json:"builtin,omitempty"`
	// Managed is true for networks created by Procyon.
	Managed bool `json:"managed,omitempty"`
	// AppDefault names the app when this is an app's own bridge network
	// (compose's procyon-<app>_default), created and removed with the app.
	AppDefault string `json:"appDefault,omitempty"`
	// HostAccess is the server's shim IP on a macvlan network, if enabled.
	HostAccess   string `json:"hostAccess,omitempty"`
	HostAccessUp bool   `json:"hostAccessUp,omitempty"`
	// Containers are the containers attached right now (running ones).
	Containers []Attached `json:"containers"`
	// Apps are Procyon apps configured to use this network, running or not.
	Apps []string `json:"apps"`
	// Used lists taken addresses (gateway, reserved, containers, app static
	// IPs) and NextIP is the first free one, for the static IP picker.
	Used   []Used `json:"used,omitempty"`
	NextIP string `json:"nextIP,omitempty"`
}

// Attached is a container connected to a network.
type Attached struct {
	Name string `json:"name"`
	IPv4 string `json:"ipv4,omitempty"`
	MAC  string `json:"mac,omitempty"`
}

// Used is a taken IP and what holds it.
type Used struct {
	IP string `json:"ip"`
	By string `json:"by"`
}

// inspectJSON is the subset of `docker network inspect` we read.
type inspectJSON struct {
	Name     string            `json:"Name"`
	ID       string            `json:"Id"`
	Driver   string            `json:"Driver"`
	Scope    string            `json:"Scope"`
	Internal bool              `json:"Internal"`
	Options  map[string]string `json:"Options"`
	Labels   map[string]string `json:"Labels"`
	IPAM     struct {
		Config []struct {
			Subnet     string            `json:"Subnet"`
			Gateway    string            `json:"Gateway"`
			IPRange    string            `json:"IPRange"`
			AuxAddress map[string]string `json:"AuxiliaryAddresses"`
		} `json:"Config"`
	} `json:"IPAM"`
	Containers map[string]struct {
		Name        string `json:"Name"`
		IPv4Address string `json:"IPv4Address"`
		MacAddress  string `json:"MacAddress"`
	} `json:"Containers"`
}

// parseInspect turns `docker network inspect` output into Networks. appIPs
// maps network name -> app name -> configured static IP ("" if none).
func parseInspect(raw []byte, appNets map[string]map[string]string) ([]Network, error) {
	var in []inspectJSON
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, fmt.Errorf("reading docker network inspect: %w", err)
	}
	res := make([]Network, 0, len(in))
	for _, x := range in {
		n := Network{
			Name: x.Name, ID: x.ID, Driver: x.Driver, Scope: x.Scope, Internal: x.Internal,
			Builtin:    Builtin(x.Name),
			Managed:    x.Labels[LabelManaged] == "1",
			HostAccess: x.Labels[LabelHostAccess],
			Parent:     x.Options["parent"],
			Containers: []Attached{}, Apps: []string{},
		}
		if p := x.Labels["com.docker.compose.project"]; strings.HasPrefix(p, "procyon-") && x.Labels["com.docker.compose.network"] == "default" {
			n.AppDefault = strings.TrimPrefix(p, "procyon-")
		}
		switch x.Driver {
		case DriverMacvlan:
			n.Mode = x.Options["macvlan_mode"]
		case DriverIpvlan:
			n.Mode = x.Options["ipvlan_mode"]
			if n.Mode == "" {
				n.Mode = "l2"
			}
		}
		used := map[string]bool{}
		mark := func(ip, by string) {
			if ip = strings.SplitN(ip, "/", 2)[0]; ip != "" && !used[ip] {
				used[ip] = true
				n.Used = append(n.Used, Used{IP: ip, By: by})
			}
		}
		for _, c := range x.IPAM.Config {
			if strings.Contains(c.Subnet, ":") {
				continue // IPv6 config; Procyon only manages IPv4 addressing
			}
			if n.Subnet == "" {
				n.Subnet, n.Gateway, n.IPRange = c.Subnet, c.Gateway, c.IPRange
			}
			mark(c.Gateway, "gateway")
			keys := make([]string, 0, len(c.AuxAddress))
			for k := range c.AuxAddress {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				by := "reserved (" + k + ")"
				if k == auxHostName {
					by = "this server (host access)"
				}
				mark(c.AuxAddress[k], by)
			}
		}
		for _, c := range x.Containers {
			a := Attached{Name: c.Name, IPv4: strings.SplitN(c.IPv4Address, "/", 2)[0], MAC: c.MacAddress}
			n.Containers = append(n.Containers, a)
			mark(a.IPv4, c.Name)
		}
		sort.Slice(n.Containers, func(i, j int) bool { return n.Containers[i].Name < n.Containers[j].Name })
		for app, ip := range appNets[x.Name] {
			n.Apps = append(n.Apps, app)
			mark(ip, app)
		}
		sort.Strings(n.Apps)
		sort.Slice(n.Used, func(i, j int) bool { return ipLess(n.Used[i].IP, n.Used[j].IP) })
		if n.Subnet != "" && !n.Builtin {
			n.NextIP = FirstFree(n.Subnet, n.IPRange, used)
		}
		res = append(res, n)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].Builtin != res[j].Builtin {
			return res[i].Builtin // bridge, host, none first
		}
		if (res[i].AppDefault == "") != (res[j].AppDefault == "") {
			return res[i].AppDefault == "" // then custom, then per-app networks
		}
		return res[i].Name < res[j].Name
	})
	return res, nil
}

func ipLess(a, b string) bool {
	x, y := parseIP4(a), parseIP4(b)
	if x == nil || y == nil {
		return a < b
	}
	return ipToU32(x) < ipToU32(y)
}

// appNetworks maps network name -> app -> static IP for every saved app.
// Apps on the default bridge are listed under their own compose network.
func appNetworks(list []apps.Status) map[string]map[string]string {
	res := map[string]map[string]string{}
	put := func(net, app, ip string) {
		if res[net] == nil {
			res[net] = map[string]string{}
		}
		res[net][app] = ip
	}
	for _, a := range list {
		if a.IsStack() {
			continue
		}
		switch a.Network {
		case "", "bridge":
			put(apps.ProjectName(a.Name)+"_default", a.Name, "")
		default:
			put(a.Network, a.Name, a.IPv4)
		}
		for _, n := range a.ExtraNetworks {
			put(n, a.Name, "")
		}
	}
	return res
}

// List returns every Docker network with its apps and addresses.
func (m *Module) List(ctx context.Context) ([]Network, error) {
	ids, err := docker.Run(ctx, "network", "ls", "-q", "--no-trunc")
	if err != nil {
		return nil, err
	}
	var appList []apps.Status
	if m.Apps != nil {
		appList, _ = m.Apps.List(ctx)
	}
	args := append([]string{"network", "inspect"}, strings.Fields(ids)...)
	out, err := docker.Run(ctx, args...)
	if err != nil {
		return nil, err
	}
	nets, err := parseInspect([]byte(out), appNetworks(appList))
	if err != nil {
		return nil, err
	}
	for i := range nets {
		if nets[i].HostAccess != "" {
			nets[i].HostAccessUp = shimUp(nets[i].ID)
		}
	}
	return nets, nil
}

// Get returns one network by name.
func (m *Module) Get(ctx context.Context, name string) (*Network, error) {
	nets, err := m.List(ctx)
	if err != nil {
		return nil, err
	}
	for i := range nets {
		if nets[i].Name == name {
			return &nets[i], nil
		}
	}
	return nil, ErrNotFound
}

// ErrNotFound is returned for unknown networks.
var ErrNotFound = errors.New("network not found")

// Create makes a new network and, for host access, the host shim.
func (m *Module) Create(ctx context.Context, s Spec) (*Network, error) {
	s.Normalize()
	if err := s.Validate(); err != nil {
		return nil, err
	}
	if s.Parent != "" {
		if err := checkParent(s.Parent); err != nil {
			return nil, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := m.Get(ctx, s.Name); err == nil {
		return nil, fmt.Errorf("a network named %q already exists", s.Name)
	}
	args, _, err := s.Args()
	if err != nil {
		return nil, err
	}
	if out, err := docker.Run(ctx, args...); err != nil {
		return nil, fmt.Errorf("docker network create: %s", friendlyCreateErr(out, err))
	}
	n, err := m.Get(ctx, s.Name)
	if err != nil {
		return nil, err
	}
	if n.HostAccess != "" {
		if err := setupShim(*n); err != nil {
			return n, fmt.Errorf("network created, but host access failed: %w", err)
		}
		n.HostAccessUp = true
	}
	return n, nil
}

// Remove deletes a network that no app uses.
func (m *Module) Remove(ctx context.Context, name string) error {
	if Builtin(name) {
		return fmt.Errorf("%q is built into Docker and can't be removed", name)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	n, err := m.Get(ctx, name)
	if err != nil {
		return err
	}
	if n.AppDefault != "" {
		return fmt.Errorf("%q is app %s's own network; it is removed with the app", name, n.AppDefault)
	}
	if len(n.Apps) > 0 {
		return fmt.Errorf("still used by %s; move those apps to another network first", strings.Join(n.Apps, ", "))
	}
	if len(n.Containers) > 0 {
		names := make([]string, len(n.Containers))
		for i, c := range n.Containers {
			names[i] = c.Name
		}
		return fmt.Errorf("containers are still attached: %s", strings.Join(names, ", "))
	}
	if n.HostAccess != "" {
		_ = removeShim(n.ID)
	}
	if out, err := docker.Run(ctx, "network", "rm", "--", n.ID); err != nil {
		return fmt.Errorf("docker network rm: %s", strings.TrimSpace(lastLine(out, err)))
	}
	return nil
}

// Restore rebuilds host access shims (they don't survive a reboot). It is
// safe to call any time.
func (m *Module) Restore(ctx context.Context) error {
	nets, err := m.List(ctx)
	if err != nil {
		return err
	}
	var errs []string
	for _, n := range nets {
		if n.HostAccess == "" || n.Driver != DriverMacvlan {
			continue
		}
		if err := setupShim(n); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", n.Name, err))
		}
	}
	if len(errs) > 0 {
		return errors.New("host access: " + strings.Join(errs, "; "))
	}
	return nil
}

func checkParent(parent string) error {
	// A VLAN sub-interface like eth0.20 is created by Docker on demand; its
	// base interface must exist.
	base := strings.SplitN(parent, ".", 2)[0]
	if _, err := os.Stat("/sys/class/net/" + base); err != nil {
		return fmt.Errorf("interface %q was not found on this server", base)
	}
	return nil
}

func friendlyCreateErr(out string, err error) string {
	msg := lastLine(out, err)
	low := strings.ToLower(msg)
	switch {
	case strings.Contains(low, "overlaps") || strings.Contains(low, "pool overlaps"):
		return msg + " (another Docker network already uses this subnet; on one parent interface you can only have one macvlan network per subnet)"
	case strings.Contains(low, "parent") && strings.Contains(low, "exist"):
		return msg + " (check the parent interface name)"
	}
	return msg
}

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	if err != nil {
		return err.Error()
	}
	return "failed"
}
