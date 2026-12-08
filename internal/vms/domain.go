package vms

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strings"
)

// MetadataNS marks domains that Procyon manages.
const MetadataNS = "https://github.com/Spacegoose02/procyon/vm"

func esc(s string) string {
	var b bytes.Buffer
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}

// Render returns the libvirt domain XML for a validated VM. arch is
// "x86_64" or "aarch64". Without kvm (no /dev/kvm), the VM runs in QEMU's
// much slower software emulation.
func Render(v VM, arch string, kvm bool) []byte {
	var b strings.Builder
	w := func(format string, a ...any) { fmt.Fprintf(&b, format, a...) }
	arm := arch == "aarch64"
	win := v.OS == "windows"
	passthrough := len(v.HostDevices) > 0

	if kvm {
		w("<domain type='kvm'>\n")
	} else {
		w("<domain type='qemu'>\n")
	}
	w("  <name>%s</name>\n", esc(v.Name))
	if v.UUID != "" {
		w("  <uuid>%s</uuid>\n", v.UUID)
	}
	if v.Description != "" {
		w("  <description>%s</description>\n", esc(v.Description))
	}
	w("  <metadata>\n    <procyon:vm xmlns:procyon='%s' os='%s'/>\n  </metadata>\n", MetadataNS, v.OS)
	w("  <memory unit='MiB'>%d</memory>\n  <currentMemory unit='MiB'>%d</currentMemory>\n", v.MemoryMiB, v.MemoryMiB)
	w("  <vcpu placement='static'>%d</vcpu>\n", v.CPUs)
	if len(v.CPUPins) > 0 {
		w("  <cputune>\n")
		for i, c := range v.CPUPins {
			w("    <vcpupin vcpu='%d' cpuset='%d'/>\n", i, c)
		}
		w("  </cputune>\n")
	}

	// Firmware. libvirt picks the matching OVMF build from its firmware
	// descriptors, so no paths are hard-coded here.
	machine := "q35"
	if arm {
		machine = "virt"
	}
	fw := v.Firmware
	if arm && fw == "bios" {
		fw = "uefi" // aarch64 has no BIOS
	}
	switch fw {
	case "bios":
		w("  <os>\n")
	default:
		w("  <os firmware='efi'>\n")
	}
	w("    <type arch='%s' machine='%s'>hvm</type>\n", arch, machine)
	switch fw {
	case "uefi":
		w("    <firmware>\n      <feature enabled='no' name='secure-boot'/>\n    </firmware>\n")
	case "uefi-secure":
		w("    <firmware>\n      <feature enabled='yes' name='secure-boot'/>\n      <feature enabled='yes' name='enrolled-keys'/>\n    </firmware>\n")
	}
	w("  </os>\n")

	w("  <features>\n    <acpi/>\n")
	if !arm {
		w("    <apic/>\n")
	} else {
		w("    <gic version='host'/>\n")
	}
	if win && !arm && kvm { // no Hyper-V enlightenments in emulation
		w("    <hyperv mode='custom'>\n      <relaxed state='on'/>\n      <vapic state='on'/>\n      <spinlocks state='on' retries='8191'/>\n")
		if passthrough {
			w("      <vendor_id state='on' value='procyon'/>\n")
		}
		w("    </hyperv>\n")
	}
	if passthrough && !arm && kvm {
		w("    <kvm>\n      <hidden state='on'/>\n    </kvm>\n")
	}
	if fw == "uefi-secure" {
		w("    <smm state='on'/>\n")
	}
	w("  </features>\n")
	if kvm {
		w("  <cpu mode='host-passthrough' check='none' migratable='off'>\n")
	} else {
		w("  <cpu mode='maximum' check='none'>\n")
	}
	w("    <topology sockets='1' dies='1' cores='%d' threads='1'/>\n  </cpu>\n", v.CPUs)
	if win {
		w("  <clock offset='localtime'>\n    <timer name='rtc' tickpolicy='catchup'/>\n    <timer name='pit' tickpolicy='delay'/>\n    <timer name='hpet' present='no'/>\n    <timer name='hypervclock' present='yes'/>\n  </clock>\n")
	} else if !arm {
		w("  <clock offset='utc'>\n    <timer name='rtc' tickpolicy='catchup'/>\n    <timer name='pit' tickpolicy='delay'/>\n    <timer name='hpet' present='no'/>\n  </clock>\n")
	} else {
		w("  <clock offset='utc'/>\n")
	}
	w("  <on_poweroff>destroy</on_poweroff>\n  <on_reboot>restart</on_reboot>\n  <on_crash>destroy</on_crash>\n")
	if !arm {
		w("  <pm>\n    <suspend-to-mem enabled='no'/>\n    <suspend-to-disk enabled='no'/>\n  </pm>\n")
	}

	w("  <devices>\n")
	vd, sd := 0, 0
	target := func(bus string) string {
		if bus == "virtio" {
			vd++
			return "vd" + driveLetters(vd-1)
		}
		sd++
		return "sd" + driveLetters(sd-1)
	}
	cdBus := "sata"
	if arm {
		cdBus = "scsi"
	}
	boot := 1
	scsi := arm && (v.ISO != "" || v.DriversISO != "")
	if v.ISO != "" {
		w("    <disk type='file' device='cdrom'>\n      <driver name='qemu' type='raw'/>\n      <source file='%s'/>\n      <target dev='%s' bus='%s'/>\n      <readonly/>\n      <boot order='%d'/>\n    </disk>\n",
			esc(v.ISO), target(cdBus), cdBus, boot)
		boot++
	}
	for _, d := range v.Disks {
		bus := d.Bus
		if arm && bus == "sata" {
			bus = "scsi"
		}
		if bus == "scsi" {
			scsi = true
		}
		format := "qcow2"
		if strings.HasSuffix(strings.ToLower(d.Path), ".img") || strings.HasSuffix(strings.ToLower(d.Path), ".raw") {
			format = "raw"
		}
		w("    <disk type='file' device='disk'>\n      <driver name='qemu' type='%s' cache='writeback' discard='unmap'/>\n      <source file='%s'/>\n      <target dev='%s' bus='%s'/>\n      <boot order='%d'/>\n    </disk>\n",
			format, esc(d.Path), target(bus), bus, boot)
		boot++
	}
	if v.DriversISO != "" {
		w("    <disk type='file' device='cdrom'>\n      <driver name='qemu' type='raw'/>\n      <source file='%s'/>\n      <target dev='%s' bus='%s'/>\n      <readonly/>\n    </disk>\n",
			esc(v.DriversISO), target(cdBus), cdBus)
	}
	if scsi {
		w("    <controller type='scsi' index='0' model='virtio-scsi'/>\n")
	}
	w("    <controller type='usb' index='0' model='qemu-xhci' ports='15'/>\n")
	for _, n := range v.Networks {
		switch n.Type {
		case "network":
			w("    <interface type='network'>\n      <source network='%s'/>\n", esc(n.Source))
		case "bridge":
			w("    <interface type='bridge'>\n      <source bridge='%s'/>\n", esc(n.Source))
		case "direct":
			w("    <interface type='direct'>\n      <source dev='%s' mode='bridge'/>\n", esc(n.Source))
		}
		if n.MAC != "" {
			w("      <mac address='%s'/>\n", n.MAC)
		}
		w("      <model type='%s'/>\n    </interface>\n", n.Model)
	}
	w("    <serial type='pty'>\n      <target port='0'/>\n    </serial>\n    <console type='pty'/>\n")
	w("    <channel type='unix'>\n      <target type='virtio' name='org.qemu.guest_agent.0'/>\n    </channel>\n")
	w("    <input type='tablet' bus='usb'/>\n    <input type='keyboard' bus='usb'/>\n")
	if v.VNC {
		// Only on loopback: the browser reaches it through Procyon's
		// authenticated websocket proxy, never directly.
		w("    <graphics type='vnc' port='-1' autoport='yes' listen='127.0.0.1'>\n      <listen type='address' address='127.0.0.1'/>\n    </graphics>\n")
		video := "virtio"
		if win && !arm {
			video = "vga" // works before the virtio-gpu driver is installed
		}
		w("    <video>\n      <model type='%s'/>\n    </video>\n", video)
	} else {
		w("    <graphics type='none'/>\n    <video>\n      <model type='none'/>\n    </video>\n")
	}
	if v.TPM {
		model := "tpm-crb"
		if arm {
			model = "tpm-tis"
		}
		w("    <tpm model='%s'>\n      <backend type='emulator' version='2.0'/>\n    </tpm>\n", model)
	}
	for _, d := range v.HostDevices {
		dom, bus, slot, fn := pciParts(d)
		w("    <hostdev mode='subsystem' type='pci' managed='yes'>\n      <source>\n        <address domain='0x%s' bus='0x%s' slot='0x%s' function='0x%s'/>\n      </source>\n    </hostdev>\n",
			dom, bus, slot, fn)
	}
	for _, d := range v.USBDevices {
		vend, prod, _ := strings.Cut(d, ":")
		w("    <hostdev mode='subsystem' type='usb' managed='yes'>\n      <source startupPolicy='optional'>\n        <vendor id='0x%s'/>\n        <product id='0x%s'/>\n      </source>\n    </hostdev>\n", vend, prod)
	}
	if passthrough {
		w("    <memballoon model='none'/>\n") // ballooning and VFIO don't mix
	} else {
		w("    <memballoon model='virtio'/>\n")
	}
	w("    <rng model='virtio'>\n      <backend model='random'>/dev/urandom</backend>\n    </rng>\n")
	w("  </devices>\n</domain>\n")
	return []byte(b.String())
}

// driveLetters turns 0 into a, 25 into z, 26 into aa.
func driveLetters(i int) string {
	s := ""
	for {
		s = string(rune('a'+i%26)) + s
		i = i/26 - 1
		if i < 0 {
			return s
		}
	}
}
