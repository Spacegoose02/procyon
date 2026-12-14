package appdata

import "os"

func sameDevice(a, b string) bool                  { return false }
func freeBytes(path string) int64                  { return 0 }
func owner(fi os.FileInfo) (uid, gid int, ok bool) { return 0, 0, false }
