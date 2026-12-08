package vms

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

func decode(input json.RawMessage, v any) error {
	if len(input) == 0 {
		input = []byte("{}")
	}
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("bad input: %v", err)
	}
	return nil
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any { return map[string]any{"type": "integer", "description": desc} }
func boolean(desc string) map[string]any {
	return map[string]any{"type": "boolean", "description": desc}
}

// vmSchema is the VM object the create and update tools take.
func vmSchema() map[string]any {
	strs := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}
	return obj(map[string]any{
		"name":        str("VM name: letters, digits, _ . - (max 63). Can't be changed later."),
		"description": str("Optional note."),
		"os":          map[string]any{"type": "string", "enum": []string{"linux", "windows", "other"}, "description": "Guest OS family; windows adds Hyper-V tuning and SATA disks."},
		"cpus":        num("Number of vCPUs."),
		"cpuPins":     map[string]any{"type": "array", "items": map[string]any{"type": "integer"}, "description": "Optional host CPU numbers, one per vCPU (see vms_devices cpus)."},
		"memoryMiB":   num("Memory in MiB, e.g. 4096."),
		"firmware":    map[string]any{"type": "string", "enum": []string{"bios", "uefi", "uefi-secure"}, "description": "uefi is the default; uefi-secure plus tpm for Windows 11."},
		"tpm":         boolean("Emulated TPM 2.0 (Windows 11)."),
		"iso":         str("Install ISO path from vms_isos, or empty."),
		"driversIso":  str("Optional second CD, e.g. virtio-win.iso for Windows."),
		"disks": map[string]any{"type": "array", "items": obj(map[string]any{
			"path":    str("Image path. Leave empty on create for <disk folder>/<vm>/vdiskN.qcow2."),
			"sizeGiB": num("Size to create when the image doesn't exist."),
			"bus":     map[string]any{"type": "string", "enum": []string{"virtio", "sata", "scsi"}},
		})},
		"networks": map[string]any{"type": "array", "items": obj(map[string]any{
			"type":   map[string]any{"type": "string", "enum": []string{"network", "bridge", "direct"}, "description": "network = libvirt NAT network (default); bridge = host bridge like br0; direct = macvtap on a host NIC (VM on the LAN, can't reach the host)."},
			"source": str("Network, bridge or interface name from vms_list status."),
			"mac":    str("Keep the existing MAC when updating; empty on create."),
		}, "type", "source")},
		"hostDevices": strs("PCI addresses to pass through (GPU and its audio function), from vms_devices."),
		"usbDevices":  strs("USB vendor:product IDs to pass through."),
		"vnc":         boolean("Browser console. Keep true unless a passed-through GPU drives a monitor."),
		"autostart":   boolean("Start with the server."),
	}, "name")
}

// AITools exposes VMs to the AI assistant. Everything that changes state
// needs the user's approval.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name:        "vms_list",
			Description: "List virtual machines with state, vCPUs, memory, IPs and Procyon's settings, plus whether this server can run VMs (KVM, libvirt, container) and the networks, bridges and NICs a VM can use.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				list, err := m.List(ctx)
				return ListResult{Status: m.GetStatus(ctx), VMs: list}, err
			},
		},
		{
			Name:        "vms_devices",
			Description: "System devices for passthrough: PCI devices by IOMMU group with their driver (vfio-pci means ready), which VM uses each, USB devices, the CPU core/thread layout for pinning, and whether the IOMMU is on.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.ListDevices(ctx)
			},
		},
		{
			Name:        "vms_isos",
			Description: "List the ISO library (install media for VMs) and running downloads.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				isos, dls, err := m.ISOs()
				return map[string]any{"isos": isos, "downloads": dls, "dir": m.GetSettings().ISODir}, err
			},
		},
		{
			Name:        "vms_iso_download",
			Description: "Download an ISO from an http(s) URL into the ISO library in the background. Check progress with vms_isos.",
			Schema:      obj(map[string]any{"url": str("ISO URL."), "name": str("Optional file name ending in .iso.")}, "url"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ URL, Name string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				name, err := m.StartDownload(in.URL, in.Name)
				return map[string]string{"downloading": name}, err
			},
		},
		{
			Name:        "vms_create",
			Description: "Create a VM. New disk images are created at the given size. Check vms_list (networks) and vms_isos first. Pass a GPU with all functions in its IOMMU group (usually video and audio).",
			Schema:      vmSchema(),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var v VM
				if err := decode(input, &v); err != nil {
					return nil, err
				}
				if v.Networks == nil {
					v.Networks = []NIC{{Type: "network", Source: "default"}}
				}
				if !v.VNC && len(v.HostDevices) == 0 {
					v.VNC = true
				}
				return m.Save(ctx, v, true)
			},
		},
		{
			Name:        "vms_update",
			Description: "Replace a Procyon VM's settings. Send the full spec from vms_list with your changes (keep disk paths and MACs). Changes to a running VM apply at its next start.",
			Schema:      vmSchema(),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var v VM
				if err := decode(input, &v); err != nil {
					return nil, err
				}
				return m.Save(ctx, v, false)
			},
		},
		{
			Name:        "vms_action",
			Description: "Start, shut down (clean, ACPI), stop (force off), reboot, pause or resume a VM.",
			Schema: obj(map[string]any{
				"name":   str("VM name."),
				"action": map[string]any{"type": "string", "enum": []string{"start", "shutdown", "stop", "reboot", "pause", "resume"}},
			}, "name", "action"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name, Action string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.Action(ctx, in.Name, in.Action); err != nil {
					return nil, err
				}
				return map[string]string{"state": m.state(ctx, in.Name)}, nil
			},
		},
		{
			Name:        "vms_remove",
			Description: "Remove a stopped Procyon VM. Its disk images are kept on disk.",
			Schema:      obj(map[string]any{"name": str("VM name.")}, "name"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				kept, err := m.Remove(ctx, in.Name)
				return map[string]any{"removed": in.Name, "keptDisks": kept}, err
			},
		},
		{
			Name: "vms_vfio_boot",
			Description: "Set the full list of PCI devices that vfio-pci claims at boot, so the host never loads its own driver for them " +
				"(Unraid's 'bind to VFIO at boot'). Pass every device to keep, or an empty list to clear it. Needs a reboot.",
			Schema:  obj(map[string]any{"devices": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "PCI addresses."}}, "devices"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Devices []string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if _, err := m.SetBootDevices(ctx, in.Devices); err != nil {
					return nil, err
				}
				return map[string]any{"bootDevices": in.Devices, "note": "Reboot the server to apply."}, nil
			},
		},
		{
			Name:        "vms_enable_iommu",
			Description: "Add the IOMMU kernel options (intel_iommu=on or amd_iommu=on, iommu=pt) to GRUB. Needs a reboot, and VT-d/AMD-Vi on in the BIOS.",
			Confirm:     true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.EnableIOMMU(ctx)
			},
		},
	}
}
