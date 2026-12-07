package shares

import "os"

// ownerName is unused on Windows (dev builds only; Samba runs on Linux).
func ownerName(os.FileInfo) string { return "" }
