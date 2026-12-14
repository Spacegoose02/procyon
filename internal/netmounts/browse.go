package netmounts

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

// ShareInfo is one share offered by a server.
type ShareInfo struct {
	Name    string `json:"name"` // SMB share name, or NFS export path
	Comment string `json:"comment,omitempty"`
}

// BrowseRequest asks a server for its shares. Password is used once and not kept.
type BrowseRequest struct {
	Type     string `json:"type"`
	Host     string `json:"host"`
	Username string `json:"username"`
	Password string `json:"password"`
	Domain   string `json:"domain"`
	// Name, when set, reuses the saved login of that remote if Password is empty.
	Name string `json:"name"`
}

// Browse lists the shares (SMB) or exports (NFS) a server offers.
func (m *Module) Browse(ctx context.Context, req BrowseRequest) ([]ShareInfo, error) {
	req.Host = strings.TrimSpace(req.Host)
	req.Username = strings.TrimSpace(req.Username)
	if err := ValidHost(req.Host); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	switch req.Type {
	case NFS:
		if !m.has("showmount") {
			return nil, errors.New("showmount isn't installed; press Install tools, or run: sudo apt install nfs-common")
		}
		out, err := m.run(ctx, "showmount", "-e", "--no-headers", req.Host)
		if err != nil {
			return nil, friendly(err)
		}
		return parseShowmount(out), nil
	case SMB:
	default:
		return nil, bad("type must be smb or nfs")
	}
	if !m.has("smbclient") {
		return nil, errors.New("smbclient isn't installed; press Install tools, or run: sudo apt install smbclient")
	}
	if req.Username != "" && !userRe.MatchString(req.Username) {
		return nil, bad("user name can only have letters, digits, spaces and . _ @ $ -")
	}
	if req.Domain != "" && !domRe.MatchString(req.Domain) {
		return nil, bad("domain can only have letters, digits and . _ -")
	}
	if err := ValidPassword(req.Password); err != nil {
		return nil, err
	}
	if req.Password == "" && req.Name != "" && nameRe.MatchString(req.Name) {
		if b, err := os.ReadFile(m.credFile(req.Name)); err == nil {
			req.Password = credValue(string(b), "password")
		}
	}
	args := []string{"-L", "//" + req.Host, "-g"}
	if req.Username == "" {
		args = append(args, "-N")
	} else {
		// The login goes in a 0600 file, never on the command line.
		f, err := os.CreateTemp("", "procyon-smb-*")
		if err != nil {
			return nil, err
		}
		defer os.Remove(f.Name())
		content := "username = " + req.Username + "\npassword = " + req.Password + "\n"
		if req.Domain != "" {
			content += "domain = " + req.Domain + "\n"
		}
		_, werr := f.WriteString(content)
		if cerr := f.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return nil, werr
		}
		args = append(args, "-A", f.Name())
	}
	out, err := m.run(ctx, "smbclient", args...)
	shares := parseSMBList(out)
	if err != nil && len(shares) == 0 {
		s := err.Error()
		switch {
		case strings.Contains(s, "NT_STATUS_LOGON_FAILURE") || strings.Contains(s, "NT_STATUS_ACCESS_DENIED"):
			if req.Username == "" {
				return nil, errors.New("the server wants a user name and password to list its shares")
			}
			return nil, errors.New("the server refused the login: wrong user name or password")
		case strings.Contains(s, "NT_STATUS_HOST_UNREACHABLE") || strings.Contains(s, "NT_STATUS_IO_TIMEOUT") ||
			strings.Contains(s, "NT_STATUS_CONNECTION_REFUSED") || strings.Contains(s, "NT_STATUS_UNSUCCESSFUL"):
			return nil, fmt.Errorf("couldn't reach an SMB server at %s (is it on, and is file sharing turned on?)", req.Host)
		}
		return nil, err
	}
	return shares, nil
}

// parseSMBList reads smbclient -L -g output: "Disk|name|comment" lines.
// Admin shares (C$, IPC$) are left out.
func parseSMBList(out string) []ShareInfo {
	shares := []ShareInfo{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.SplitN(strings.TrimSpace(l), "|", 3)
		if len(f) < 2 || f[0] != "Disk" || f[1] == "" || strings.HasSuffix(f[1], "$") {
			continue
		}
		s := ShareInfo{Name: f[1]}
		if len(f) == 3 {
			s.Comment = f[2]
		}
		shares = append(shares, s)
	}
	sort.Slice(shares, func(i, j int) bool { return strings.ToLower(shares[i].Name) < strings.ToLower(shares[j].Name) })
	return shares
}

