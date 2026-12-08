// Package vms is the VMs page: KVM virtual machines through libvirt (the
// virsh CLI, no SDK), a browser console over noVNC, and the System Devices
// view for GPU and PCI passthrough (IOMMU groups and vfio-pci binding).
// See docs/VMS.md.
package vms

import (
	"crypto/rand"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// VM is Procyon's description of a virtual machine. Like app.json for apps,
// it is the source of truth: the libvirt domain XML is always rendered from
// it (see Render) and never parsed back.
type VM struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// OS tunes defaults: "linux", "windows" (Hyper-V enlightenments, local
	// clock, SATA disks unless set) or "other".
	OS        string `json:"os"`
	CPUs      int    `json:"cpus"`
	CPUPins   []int  `json:"cpuPins,omitempty"` // host CPU numbers; empty = float, else one per vCPU
	MemoryMiB int    `json:"memoryMiB"`
	// Firmware is "bios" (SeaBIOS), "uefi" (OVMF) or "uefi-secure" (OVMF
	// with Secure Boot, for Windows 11).
	Firmware    string   `json:"firmware"`
	TPM         bool     `json:"tpm,omitempty"`        // emulated TPM 2.0 (swtpm), for Windows 11
	ISO         string   `json:"iso,omitempty"`        // install media, attached as the first boot device
	DriversISO  string   `json:"driversIso,omitempty"` // second CD-ROM, e.g. virtio-win.iso
	Disks       []Disk   `json:"disks"`
	Networks    []NIC    `json:"networks"`
	HostDevices []string `json:"hostDevices,omitempty"` // PCI addresses passed through, 0000:01:00.0
	USBDevices  []string `json:"usbDevices,omitempty"`  // vendor:product, 046d:c52b
	VNC         bool     `json:"vnc"`                   // browser console; turn off for a GPU-only VM
	Autostart   bool     `json:"autostart,omitempty"`
	UUID        string   `json:"uuid,omitempty"` // set once on create
}

// Disk is a virtual disk image file.
type Disk struct {
	// Path is the image file. Empty on create means
	// <disk folder>/<vm>/vdisk<N>.qcow2.
	Path    string `json:"path"`
	SizeGiB int    `json:"sizeGiB,omitempty"` // used to create a missing image
	Bus     string `json:"bus,omitempty"`     // virtio (default), sata or scsi
}

// NIC is a network card.
type NIC struct {
	// Type is "network" (a libvirt network such as "default", NAT),
	// "bridge" (a host bridge such as br0, the VM gets a LAN address) or
	// "direct" (macvtap on a host interface, like Docker's macvlan: the VM
	// is on the LAN, but can't talk to the host itself).
	Type   string `json:"type"`
	Source string `json:"source"`
	MAC    string `json:"mac,omitempty"`   // generated on create
	Model  string `json:"model,omitempty"` // virtio (default) or e1000e
}

