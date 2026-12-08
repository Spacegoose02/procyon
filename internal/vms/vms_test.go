package vms

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// fakeHost builds a sysfs tree: an Intel iGPU (group 1), an NVIDIA GPU with
// its HDMI audio (group 13), a host bridge (group 0), two identical NICs
// (groups 15, 16), four CPUs as two cores, and one USB device.
func fakeHost(t *testing.T) *Module {
	t.Helper()
	root := t.TempDir()
	write := func(p, s string) {
		p = filepath.Join(root, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link := func(p, target string) {
		p = filepath.Join(root, p)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.Symlink(target, p); err != nil {
			t.Fatal(err)
		}
	}
	devs := []struct{ addr, vendor, device, class, driver, group, bootVGA string }{
		{"0000:00:00.0", "8086", "a700", "060000", "", "0", ""},
		{"0000:00:02.0", "8086", "a780", "030000", "i915", "1", "1"},
		{"0000:01:00.0", "10de", "2504", "030000", "nvidia", "13", "0"},
		{"0000:01:00.1", "10de", "228e", "040300", "snd_hda_intel", "13", ""},
		{"0000:03:00.0", "8086", "125c", "020000", "igc", "15", ""},
		{"0000:04:00.0", "8086", "125c", "020000", "igc", "16", ""},
	}
	for _, d := range devs {
		base := "sys/bus/pci/devices/" + d.addr
		write(base+"/vendor", "0x"+d.vendor)
		write(base+"/device", "0x"+d.device)
		write(base+"/class", "0x"+d.class)
		write(base+"/driver_override", "(null)")
		if d.bootVGA != "" {
			write(base+"/boot_vga", d.bootVGA)
		}
		if d.driver != "" {
			link(base+"/driver", "../../drivers/"+d.driver)
			write("sys/bus/pci/drivers/"+d.driver+"/unbind", "")
		}
		link(base+"/iommu_group", "../../../../kernel/iommu_groups/"+d.group)
		_ = os.MkdirAll(filepath.Join(root, "sys/kernel/iommu_groups", d.group, "devices"), 0o755)
	}
	write("sys/bus/pci/drivers_probe", "")
	for i, core := range []string{"0", "1", "0", "1"} {
		write("sys/devices/system/cpu/cpu"+string(rune('0'+i))+"/topology/core_id", core)
		write("sys/devices/system/cpu/cpu"+string(rune('0'+i))+"/topology/physical_package_id", "0")
	}
	write("sys/bus/usb/devices/1-2/idVendor", "046d")
	write("sys/bus/usb/devices/1-2/idProduct", "c52b")
	write("sys/bus/usb/devices/1-2/product", "USB Receiver")
	write("sys/bus/usb/devices/1-2/bDeviceClass", "00")
	write("sys/bus/usb/devices/usb1/idVendor", "1d6b") // root hub, skipped
	_ = os.MkdirAll(filepath.Join(root, "sys/class/net/eno1/device"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "sys/class/net/br0/bridge"), 0o755)
	_ = os.MkdirAll(filepath.Join(root, "sys/class/net/docker0/bridge"), 0o755)
	write("proc/cpuinfo", "vendor_id\t: GenuineIntel")
	write("proc/meminfo", "MemTotal:       32768000 kB")
	return &Module{Dir: filepath.Join(root, "state"), Sys: filepath.Join(root, "sys"), Proc: filepath.Join(root, "proc"),
		Etc: filepath.Join(root, "etc"), Dev: filepath.Join(root, "dev"), Arch: "x86_64",
		LookPath: func(string) (string, error) { return "", errors.New("not installed") }}
}

// fakeVirsh records commands and answers like virsh with a set of domains.
type fakeVirsh struct {
	mu      sync.Mutex
	calls   []string
	domains map[string]string // name -> state
}

func (f *fakeVirsh) run(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	switch name {
	case "qemu-img":
		return nil, os.WriteFile(args[len(args)-2], []byte("qcow"), 0o644)
	case "lspci":
		return []byte(`0000:01:00.0 "VGA compatible controller [0300]" "NVIDIA Corporation [10de]" "GA106 [GeForce RTX 3060 Lite Hash Rate] [2504]" -ra1 "" ""` + "\n"), nil
	case "virsh":
	default:
		return nil, nil
	}
	args = args[3:] // -q -c URI
	switch args[0] {
	case "list":
		var names []string
		for n := range f.domains {
			names = append(names, n)
		}
		slices.Sort(names)
		return []byte(strings.Join(names, "\n") + "\n"), nil
	case "define":
		b, _ := os.ReadFile(args[1])
		var name string
		if i := strings.Index(string(b), "<name>"); i >= 0 {
			name = string(b[i+6 : i+6+strings.Index(string(b[i+6:]), "<")])
		}
		f.domains[name] = "shut off"
	case "dominfo":
		return []byte("Name:           " + args[1] + "\nState:          " + f.domains[args[1]] + "\nCPU(s):         2\nMax memory:     2097152 KiB\nAutostart:      disable\n"), nil
	case "domstate":
		if s, ok := f.domains[args[1]]; ok {
			return []byte(s + "\n"), nil
		}
		return nil, errors.New("virsh: failed to get domain")
	case "start":
		f.domains[args[1]] = "running"
	case "destroy":
		f.domains[args[1]] = "shut off"
	case "undefine":
		delete(f.domains, args[len(args)-1])
	case "vncdisplay":
		return []byte("127.0.0.1:2\n"), nil
	}
	return nil, nil
}

func (f *fakeVirsh) called(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func withVirsh(m *Module) *fakeVirsh {
	f := &fakeVirsh{domains: map[string]string{}}
	m.Run = f.run
	m.LookPath = func(b string) (string, error) {
		if b == "update-initramfs" || b == "update-grub" {
			return "", errors.New("no")
		}
		return "/usr/bin/" + b, nil
	}
	return f
}

func validVM() VM {
	v := VM{Name: "debian", CPUs: 2, MemoryMiB: 2048, Disks: []Disk{{Path: "/srv/vms/debian/vdisk1.qcow2", SizeGiB: 20}},
		Networks: []NIC{{Type: "network", Source: "default"}}, VNC: true}
	v.Normalize()
	return v
}

func TestValidate(t *testing.T) {
	if err := func() error { v := validVM(); return v.Validate() }(); err != nil {
		t.Fatalf("valid VM refused: %v", err)
	}
	bad := map[string]func(*VM){
		"name with space":    func(v *VM) { v.Name = "my vm" },
		"name with slash":    func(v *VM) { v.Name = "../x" },
		"os":                 func(v *VM) { v.OS = "bsd" },
		"zero cpus":          func(v *VM) { v.CPUs = -1 },
		"pins mismatch":      func(v *VM) { v.CPUPins = []int{1} },
		"pins twice":         func(v *VM) { v.CPUPins = []int{1, 1} },
		"tiny memory":        func(v *VM) { v.MemoryMiB = 64 },
		"firmware":           func(v *VM) { v.Firmware = "coreboot" },
		"relative disk":      func(v *VM) { v.Disks[0].Path = "vdisk.qcow2" },
		"disk in /etc":       func(v *VM) { v.Disks[0].Path = "/etc/shadow" },
		"disk in /":          func(v *VM) { v.Disks[0].Path = "/disk.img" },
		"disk with comma":    func(v *VM) { v.Disks[0].Path = "/srv/a,b.qcow2" },
		"dotdot":             func(v *VM) { v.Disks[0].Path = "/srv/../etc/x" },
		"disk twice":         func(v *VM) { v.Disks = append(v.Disks, v.Disks[0]) },
		"bus":                func(v *VM) { v.Disks[0].Bus = "ide" },
		"iso in /proc":       func(v *VM) { v.ISO = "/proc/self/environ" },
		"net type":           func(v *VM) { v.Networks[0].Type = "user" },
		"net source quote":   func(v *VM) { v.Networks[0].Source = "br0'/>" },
		"mac":                func(v *VM) { v.Networks[0].MAC = "zz:54:00:00:00:00" },
		"pci":                func(v *VM) { v.HostDevices = []string{"01:00"} },
		"pci twice":          func(v *VM) { v.HostDevices = []string{"0000:01:00.0", "0000:01:00.0"} },
		"usb":                func(v *VM) { v.USBDevices = []string{"logitech"} },
		"no screen":          func(v *VM) { v.VNC = false },
		"bad uuid":           func(v *VM) { v.UUID = "x" },
		"description length": func(v *VM) { v.Description = strings.Repeat("a", 501) },
	}
	for name, mut := range bad {
		v := validVM()
		mut(&v)
		if err := v.Validate(); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestNormalize(t *testing.T) {
	v := VM{Name: "win", OS: "windows", Disks: []Disk{{Path: "/srv/a.qcow2"}}, Networks: []NIC{{Type: "network", Source: "default", MAC: "52:54:00:AA:BB:CC"}},
		HostDevices: []string{"01:00.0", " 0000:01:00.1 "}}
	v.Normalize()
	if v.CPUs != 2 || v.MemoryMiB != 2048 || v.Firmware != "uefi" {
		t.Errorf("defaults: %+v", v)
	}
	if v.Disks[0].Bus != "sata" || v.Networks[0].Model != "e1000e" || v.Networks[0].MAC != "52:54:00:aa:bb:cc" {
		t.Errorf("windows defaults: %+v %+v", v.Disks[0], v.Networks[0])
	}
	if !slices.Equal(v.HostDevices, []string{"0000:01:00.0", "0000:01:00.1"}) {
		t.Errorf("host devices: %v", v.HostDevices)
	}
}

func TestRender(t *testing.T) {
	v := validVM()
	v.Description = `a <b> & "c"`
	v.CPUPins = []int{2, 3}
	v.ISO = "/srv/isos/debian.iso"
	v.HostDevices = []string{"0000:01:00.0", "0000:01:00.1"}
	v.USBDevices = []string{"046d:c52b"}
	v.Networks = append(v.Networks, NIC{Type: "bridge", Source: "br0", Model: "virtio"}, NIC{Type: "direct", Source: "eno1", Model: "virtio"})
	v.TPM = true
	v.Firmware = "uefi-secure"
	v.UUID = newUUID()
	if err := v.Validate(); err != nil {
		t.Fatal(err)
	}
	x := string(Render(v, "x86_64", true))
	for _, want := range []string{
		"<domain type='kvm'>", "<description>a &lt;b&gt; &amp; &#34;c&#34;</description>",
		"<vcpupin vcpu='0' cpuset='2'/>", "<vcpupin vcpu='1' cpuset='3'/>",
		"<os firmware='efi'>", "name='secure-boot'", "<smm state='on'/>",
		"<source file='/srv/isos/debian.iso'/>", "<boot order='1'/>",
		"<target dev='vda' bus='virtio'/>", "<boot order='2'/>",
		"<source network='default'/>", "<source bridge='br0'/>", "<source dev='eno1' mode='bridge'/>",
		"listen='127.0.0.1'", "<tpm model='tpm-crb'>",
		"<address domain='0x0000' bus='0x01' slot='0x00' function='0x1'/>",
		"<vendor id='0x046d'/>", "<product id='0xc52b'/>",
		"<memballoon model='none'/>", "<kvm>", "MiB'>2048</memory>",
	} {
		if !strings.Contains(x, want) {
			t.Errorf("missing %q in:\n%s", want, x)
		}
	}
	// Software emulation and aarch64.
	v.HostDevices = nil
	y := string(Render(v, "x86_64", false))
	if !strings.Contains(y, "<domain type='qemu'>") || !strings.Contains(y, "mode='maximum'") || strings.Contains(y, "<kvm>") {
		t.Errorf("emulation XML:\n%s", y)
	}
	a := string(Render(v, "aarch64", true))
	if !strings.Contains(a, "machine='virt'") || !strings.Contains(a, "bus='scsi'") || strings.Contains(a, "bus='sata'") {
		t.Errorf("aarch64 XML:\n%s", a)
	}
	// Validate against libvirt's schema when the tool is installed.
	if p, err := exec.LookPath("virt-xml-validate"); err == nil {
		for i, doc := range []string{x, y, a} {
			f := filepath.Join(t.TempDir(), "d.xml")
			_ = os.WriteFile(f, []byte(doc), 0o644)
			if out, err := exec.Command(p, f, "domain").CombinedOutput(); err != nil {
				t.Errorf("document %d fails libvirt's schema: %s", i, out)
			}
		}
	}
}

func TestDriveLetters(t *testing.T) {
	for i, want := range map[int]string{0: "a", 25: "z", 26: "aa", 27: "ab"} {
		if got := driveLetters(i); got != want {
			t.Errorf("%d: %q, want %q", i, got, want)
		}
	}
}

func TestParsers(t *testing.T) {
	d := parseDomInfo([]byte("Id:             3\nName:           deb\nState:          shut off\nCPU(s):         4\nMax memory:     4194304 KiB\nAutostart:      enable\n"))
	if d.State != "shut off" || d.CPUs != 4 || d.MemoryMiB != 4096 || !d.Autostart {
		t.Errorf("dominfo: %+v", d)
	}
	ips := parseIPs([]byte(" Name       MAC address          Protocol     Address\n-------\n vnet0      52:54:00:aa:bb:cc    ipv4         192.168.122.34/24\n vnet0      52:54:00:aa:bb:cc    ipv6         fe80::1/64\n"))
	if !slices.Equal(ips, []string{"192.168.122.34"}) {
		t.Errorf("ips: %v", ips)
	}
	for in, want := range map[string]int{"127.0.0.1:0": 5900, ":3": 5903, "[::1]:1": 5901, "localhost:2": 5902} {
		if got, err := parseVNCDisplay(in); err != nil || got != want {
			t.Errorf("%s: %d %v", in, got, err)
		}
	}
	for _, in := range []string{"0.0.0.0:0", "192.168.1.5:1", "nonsense", "127.0.0.1:x"} {
		if _, err := parseVNCDisplay(in); err == nil {
			t.Errorf("%s accepted", in)
		}
	}
	q := quoted(`"VGA compatible controller [0300]" "NVIDIA Corporation [10de]" "GA106 [GeForce RTX 3060] [2504]" -ra1`)
	if len(q) != 3 || stripID(q[1]) != "NVIDIA Corporation" || stripID(q[2]) != "GA106 [GeForce RTX 3060]" {
		t.Errorf("lspci: %q", q)
	}
}

func TestDevices(t *testing.T) {
	m := fakeHost(t)
	withVirsh(m)
	d, err := m.ListDevices(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !d.IOMMU || d.CPUVendor != "intel" || d.Cmdline != "intel_iommu=on iommu=pt" {
		t.Errorf("summary: %+v", d)
	}
	if len(d.PCI) != 6 {
		t.Fatalf("pci: %+v", d.PCI)
	}
	gpu := d.PCI[slices.IndexFunc(d.PCI, func(p PCIDevice) bool { return p.Address == "0000:01:00.0" })]
	if gpu.Kind != "gpu" || gpu.IOMMUGroup != 13 || gpu.Driver != "nvidia" || gpu.ID != "10de:2504" || gpu.Vendor != "NVIDIA Corporation" {
		t.Errorf("gpu: %+v", gpu)
	}
	if !d.PCI[1].BootVGA || d.PCI[0].Kind != "bridge" {
		t.Errorf("order or boot VGA: %+v", d.PCI[:2])
	}
	if len(d.USB) != 1 || d.USB[0].ID != "046d:c52b" {
		t.Errorf("usb: %+v", d.USB)
	}
	if len(d.CPUs) != 2 || !slices.Equal(d.CPUs[0].Threads, []int{0, 2}) {
		t.Errorf("cpus: %+v", d.CPUs)
	}
}

func TestSetBootDevices(t *testing.T) {
	m := fakeHost(t)
	withVirsh(m)
	ctx := context.Background()
	// Selecting the GPU brings its audio function (same IOMMU group).
	d, err := m.SetBootDevices(ctx, []string{"0000:01:00.0"})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(m.Etc, "modprobe.d/procyon-vfio.conf"))
	if !strings.Contains(string(b), "options vfio-pci ids=10de:228e,10de:2504") || !strings.Contains(string(b), "softdep nvidia pre: vfio-pci") {
		t.Errorf("modprobe file:\n%s", b)
	}
	if _, err := os.Stat(filepath.Join(m.Etc, "modules-load.d/procyon-vfio.conf")); err != nil {
		t.Error(err)
	}
	if !slices.Equal(m.bootList(), []string{"0000:01:00.0", "0000:01:00.1"}) {
		t.Errorf("boot list: %v", m.bootList())
	}
	if !d.Pending {
		t.Error("a reboot should be pending: the GPU is still on nvidia")
	}
	// Two NICs share an ID: binding one would take both.
	if _, err := m.SetBootDevices(ctx, []string{"0000:03:00.0"}); err == nil || !strings.Contains(err.Error(), "same ID") {
		t.Errorf("twin device: %v", err)
	}
	if _, err := m.SetBootDevices(ctx, []string{"0000:00:00.0"}); err == nil {
		t.Error("bridge accepted")
	}
	if _, err := m.SetBootDevices(ctx, []string{"0000:09:00.0"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown device: %v", err)
	}
	// Clearing removes the files.
	if _, err := m.SetBootDevices(ctx, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(m.Etc, "modprobe.d/procyon-vfio.conf")); !os.IsNotExist(err) {
		t.Error("modprobe file kept after clearing")
	}
}

func TestBindNow(t *testing.T) {
	m := fakeHost(t)
	f := withVirsh(m)
	if err := m.BindNow(context.Background(), "0000:01:00.0", true); err != nil {
		t.Fatal(err)
	}
	pci := filepath.Join(m.Sys, "bus/pci")
	for _, a := range []string{"0000:01:00.0", "0000:01:00.1"} {
		if b, _ := os.ReadFile(filepath.Join(pci, "devices", a, "driver_override")); string(b) != "vfio-pci" {
			t.Errorf("%s override %q", a, b)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(pci, "drivers/nvidia/unbind")); string(b) != "0000:01:00.0" {
		t.Errorf("nvidia unbind %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(pci, "drivers/snd_hda_intel/unbind")); string(b) != "0000:01:00.1" {
		t.Errorf("audio unbind %q", b)
	}
	if !f.called("modprobe vfio-pci") {
		t.Error("vfio-pci not loaded")
	}
	if err := m.BindNow(context.Background(), "../../etc", true); err == nil {
		t.Error("bad address accepted")
	}
}

func TestEnableIOMMU(t *testing.T) {
	m := fakeHost(t)
	f := withVirsh(m)
	if _, err := m.EnableIOMMU(context.Background()); err == nil {
		t.Error("worked without update-grub")
	}
	m.LookPath = func(string) (string, error) { return "/usr/sbin/x", nil }
	if _, err := m.EnableIOMMU(context.Background()); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(m.Etc, "default/grub.d/procyon-iommu.cfg"))
	if !strings.Contains(string(b), `GRUB_CMDLINE_LINUX_DEFAULT="$GRUB_CMDLINE_LINUX_DEFAULT intel_iommu=on iommu=pt"`) {
		t.Errorf("grub file:\n%s", b)
	}
	if !f.called("update-grub") {
		t.Error("update-grub not run")
	}
}

func TestSaveStartRemove(t *testing.T) {
	m := fakeHost(t)
	f := withVirsh(m)
	ctx := context.Background()
	diskDir := filepath.Join(t.TempDir(), "vms")
	isoDir := filepath.Join(t.TempDir(), "isos")
	if _, err := m.SaveSettings(Settings{DiskDir: diskDir, ISODir: isoDir}); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(isoDir, 0o755)
	iso := filepath.Join(isoDir, "debian.iso")
	_ = os.WriteFile(iso, []byte("iso"), 0o644)

	v := VM{Name: "gaming", OS: "windows", CPUs: 2, CPUPins: []int{1, 3}, MemoryMiB: 8192, ISO: iso,
		Disks: []Disk{{SizeGiB: 64}}, Networks: []NIC{{Type: "network", Source: "default"}},
		HostDevices: []string{"0000:01:00.0", "0000:01:00.1"}, VNC: true}
	saved, err := m.Save(ctx, v, true)
	if err != nil {
		t.Fatal(err)
	}
	disk := filepath.Join(diskDir, "gaming", "vdisk1.qcow2")
	if saved.Disks[0].Path != disk || saved.UUID == "" || !macRe.MatchString(saved.Networks[0].MAC) {
		t.Errorf("defaults not filled: %+v", saved)
	}
	if _, err := os.Stat(disk); err != nil {
		t.Errorf("disk not created: %v", err)
	}
	if !f.called("qemu-img create -q -f qcow2 "+disk+" 64G") || !f.called("virsh -q -c qemu:///system define") || !f.called("virsh -q -c qemu:///system autostart --disable gaming") {
		t.Errorf("calls: %v", f.calls)
	}
	if _, err := m.Save(ctx, v, true); err == nil {
		t.Error("duplicate name accepted")
	}
	// A second VM can't take the same GPU, or a CPU that doesn't exist.
	other := validVM()
	other.Disks[0].Path = filepath.Join(diskDir, "other.qcow2")
	other.HostDevices = []string{"0000:01:00.0"}
	if _, err := m.Save(ctx, other, true); err == nil || !strings.Contains(err.Error(), "gaming") {
		t.Errorf("shared GPU: %v", err)
	}
	other.HostDevices = nil
	other.CPUPins, other.CPUs = []int{7, 8}, 2
	if _, err := m.Save(ctx, other, true); err == nil {
		t.Error("CPU 8 on a 4-CPU host accepted")
	}
	// Missing ISO.
	other.CPUPins = nil
	other.ISO = filepath.Join(isoDir, "missing.iso")
	if _, err := m.Save(ctx, other, true); err == nil {
		t.Error("missing ISO accepted")
	}

	// Edit keeps the UUID and the existing disk.
	saved.MemoryMiB = 4096
	uuid := saved.UUID
	saved.UUID = ""
	again, err := m.Save(ctx, saved, false)
	if err != nil {
		t.Fatal(err)
	}
	if again.UUID != uuid {
		t.Error("uuid lost")
	}

	list, err := m.List(ctx)
	if err != nil || len(list) != 1 || !list[0].Managed || list[0].State != "shut off" || list[0].Spec.MemoryMiB != 4096 {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := m.Action(ctx, "gaming", "start"); err != nil {
		t.Fatal(err)
	}
	if err := m.Action(ctx, "gaming", "explode"); err == nil {
		t.Error("unknown action accepted")
	}
	if port, err := m.vncPort(ctx, "gaming"); err != nil || port != 5902 {
		t.Errorf("vnc port %d %v", port, err)
	}
	if _, err := m.Remove(ctx, "gaming"); err == nil {
		t.Error("removed a running VM")
	}
	_ = m.Action(ctx, "gaming", "stop")
	kept, err := m.Remove(ctx, "gaming")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(kept, []string{disk}) {
		t.Errorf("kept %v", kept)
	}
	if _, err := os.Stat(disk); err != nil {
		t.Error("disk deleted; it must be kept")
	}
	if !f.called("virsh -q -c qemu:///system undefine --nvram gaming") {
		t.Error("not undefined")
	}
}

func TestSyncDomains(t *testing.T) {
	m := fakeHost(t)
	f := withVirsh(m)
	v := validVM()
	v.UUID = newUUID()
	if err := writeJSON(m.specFile(v.Name), v); err != nil {
		t.Fatal(err)
	}
	list, _ := m.List(context.Background())
	if len(list) != 1 || list[0].State != "not defined" {
		t.Fatalf("list before sync: %+v", list)
	}
	m.SyncDomains(context.Background())
	if f.domains["debian"] != "shut off" {
		t.Errorf("not defined after sync: %v", f.calls)
	}
}

func TestISOs(t *testing.T) {
	m := fakeHost(t)
	dir := t.TempDir()
	if _, err := m.SaveSettings(Settings{DiskDir: "/srv/vms", ISODir: dir}); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(dir, "debian.iso"), []byte("x"), 0o644)
	_ = os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("x"), 0o644)
	isos, _, err := m.ISOs()
	if err != nil || len(isos) != 1 || isos[0].Name != "debian.iso" {
		t.Fatalf("isos: %+v %v", isos, err)
	}
	for _, bad := range [][2]string{{"ftp://x/a.iso", ""}, {"https://x/a.exe", ""}, {"https://x/a.iso", "../a.iso"}, {"https://x/debian.iso", ""}} {
		if _, err := m.StartDownload(bad[0], bad[1]); err == nil {
			t.Errorf("download %v accepted", bad)
		}
	}
	v := validVM()
	v.ISO = filepath.Join(dir, "debian.iso")
	_ = writeJSON(m.specFile(v.Name), v)
	if err := m.DeleteISO("debian.iso"); err == nil {
		t.Error("deleted an ISO a VM uses")
	}
	_ = os.Remove(m.specFile(v.Name))
	if err := m.DeleteISO("../vms.json"); !errors.Is(err, ErrNotFound) {
		t.Errorf("path escape: %v", err)
	}
	if err := m.DeleteISO("debian.iso"); err != nil {
		t.Error(err)
	}
}

func TestStatus(t *testing.T) {
	m := fakeHost(t)
	withVirsh(m)
	st := m.GetStatus(context.Background())
	if !st.Installed || !st.Running || st.KVM || st.HostMiB != 32000 {
		t.Errorf("status: %+v", st)
	}
	if !slices.Equal(st.Bridges, []string{"br0"}) || !slices.Equal(st.Ifaces, []string{"eno1"}) {
		t.Errorf("interfaces: %v %v", st.Bridges, st.Ifaces)
	}
	if len(st.Problems) == 0 || !strings.Contains(st.Problems[0], "/dev/kvm") {
		t.Errorf("problems: %v", st.Problems)
	}
	b, _ := json.Marshal(st)
	if !strings.Contains(string(b), `"settings":{"diskDir":"/srv/vms","isoDir":"/srv/isos"}`) {
		t.Errorf("json: %s", b)
	}
}

func TestAITools(t *testing.T) {
	m := fakeHost(t)
	withVirsh(m)
	seen := map[string]bool{}
	for _, tool := range m.AITools() {
		if seen[tool.Name] || !strings.HasPrefix(tool.Name, "vms_") {
			t.Errorf("tool name %q", tool.Name)
		}
		seen[tool.Name] = true
		readOnly := tool.Name == "vms_list" || tool.Name == "vms_devices" || tool.Name == "vms_isos"
		if tool.Confirm == readOnly {
			t.Errorf("%s: Confirm %v", tool.Name, tool.Confirm)
		}
	}
	for _, tool := range m.AITools() {
		if tool.Name == "vms_action" {
			if _, err := tool.Run(context.Background(), json.RawMessage(`{"name":"x","action":"explode"}`)); err == nil {
				t.Error("vms_action accepted a bad action")
			}
		}
	}
}

func TestRestoreAtBootChecksIDs(t *testing.T) {
	m := fakeHost(t)
	withVirsh(m)
	ctx := context.Background()
	if _, err := m.SetBootDevices(ctx, []string{"0000:01:00.0"}); err != nil {
		t.Fatal(err)
	}
	// A backup restored on other hardware: the address now holds another device.
	_ = os.WriteFile(filepath.Join(m.Sys, "bus/pci/devices/0000:01:00.1/device"), []byte("0x1234\n"), 0o644)
	m.RestoreAtBoot(ctx)
	override := func(a string) string {
		b, _ := os.ReadFile(filepath.Join(m.Sys, "bus/pci/devices", a, "driver_override"))
		return strings.TrimSpace(string(b))
	}
	if override("0000:01:00.0") != "(null)" || override("0000:01:00.1") != "(null)" {
		t.Error("bound devices after the hardware changed")
	}
	// Same hardware: both functions are bound.
	_ = os.WriteFile(filepath.Join(m.Sys, "bus/pci/devices/0000:01:00.1/device"), []byte("0x228e\n"), 0o644)
	m.RestoreAtBoot(ctx)
	if override("0000:01:00.0") != "vfio-pci" || override("0000:01:00.1") != "vfio-pci" {
		t.Error("the boot list wasn't bound")
	}
}
