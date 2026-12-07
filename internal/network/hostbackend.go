package network

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// backendInfo says which network stack owns an interface.
type backendInfo struct {
	name   string // BackendNM, BackendNetplan, BackendIfupdown or ""
	reason string // why name is "" (shown in the UI)
	iface  string
	conn   string // NetworkManager connection name
	files  []string
}

// detect finds the network stack that manages iface.
func (e *hostEnv) detect(ctx context.Context, iface string) backendInfo {
	if e.has("nmcli") {
		if out, err := e.run(ctx, "nmcli", "-t", "-f", "DEVICE,STATE,CONNECTION", "device", "status"); err == nil {
			for _, line := range strings.Split(out, "\n") {
				f := splitNM(line)
				if len(f) == 3 && f[0] == iface && strings.HasPrefix(f[1], "connected") && f[2] != "" {
					return backendInfo{name: BackendNM, iface: iface, conn: f[2]}
				}
			}
		}
	}
	if e.has("netplan") {
		if files := e.netplanFilesFor(iface); len(files) > 0 {
			return backendInfo{name: BackendNetplan, iface: iface, files: files}
		}
	}
	if e.has("ifup") {
		if f := e.ifupdownFileFor(iface); f != "" {
			return backendInfo{name: BackendIfupdown, iface: iface, files: []string{f}}
		}
	}
	return backendInfo{reason: "not configured by NetworkManager, netplan or /etc/network/interfaces, so Procyon can only show it"}
}

// splitNM splits nmcli terse output, which escapes ':' as '\:'.
func splitNM(line string) []string {
	var res []string
	var cur strings.Builder
	for i := 0; i < len(line); i++ {
		switch {
		case line[i] == '\\' && i+1 < len(line):
			i++
			cur.WriteByte(line[i])
		case line[i] == ':':
			res = append(res, cur.String())
			cur.Reset()
		default:
			cur.WriteByte(line[i])
		}
	}
	return append(res, cur.String())
}

// method reports dhcp or static for the interface, "" if unknown.
func (b backendInfo) method(e *hostEnv, ctx context.Context) string {
	switch b.name {
	case BackendNM:
		out, err := e.run(ctx, "nmcli", "-g", "ipv4.method", "connection", "show", b.conn)
		if err != nil {
			return ""
		}
		switch strings.TrimSpace(out) {
		case "auto":
			return "dhcp"
		case "manual":
			return "static"
		}
	case BackendNetplan:
		method := ""
		for _, f := range b.files { // later files win
			doc, _ := readYAML(f)
			if d := netplanIface(doc, b.iface); d != nil {
				if v, ok := d["dhcp4"].(bool); ok && v {
					method = "dhcp"
				} else if _, ok := d["addresses"]; ok {
					method = "static"
				} else if ok && !v {
					method = "static"
				}
			}
		}
		return method
	case BackendIfupdown:
		return ifupdownMethod(b.files[0], b.iface)
	}
	return ""
}

// ---------------- steps: what gets applied and how to undo it ----------------

// fileState is a file's full contents (or its absence).
type fileState struct {
	Path   string `json:"path"`
	Data   []byte `json:"data,omitempty"`
	Delete bool   `json:"delete,omitempty"`
	Mode   uint32 `json:"mode,omitempty"`
}

// hostSteps is a change or its undo: commands before (errors ignored, e.g.
// ifdown), files to write, commands after (must succeed).
type hostSteps struct {
	Before [][]string  `json:"before,omitempty"`
	Files  []fileState `json:"files,omitempty"`
	After  [][]string  `json:"after,omitempty"`
}

// allowedBins are the only programs a persisted step may run.
var allowedBins = map[string]bool{"nmcli": true, "netplan": true, "ifup": true, "ifdown": true, "systemctl": true}

