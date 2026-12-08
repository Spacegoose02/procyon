package storage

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

// AITools exposes disks and mounts to the AI assistant. Anything that
// changes state needs the user's approval (Confirm).
func (m *Module) AITools() []ai.Tool {
	disk := str("Disk name from storage_disks, e.g. sdb or nvme0n1.")
	return []ai.Tool{
		{
			Name: "storage_disks",
			Description: "List the server's disks: name, model, size, serial, type (hdd/ssd/nvme/usb), partitions with filesystem, " +
				"mounts and space used, S.M.A.R.T. health summary and temperature, whether it's the system disk, and why it can't be formatted (busy).",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.Disks(ctx) },
		},
		{
			Name: "storage_smart",
			Description: "Full S.M.A.R.T. report of one disk: health, temperature, power-on hours, attributes (ATA) or the NVMe health log, " +
				"and the self-test log. Wakes the disk if it's spun down.",
			Schema: obj(map[string]any{"disk": disk}, "disk"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Disk string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				r, err := m.Smart(ctx, in.Disk)
				if err != nil {
					return nil, err
				}
				r.Messages = nil
				return r, nil
			},
		},
		{
			Name:        "storage_selftest",
			Description: "Start a S.M.A.R.T. self-test on a disk. short takes about 2 minutes, long can take many hours on large drives. The disk stays usable. Check the result later with storage_smart.",
			Schema: obj(map[string]any{"disk": disk,
				"type": map[string]any{"type": "string", "enum": []string{"short", "long"}}}, "disk", "type"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Disk, Type string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.SelfTest(ctx, in.Disk, in.Type); err != nil {
					return nil, err
				}
				return fmt.Sprintf("Started a %s self-test on %s.", in.Type, in.Disk), nil
			},
		},
		{
			Name:        "storage_mounts",
			Description: "List mounted filesystems (disks, pools, network shares) with space used, and which ones Procyon mounts at boot.",
			Run:         func(ctx context.Context, _ json.RawMessage) (any, error) { return m.Mounts(ctx) },
		},
		{
			Name:        "storage_mount",
			Description: "Mount a partition at /mnt/disks/<name>, optionally at every boot. Use storage_disks to find unmounted partitions.",
			Schema: obj(map[string]any{
				"partition": str("Partition name, e.g. sdb1."),
				"name":      str("Folder name under /mnt/disks: letters, digits, _ . -"),
				"at_boot":   map[string]any{"type": "boolean", "description": "Also mount it at every boot (adds a nofail line to /etc/fstab)."},
			}, "partition", "name"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Partition, Name string
					AtBoot          bool `json:"at_boot"`
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return m.Mount(ctx, in.Partition, in.Name, in.AtBoot)
			},
		},
		{
			Name:        "storage_unmount",
			Description: "Unmount a data disk under /mnt or /media and stop mounting it at boot. Files are kept. Fails if apps or shares are using it.",
			Schema:      obj(map[string]any{"target": str("Mountpoint, e.g. /mnt/disks/media.")}, "target"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Target string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.Unmount(ctx, in.Target); err != nil {
					return nil, err
				}
				return "Unmounted " + in.Target + ". Files on the disk were not touched.", nil
			},
		},
		{
			Name: "storage_format",
			Description: "ERASE a disk and create one partition with a new ext4, xfs or btrfs filesystem. Every file on the disk is lost. " +
				"Only use it when the user clearly asked to format this exact disk; tell them the model, size and serial first. " +
				"The system disk and mounted or in-use disks are refused.",
			Schema: obj(map[string]any{
				"disk":       disk,
				"serial":     str("The disk's serial number from storage_disks (empty if it has none)."),
				"filesystem": map[string]any{"type": "string", "enum": []string{"ext4", "xfs", "btrfs"}},
				"label":      str("Filesystem label: letters, digits, _ - (xfs max 12, ext4 max 16)."),
				"mount":      map[string]any{"type": "boolean", "description": "Mount it at /mnt/disks/<label> now and at every boot."},
			}, "disk", "serial", "filesystem", "label"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Disk string `json:"disk"`
					FormatRequest
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				in.Confirm = in.Disk
				return m.Format(ctx, in.Disk, in.FormatRequest)
			},
		},
	}
}