// parseShowmount reads showmount -e --no-headers output: "/export clients".
func parseShowmount(out string) []ShareInfo {
	shares := []ShareInfo{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) == 0 || !strings.HasPrefix(f[0], "/") {
			continue
		}
		s := ShareInfo{Name: f[0]}
		if len(f) > 1 {
			s.Comment = "Allowed: " + strings.Join(f[1:], " ")
		}
		shares = append(shares, s)
	}
	sort.Slice(shares, func(i, j int) bool { return shares[i].Name < shares[j].Name })
	return shares
}

// Server is a machine on the local network that answers on the SMB or NFS port.
type Server struct {
	Host string `json:"host"` // IPv4 address
	Name string `json:"name,omitempty"`
	SMB  bool   `json:"smb"`
	NFS  bool   `json:"nfs"`
}

// Dial is replaced in tests.
var dial = func(ctx context.Context, addr string) bool {
	d := net.Dialer{Timeout: 500 * time.Millisecond}
	c, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return false
	}
	c.Close()
	return true
}

// Scan looks for SMB (port 445) and NFS (port 2049) servers on this server's
// own LANs: each private IPv4 network up to a /24, skipping Docker bridges.
func (m *Module) Scan(ctx context.Context) ([]Server, error) {
	nets, self := localNets()
	if len(nets) == 0 {
		return nil, errors.New("no local network found to search; type the server's name or address instead")
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	var hosts []netip.Addr
	for _, p := range nets {
		for a := p.Masked().Addr().Next(); p.Contains(a); a = a.Next() {
			if !self[a] && p.Contains(a.Next()) { // skip broadcast
				hosts = append(hosts, a)
			}
		}
	}
	var (
		mu  sync.Mutex
		out []Server
		wg  sync.WaitGroup
		sem = make(chan struct{}, 128)
	)
	for _, a := range hosts {
		wg.Add(1)
		sem <- struct{}{}
		go func(a netip.Addr) {
			defer wg.Done()
			defer func() { <-sem }()
			s := Server{Host: a.String()}
			s.SMB = dial(ctx, net.JoinHostPort(s.Host, "445"))
			s.NFS = dial(ctx, net.JoinHostPort(s.Host, "2049"))
			if !s.SMB && !s.NFS {
				return
			}
			lctx, lcancel := context.WithTimeout(ctx, 2*time.Second)
			if names, err := net.DefaultResolver.LookupAddr(lctx, s.Host); err == nil && len(names) > 0 {
				s.Name = strings.TrimSuffix(names[0], ".")
			}
			lcancel()
			mu.Lock()
			out = append(out, s)
			mu.Unlock()
		}(a)
	}
	wg.Wait()
	sort.Slice(out, func(i, j int) bool {
		a, _ := netip.ParseAddr(out[i].Host)
		b, _ := netip.ParseAddr(out[j].Host)
		return a.Less(b)
	})
	if out == nil {
		out = []Server{}
	}
	return out, nil
}

// localNets returns this machine's private IPv4 networks (narrowed to /24)
// and its own addresses.
func localNets() ([]netip.Prefix, map[netip.Addr]bool) {
	self := map[netip.Addr]bool{}
	var nets []netip.Prefix
	seen := map[netip.Prefix]bool{}
	ifs, err := net.Interfaces()
	if err != nil {
		return nil, self
	}
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || skipIface(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			ipn, ok := a.(*net.IPNet)
			if !ok {
				continue
			}
			ip, ok := netip.AddrFromSlice(ipn.IP.To4())
			if !ok || !ip.Is4() || !ip.IsPrivate() {
				continue
			}
			self[ip] = true
			bits, _ := ipn.Mask.Size()
			p := ScanPrefix(ip, bits)
			if !seen[p] {
				seen[p] = true
				nets = append(nets, p)
			}
		}
	}
	return nets, self
}

// ScanPrefix narrows a network to at most a /24 around ip.
func ScanPrefix(ip netip.Addr, bits int) netip.Prefix {
	if bits < 24 {
		bits = 24
	}
	p, _ := ip.Prefix(bits)
	return p
}

func skipIface(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vnet", "tailscale", "wg", "zt", "tun", "lxc", "cni", "flannel"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