func (e *hostEnv) exec(ctx context.Context, s hostSteps) error {
	for _, c := range s.Before {
		if len(c) > 0 && allowedBins[c[0]] {
			_, _ = e.run(ctx, c[0], c[1:]...)
		}
	}
	for _, f := range s.Files {
		p := e.path(f.Path)
		if f.Delete {
			if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		mode := os.FileMode(f.Mode)
		if mode == 0 {
			mode = 0o644
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			return err
		}
		tmp := p + ".procyon-tmp"
		if err := os.WriteFile(tmp, f.Data, mode); err != nil {
			return err
		}
		_ = os.Chmod(tmp, mode)
		if err := os.Rename(tmp, p); err != nil {
			return err
		}
	}
	for _, c := range s.After {
		if len(c) == 0 || !allowedBins[c[0]] {
			return fmt.Errorf("refusing to run %v", c)
		}
		if _, err := e.run(ctx, c[0], c[1:]...); err != nil {
			return err
		}
	}
	return nil
}

// backup captures the current state of every file a change will write.
func (e *hostEnv) backup(files []fileState) []fileState {
	res := make([]fileState, 0, len(files))
	for _, f := range files {
		p := e.path(f.Path)
		st, err := os.Lstat(p)
		if err != nil {
			res = append(res, fileState{Path: f.Path, Delete: true})
			continue
		}
		data, _ := os.ReadFile(p)
		res = append(res, fileState{Path: f.Path, Data: data, Mode: uint32(st.Mode().Perm())})
	}
	return res
}

// plan works out the steps for a change and the steps that undo it.
func (e *hostEnv) plan(ctx context.Context, b backendInfo, c HostChange) (do, undo hostSteps, err error) {
	switch b.name {
	case BackendNM:
		return e.planNM(ctx, b, c)
	case BackendNetplan:
		do, err = e.planNetplan(b, c)
	case BackendIfupdown:
		do, err = e.planIfupdown(b, c)
	default:
		return do, undo, fmt.Errorf("%s: %s", c.Interface, b.reason)
	}
	if err != nil {
		return do, undo, err
	}
	undo = hostSteps{Before: do.Before, Files: e.backup(do.Files), After: do.After}
	return do, undo, nil
}

// ---------------- NetworkManager ----------------

var nmFields = []string{"ipv4.method", "ipv4.addresses", "ipv4.gateway", "ipv4.dns", "ipv4.ignore-auto-dns", "ipv6.dns", "ipv6.ignore-auto-dns"}

func (e *hostEnv) planNM(ctx context.Context, b backendInfo, c HostChange) (do, undo hostSteps, err error) {
	out, err := e.run(ctx, "nmcli", "-t", "-f", strings.Join(nmFields, ","), "connection", "show", b.conn)
	if err != nil {
		return do, undo, err
	}
	old := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok {
			old[k] = strings.ReplaceAll(v, `\:`, ":")
		}
	}
	set := []string{"nmcli", "connection", "modify", b.conn}
	if v := c.IPv4; v != nil {
		if v.Method == "dhcp" {
			set = append(set, "ipv4.method", "auto", "ipv4.gateway", "", "ipv4.addresses", "")
		} else {
			set = append(set, "ipv4.method", "manual", "ipv4.addresses", v.Address, "ipv4.gateway", v.Gateway)
		}
	}
	if c.DNS != nil {
		v4, v6 := splitFamilies(*c.DNS)
		auto := len(*c.DNS) == 0
		set = append(set, "ipv4.dns", strings.Join(v4, ","), "ipv4.ignore-auto-dns", yesNo(!auto),
			"ipv6.dns", strings.Join(v6, ","), "ipv6.ignore-auto-dns", yesNo(!auto && len(v6) > 0))
	}
	up := []string{"nmcli", "connection", "up", b.conn}
	do = hostSteps{After: [][]string{set, up}}

	restore := []string{"nmcli", "connection", "modify", b.conn}
	// Order matters: nmcli rejects manual without addresses, so set the
	// addresses before the method.
	for _, k := range []string{"ipv4.addresses", "ipv4.gateway", "ipv4.method", "ipv4.dns", "ipv4.ignore-auto-dns", "ipv6.dns", "ipv6.ignore-auto-dns"} {
		if v, ok := old[k]; ok {
			restore = append(restore, k, v)
		}
	}
	undo = hostSteps{After: [][]string{restore, up}}
	return do, undo, nil
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}

func splitFamilies(list []string) (v4, v6 []string) {
	for _, s := range list {
		if strings.Contains(s, ":") {
			v6 = append(v6, s)
		} else {
			v4 = append(v4, s)
		}
	}
	return
}

