//go:build linux

package monitor

import (
	"bufio"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// hostCounters reads cumulative counters from /proc. Rates come from the
// difference between two reads.
func hostCounters() counters {
	var c counters
	if b, err := os.ReadFile("/proc/stat"); err == nil {
		c.cpuBusy, c.cpuTotal = parseProcStat(string(b))
	}
	if b, err := os.ReadFile("/proc/meminfo"); err == nil {
		c.memTotal, c.memAvail = parseMeminfo(string(b))
	}
	if b, err := os.ReadFile("/proc/loadavg"); err == nil {
		if f := strings.Fields(string(b)); len(f) > 0 {
			c.load, _ = strconv.ParseFloat(f[0], 64)
		}
	}
	if b, err := os.ReadFile("/proc/net/dev"); err == nil {
		c.rx, c.tx = parseNetDev(string(b), physicalIface)
	}
	if b, err := os.ReadFile("/proc/diskstats"); err == nil {
		c.diskR, c.diskW = parseDiskstats(string(b), wholeDisk)
	}
	return c
}

// physicalIface keeps interfaces backed by a device (eth0, enp3s0, wlan0),
// so container and bridge traffic isn't counted twice. Bonds count too.
func physicalIface(name string) bool {
	if name == "lo" {
		return false
	}
	if _, err := os.Stat(filepath.Join("/sys/class/net", name, "device")); err == nil {
		return true
	}
	_, err := os.Stat(filepath.Join("/sys/class/net", name, "bonding"))
	return err == nil
}

// wholeDisk keeps real block devices (sda, nvme0n1, vda, mmcblk0), not
// partitions, loop devices, RAM disks or device-mapper volumes.
func wholeDisk(name string) bool {
	for _, p := range []string{"loop", "ram", "zram", "dm-", "md", "sr", "fd"} {
		if strings.HasPrefix(name, p) {
			return false
		}
	}
	_, err := os.Stat(filepath.Join("/sys/block", name, "device"))
	return err == nil
}

// realFS lists filesystem types that hold user data.
var realFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true, "zfs": true, "f2fs": true,
	"vfat": true, "exfat": true, "ntfs": true, "ntfs3": true, "fuseblk": true, "fuse.mergerfs": true,
	"fuse.shfs": true, "nfs": true, "nfs4": true, "cifs": true, "smb3": true, "bcachefs": true,
}

// diskUsage lists mounted filesystems that hold data, one entry per
// device, plus the given extra paths (e.g. the app data root).
func diskUsage(extra ...string) []Disk {
	var res []Disk
	seen := map[string]bool{}
	add := func(path, dev, fstype string) {
		var st syscall.Statfs_t
		if syscall.Statfs(path, &st) != nil || st.Blocks == 0 {
			return
		}
		// The filesystem id dedupes bind mounts and extra paths on a listed disk.
		key := strconv.FormatInt(int64(st.Fsid.X__val[0]), 10) + ":" + strconv.FormatInt(int64(st.Fsid.X__val[1]), 10)
		if seen[key] {
			return
		}
		seen[key] = true
		total := st.Blocks * uint64(st.Bsize)
		free := st.Bavail * uint64(st.Bsize)
		used := total - st.Bfree*uint64(st.Bsize)
		res = append(res, Disk{Path: path, Device: dev, FS: fstype, Total: total, Used: used, Free: free})
	}
	if f, err := os.Open("/proc/mounts"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			fl := strings.Fields(sc.Text())
			if len(fl) < 3 || !realFS[fl[2]] {
				continue
			}
			mp := strings.ReplaceAll(fl[1], `\040`, " ")
			if strings.HasPrefix(mp, "/boot") || strings.HasPrefix(mp, "/snap") || strings.HasPrefix(mp, "/var/lib/docker") {
				continue
			}
			add(mp, fl[0], fl[2])
		}
		f.Close()
	}
	for _, p := range extra {
		if a, err := filepath.Abs(p); err == nil {
			p = a
		}
		for p != "/" {
			if _, err := os.Stat(p); err == nil {
				break
			}
			p = filepath.Dir(p)
		}
		add(p, "", "")
	}
	sort.SliceStable(res, func(i, j int) bool { return res[i].Path < res[j].Path })
	return res
}
