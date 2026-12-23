package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// EventLog receives events. monitor.Module implements it, and every event
// in its log can go out as a notification.
type EventLog interface {
	Notify(level, kind, subject, text string)
}

// HealthInterval is how often disk health is checked for changes.
const HealthInterval = 30 * time.Minute

var healthRank = map[string]int{"ok": 0, "warning": 1, "failing": 2}

// seenHealth is what was last reported for a disk, saved in
// <Dir>/storage-health.json so a restart doesn't report it again.
type seenHealth struct {
	Status   string `json:"status"`
	Warnings string `json:"warnings,omitempty"`
}

func (m *Module) healthFile() string { return filepath.Join(m.Dir, "storage-health.json") }

// checkHealth logs an event when a disk's S.M.A.R.T. health gets worse
// (ok -> warning -> failing, or more warnings such as a growing count of
// reallocated sectors) or recovers. Spun-down disks are not woken, and
// unknown or standby readings change nothing.
func (m *Module) checkHealth(ctx context.Context) {
	if m.Events == nil || !m.has("smartctl") {
		return
	}
	ov, err := m.Disks(ctx)
	if err != nil {
		return
	}
	seen := map[string]seenHealth{}
	if b, err := os.ReadFile(m.healthFile()); err == nil {
		_ = json.Unmarshal(b, &seen)
	}
	changed := false
	for _, d := range ov.Disks {
		if d.Smart == nil {
			continue
		}
		rank, known := healthRank[d.Smart.Status]
		if !known {
			continue
		}
		key := d.Serial
		if key == "" {
			key = d.Path
		}
		name := d.Path
		if d.Model != "" {
			name += " (" + d.Model + ")"
		}
		now := seenHealth{Status: d.Smart.Status, Warnings: strings.Join(d.Smart.Warnings, ", ")}
		old, had := seen[key]
		if had && old == now {
			continue
		}
		seen[key] = now
		changed = true
		oldRank := 0
		if had {
			oldRank = healthRank[old.Status]
		}
		switch {
		case rank == 2 && (oldRank < 2 || now.Warnings != old.Warnings):
			m.Events.Notify("err", "storage", d.Path, "Disk "+name+" is failing S.M.A.R.T. checks: "+orNone(now.Warnings)+". Back up its data and replace it.")
		case rank == 1 && (oldRank < 1 || now.Warnings != old.Warnings):
			m.Events.Notify("warn", "storage", d.Path, "Disk "+name+" has S.M.A.R.T. warnings: "+orNone(now.Warnings))
		case rank == 0 && had && oldRank > 0:
			m.Events.Notify("info", "storage", d.Path, "Disk "+name+" passes its S.M.A.R.T. checks again")
		}
	}
	if changed {
		if b, err := json.Marshal(seen); err == nil {
			_ = os.WriteFile(m.healthFile(), b, 0o644)
		}
	}
}

func orNone(s string) string {
	if s == "" {
		return "the disk reports itself as failing"
	}
	return s
}

// logRun logs a finished parity or mover run.
func (m *Module) logRun(run ParityRun) {
	if m.Events == nil {
		return
	}
	what := map[string]string{"sync": "Parity sync", "scrub": "Parity check (scrub)", "move": "Mover", "rebuild": "Rebuild of " + run.Disk}[run.Kind]
	if what == "" {
		what = run.Kind
	}
	subject := "parity"
	if run.Kind == "move" {
		subject = "mover"
	}
	if run.Kind == "rebuild" {
		subject = "rebuild"
	}
	switch {
	case run.Skipped:
		m.Events.Notify("warn", "storage", subject, what+" skipped. "+run.Summary)
	case !run.OK:
		m.Events.Notify("err", "storage", subject, what+" failed: "+run.Summary)
	default:
		m.Events.Notify("info", "storage", subject, what+" finished: "+run.Summary)
	}
}
