package vms

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// PCIDevice is one PCI function, as the System Devices view shows it.
type PCIDevice struct {
	Address    string `json:"address"`  // 0000:01:00.0
	ID         string `json:"id"`       // vendor:device, 10de:2484
	Class      string `json:"class"`    // 0300
	Kind       string `json:"kind"`     // gpu, audio, usb, network, storage, bridge, other
	Vendor     string `json:"vendor"`   // from lspci when installed
	Name       string `json:"name"`     // from lspci when installed
	Driver     string `json:"driver"`   // bound kernel driver, "" if none
	IOMMUGroup int    `json:"group"`    // -1 when IOMMU is off
	BootVGA    bool   `json:"bootVga"`  // the GPU the host booted on
	BindAtBoot bool   `json:"bindBoot"` // in Procyon's vfio list
	UsedBy     string `json:"usedBy,omitempty"`
}

// USBDevice is a USB device that can be passed to a VM.
type USBDevice struct {
	ID   string `json:"id"` // vendor:product
	Name string `json:"name"`
	Bus  string `json:"bus"` // 1-2
}

// CPUCore is one physical core and its hardware threads.
type CPUCore struct {
	Package int   `json:"package"`
	Core    int   `json:"core"`
	Threads []int `json:"threads"`
}

// Devices is GET /api/vms/devices.
type Devices struct {
	IOMMU     bool        `json:"iommu"`     // groups exist, so passthrough can work
	CPUVendor string      `json:"cpuVendor"` // intel, amd or ""
	Cmdline   string      `json:"cmdline"`   // kernel options to add when IOMMU is off
	Pending   bool        `json:"pending"`   // IOMMU or vfio settings written, reboot needed
	PCI       []PCIDevice `json:"pci"`
	USB       []USBDevice `json:"usb"`
	CPUs      []CPUCore   `json:"cpus"`
}