// ---------------- netplan ----------------

var netplanKinds = []string{"ethernets", "bonds", "bridges", "vlans", "wifis"}

func (e *hostEnv) netplanFiles() []string {
	files, _ := filepath.Glob(e.path("/etc/netplan/*.yaml"))
	more, _ := filepath.Glob(e.path("/etc/netplan/*.yml"))
	files = append(files, more...)
	sort.Slice(files, func(i, j int) bool { return filepath.Base(files[i]) < filepath.Base(files[j]) })
	return files
}

// netplanFilesFor lists netplan files (absolute, under root) defining iface.
func (e *hostEnv) netplanFilesFor(iface string) []string {
	var res []string
	for _, f := range e.netplanFiles() {
		doc, err := readYAML(f)
		if err == nil && netplanIface(doc, iface) != nil {
			res = append(res, f)
		}
	}
	return res
}

func readYAML(path string) (map[string]any, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	return doc, nil
}

// netplanIface returns the definition of iface in a netplan doc.
func netplanIface(doc map[string]any, iface string) map[string]any {
	nw, _ := doc["network"].(map[string]any)
	for _, kind := range netplanKinds {
		defs, _ := nw[kind].(map[string]any)
		for name, d := range defs {
			m, _ := d.(map[string]any)
			if m == nil {
				m = map[string]any{}
				defs[name] = m
			}
			if name == iface {
				return m
			}
			// A definition with match + set-name renames the NIC.
			if sn, _ := m["set-name"].(string); sn == iface {
				return m
			}
		}
	}
	return nil
}

func (e *hostEnv) planNetplan(b backendInfo, c HostChange) (hostSteps, error) {
	var s hostSteps
	cloudInit := false
	for i, abs := range b.files {
		doc, err := readYAML(abs)
		if err != nil {
			return s, fmt.Errorf("reading %s: %v", abs, err)
		}
		d := netplanIface(doc, c.Interface)
		last := i == len(b.files)-1
		if v := c.IPv4; v != nil {
			delete(d, "dhcp4")
			delete(d, "gateway4")
			d["addresses"] = keepIPv6(d["addresses"])
			d["routes"] = dropDefault4(d["routes"])
			if last {
				if v.Method == "dhcp" {
					d["dhcp4"] = true
				} else {
					d["dhcp4"] = false
					d["addresses"] = append([]any{v.Address}, d["addresses"].([]any)...)
					if v.Gateway != "" {
						d["routes"] = append(d["routes"].([]any), map[string]any{"to": "default", "via": v.Gateway})
					}
				}
			}
			for _, k := range []string{"addresses", "routes"} {
				if l, _ := d[k].([]any); len(l) == 0 {
					delete(d, k)
				}
			}
		}
		if c.DNS != nil {
			delete(d, "nameservers")
			if o, ok := d["dhcp4-overrides"].(map[string]any); ok {
				delete(o, "use-dns")
				if len(o) == 0 {
					delete(d, "dhcp4-overrides")
				}
			}
			if last && len(*c.DNS) > 0 {
				ns := make([]any, len(*c.DNS))
				for i, x := range *c.DNS {
					ns[i] = x
				}
				d["nameservers"] = map[string]any{"addresses": ns}
				o, _ := d["dhcp4-overrides"].(map[string]any)
				if o == nil {
					o = map[string]any{}
				}
				o["use-dns"] = false
				d["dhcp4-overrides"] = o
			}
		}
		out, err := yaml.Marshal(doc)
		if err != nil {
			return s, err
		}
		rel := "/" + strings.TrimPrefix(abs, strings.TrimSuffix(e.root, "/")+"/")
		hdr := "# Edited by SGIU Procyon (server network settings). A backup was kept until the change was confirmed.\n"
		s.Files = append(s.Files, fileState{Path: filepath.Clean(rel), Data: append([]byte(hdr), out...), Mode: 0o600})
		if strings.Contains(filepath.Base(abs), "cloud-init") {
			cloudInit = true
		}
	}
	if cloudInit {
		// Otherwise cloud-init rewrites the netplan file at the next boot.
		s.Files = append(s.Files, fileState{Path: "/etc/cloud/cloud.cfg.d/99-procyon-disable-network-config.cfg",
			Data: []byte("# Written by SGIU Procyon: the server's network is managed in Procyon.\nnetwork: {config: disabled}\n"), Mode: 0o644})
	}
	s.After = [][]string{{"netplan", "generate"}, {"netplan", "apply"}}
	return s, nil
}

