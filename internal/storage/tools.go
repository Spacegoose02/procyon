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
		{
			Name: "storage_pool",
			Description: "Show the disk pool (mergerfs at /mnt/user plus SnapRAID parity): data and parity disks with space and health, " +
				"settings, the parity schedule, the last sync and scrub, a running job, an unfinished disk rebuild, and partitions that could be added.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				p, err := m.GetPool(ctx)
				if p.LastSync != nil {
					p.LastSync.Output = ""
				}
				if p.LastScrub != nil {
					p.LastScrub.Output = ""
				}
				if p.LastRebuild != nil {
					p.LastRebuild.Output = tail(p.LastRebuild.Output, 20)
				}
				if p.Rebuild != nil && p.Rebuild.Last != nil {
					p.Rebuild.Last.Output = ""
				}
				return p, err
			},
		},
		{
			Name: "storage_pool_add_disk",
			Description: "Add a formatted partition to the pool. data: its files stay and appear in /mnt/user. parity: must be empty " +
				"and at least as big as the biggest data disk (max two). Use storage_pool to see candidates.",
			Schema: obj(map[string]any{
				"partition": str("Partition name, e.g. sdb1."),
				"role":      map[string]any{"type": "string", "enum": []string{"data", "parity"}},
			}, "partition", "role"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Partition, Role string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return m.AddDisk(ctx, in.Partition, in.Role)
			},
		},
		{
			Name:        "storage_pool_remove_disk",
			Description: "Take a disk out of the pool (disk1, parity1, ...). Its files stay on it but leave /mnt/user. Removing a data disk while parity exists makes the next sync rebuild parity.",
			Schema:      obj(map[string]any{"name": str("Pool disk name, e.g. disk2 or parity1.")}, "name"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.RemoveDisk(ctx, in.Name); err != nil {
					return nil, err
				}
				return in.Name + " left the pool. Its files were not touched.", nil
			},
		},
		{
			Name:        "storage_pool_settings",
			Description: "Change pool settings. Send all fields as returned by storage_pool with your changes.",
			Schema: obj(map[string]any{
				"createPolicy":     map[string]any{"type": "string", "enum": []string{"pfrd", "mfs", "lfs", "epmfs"}, "description": "Where new files go."},
				"minFreeGB":        map[string]any{"type": "integer", "description": "Skip disks with less free space than this for new files."},
				"syncHour":         map[string]any{"type": "integer", "description": "Hour of the daily parity sync, 0-23, or -1 for off."},
				"scrubDay":         map[string]any{"type": "integer", "description": "Weekday of the scrub after the sync, 0 = Sunday, or -1 for off."},
				"scrubPercent":     map[string]any{"type": "integer", "description": "Percent of the array each scrub checks, 1-100."},
				"deleteThreshold":  map[string]any{"type": "integer", "description": "Skip a scheduled sync when more files than this were deleted."},
				"cacheReserveGB":   map[string]any{"type": "integer", "description": "New files skip the cache when it has less free space than this."},
				"moverHour":        map[string]any{"type": "integer", "description": "Hour of the daily mover run, 0-23, or -1 for off."},
				"moverMinAgeHours": map[string]any{"type": "integer", "description": "Only move files unchanged for this many hours (0 = all)."},
				"moverThreshold":   map[string]any{"type": "integer", "description": "Scheduled mover only runs when the cache is at least this % full (0 = always)."},
				"keepOnCache":      map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Top-level pool folders the mover leaves on the cache, e.g. appdata."},
			}, "createPolicy", "minFreeGB", "syncHour", "scrubDay", "scrubPercent", "deleteThreshold"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var s PoolSettings
				if err := decode(input, &s); err != nil {
					return nil, err
				}
				return m.SetPoolSettings(ctx, s)
			},
		},
		{
			Name: "storage_pool_system_disk",
			Description: "Add the system disk's free space to the pool as disk0 (a folder on the OS disk), or take it out. Useful on " +
				"servers with one disk. New files stop going there when its free space drops to reserve_gb, so Debian and Docker keep room. " +
				"Files already there stay on the system disk when it leaves.",
			Schema: obj(map[string]any{
				"in_pool":    map[string]any{"type": "boolean"},
				"reserve_gb": map[string]any{"type": "integer", "description": fmt.Sprintf("Free space to keep for the system, at least %d GB (50 is a good default).", MinSystemReserveGB)},
			}, "in_pool", "reserve_gb"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					InPool    bool `json:"in_pool"`
					ReserveGB int  `json:"reserve_gb"`
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if _, err := m.SetSystemInPool(ctx, in.InPool, in.ReserveGB); err != nil {
					return nil, err
				}
				if in.InPool {
					return fmt.Sprintf("The system disk's free space is in the pool, keeping %d GB free for the system.", in.ReserveGB), nil
				}
				return "The system disk left the pool. Files on it stay in disk0.", nil
			},
		},
		{
			Name: "storage_cache_set",
			Description: "Give the pool a cache: new files land on it first and the mover moves them to the data disks on a schedule. " +
				"partition is a formatted partition from storage_pool candidates (an SSD is best), or \"system\" for spare room on the system disk. " +
				"The cache isn't protected by parity.",
			Schema:  obj(map[string]any{"partition": str(`Partition name, e.g. nvme1n1p1, or "system".`)}, "partition"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Partition string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return m.SetCache(ctx, in.Partition)
			},
		},
		{
			Name:        "storage_cache_remove",
			Description: "Take the cache out of the pool. It must be empty: clear keepOnCache and run storage_mover_run first.",
			Confirm:     true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				if err := m.RemoveCache(ctx); err != nil {
					return nil, err
				}
				return "The cache left the pool.", nil
			},
		},
		{
			Name:        "storage_mover_run",
			Description: "Run the mover now: move files from the cache to the data disks (except keepOnCache folders). Runs in the background; storage_pool shows the result.",
			Confirm:     true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				if err := m.StartMover(); err != nil {
					return nil, err
				}
				return "The mover started.", nil
			},
		},
		{
			Name:        "storage_parity_run",
			Description: "Start a SnapRAID sync (update parity with recent changes) or scrub (check part of the array for silent errors) now. It runs in the background; check storage_pool for the result.",
			Schema:      obj(map[string]any{"kind": map[string]any{"type": "string", "enum": []string{"sync", "scrub"}}}, "kind"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Kind string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.StartParity(in.Kind); err != nil {
					return nil, err
				}
				return "Started a parity " + in.Kind + ".", nil
			},
		},
		{
			Name: "storage_rebuild_disk",
			Description: "Rebuild a failed or missing pool disk (disk2, parity1) from parity onto a replacement partition: empty, formatted, at least as " +
				"big as the old disk and no bigger than the parity disk (see storage_pool candidates). A data disk comes back as it was at the last sync (syncedAt); " +
				"anything newer on it is lost, so tell the user that date first. The old disk isn't erased. Takes hours to days in the background; storage_pool shows progress. " +
				"If the disk is only unplugged, reconnecting it is better than rebuilding.",
			Schema: obj(map[string]any{
				"disk":      str("The failed pool disk, e.g. disk2 or parity1."),
				"partition": str("The replacement partition, e.g. sdd1."),
				"read_only": map[string]any{"type": "boolean", "description": "Block new files, deletes and renames on the other data disks meanwhile, so nothing the rebuild needs disappears. Recommended (default true)."},
			}, "disk", "partition"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				in := struct {
					Disk, Partition string
					ReadOnly        bool `json:"read_only"`
				}{ReadOnly: true}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.StartRebuild(ctx, in.Disk, in.Partition, in.ReadOnly); err != nil {
					return nil, err
				}
				return "Started rebuilding " + in.Disk + " onto " + in.Partition + ".", nil
			},
		},
		{
			Name:        "storage_rebuild_resume",
			Description: "Continue a disk rebuild that failed or was interrupted by a restart (rebuild in storage_pool with no running job).",
			Confirm:     true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				if err := m.ResumeRebuild(ctx); err != nil {
					return nil, err
				}
				return "The rebuild continues.", nil
			},
		},
		{
			Name: "storage_rebuild_accept",
			Description: "End a rebuild that couldn't recover every file: the disk joins the pool with what was recovered. After the next parity sync " +
				"the other files can't be recovered any more, so only use it when the user accepts losing them.",
			Confirm: true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				if err := m.AcceptRebuild(ctx); err != nil {
					return nil, err
				}
				return "The disk is in the pool with what was recovered.", nil
			},
		},
		{
			Name:        "storage_parity_status",
			Description: "Run `snapraid status`: array usage, how much is unsynced or unscrubbed, and any errors. May spin up disks.",
			Run:         func(ctx context.Context, _ json.RawMessage) (any, error) { return m.ParityStatus(ctx) },
		},
	}
}
