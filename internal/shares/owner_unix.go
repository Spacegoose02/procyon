//go:build !windows

package shares

import (
	"os"
	"os/user"
	"strconv"
	"syscall"
)

// ownerName returns the account owning fi, or "" for root or unknown.
func ownerName(fi os.FileInfo) string {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return ""
	}
	u, err := user.LookupId(strconv.Itoa(int(st.Uid)))
	if err != nil {
		return ""
	}
	return u.Username
}
