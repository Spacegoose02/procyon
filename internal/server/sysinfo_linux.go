//go:build linux

package server

import (
	"os"
	"strings"
	"syscall"
	"time"
)

func memInfo() map[string]uint64 {
	b, err := os.ReadFile("/proc/meminfo")
	res := map[string]uint64{}
	if err != nil {
		return res
	}
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		var v uint64
		for _, c := range f[1] {
			v = v*10 + uint64(c-'0')
		}
		switch f[0] {
		case "MemTotal:":
			res["total"] = v * 1024
		case "MemAvailable:":
			res["available"] = v * 1024
		}
	}
	return res
}

func loadAvg() string {
	b, _ := os.ReadFile("/proc/loadavg")
	f := strings.Fields(string(b))
	if len(f) < 3 {
		return ""
	}
	return strings.Join(f[:3], " ")
}

func uptime() string {
	b, _ := os.ReadFile("/proc/uptime")
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return ""
	}
	d, err := time.ParseDuration(strings.SplitN(f[0], ".", 2)[0] + "s")
	if err != nil {
		return ""
	}
	return (d.Truncate(time.Minute)).String()
}

// disks reports usage for each path, skipping paths on a filesystem that was
// already listed (e.g. appdata on the OS disk).
func disks(paths ...string) []any {
	seen := map[[2]int32]bool{}
	var res []any
	for _, p := range paths {
		d, fsid := diskUsage(p)
		if seen[fsid] {
			continue
		}
		seen[fsid] = true
		res = append(res, d)
	}
	return res
}

func diskUsage(path string) (map[string]any, [2]int32) {
	var st syscall.Statfs_t
	p := path
	// Walk up to an existing parent so a not-yet-created appdata folder still reports.
	for {
		if err := syscall.Statfs(p, &st); err == nil || p == "/" {
			break
		}
		p = p[:max(strings.LastIndex(p, "/"), 1)]
	}
	total := st.Blocks * uint64(st.Bsize)
	free := st.Bavail * uint64(st.Bsize)
	return map[string]any{"path": path, "total": total, "free": free}, st.Fsid.X__val
}