var (
	nameRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,62}$`)
	ifaceRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:@-]{0,31}$`)
	macRe    = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
	pciRe    = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{2}:[0-9a-f]{2}\.[0-7]$`)
	usbRe    = regexp.MustCompile(`^[0-9a-f]{4}:[0-9a-f]{4}$`)
	uuidRe   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
	unsafeRe = regexp.MustCompile(`[\x00-\x1f,]`)
)

// Limits keep a typo from asking libvirt for something absurd.
const (
	MaxCPUs    = 256
	MaxMemMiB  = 4 << 20 // 4 TiB
	MaxDiskGiB = 64 << 10
	MaxDisks   = 8
	MaxNICs    = 4
)

// systemDirs can't hold VM disks or ISOs.
var systemDirs = []string{"/bin", "/boot", "/dev", "/etc", "/lib", "/lib64", "/proc", "/run", "/sbin", "/sys", "/usr"}

func checkPath(what, p string) error {
	if p == "" {
		return fmt.Errorf("%s: a path is required", what)
	}
	if !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return fmt.Errorf("%s %q: use an absolute path without .. or a trailing slash", what, p)
	}
	if unsafeRe.MatchString(p) {
		return fmt.Errorf("%s %q: contains a comma or control character", what, p)
	}
	if filepath.Dir(p) == "/" {
		return fmt.Errorf("%s %q: put it in a folder, not directly in /", what, p)
	}
	for _, d := range systemDirs {
		if strings.HasPrefix(p, d+"/") {
			return fmt.Errorf("%s %q: system folders can't be used", what, p)
		}
	}
	return nil
}

// Normalize fills defaults: OS, firmware, bus and NIC model.
func (v *VM) Normalize() {
	v.Name = strings.TrimSpace(v.Name)
	if v.OS == "" {
		v.OS = "linux"
	}
	if v.Firmware == "" {
		v.Firmware = "uefi"
	}
	if v.CPUs == 0 {
		v.CPUs = 2
	}
	if v.MemoryMiB == 0 {
		v.MemoryMiB = 2048
	}
	for i := range v.Disks {
		if v.Disks[i].Bus == "" {
			v.Disks[i].Bus = "virtio"
			if v.OS == "windows" {
				v.Disks[i].Bus = "sata" // works without virtio drivers during setup
			}
		}
	}
	for i := range v.Networks {
		v.Networks[i].MAC = strings.ToLower(strings.TrimSpace(v.Networks[i].MAC))
		if v.Networks[i].Model == "" {
			v.Networks[i].Model = "virtio"
			if v.OS == "windows" {
				v.Networks[i].Model = "e1000e"
			}
		}
	}
	for i, d := range v.HostDevices {
		d = strings.ToLower(strings.TrimSpace(d))
		if len(d) == 7 { // 01:00.0
			d = "0000:" + d
		}
		v.HostDevices[i] = d
	}
	for i, d := range v.USBDevices {
		v.USBDevices[i] = strings.ToLower(strings.TrimSpace(d))
	}
}

// Validate checks everything that ends up in the domain XML or on a
// command line.
func (v *VM) Validate() error {
	if !nameRe.MatchString(v.Name) {
		return errors.New("name: use letters, digits, _ . - (max 63), starting with a letter or digit")
	}
	if len(v.Description) > 500 || strings.ContainsAny(v.Description, "\x00") {
		return errors.New("description: at most 500 characters")
	}
	if !slices.Contains([]string{"linux", "windows", "other"}, v.OS) {
		return fmt.Errorf("os %q: use linux, windows or other", v.OS)
	}
	if v.CPUs < 1 || v.CPUs > MaxCPUs {
		return fmt.Errorf("cpus: 1 to %d", MaxCPUs)
	}
	if len(v.CPUPins) > 0 {
		if len(v.CPUPins) != v.CPUs {
			return fmt.Errorf("cpu pinning: pick %d host CPUs (one per vCPU) or none", v.CPUs)
		}
		seen := map[int]bool{}
		for _, c := range v.CPUPins {
			if c < 0 || c > 4095 || seen[c] {
				return fmt.Errorf("cpu pinning: host CPU %d is invalid or listed twice", c)
			}
			seen[c] = true
		}
	}
	if v.MemoryMiB < 128 || v.MemoryMiB > MaxMemMiB {
		return errors.New("memory: at least 128 MiB")
	}
	if !slices.Contains([]string{"bios", "uefi", "uefi-secure"}, v.Firmware) {
		return fmt.Errorf("firmware %q: use bios, uefi or uefi-secure", v.Firmware)
	}
	for _, iso := range []struct{ what, p string }{{"iso", v.ISO}, {"drivers iso", v.DriversISO}} {
		if iso.p != "" {
			if err := checkPath(iso.what, iso.p); err != nil {
				return err
			}
		}
	}
	if len(v.Disks) > MaxDisks {
		return fmt.Errorf("at most %d disks", MaxDisks)
	}
	paths := map[string]bool{}
	for i, d := range v.Disks {
		if err := checkPath(fmt.Sprintf("disk %d", i+1), d.Path); err != nil {
			return err
		}
		if paths[d.Path] {
			return fmt.Errorf("disk %s is listed twice", d.Path)
		}
		paths[d.Path] = true
		if d.SizeGiB < 0 || d.SizeGiB > MaxDiskGiB {
			return fmt.Errorf("disk %d: size 1 to %d GiB", i+1, MaxDiskGiB)
		}
		if !slices.Contains([]string{"virtio", "sata", "scsi"}, d.Bus) {
			return fmt.Errorf("disk %d: bus %q, use virtio, sata or scsi", i+1, d.Bus)
		}
	}
	if len(v.Networks) > MaxNICs {
		return fmt.Errorf("at most %d network cards", MaxNICs)
	}
	for i, n := range v.Networks {
		if !slices.Contains([]string{"network", "bridge", "direct"}, n.Type) {
			return fmt.Errorf("network %d: type %q, use network, bridge or direct", i+1, n.Type)
		}
		if !ifaceRe.MatchString(n.Source) {
			return fmt.Errorf("network %d: %q is not a valid network or interface name", i+1, n.Source)
		}
		if n.MAC != "" && !macRe.MatchString(n.MAC) {
			return fmt.Errorf("network %d: MAC %q, use aa:bb:cc:dd:ee:ff", i+1, n.MAC)
		}
		if !slices.Contains([]string{"virtio", "e1000e", "rtl8139"}, n.Model) {
			return fmt.Errorf("network %d: model %q, use virtio, e1000e or rtl8139", i+1, n.Model)
		}
	}
	seen := map[string]bool{}
	for _, d := range v.HostDevices {
		if !pciRe.MatchString(d) {
			return fmt.Errorf("PCI device %q: use an address like 0000:01:00.0", d)
		}
		if seen[d] {
			return fmt.Errorf("PCI device %s is listed twice", d)
		}
		seen[d] = true
	}
	for _, d := range v.USBDevices {
		if !usbRe.MatchString(d) {
			return fmt.Errorf("USB device %q: use vendor:product like 046d:c52b", d)
		}
	}
	if v.UUID != "" && !uuidRe.MatchString(v.UUID) {
		return errors.New("uuid is malformed")
	}
	if !v.VNC && len(v.HostDevices) == 0 {
		return errors.New("a VM without the VNC console needs a passed-through GPU, or you can't see its screen")
	}
	return nil
}

// newMAC returns a random address in QEMU's 52:54:00 range.
func newMAC() string {
	b := make([]byte, 3)
	_, _ = rand.Read(b)
	return fmt.Sprintf("52:54:00:%02x:%02x:%02x", b[0], b[1], b[2])
}

func newUUID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// pciParts splits 0000:01:00.0 into domain, bus, slot, function.
func pciParts(addr string) (dom, bus, slot, fn string) {
	dom, rest, _ := strings.Cut(addr, ":")
	bus, rest, _ = strings.Cut(rest, ":")
	slot, fn, _ = strings.Cut(rest, ".")
	return
}
