package vms

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// ErrNotFound is returned for an unknown VM, ISO or device.
var ErrNotFound = errors.New("not found")

// URI is the libvirt connection every virsh call uses.
const URI = "qemu:///system"

// Runner runs a command and returns its stdout. A non-zero exit returns an
// error carrying stderr. Tests replace it.
type Runner func(ctx context.Context, stdin string, name string, args ...string) ([]byte, error)

// ExecRunner runs commands with exec.Command and argument lists (never a shell).
func ExecRunner(ctx context.Context, stdin string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		msg = strings.ReplaceAll(strings.TrimPrefix(msg, "error: "), "\nerror: ", ": ")
		return out.Bytes(), fmt.Errorf("%s: %s", name, msg)
	}
	return out.Bytes(), nil
}

// Module serves /api/vms/*. It implements server.Module.
//
// The exported methods (Status, List, Get, Save, Action, Remove, ListDevices,
// SetBootDevices, BindNow, EnableIOMMU, ISOs, Download...) are what the HTTP
// handlers and the assistant's tools call.
type Module struct {
	Dir      string // Procyon state folder: Dir/vms/<name>.json, Dir/vms.json, Dir/vfio.json
	Sys      string // /sys
	Proc     string // /proc
	Etc      string // /etc
	Dev      string // /dev
	Arch     string // x86_64 or aarch64
	Run      Runner
	LookPath func(string) (string, error)

	mu  sync.Mutex // serializes VM and device changes
	dmu sync.Mutex
	dls map[string]*dlJob
}

// New returns a Module with the real system paths.
func New(dir string) *Module {
	arch := "x86_64"
	if runtime.GOARCH == "arm64" {
		arch = "aarch64"
	}
	return &Module{Dir: dir, Sys: "/sys", Proc: "/proc", Etc: "/etc", Dev: "/dev", Arch: arch}
}

func (m *Module) run(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if m.Run == nil {
		return ExecRunner(ctx, stdin, name, args...)
	}
	return m.Run(ctx, stdin, name, args...)
}

func (m *Module) virsh(ctx context.Context, args ...string) ([]byte, error) {
	return m.run(ctx, "", "virsh", append([]string{"-q", "-c", URI}, args...)...)
}