func readTrim(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

func kindOf(class string) string {
	switch {
	case strings.HasPrefix(class, "03"):
		return "gpu"
	case class == "0403" || class == "0401":
		return "audio"
	case class == "0c03":
		return "usb"
	case strings.HasPrefix(class, "02"):
		return "network"
	case strings.HasPrefix(class, "01"):
		return "storage"
	case strings.HasPrefix(class, "06"):
		return "bridge"
	}
	return "other"
}

// lspciNames runs lspci -Dmmnn and returns address -> [vendor, name].
func (m *Module) lspciNames(ctx context.Context) map[string][2]string {
	out, err := m.run(ctx, "", "lspci", "-Dmmnn")
	if err != nil {
		return nil
	}
	res := map[string][2]string{}
	for _, line := range strings.Split(string(out), "\n") {
		addr, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		f := quoted(rest)
		if len(f) >= 3 {
			res[addr] = [2]string{stripID(f[1]), stripID(f[2])}
		}
	}
	return res
}

// quoted returns the "..." fields of an lspci -mm line.
func quoted(s string) []string {
	var res []string
	for {
		i := strings.IndexByte(s, '"')
		if i < 0 {
			return res
		}
		j := strings.IndexByte(s[i+1:], '"')
		if j < 0 {
			return res
		}
		res = append(res, s[i+1:i+1+j])
		s = s[i+j+2:]
	}
}

// stripID turns "NVIDIA Corporation [10de]" into "NVIDIA Corporation".
func stripID(s string) string {
	if i := strings.LastIndex(s, " ["); i > 0 && strings.HasSuffix(s, "]") {
		return s[:i]
	}
	return s
}

// pciDevices reads /sys/bus/pci/devices.
func (m *Module) pciDevices(ctx context.Context) ([]PCIDevice, error) {
	base := filepath.Join(m.Sys, "bus/pci/devices")
	ents, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	names := m.lspciNames(ctx)
	boot := m.bootList()
	var res []PCIDevice
	for _, e := range ents {
		addr := e.Name()
		if !pciRe.MatchString(addr) {
			continue
		}
		dir := filepath.Join(base, addr)
		d := PCIDevice{Address: addr, IOMMUGroup: -1}
		d.ID = strings.TrimPrefix(readTrim(filepath.Join(dir, "vendor")), "0x") + ":" + strings.TrimPrefix(readTrim(filepath.Join(dir, "device")), "0x")
		cls := strings.TrimPrefix(readTrim(filepath.Join(dir, "class")), "0x")
		if len(cls) >= 4 {
			d.Class = cls[:4]
		}
		d.Kind = kindOf(d.Class)
		if l, err := os.Readlink(filepath.Join(dir, "driver")); err == nil {
			d.Driver = filepath.Base(l)
		}
		if l, err := os.Readlink(filepath.Join(dir, "iommu_group")); err == nil {
			d.IOMMUGroup, _ = strconv.Atoi(filepath.Base(l))
		}
		d.BootVGA = readTrim(filepath.Join(dir, "boot_vga")) == "1"
		d.BindAtBoot = slices.Contains(boot, addr)
		if n, ok := names[addr]; ok {
			d.Vendor, d.Name = n[0], n[1]
		}
		res = append(res, d)
	}
	sort.Slice(res, func(i, j int) bool {
		if res[i].IOMMUGroup != res[j].IOMMUGroup {
			return res[i].IOMMUGroup < res[j].IOMMUGroup
		}
		return res[i].Address < res[j].Address
	})
	return res, nil
}

func (m *Module) usbDevices() []USBDevice {
	base := filepath.Join(m.Sys, "bus/usb/devices")
	ents, _ := os.ReadDir(base)
	var res []USBDevice
	for _, e := range ents {
		dir := filepath.Join(base, e.Name())
		if strings.Contains(e.Name(), ":") || strings.HasPrefix(e.Name(), "usb") {
			continue // interfaces and root hubs
		}
		if readTrim(filepath.Join(dir, "bDeviceClass")) == "09" {
			continue // hubs
		}
		v, p := readTrim(filepath.Join(dir, "idVendor")), readTrim(filepath.Join(dir, "idProduct"))
		if !usbRe.MatchString(v + ":" + p) {
			continue
		}
		name := strings.TrimSpace(readTrim(filepath.Join(dir, "manufacturer")) + " " + readTrim(filepath.Join(dir, "product")))
		if name == "" {
			name = "USB device"
		}
		res = append(res, USBDevice{ID: v + ":" + p, Name: name, Bus: e.Name()})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Bus < res[j].Bus })
	return res
}

func (m *Module) cpuCores() []CPUCore {
	base := filepath.Join(m.Sys, "devices/system/cpu")
	ents, _ := os.ReadDir(base)
	type key struct{ pkg, core int }
	cores := map[key]*CPUCore{}
	for _, e := range ents {
		n, err := strconv.Atoi(strings.TrimPrefix(e.Name(), "cpu"))
		if err != nil || !strings.HasPrefix(e.Name(), "cpu") {
			continue
		}
		topo := filepath.Join(base, e.Name(), "topology")
		pkg, _ := strconv.Atoi(readTrim(filepath.Join(topo, "physical_package_id")))
		core, err := strconv.Atoi(readTrim(filepath.Join(topo, "core_id")))
		if err != nil {
			core = n // offline or no topology: treat as its own core
		}
		k := key{pkg, core}
		if cores[k] == nil {
			cores[k] = &CPUCore{Package: pkg, Core: core}
		}
		cores[k].Threads = append(cores[k].Threads, n)
	}
	res := make([]CPUCore, 0, len(cores))
	for _, c := range cores {
		sort.Ints(c.Threads)
		res = append(res, *c)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Threads[0] < res[j].Threads[0] })
	return res
}

