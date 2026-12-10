//go:build !windows

package bundles

import (
	"os"
	"syscall"
)

// owner returns a folder's owner and group IDs.
func owner(path string) (uid, gid int, ok bool) {
	fi, err := os.Stat(path)
	if err != nil {
		return 0, 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

func defaultChown(path string, uid, gid int) error { return os.Lchown(path, uid, gid) }
