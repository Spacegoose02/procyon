package bundles

// owner is not available on Windows (Procyon runs on Linux; this keeps
// GOOS=windows go vet working).
func owner(string) (int, int, bool) { return 0, 0, false }

func defaultChown(string, int, int) error { return nil }
