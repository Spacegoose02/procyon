package updates

import "errors"

// freeBytes is unavailable on Windows (dev builds only; Procyon runs on Linux).
func freeBytes(string) (int64, error) { return 0, errors.New("not supported") }
