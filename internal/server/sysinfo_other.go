//go:build !linux

package server

// Non-Linux builds exist only for UI development (e.g. on Windows); system
// stats are empty there.

func memInfo() map[string]uint64 { return map[string]uint64{} }
func loadAvg() string            { return "" }
func uptime() string             { return "" }

func disks(paths ...string) []any { return []any{} }
