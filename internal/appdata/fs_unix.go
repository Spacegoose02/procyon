//go:build !windows

package appdata

import (
	"os"
	"syscall"
)

// sameDevice reports whether path a and (the nearest existing parent of)
// path b are on the same filesystem, so a rename can move between them.
func sameDevice(a, b string) bool {
	var sa, sb syscall.Stat_t
	if syscall.Stat(a, &sa) != nil || syscall.Stat(existingParent(b), &sb) != nil {
		return false
	}
	return sa.Dev == sb.Dev
}

// freeBytes is the space free on the filesystem holding path.
func freeBytes(path string) int64 {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil {
		return 0
	}
	return int64(s.Bavail) * int64(s.Bsize)
}

// owner returns a file's owner.
func owner(fi os.FileInfo) (uid, gid int, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}
