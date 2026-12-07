//go:build windows

package files

import "io/fs"

// Windows has no uid/gid; the Windows dev build shows no owners and
// chown calls fail with the OS error.
func ownerOf(fs.FileInfo) (int, int, bool) { return 0, 0, false }

func devOf(fs.FileInfo) uint64 { return 0 }
