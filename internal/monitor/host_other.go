//go:build !linux

package monitor

// Non-Linux builds exist for UI development only: host counters are empty.

func hostCounters() counters           { return counters{} }
func diskUsage(extra ...string) []Disk { return nil }
