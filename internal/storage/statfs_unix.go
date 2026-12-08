//go:build !windows

package storage

import "syscall"

// usage reads free space with statfs.
func usage(path string) *Usage {
	var s syscall.Statfs_t
	if err := syscall.Statfs(path, &s); err != nil || s.Blocks == 0 {
		return nil
	}
	bs := uint64(s.Bsize)
	size := s.Blocks * bs
	free := s.Bfree * bs
	return &Usage{Size: size, Used: size - free, Avail: s.Bavail * bs}
}