func keepIPv6(v any) []any {
	res := []any{}
	l, _ := v.([]any)
	for _, a := range l {
		addr, _ := a.(string)
		if m, ok := a.(map[string]any); ok { // mapping form: {"2001:db8::1/64": {lifetime: 0}}
			for k := range m {
				addr = k
			}
		}
		if strings.Contains(addr, ":") {
			res = append(res, a)
		}
	}
	return res
}

func dropDefault4(v any) []any {
	res := []any{}
	l, _ := v.([]any)
	for _, r := range l {
		m, _ := r.(map[string]any)
		to, _ := m["to"].(string)
		if to == "default" || to == "0.0.0.0/0" {
			if via, _ := m["via"].(string); !strings.Contains(via, ":") {
				continue
			}
		}
		res = append(res, r)
	}
	return res
}

// ---------------- ifupdown ----------------

var ifupdownStart = regexp.MustCompile(`^\s*(iface|auto|allow-[a-z-]+|mapping|source|source-directory|rename)\b`)

func readLines(p string) []string {
	b, err := os.ReadFile(p)
	if err != nil {
		return nil
	}
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

// stanza returns the line range [start, end) of `iface <name> inet ...`,
// or -1 when absent.
func stanza(lines []string, name string) (int, int) {
	for i, l := range lines {
		f := strings.Fields(l)
		if len(f) >= 4 && f[0] == "iface" && f[1] == name && f[2] == "inet" {
			j := i + 1
			for j < len(lines) && !ifupdownStart.MatchString(lines[j]) {
				j++
			}
			// Keep trailing blank lines and comments outside the stanza.
			for j > i+1 && (strings.TrimSpace(lines[j-1]) == "" || strings.HasPrefix(strings.TrimSpace(lines[j-1]), "#")) {
				j--
			}
			return i, j
		}
	}
	return -1, -1
}

func (e *hostEnv) ifupdownFileFor(iface string) string {
	files := []string{e.path("/etc/network/interfaces")}
	more, _ := filepath.Glob(e.path("/etc/network/interfaces.d/*"))
	files = append(files, more...)
	for _, f := range files {
		if i, _ := stanza(readLines(f), iface); i >= 0 {
			return f
		}
	}
	return ""
}

// ifupdownMethod returns dhcp/static for iface in file.
func ifupdownMethod(file, iface string) string {
	lines := readLines(file)
	i, _ := stanza(lines, iface)
	if i < 0 {
		return ""
	}
	switch strings.Fields(lines[i])[3] {
	case "dhcp":
		return "dhcp"
	case "static":
		return "static"
	}
	return ""
}

var addrKeys = map[string]bool{"address": true, "netmask": true, "gateway": true, "broadcast": true, "network": true}

func (e *hostEnv) dnsMode() string {
	if t, err := os.Readlink(e.path("/etc/resolv.conf")); err == nil && strings.Contains(t, "systemd") {
		return "resolved"
	}
	if t, err := os.Readlink(e.path("/etc/resolv.conf")); err == nil && strings.Contains(t, "resolvconf") || e.has("resolvconf") {
		return "resolvconf"
	}
	return "plain"
}

func (e *hostEnv) rel(abs string) string {
	return filepath.Clean("/" + strings.TrimPrefix(abs, strings.TrimSuffix(e.root, "/")+"/"))
}

func (e *hostEnv) planIfupdown(b backendInfo, c HostChange) (hostSteps, error) {
	var s hostSteps
	file := b.files[0]
	lines := readLines(file)
	start, end := stanza(lines, c.Interface)
	if start < 0 {
		return s, fmt.Errorf("no iface %s stanza in %s", c.Interface, file)
	}
	head := strings.Fields(lines[start])
	indent := "    "
	var opts []string
	for _, l := range lines[start+1 : end] {
		f := strings.Fields(l)
		if len(f) > 0 && l != strings.TrimLeft(l, " \t") {
			indent = l[:len(l)-len(strings.TrimLeft(l, " \t"))]
		}
		if len(f) > 0 && c.IPv4 != nil && addrKeys[f[0]] {
			continue
		}
		if len(f) > 0 && c.DNS != nil && f[0] == "dns-nameservers" {
			continue
		}
		opts = append(opts, l)
	}
	method := head[3]
	if v := c.IPv4; v != nil {
		method = v.Method
		if method == "static" {
			add := []string{indent + "address " + v.Address}
			if v.Gateway != "" {
				add = append(add, indent+"gateway "+v.Gateway)
			}
			opts = append(add, opts...)
		}
	}
	mode := e.dnsMode()
	if c.DNS != nil && len(*c.DNS) > 0 && mode == "resolvconf" {
		opts = append(opts, indent+"dns-nameservers "+strings.Join(*c.DNS, " "))
	}
	newStanza := append([]string{fmt.Sprintf("iface %s inet %s%s", c.Interface, method, rest(head))}, opts...)
	out := append(append(append([]string{}, lines[:start]...), newStanza...), lines[end:]...)
	s.Files = append(s.Files, fileState{Path: e.rel(file), Data: []byte(strings.Join(out, "\n") + "\n"), Mode: 0o644})

	if c.DNS != nil {
		switch mode {
		case "resolved":
			s.Files = append(s.Files, resolvedDropIn(*c.DNS))
			s.After = append(s.After, []string{"systemctl", "restart", "systemd-resolved"})
		case "plain":
			if len(*c.DNS) > 0 {
				s.Files = append(s.Files, fileState{Path: "/etc/resolv.conf", Data: rewriteResolv(e.path("/etc/resolv.conf"), *c.DNS), Mode: 0o644})
			}
			if method == "dhcp" || len(*c.DNS) == 0 {
				// Stop dhclient from overwriting resolv.conf (or let it again).
				s.Files = append(s.Files, fileState{Path: "/etc/dhcp/dhclient.conf", Data: dhclientSupersede(e.path("/etc/dhcp/dhclient.conf"), *c.DNS), Mode: 0o644})
			}
		}
	}
	if c.IPv4 != nil {
		s.Before = [][]string{{"ifdown", "--force", c.Interface}}
		s.After = append([][]string{{"ifup", c.Interface}}, s.After...)
	}
	return s, nil
}

// rest returns anything after "iface name inet method" (rare options).
func rest(head []string) string {
	if len(head) > 4 {
		return " " + strings.Join(head[4:], " ")
	}
	return ""
}

func resolvedDropIn(dns []string) fileState {
	p := "/etc/systemd/resolved.conf.d/90-procyon-dns.conf"
	if len(dns) == 0 {
		return fileState{Path: p, Delete: true}
	}
	return fileState{Path: p, Mode: 0o644, Data: []byte("# Written by SGIU Procyon (server network settings).\n[Resolve]\nDNS=" + strings.Join(dns, " ") + "\n")}
}

func rewriteResolv(path string, dns []string) []byte {
	var out []string
	done := false
	for _, l := range readLines(path) {
		if f := strings.Fields(l); len(f) > 0 && f[0] == "nameserver" {
			if !done {
				for _, d := range dns {
					out = append(out, "nameserver "+d)
				}
				done = true
			}
			continue
		}
		out = append(out, l)
	}
	if !done {
		for _, d := range dns {
			out = append(out, "nameserver "+d)
		}
	}
	return []byte(strings.TrimLeft(strings.Join(out, "\n"), "\n") + "\n")
}

const supersedeTag = "# procyon-dns"

func dhclientSupersede(path string, dns []string) []byte {
	var out []string
	for _, l := range readLines(path) {
		if !strings.HasSuffix(strings.TrimSpace(l), supersedeTag) {
			out = append(out, l)
		}
	}
	var v4 []string
	for _, d := range dns {
		if ip := net.ParseIP(d); ip != nil && ip.To4() != nil {
			v4 = append(v4, d)
		}
	}
	if len(v4) > 0 {
		out = append(out, "supersede domain-name-servers "+strings.Join(v4, ", ")+"; "+supersedeTag)
	}
	return []byte(strings.TrimLeft(strings.Join(out, "\n"), "\n") + "\n")
}
