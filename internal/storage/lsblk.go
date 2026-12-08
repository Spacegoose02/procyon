package storage

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// lsblkColumns are the columns Procyon asks lsblk for.
const lsblkColumns = "NAME,PATH,TYPE,SIZE,MODEL,SERIAL,WWN,VENDOR,REV,ROTA,TRAN,RM,FSTYPE,LABEL,UUID,MOUNTPOINT,MOUNTPOINTS"

// lsblkArgs lists every block device as JSON with sizes in bytes.
func lsblkArgs() []string { return []string{"-J", "-b", "-o", lsblkColumns} }

// lsblkArgsOld is for util-linux before 2.37, which has no MOUNTPOINTS column.
func lsblkArgsOld() []string {
	return []string{"-J", "-b", "-o", strings.TrimSuffix(lsblkColumns, ",MOUNTPOINTS")}
}

// flexInt accepts a JSON number, a numeric string or null (older lsblk
// versions print sizes as strings).
type flexInt int64

func (f *flexInt) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	if s == "null" || s == "" {
		*f = 0
		return nil
	}
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil {
		return fmt.Errorf("bad number %s", b)
	}
	*f = flexInt(n)
	return nil
}

// flexBool accepts true/false, "1"/"0" or null.
type flexBool bool

func (f *flexBool) UnmarshalJSON(b []byte) error {
	s := strings.Trim(string(b), `"`)
	*f = flexBool(s == "true" || s == "1")
	return nil
}

type blkDev struct {
	Name        string    `json:"name"`
	Path        string    `json:"path"`
	Type        string    `json:"type"`
	Size        flexInt   `json:"size"`
	Model       string    `json:"model"`
	Serial      string    `json:"serial"`
	WWN         string    `json:"wwn"`
	Vendor      string    `json:"vendor"`
	Rev         string    `json:"rev"`
	Rota        flexBool  `json:"rota"`
	Tran        string    `json:"tran"`
	RM          flexBool  `json:"rm"`
	FSType      string    `json:"fstype"`
	Label       string    `json:"label"`
	UUID        string    `json:"uuid"`
	Mountpoint  string    `json:"mountpoint"`
	Mountpoints []*string `json:"mountpoints"`
	Children    []blkDev  `json:"children"`
}

func (d blkDev) mounts() []string {
	var out []string
	for _, m := range d.Mountpoints {
		if m != nil && *m != "" && !slices.Contains(out, *m) {
			out = append(out, *m)
		}
	}
	if d.Mountpoint != "" && !slices.Contains(out, d.Mountpoint) {
		out = append(out, d.Mountpoint)
	}
	return out
}

// Disk is one physical (or virtual) disk.
type Disk struct {
	Name      string `json:"name"` // sda, nvme0n1
	Path      string `json:"path"` // /dev/sda
	Size      int64  `json:"size"`
	Model     string `json:"model,omitempty"`
	Serial    string `json:"serial,omitempty"`
	WWN       string `json:"wwn,omitempty"`
	Vendor    string `json:"vendor,omitempty"`
	Rev       string `json:"rev,omitempty"`
	Tran      string `json:"tran,omitempty"` // sata, nvme, usb, ...
	Kind      string `json:"kind"`           // hdd, ssd, nvme, usb
	Removable bool   `json:"removable"`
	// System is set for the disk Debian runs from (/, /boot, swap, ...).
	// Procyon never formats it.
	System bool `json:"system"`
	// Busy explains why the disk can't be formatted right now (mounted,
	// part of LVM or RAID, ...). Empty means it can be.
	Busy       string      `json:"busy,omitempty"`
	Partitions []Partition `json:"partitions"`
	Smart      *Health     `json:"smart,omitempty"`
}

// Partition is a partition, or a filesystem written straight to the disk.
type Partition struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Size   int64  `json:"size"`
	FSType string `json:"fstype,omitempty"`
	Label  string `json:"label,omitempty"`
	UUID   string `json:"uuid,omitempty"`
	// Mounts includes mounts of anything stacked on the partition (LVM,
	// LUKS), so a partition holding the root LV shows "/".
	Mounts []string `json:"mounts"`
	// Holder names a stacked device (LVM volume, RAID, LUKS) if there is one.
	Holder string `json:"holder,omitempty"`
	Usage  *Usage `json:"usage,omitempty"`
	Pool   string `json:"pool,omitempty"` // pool member name (disk1, parity1)
}

// Usage is filesystem space in bytes.
type Usage struct {
	Size  uint64 `json:"size"`
	Used  uint64 `json:"used"`
	Avail uint64 `json:"avail"`
}

