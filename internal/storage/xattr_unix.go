//go:build !windows

package storage

import "syscall"

// setXattr sets an extended attribute; mergerfs reads runtime settings from
// xattrs on its .mergerfs control file.
func setXattr(path, name, value string) error {
	return syscall.Setxattr(path, name, []byte(value), 0)
}
