package backups

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// inflight is a running backup or restore as saved in running.json. The file
// is what's left of a run when Procyon restarts, is upgraded or loses power
// in the middle of it.
type inflight struct {
	ID       string    `json:"id"`
	Kind     string    `json:"kind"` // backup, restore
	Name     string    `json:"name"` // of the job, or the repository
	Job      string    `json:"job,omitempty"`
	Trigger  string    `json:"trigger,omitempty"`
	Start    time.Time `json:"start"`
	Snapshot string    `json:"snapshot,omitempty"`
	// Stopped are the apps this run stopped and will start again.
	Stopped []string `json:"stopped,omitempty"`
	// Reported is set once the interrupted run is in the history. The entry
	// then only stays until its apps are up.
	Reported bool `json:"reported,omitempty"`
}

// How long Recover keeps trying to start an app: after a power cut Docker
// can take a while to come up. Variables so tests can shorten them.
var (
	recoverRetry   = 10 * time.Second
	recoverTimeout = 5 * time.Minute
)

func (m *Module) runningFile() string { return filepath.Join(m.Dir, "backups", "running.json") }

// saveInflight writes running.json, or removes it when nothing runs. Call it
// with runMu held. A failed write must not stop a backup, so it's ignored.
func (m *Module) saveInflight() {
	if len(m.inflight) == 0 {
		_ = os.Remove(m.runningFile())
		return
	}
	if err := os.MkdirAll(filepath.Dir(m.runningFile()), 0o700); err != nil {
		return
	}
	b, _ := json.MarshalIndent(m.inflight, "", "  ")
	tmp := m.runningFile() + ".tmp"
	if os.WriteFile(tmp, b, 0o600) == nil {
		_ = os.Rename(tmp, m.runningFile())
	}
}

// track saves a run that is starting and returns its ID.
func (m *Module) track(r inflight) string {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	r.ID = newID()
	m.inflight = append(m.inflight, r)
	m.saveInflight()
	return r.ID
}

func (m *Module) updateInflight(id string, f func(*inflight)) {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	if i := slices.IndexFunc(m.inflight, func(r inflight) bool { return r.ID == id }); i >= 0 {
		f(&m.inflight[i])
		m.saveInflight()
	}
}

func (m *Module) trackStopped(id, app string) {
	m.updateInflight(id, func(r *inflight) { r.Stopped = append(r.Stopped, app) })
}

func (m *Module) untrack(id string) {
	m.runMu.Lock()
	defer m.runMu.Unlock()
	m.inflight = slices.DeleteFunc(m.inflight, func(r inflight) bool { return r.ID == id })
	m.saveInflight()
}

// Recover cleans up after runs that Procyon's last stop interrupted: each
// goes into its job's history and the event log as failed, and the apps it
// had stopped are started again in the background. Call it once, before
// anything can start a backup.
func (m *Module) Recover(ctx context.Context) {
	b, err := os.ReadFile(m.runningFile())
	if err != nil {
		return
	}
	var left []inflight
	if json.Unmarshal(b, &left) != nil || len(left) == 0 {
		_ = os.Remove(m.runningFile())
		return
	}
	m.runMu.Lock()
	m.inflight = slices.Clone(left)
	m.runMu.Unlock()
	for _, r := range left {
		if r.Reported {
			continue
		}
		run := Run{Kind: r.Kind, Trigger: r.Trigger, Start: r.Start, End: m.now(), Status: "failed", Snapshot: r.Snapshot,
			Error: "Procyon stopped while this backup was running, so it didn't finish"}
		if r.Kind == "restore" {
			run.Error = "Procyon stopped while this restore was running, so some files may be missing. Run the restore again"
		}
		if r.Job != "" {
			m.record(r.Job, run)
		}
		m.logRun(r.Name, run)
		m.updateInflight(r.ID, func(r *inflight) { r.Reported = true })
	}
	done := make(chan struct{})
	m.recovered = done
	go func() {
		defer close(done)
		for _, r := range left {
			var failed []string
			for _, app := range r.Stopped {
				if err := m.startAgain(ctx, app); err != nil {
					failed = append(failed, app)
				}
			}
			if ctx.Err() != nil {
				return // shutting down: the next start tries again
			}
			if len(failed) > 0 && m.Events != nil {
				m.Events.Notify("err", "backup", r.Name, "Couldn't start "+strings.Join(failed, ", ")+
					" again after an interrupted "+r.Kind+". Start it from the dashboard")
			}
			m.untrack(r.ID)
		}
	}()
}

// startAgain starts an app, retrying while Docker isn't ready yet. An app
// that was removed meanwhile is fine.
func (m *Module) startAgain(ctx context.Context, app string) error {
	if m.Apps == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, recoverTimeout)
	defer cancel()
	for {
		_, err := m.Apps.Action(ctx, app, "start")
		if err == nil || errors.Is(err, apps.ErrNotFound) {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(recoverRetry):
		}
	}
}