func (m *Module) cpuVendor() string {
	info := readTrim(filepath.Join(m.Proc, "cpuinfo"))
	switch {
	case strings.Contains(info, "GenuineIntel"):
		return "intel"
	case strings.Contains(info, "AuthenticAMD"):
		return "amd"
	}
	return ""
}

func (m *Module) iommuOn() bool {
	ents, err := os.ReadDir(filepath.Join(m.Sys, "kernel/iommu_groups"))
	return err == nil && len(ents) > 0
}

// iommuArgs are the kernel options that turn the IOMMU on in passthrough mode.
func iommuArgs(vendor string) string {
	if vendor == "intel" {
		return "intel_iommu=on iommu=pt"
	}
	return "amd_iommu=on iommu=pt"
}

// ListDevices returns PCI devices by IOMMU group, USB devices and the CPU
// layout, with which VM uses each device.
func (m *Module) ListDevices(ctx context.Context) (Devices, error) {
	pci, err := m.pciDevices(ctx)
	if err != nil {
		return Devices{}, fmt.Errorf("reading PCI devices: %w", err)
	}
	specs, _ := m.loadAll()
	for i := range pci {
		for _, v := range specs {
			if slices.Contains(v.HostDevices, pci[i].Address) {
				pci[i].UsedBy = v.Name
			}
		}
	}
	d := Devices{IOMMU: m.iommuOn(), CPUVendor: m.cpuVendor(), PCI: pci, USB: m.usbDevices(), CPUs: m.cpuCores()}
	d.Cmdline = iommuArgs(d.CPUVendor)
	d.Pending = m.pendingReboot()
	return d, nil
}

// ---------- vfio-pci binding ----------

type vfioState struct {
	Devices []string          `json:"devices"` // PCI addresses bound to vfio-pci at boot
	IDs     map[string]string `json:"ids"`     // address -> vendor:device when saved, so a restore on other hardware binds nothing by mistake
	Written string            `json:"written"` // content of the modprobe file at the last apply, to spot a pending reboot
	IOMMU   bool              `json:"iommu"`   // EnableIOMMU wrote the GRUB file
}

func (m *Module) vfioFile() string { return filepath.Join(m.Dir, "vfio.json") }

