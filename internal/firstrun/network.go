package firstrun

import (
	"bufio"
	"context"
	"encoding/binary"
	"encoding/hex"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// Interface is a network interface with its IPv4 addresses.
type Interface struct {
	Name      string   `json:"name"`
	MAC       string   `json:"mac,omitempty"`
	Addresses []string `json:"addresses"`
	// Method is how the address is set: "dhcp", "static", or "" if unknown.
	Method string `json:"method,omitempty"`
}

// Check is one reachability test.
type Check struct {
	Name  string `json:"name"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
}

// Network is the wizard's network report.
type Network struct {
	Interfaces []Interface `json:"interfaces"`
	Gateway    string      `json:"gateway,omitempty"`
	Checks     []Check     `json:"checks"`
}

// Paths the network check reads; tests point them at fixtures.
var (
	procRoute      = "/proc/net/route"
	ifupdownFiles  = []string{"/etc/network/interfaces", "/etc/network/interfaces.d/*"}
	netplanFiles   = "/etc/netplan/*.yaml"
	skipIfPrefixes = []string{"lo", "docker", "br-", "veth", "virbr", "vnet", "tap", "macvlan", "procyon-shim"}
)

// CheckNetwork lists the server's addresses, its default gateway, and whether
// DNS and the container registries can be reached.
func CheckNetwork(ctx context.Context) Network {
	n := Network{Interfaces: listInterfaces(), Gateway: defaultGateway(procRoute), Checks: []Check{}}
	methods := addressMethods()
	for i := range n.Interfaces {
		n.Interfaces[i].Method = methods[n.Interfaces[i].Name]
	}

	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	checks := []func(context.Context) Check{
		func(ctx context.Context) Check {
			c := Check{Name: "DNS (looking up github.com)"}
			_, err := net.DefaultResolver.LookupHost(ctx, "github.com")
			c.OK, c.Error = err == nil, errText(err)
			return c
		},
		reach("Docker Hub (registry-1.docker.io)", "https://registry-1.docker.io/v2/"),
		reach("GitHub images (ghcr.io)", "https://ghcr.io/v2/"),
	}
	res := make([]Check, len(checks))
	var wg sync.WaitGroup
	for i, fn := range checks {
		wg.Add(1)
		go func() { defer wg.Done(); res[i] = fn(ctx) }()
	}
	wg.Wait()
	n.Checks = res
	return n
}

// reach treats any HTTP answer as reachable: registries answer 401 without a login.
func reach(name, url string) func(context.Context) Check {
	return func(ctx context.Context) Check {
		c := Check{Name: name}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err == nil {
			var res *http.Response
			if res, err = http.DefaultClient.Do(req); err == nil {
				res.Body.Close()
			}
		}
		c.OK, c.Error = err == nil, errText(err)
		return c
	}
}

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func listInterfaces() []Interface {
	ifs, err := net.Interfaces()
	if err != nil {
		return []Interface{}
	}
	out := []Interface{}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || skipInterface(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		var v4 []string
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && ipn.IP.To4() != nil {
				v4 = append(v4, ipn.String())
			}
		}
		if len(v4) == 0 {
			continue
		}
		out = append(out, Interface{Name: ifc.Name, MAC: ifc.HardwareAddr.String(), Addresses: v4})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func skipInterface(name string) bool {
	for _, p := range skipIfPrefixes {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}

// defaultGateway reads the IPv4 default route from /proc/net/route.
func defaultGateway(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) < 3 || fl[1] != "00000000" || fl[0] == "Iface" {
			continue
		}
		b, err := hex.DecodeString(fl[2])
		if err != nil || len(b) != 4 {
			continue
		}
		ip := make(net.IP, 4)
		binary.LittleEndian.PutUint32(ip, binary.BigEndian.Uint32(b))
		return ip.String()
	}
	return ""
}

// addressMethods finds "dhcp" or "static" per interface from ifupdown
// (Debian's default) and netplan (Ubuntu's). Best effort: NetworkManager
// setups stay unknown.
func addressMethods() map[string]string {
	res := map[string]string{}
	for _, pat := range ifupdownFiles {
		files, _ := filepath.Glob(pat)
		for _, f := range files {
			if b, err := os.ReadFile(f); err == nil {
				parseIfupdown(string(b), res)
			}
		}
	}
	files, _ := filepath.Glob(netplanFiles)
	for _, f := range files {
		if b, err := os.ReadFile(f); err == nil {
			parseNetplan(string(b), res)
		}
	}
	return res
}

// parseIfupdown reads "iface eth0 inet dhcp" lines.
func parseIfupdown(text string, res map[string]string) {
	for _, l := range strings.Split(text, "\n") {
		f := strings.Fields(l)
		if len(f) >= 4 && f[0] == "iface" && f[2] == "inet" {
			switch f[3] {
			case "dhcp":
				res[f[1]] = "dhcp"
			case "static":
				res[f[1]] = "static"
			}
		}
	}
}

// parseNetplan is a small reader for the common netplan shape:
//
//	ethernets:
//	  enp1s0:
//	    dhcp4: true            (or addresses: [...])
//
// It avoids a YAML decode of arbitrary files; anything unusual stays unknown.
func parseNetplan(text string, res map[string]string) {
	cur, curIndent := "", -1
	inSection := false
	for _, l := range strings.Split(text, "\n") {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		indent := len(l) - len(strings.TrimLeft(l, " "))
		switch {
		case t == "ethernets:" || t == "bridges:" || t == "bonds:" || t == "vlans:" || t == "wifis:":
			inSection, cur, curIndent = true, "", -1
		case inSection && strings.HasSuffix(t, ":") && (curIndent == -1 || indent <= curIndent):
			cur, curIndent = strings.Trim(strings.TrimSuffix(t, ":"), `"'`), indent
		case cur != "" && indent > curIndent:
			k, v, _ := strings.Cut(t, ":")
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k == "dhcp4" && (v == "true" || v == "yes") {
				res[cur] = "dhcp"
			} else if k == "addresses" && res[cur] == "" {
				res[cur] = "static"
			}
		}
	}
}
