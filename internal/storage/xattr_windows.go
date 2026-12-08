package storage

import "errors"

// setXattr is unavailable on Windows (dev builds only; the pool is Linux-only).
func setXattr(string, string, string) error { return errors.New("not supported on Windows") }
