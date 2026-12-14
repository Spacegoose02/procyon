//go:build !windows

package netmounts

import "syscall"

func usage(path string) *Usage {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil || s.Blocks == 0 {
		return nil
	}
	bs := uint64(s.Bsize)
	size := s.Blocks * bs
	return &Usage{Size: size, Used: size - s.Bfree*bs, Avail: s.Bavail * bs}
}