func (m *Module) has(bin string) bool {
	look := m.LookPath
	if look == nil {
		look = exec.LookPath
	}
	_, err := look(bin)
	return err == nil
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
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

// ---------- settings ----------

// Settings are the VM folders.
type Settings struct {
	DiskDir string `json:"diskDir"` // new disk images go in DiskDir/<vm>/
	ISODir  string `json:"isoDir"`  // the ISO library
}

func (m *Module) settingsFile() string { return filepath.Join(m.Dir, "vms.json") }

// GetSettings returns the VM folders, with defaults.
func (m *Module) GetSettings() Settings {
	s := Settings{DiskDir: "/srv/vms", ISODir: "/srv/isos"}
	if b, err := os.ReadFile(m.settingsFile()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// SaveSettings validates and stores the VM folders.
func (m *Module) SaveSettings(s Settings) (Settings, error) {
	if err := checkPath("disk folder", s.DiskDir); err != nil {
		return s, err
	}
	if err := checkPath("ISO folder", s.ISODir); err != nil {
		return s, err
	}
	return s, writeJSON(m.settingsFile(), s)
}

// ---------- status ----------

// Status says whether this server can run VMs, and why not.
type Status struct {
	Installed bool     `json:"installed"` // virsh and QEMU are installed
	Running   bool     `json:"running"`   // libvirt answers
	KVM       bool     `json:"kvm"`       // /dev/kvm exists
	Container string   `json:"container,omitempty"`
	Arch      string   `json:"arch"`
	Problems  []string `json:"problems,omitempty"`
	Settings  Settings `json:"settings"`
	Networks  []string `json:"networks"` // libvirt networks
	Bridges   []string `json:"bridges"`  // host bridges (br0)
	Ifaces    []string `json:"ifaces"`   // physical interfaces, for direct (macvtap)
	HostCPUs  int      `json:"hostCpus"`
	HostMiB   int      `json:"hostMiB"`
}

func (m *Module) kvm() bool {
	_, err := os.Stat(filepath.Join(m.Dev, "kvm"))
	return err == nil
}

func qemuBinary(arch string) string { return "qemu-system-" + arch }

// GetStatus checks libvirt, QEMU and KVM.
func (m *Module) GetStatus(ctx context.Context) Status {
	st := Status{Arch: m.Arch, Settings: m.GetSettings(), HostCPUs: runtime.NumCPU()}
	st.HostMiB = memTotalMiB(filepath.Join(m.Proc, "meminfo"))
	if out, err := m.run(ctx, "", "systemd-detect-virt", "-c"); err == nil {
		if c := strings.TrimSpace(string(out)); c != "" && c != "none" {
			st.Container = c
		}
	}
	st.KVM = m.kvm()
	st.Installed = m.has("virsh") && m.has(qemuBinary(m.Arch))
	if st.Installed {
		if out, err := m.virsh(ctx, "net-list", "--all", "--name"); err == nil {
			st.Running = true
			st.Networks = lines(out)
		} else {
			st.Problems = append(st.Problems, "libvirt isn't answering ("+err.Error()+"). Try: sudo systemctl enable --now libvirtd")
		}
	}
	st.Bridges, st.Ifaces = m.hostIfaces()
	switch {
	case st.Container != "" && !st.KVM:
		st.Problems = append(st.Problems, fmt.Sprintf("Procyon is running inside a container (%s), which can't run VMs. Create VMs on the host instead (on Proxmox, in the Proxmox UI).", st.Container))
	case !st.KVM:
		st.Problems = append(st.Problems, "/dev/kvm is missing, so VMs run in slow software emulation and passthrough is off. Turn on virtualization (Intel VT-x or AMD-V) in the BIOS. If this server is itself a VM, turn on nested virtualization.")
	}
	if !st.Installed {
		st.Problems = append(st.Problems, "VM support isn't installed yet (QEMU and libvirt). Use Install VM support.")
	}
	return st
}

func lines(b []byte) []string {
	var res []string
	for _, l := range strings.Split(string(b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			res = append(res, l)
		}
	}
	return res
}

func memTotalMiB(path string) int {
	for _, l := range strings.Split(readTrim(path), "\n") {
		if f := strings.Fields(l); len(f) >= 2 && f[0] == "MemTotal:" {
			kb, _ := strconv.Atoi(f[1])
			return kb / 1024
		}
	}
	return 0
}

// hostIfaces lists bridges and physical NICs from /sys/class/net, leaving
// out Docker's and libvirt's own bridges.
func (m *Module) hostIfaces() (bridges, ifaces []string) {
	base := filepath.Join(m.Sys, "class/net")
	ents, _ := os.ReadDir(base)
	for _, e := range ents {
		n := e.Name()
		if n == "lo" || n == "docker0" || strings.HasPrefix(n, "br-") || strings.HasPrefix(n, "virbr") || strings.HasPrefix(n, "veth") || strings.HasPrefix(n, "vnet") || strings.HasPrefix(n, "macvtap") {
			continue
		}
		if _, err := os.Stat(filepath.Join(base, n, "bridge")); err == nil {
			bridges = append(bridges, n)
		} else if _, err := os.Stat(filepath.Join(base, n, "device")); err == nil {
			ifaces = append(ifaces, n)
		}
	}
	return bridges, ifaces
}

// InstallTools installs QEMU, libvirt and OVMF from the distribution and
// starts libvirt with its default NAT network.
func (m *Module) InstallTools(ctx context.Context) (string, error) {
	pkgs := []string{"qemu-utils", "libvirt-daemon-system", "libvirt-daemon-driver-qemu", "libvirt-clients",
		"libvirt-daemon-config-network", "dnsmasq-base", "swtpm", "swtpm-tools", "pciutils", "usbutils"}
	if m.Arch == "aarch64" {
		pkgs = append(pkgs, "qemu-system-arm", "qemu-efi-aarch64")
	} else {
		pkgs = append(pkgs, "qemu-system-x86", "ovmf")
	}
	args := append([]string{"DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "-q", "--no-install-recommends"}, pkgs...)
	out, err := m.run(ctx, "", "env", args...)
	if err != nil {
		return tail(string(out), 20), err
	}
	_, _ = m.run(ctx, "", "systemctl", "enable", "--now", "libvirtd")
	_, _ = m.virsh(ctx, "net-autostart", "default")
	_, _ = m.virsh(ctx, "net-start", "default")
	return tail(string(out), 20), nil
}

// ---------- VM specs on disk ----------

func (m *Module) specDir() string             { return filepath.Join(m.Dir, "vms") }
func (m *Module) specFile(name string) string { return filepath.Join(m.specDir(), name+".json") }

func (m *Module) loadSpec(name string) (VM, error) {
	var v VM
	if !nameRe.MatchString(name) {
		return v, fmt.Errorf("VM %q: %w", name, ErrNotFound)
	}
	b, err := os.ReadFile(m.specFile(name))
	if errors.Is(err, os.ErrNotExist) {
		return v, fmt.Errorf("VM %q: %w", name, ErrNotFound)
	}
	if err != nil {
		return v, err
	}
	return v, json.Unmarshal(b, &v)
}

func (m *Module) loadAll() ([]VM, error) {
	ents, err := os.ReadDir(m.specDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var res []VM
	for _, e := range ents {
		if name, ok := strings.CutSuffix(e.Name(), ".json"); ok {
			if v, err := m.loadSpec(name); err == nil {
				res = append(res, v)
			}
		}
	}
	return res, nil
}

// ---------- list ----------

// Info is one VM in GET /api/vms.
type Info struct {
	Name      string   `json:"name"`
	State     string   `json:"state"` // running, shut off, paused, not defined...
	Managed   bool     `json:"managed"`
	CPUs      int      `json:"cpus"`
	MemoryMiB int      `json:"memoryMiB"`
	Autostart bool     `json:"autostart"`
	IPs       []string `json:"ips,omitempty"`
	Spec      *VM      `json:"spec,omitempty"` // Procyon's settings, when managed
}

type domInfo struct {
	State     string
	CPUs      int
	MemoryMiB int
	Autostart bool
}

func parseDomInfo(out []byte) domInfo {
	var d domInfo
	for _, l := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(l, ":")
		if !ok {
			continue
		}
		v = strings.TrimSpace(v)
		switch strings.TrimSpace(k) {
		case "State":
			d.State = v
		case "CPU(s)":
			d.CPUs, _ = strconv.Atoi(v)
		case "Max memory":
			kb, _ := strconv.Atoi(strings.Fields(v + " 0")[0])
			d.MemoryMiB = kb / 1024
		case "Autostart":
			d.Autostart = v == "enable"
		}
	}
	return d
}

// parseIPs reads IPv4 addresses from virsh domifaddr.
func parseIPs(out []byte) []string {
	var res []string
	for _, l := range strings.Split(string(out), "\n") {
		f := strings.Fields(l)
		if len(f) >= 4 && f[2] == "ipv4" {
			ip, _, _ := strings.Cut(f[3], "/")
			if !slices.Contains(res, ip) {
				res = append(res, ip)
			}
		}
	}
	return res
}

func (m *Module) domains(ctx context.Context) ([]string, error) {
	out, err := m.virsh(ctx, "list", "--all", "--name")
	if err != nil {
		return nil, err
	}
	return lines(out), nil
}

// List returns libvirt's domains and Procyon's VMs. Domains created outside
// Procyon are listed too (Managed false): they can be started, stopped and
// opened in the console, but not edited here.
func (m *Module) List(ctx context.Context) ([]Info, error) {
	specs, err := m.loadAll()
	if err != nil {
		return nil, err
	}
	byName := map[string]VM{}
	for _, v := range specs {
		byName[v.Name] = v
	}
	var doms []string
	if m.has("virsh") {
		doms, _ = m.domains(ctx)
	}
	res := []Info{}
	for _, name := range doms {
		in := Info{Name: name}
		if out, err := m.virsh(ctx, "dominfo", name); err == nil {
			d := parseDomInfo(out)
			in.State, in.CPUs, in.MemoryMiB, in.Autostart = d.State, d.CPUs, d.MemoryMiB, d.Autostart
		}
		if v, ok := byName[name]; ok {
			v := v
			in.Managed, in.Spec = true, &v
			delete(byName, name)
		}
		if in.State == "running" {
			for _, src := range []string{"lease", "arp"} {
				if out, err := m.virsh(ctx, "domifaddr", name, "--source", src); err == nil {
					if in.IPs = parseIPs(out); len(in.IPs) > 0 {
						break
					}
				}
			}
		}
		res = append(res, in)
	}
	for _, v := range byName {
		v := v
		res = append(res, Info{Name: v.Name, State: "not defined", Managed: true, CPUs: v.CPUs, MemoryMiB: v.MemoryMiB, Autostart: v.Autostart, Spec: &v})
	}
	sort.Slice(res, func(i, j int) bool { return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name) })
	return res, nil
}

// Get returns one VM.
func (m *Module) Get(ctx context.Context, name string) (Info, error) {
	list, err := m.List(ctx)
	if err != nil {
		return Info{}, err
	}
	for _, in := range list {
		if in.Name == name {
			return in, nil
		}
	}
	return Info{}, fmt.Errorf("VM %q: %w", name, ErrNotFound)
}

func (m *Module) state(ctx context.Context, name string) string {
	out, err := m.virsh(ctx, "domstate", name)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ---------- create and edit ----------

// Save creates a VM (create true) or replaces an existing VM's settings.
// Missing disk images are created; existing ones are never touched. Changes
// to a running VM apply from its next start.
func (m *Module) Save(ctx context.Context, v VM, create bool) (VM, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v.Normalize()
	var prev *VM
	if create {
		if _, err := os.Stat(m.specFile(v.Name)); err == nil && nameRe.MatchString(v.Name) {
			return v, fmt.Errorf("a VM named %q already exists", v.Name)
		}
		if doms, err := m.domains(ctx); err == nil && slices.Contains(doms, v.Name) {
			return v, fmt.Errorf("libvirt already has a VM named %q", v.Name)
		}
		v.UUID = newUUID()
	} else {
		old, err := m.loadSpec(v.Name)
		if err != nil {
			return v, err
		}
		prev = &old
		v.UUID = old.UUID
	}
	for i := range v.Networks {
		if v.Networks[i].MAC == "" {
			v.Networks[i].MAC = newMAC()
		}
	}
	set := m.GetSettings()
	for i := range v.Disks {
		if v.Disks[i].Path == "" && nameRe.MatchString(v.Name) {
			v.Disks[i].Path = filepath.Join(set.DiskDir, v.Name, fmt.Sprintf("vdisk%d.qcow2", i+1))
		}
	}
	if err := v.Validate(); err != nil {
		return v, err
	}
	if err := m.checkHost(v); err != nil {
		return v, err
	}
	for _, iso := range []string{v.ISO, v.DriversISO} {
		if iso == "" {
			continue
		}
		if fi, err := os.Stat(iso); err != nil || fi.IsDir() {
			return v, fmt.Errorf("ISO %s doesn't exist", iso)
		}
	}
	for i, d := range v.Disks {
		if _, err := os.Stat(d.Path); err == nil {
			continue
		}
		if d.SizeGiB < 1 {
			return v, fmt.Errorf("disk %d: %s doesn't exist, so give a size to create it", i+1, d.Path)
		}
		if err := os.MkdirAll(filepath.Dir(d.Path), 0o755); err != nil {
			return v, err
		}
		format := "qcow2"
		if !strings.HasSuffix(d.Path, ".qcow2") {
			format = "raw"
		}
		if _, err := m.run(ctx, "", "qemu-img", "create", "-q", "-f", format, d.Path, strconv.Itoa(d.SizeGiB)+"G"); err != nil {
			return v, err
		}
	}
	if err := writeJSON(m.specFile(v.Name), v); err != nil {
		return v, err
	}
	if err := m.define(ctx, v); err != nil {
		if prev != nil {
			_ = writeJSON(m.specFile(v.Name), *prev)
		} else {
			_ = os.Remove(m.specFile(v.Name))
		}
		return v, err
	}
	return v, nil
}

// checkHost compares the VM with this server: devices exist, pinned CPUs
// exist, and a PCI device isn't given to two VMs.
func (m *Module) checkHost(v VM) error {
	for _, d := range v.HostDevices {
		if _, err := os.Stat(filepath.Join(m.Sys, "bus/pci/devices", d)); err != nil {
			return fmt.Errorf("PCI device %s isn't on this server", d)
		}
	}
	n := runtime.NumCPU()
	if cores := m.cpuCores(); len(cores) > 0 {
		n = 0
		for _, c := range cores {
			n += len(c.Threads)
		}
	}
	for _, c := range v.CPUPins {
		if c >= n {
			return fmt.Errorf("cpu pinning: this server has CPUs 0 to %d", n-1)
		}
	}
	others, _ := m.loadAll()
	for _, o := range others {
		if o.Name == v.Name {
			continue
		}
		for _, d := range v.HostDevices {
			if slices.Contains(o.HostDevices, d) {
				return fmt.Errorf("PCI device %s is already given to VM %s. A device can belong to one VM at a time", d, o.Name)
			}
		}
	}
	return nil
}

// define writes the domain XML and registers it with libvirt.
func (m *Module) define(ctx context.Context, v VM) error {
	if !m.has("virsh") {
		return nil // saved; defined once VM support is installed (SyncDomains)
	}
	xmlPath := filepath.Join(m.specDir(), v.Name+".xml")
	if err := os.WriteFile(xmlPath, Render(v, m.Arch, m.kvm()), 0o600); err != nil {
		return err
	}
	defer os.Remove(xmlPath)
	if _, err := m.virsh(ctx, "define", xmlPath); err != nil {
		return err
	}
	flag := []string{"autostart", v.Name}
	if !v.Autostart {
		flag = []string{"autostart", "--disable", v.Name}
	}
	_, err := m.virsh(ctx, flag...)
	return err
}

// SyncDomains defines Procyon's VMs that libvirt doesn't know, for example
// after a configuration restore on a fresh install. Run at startup.
func (m *Module) SyncDomains(ctx context.Context) {
	if !m.has("virsh") {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	doms, err := m.domains(ctx)
	if err != nil {
		return
	}
	specs, _ := m.loadAll()
	for _, v := range specs {
		if !slices.Contains(doms, v.Name) {
			_ = m.define(ctx, v)
		}
	}
}

// ---------- actions ----------

// Actions maps an action to its virsh command.
var Actions = map[string]string{
	"start":    "start",
	"shutdown": "shutdown", // ACPI power button: the guest shuts down cleanly
	"stop":     "destroy",  // pull the plug
	"reboot":   "reboot",
	"pause":    "suspend",
	"resume":   "resume",
}

// Action starts, shuts down, force-stops, reboots, pauses or resumes a VM.
func (m *Module) Action(ctx context.Context, name, action string) error {
	cmd, ok := Actions[action]
	if !ok {
		return fmt.Errorf("unknown action %q", action)
	}
	if !nameRe.MatchString(name) {
		return fmt.Errorf("VM %q: %w", name, ErrNotFound)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	doms, err := m.domains(ctx)
	if err != nil {
		return err
	}
	if !slices.Contains(doms, name) {
		v, err := m.loadSpec(name)
		if err != nil {
			return err
		}
		if action != "start" {
			return fmt.Errorf("VM %s isn't running", name)
		}
		if err := m.define(ctx, v); err != nil {
			return err
		}
	}
	_, err = m.virsh(ctx, cmd, name)
	if err != nil && strings.Contains(err.Error(), "vfio") {
		err = fmt.Errorf("%w. Check the device on the System Devices tab: everything in its IOMMU group must go to the VM", err)
	}
	return err
}

// Remove deletes a stopped VM's definition. Its disk images are kept
// (AGENTS.md rule 3) and returned so the UI can say where they are.
func (m *Module) Remove(ctx context.Context, name string) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	v, err := m.loadSpec(name)
	if err != nil {
		return nil, err
	}
	if st := m.state(ctx, name); st != "" && st != "shut off" {
		return nil, fmt.Errorf("VM %s is %s. Stop it first", name, st)
	}
	if m.has("virsh") {
		if doms, err := m.domains(ctx); err == nil && slices.Contains(doms, name) {
			if _, err := m.virsh(ctx, "undefine", "--nvram", name); err != nil {
				return nil, err
			}
		}
	}
	if err := os.Remove(m.specFile(name)); err != nil {
		return nil, err
	}
	var kept []string
	for _, d := range v.Disks {
		kept = append(kept, d.Path)
	}
	return kept, nil
}

// vncPort returns the loopback VNC port of a running VM.
func (m *Module) vncPort(ctx context.Context, name string) (int, error) {
	if !nameRe.MatchString(name) {
		return 0, fmt.Errorf("VM %q: %w", name, ErrNotFound)
	}
	out, err := m.virsh(ctx, "vncdisplay", name)
	if err != nil {
		return 0, fmt.Errorf("the VM has no VNC console (is it running?): %w", err)
	}
	return parseVNCDisplay(strings.TrimSpace(string(out)))
}

// parseVNCDisplay turns "127.0.0.1:0" or ":3" into 5900 or 5903. Only
// loopback displays are accepted.
func parseVNCDisplay(s string) (int, error) {
	i := strings.LastIndex(s, ":")
	if i < 0 {
		return 0, fmt.Errorf("unexpected VNC display %q", s)
	}
	host, num := s[:i], s[i+1:]
	host = strings.Trim(host, "[]")
	if host != "" && host != "127.0.0.1" && host != "localhost" && host != "::1" {
		return 0, fmt.Errorf("the VNC console listens on %s, not loopback. Edit and save the VM in Procyon to fix it", host)
	}
	n, err := strconv.Atoi(num)
	if err != nil || n < 0 || n > 59635 {
		return 0, fmt.Errorf("unexpected VNC display %q", s)
	}
	return 5900 + n, nil
}