// systemMounts are mountpoints that make a disk the OS disk.
var systemMounts = []string{"/", "/boot", "/boot/efi", "/efi", "/usr", "/var", "/home", "/opt", "/srv", "[SWAP]"}

func isSystemMount(m string) bool {
	return slices.Contains(systemMounts, m) || strings.HasPrefix(m, "/var/") || strings.HasPrefix(m, "/usr/") || strings.HasPrefix(m, "/boot/")
}

// skipDisk filters out devices that aren't real disks.
func skipDisk(d blkDev) bool {
	if d.Type != "disk" {
		return true
	}
	for _, p := range []string{"zram", "ram", "loop", "fd"} {
		if strings.HasPrefix(d.Name, p) {
			return true
		}
	}
	return d.Size == 0
}

// collect returns the mountpoints of d and everything stacked on it, and
// the first stacked (non-partition) holder.
func collect(d blkDev) (mounts []string, holder string) {
	mounts = d.mounts()
	for _, c := range d.Children {
		m, h := collect(c)
		mounts = append(mounts, m...)
		if holder == "" {
			holder = c.Name
			if h != "" && c.Type == "part" {
				holder = h
			}
		}
	}
	return mounts, holder
}

func kind(d blkDev) string {
	switch {
	case d.Tran == "nvme" || strings.HasPrefix(d.Name, "nvme"):
		return "nvme"
	case d.Tran == "usb":
		return "usb"
	case bool(d.Rota):
		return "hdd"
	}
	return "ssd"
}

func trim(s string) string { return strings.TrimSpace(s) }

// ParseLsblk turns `lsblk -J -b -o ...` output into disks.
func ParseLsblk(b []byte) ([]Disk, error) {
	var out struct {
		Blockdevices []blkDev `json:"blockdevices"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		return nil, fmt.Errorf("reading lsblk output: %w", err)
	}
	disks := []Disk{}
	for _, d := range out.Blockdevices {
		if skipDisk(d) {
			continue
		}
		path := d.Path
		if path == "" {
			path = "/dev/" + d.Name
		}
		disk := Disk{
			Name: d.Name, Path: path, Size: int64(d.Size),
			Model: trim(d.Model), Serial: trim(d.Serial), WWN: trim(d.WWN), Vendor: trim(d.Vendor), Rev: trim(d.Rev),
			Tran: d.Tran, Kind: kind(d), Removable: bool(d.RM), Partitions: []Partition{},
		}
		var allMounts []string
		var stacked string
		addPart := func(p blkDev, self bool) {
			pp := Partition{Name: p.Name, Path: p.Path, Size: int64(p.Size), FSType: p.FSType, Label: trim(p.Label), UUID: p.UUID}
			if pp.Path == "" {
				pp.Path = "/dev/" + p.Name
			}
			if self {
				pp.Mounts = p.mounts()
			} else {
				pp.Mounts, pp.Holder = collect(p)
			}
			if pp.Mounts == nil {
				pp.Mounts = []string{}
			}
			if pp.Holder != "" && stacked == "" {
				stacked = pp.Holder
			}
			allMounts = append(allMounts, pp.Mounts...)
			disk.Partitions = append(disk.Partitions, pp)
		}
		if d.FSType != "" || len(d.mounts()) > 0 {
			addPart(d, true) // filesystem on the whole disk
		}
		for _, c := range d.Children {
			if c.Type == "part" {
				addPart(c, false)
				continue
			}
			// Whole-disk LVM/RAID/LUKS member.
			m, _ := collect(c)
			allMounts = append(allMounts, m...)
			if stacked == "" {
				stacked = c.Name
			}
		}
		for _, m := range allMounts {
			if isSystemMount(m) {
				disk.System = true
			}
		}
		switch {
		case disk.System:
			disk.Busy = "This is the system disk Debian runs from."
		case len(allMounts) > 0:
			disk.Busy = "Mounted at " + strings.Join(allMounts, ", ") + ". Unmount it first."
		case stacked != "":
			disk.Busy = "In use by " + stacked + " (LVM, RAID or encryption). Stop that first."
		}
		disks = append(disks, disk)
	}
	return disks, nil
}

// findDisk returns the disk with this name.
func findDisk(disks []Disk, name string) (Disk, bool) {
	i := slices.IndexFunc(disks, func(d Disk) bool { return d.Name == name })
	if i < 0 {
		return Disk{}, false
	}
	return disks[i], true
}

// findPartition returns a partition (and its disk) by name.
func findPartition(disks []Disk, name string) (Partition, Disk, bool) {
	for _, d := range disks {
		for _, p := range d.Partitions {
			if p.Name == name {
				return p, d, true
			}
		}
	}
	return Partition{}, Disk{}, false
}