func (m *Module) loadVFIO() vfioState {
	var st vfioState
	b, err := os.ReadFile(m.vfioFile())
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (m *Module) bootList() []string { return m.loadVFIO().Devices }

func (m *Module) pendingReboot() bool {
	st := m.loadVFIO()
	if st.IOMMU && !m.iommuOn() {
		return true
	}
	if st.Written == "" {
		return false
	}
	// A device on the boot list that isn't on vfio-pci yet means the new
	// modprobe settings haven't been through a boot.
	for _, a := range st.Devices {
		l, err := os.Readlink(filepath.Join(m.Sys, "bus/pci/devices", a, "driver"))
		if err == nil && filepath.Base(l) != "vfio-pci" {
			return true
		}
	}
	return false
}

const vfioHeader = "# Written by SGIU Procyon (VMs > System Devices). Changes here are overwritten.\n"

// SetBootDevices sets the PCI devices that vfio-pci claims at boot, before
// the host's own drivers (nvidia, amdgpu, snd_hda_intel...) can. It writes
// /etc/modprobe.d/procyon-vfio.conf and /etc/modules-load.d/procyon-vfio.conf
// and refreshes the initramfs. Takes effect after a reboot.
//
// The rest of each device's IOMMU group is added, since a group can only
// move as a whole. Binding is by vendor:device ID, so a device whose twin
// (same ID) isn't selected is refused: both would be taken from the host.
func (m *Module) SetBootDevices(ctx context.Context, addrs []string) (Devices, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	pci, err := m.pciDevices(ctx)
	if err != nil {
		return Devices{}, err
	}
	byAddr := map[string]PCIDevice{}
	for _, d := range pci {
		byAddr[d.Address] = d
	}
	var ids []string
	var clean []string
	for _, a := range addrs {
		a = strings.ToLower(strings.TrimSpace(a))
		d, ok := byAddr[a]
		if !ok {
			return Devices{}, fmt.Errorf("PCI device %q: %w", a, ErrNotFound)
		}
		if d.Kind == "bridge" {
			return Devices{}, fmt.Errorf("%s is a PCI bridge and can't be passed through", a)
		}
		// The whole IOMMU group moves together, so bind all of it.
		group := []PCIDevice{d}
		if d.IOMMUGroup >= 0 {
			group = nil
			for _, x := range pci {
				if x.IOMMUGroup == d.IOMMUGroup && x.Kind != "bridge" {
					group = append(group, x)
				}
			}
		}
		for _, x := range group {
			if !slices.Contains(clean, x.Address) {
				clean = append(clean, x.Address)
			}
			if !slices.Contains(ids, x.ID) {
				ids = append(ids, x.ID)
			}
		}
	}
	for _, d := range pci {
		if slices.Contains(ids, d.ID) && !slices.Contains(clean, d.Address) {
			return Devices{}, fmt.Errorf("%s has the same ID (%s) as a selected device, so it would be taken from the host too. Select both, or leave this one to libvirt, which detaches it when the VM starts", d.Address, d.ID)
		}
	}
	sort.Strings(clean)
	sort.Strings(ids)

	conf := filepath.Join(m.Etc, "modprobe.d/procyon-vfio.conf")
	load := filepath.Join(m.Etc, "modules-load.d/procyon-vfio.conf")
	st := m.loadVFIO()
	if len(clean) == 0 {
		for _, f := range []string{conf, load} {
			if err := os.Remove(f); err != nil && !errors.Is(err, os.ErrNotExist) {
				return Devices{}, err
			}
		}
		st.Devices, st.Written, st.IDs = nil, "", nil
	} else {
		var b strings.Builder
		b.WriteString(vfioHeader)
		fmt.Fprintf(&b, "# Devices: %s\n", strings.Join(clean, " "))
		fmt.Fprintf(&b, "options vfio-pci ids=%s disable_vga=1\n", strings.Join(ids, ","))
		for _, drv := range []string{"nvidia", "nouveau", "amdgpu", "radeon", "i915", "xe", "snd_hda_intel", "xhci_pci", "ahci", "nvme"} {
			fmt.Fprintf(&b, "softdep %s pre: vfio-pci\n", drv)
		}
		for _, f := range []string{conf, load} {
			if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
				return Devices{}, err
			}
		}
		if err := os.WriteFile(conf, []byte(b.String()), 0o644); err != nil {
			return Devices{}, err
		}
		if err := os.WriteFile(load, []byte(vfioHeader+"vfio\nvfio_iommu_type1\nvfio_pci\n"), 0o644); err != nil {
			return Devices{}, err
		}
		st.Devices, st.Written = clean, b.String()
		st.IDs = map[string]string{}
		for _, a := range clean {
			st.IDs[a] = byAddr[a].ID
		}
	}
	if err := writeJSON(m.vfioFile(), st); err != nil {
		return Devices{}, err
	}
	if m.has("update-initramfs") {
		if _, err := m.run(ctx, "", "update-initramfs", "-u"); err != nil {
			return Devices{}, fmt.Errorf("saved, but refreshing the initramfs failed: %w", err)
		}
	}
	return m.ListDevices(ctx)
}

// BindNow hands a device (and the rest of its IOMMU group, except bridges)
// to vfio-pci right away, without a reboot. It fails if the host driver is
// busy, for example a GPU showing the console or running containers.
func (m *Module) BindNow(ctx context.Context, addr string, vfio bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	addr = strings.ToLower(strings.TrimSpace(addr))
	if !pciRe.MatchString(addr) {
		return fmt.Errorf("PCI device %q: use an address like 0000:01:00.0", addr)
	}
	pci, err := m.pciDevices(ctx)
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(pci, func(d PCIDevice) bool { return d.Address == addr })
	if idx < 0 {
		return fmt.Errorf("PCI device %s: %w", addr, ErrNotFound)
	}
	group := []PCIDevice{pci[idx]}
	if g := pci[idx].IOMMUGroup; g >= 0 {
		group = nil
		for _, d := range pci {
			if d.IOMMUGroup == g && d.Kind != "bridge" {
				group = append(group, d)
			}
		}
	}
	if vfio {
		_, _ = m.run(ctx, "", "modprobe", "vfio-pci")
	}
	sys := filepath.Join(m.Sys, "bus/pci")
	for _, d := range group {
		dev := filepath.Join(sys, "devices", d.Address)
		override := "vfio-pci"
		if !vfio {
			override = "\n" // clears the override
		}
		if err := os.WriteFile(filepath.Join(dev, "driver_override"), []byte(override), 0o200); err != nil {
			return fmt.Errorf("%s: %w", d.Address, err)
		}
		if d.Driver != "" && (d.Driver != "vfio-pci") == vfio {
			if err := os.WriteFile(filepath.Join(sys, "drivers", d.Driver, "unbind"), []byte(d.Address), 0o200); err != nil {
				return fmt.Errorf("%s: releasing it from %s failed (is it in use?): %w", d.Address, d.Driver, err)
			}
		}
		if err := os.WriteFile(filepath.Join(sys, "drivers_probe"), []byte(d.Address), 0o200); err != nil && vfio {
			return fmt.Errorf("%s: binding to vfio-pci failed: %w", d.Address, err)
		}
	}
	return nil
}

// EnableIOMMU adds the IOMMU kernel options through
// /etc/default/grub.d/procyon-iommu.cfg and runs update-grub. Takes effect
// after a reboot. BIOS settings (VT-d or AMD-Vi) must be on too.
func (m *Module) EnableIOMMU(ctx context.Context) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.has("update-grub") {
		return "", errors.New("update-grub isn't installed. This server doesn't boot with GRUB, so add these kernel options to its boot loader yourself: " + iommuArgs(m.cpuVendor()))
	}
	args := iommuArgs(m.cpuVendor())
	f := filepath.Join(m.Etc, "default/grub.d/procyon-iommu.cfg")
	body := vfioHeader + fmt.Sprintf("GRUB_CMDLINE_LINUX_DEFAULT=\"$GRUB_CMDLINE_LINUX_DEFAULT %s\"\n", args)
	if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
		return "", err
	}
	out, err := m.run(ctx, "", "update-grub")
	if err != nil {
		return tail(string(out), 15), err
	}
	st := m.loadVFIO()
	st.IOMMU = true
	return "Added " + args + " to the kernel options. Reboot the server to turn the IOMMU on.", writeJSON(m.vfioFile(), st)
}

// RestoreAtBoot binds the boot list to vfio-pci if modprobe didn't (a
// device whose host driver loaded first). Run once at startup.
func (m *Module) RestoreAtBoot(ctx context.Context) {
	st := m.loadVFIO()
	same := true
	for _, a := range st.Devices {
		dev := filepath.Join(m.Sys, "bus/pci/devices", a)
		id := strings.TrimPrefix(readTrim(filepath.Join(dev, "vendor")), "0x") + ":" + strings.TrimPrefix(readTrim(filepath.Join(dev, "device")), "0x")
		same = same && st.IDs[a] == id
	}
	// Different hardware at these addresses (a backup restored on another
	// server, or a card moved): bind nothing rather than the wrong device.
	for _, a := range st.Devices {
		if !same {
			break
		}
		l, err := os.Readlink(filepath.Join(m.Sys, "bus/pci/devices", a, "driver"))
		if err == nil && filepath.Base(l) == "vfio-pci" {
			continue
		}
		_ = m.BindNow(ctx, a, true)
	}
	m.SyncDomains(ctx)
}
