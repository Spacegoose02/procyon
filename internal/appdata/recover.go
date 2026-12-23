package appdata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// journal is the step a tidy-up is working on, saved in running.json. If
// Procyon stops in the middle of it, Recover reads it at the next start and
// puts the apps back, or finishes the step when only starting them was left.
type journal struct {
	Target string `json:"target"`
	Step   Step   `json:"step"`
	// Prev are the apps' settings before the move.
	Prev map[string]*apps.App `json:"prev"`
	// Touched are the folders (From) whose move was started. Their To was
	// empty or missing before, so what is there now is ours.
	Touched []string `json:"touched,omitempty"`
	// Moved is set once every folder is moved and all settings are saved.
	Moved bool `json:"moved,omitempty"`
	// Undone is set once a rollback has put folders and settings back, so
	// only the apps have to be started.
	Undone bool `json:"undone,omitempty"`
}

// How long Recover waits for Docker and for disks to be mounted. Variables
// so tests can shorten them.
var (
	recoverRetry   = 5 * time.Second
	recoverTimeout = 5 * time.Minute
)

func (m *Module) journalFile() string { return filepath.Join(m.Dir, "running.json") }

func (m *Module) saveJournal(j *journal) error {
	if err := writeJSON(m.journalFile(), j); err != nil {
		return fmt.Errorf("saving progress: %w", err)
	}
	return nil
}

func (m *Module) clearJournal() { _ = os.Remove(m.journalFile()) }

func isRunning(state string) bool {
	switch state {
	case "running", "partial", "restarting", "paused":
		return true
	}
	return false
}

func exists(p string) bool {
	_, err := os.Lstat(p)
	return err == nil
}

// copyTmp is where a folder is copied to before it gets its final name.
func copyTmp(f Folder) string {
	return filepath.Join(filepath.Dir(f.To), ".procyon-copy-"+filepath.Base(f.To))
}

// putBack undoes moveFolder, also a half-done one. Only call it for a folder
// whose move was started: it deletes the copy at To.
func putBack(f Folder) error {
	if f.Mode != "move" {
		// Our copy; the original is untouched.
		return errors.Join(os.RemoveAll(copyTmp(f)), os.RemoveAll(f.To))
	}
	if !exists(f.To) || !emptyOrMissing(f.From) {
		return nil // it never moved
	}
	_ = os.Remove(f.From) // an empty folder in the way
	return os.Rename(f.To, f.From)
}

// Recover deals with a tidy-up that Procyon's last stop interrupted. It
// works in the background, and no new tidy-up can start meanwhile. Call it
// once, before anything can start one.
func (m *Module) Recover(ctx context.Context) {
	b, err := os.ReadFile(m.journalFile())
	if err != nil {
		return
	}
	var jr journal
	if json.Unmarshal(b, &jr) != nil || len(jr.Step.Apps) == 0 {
		m.clearJournal()
		return
	}
	st := jr.Step
	st.State, st.Detail = Working, "Procyon stopped during the move; cleaning up"
	job := &Job{Plan: Plan{Target: jr.Target, Steps: []Step{st}, Refs: []string{}}, Trigger: "restart", Started: time.Now()}
	m.mu.Lock()
	m.job = job
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		names := make([]string, len(st.Apps))
		for i, a := range st.Apps {
			names[i] = a.Name
		}
		who := strings.Join(names, ", ")
		if err := m.recover(ctx, &jr); err != nil {
			m.set(job, 0, Failed, err.Error())
			m.notify("err", who, "Procyon stopped while the App data tidy-up was moving "+who+", and cleaning up failed: "+err.Error())
		} else if jr.Moved {
			m.set(job, 0, Done, "")
			m.notify("info", who, "Procyon stopped during the App data tidy-up. "+who+" had been moved already and was started again.")
		} else {
			m.set(job, 0, Failed, "Procyon stopped during the move; everything was put back as it was")
			m.notify("warning", who, "Procyon stopped while the App data tidy-up was moving "+who+". Everything was put back as it was; run the tidy-up again.")
		}
		m.mu.Lock()
		job.Done, job.Finished = true, time.Now()
		m.mu.Unlock()
	}()
}

func (m *Module) recover(ctx context.Context, jr *journal) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	// The journal stays when this fails, so the next start tries again.
	if err := m.waitReady(ctx, jr); err != nil {
		return err
	}
	st := jr.Step
	running := map[string]bool{}
	for _, a := range st.Apps {
		running[a.Name] = isRunning(a.State)
	}
	var problems []string
	switch {
	case jr.Undone:
	case jr.Moved:
		m.addLeftovers(st)
	default:
		for _, a := range st.Apps {
			if !running[a.Name] {
				continue
			}
			if _, err := m.Apps.Action(ctx, a.Name, "stop"); err != nil && !errors.Is(err, apps.ErrNotFound) {
				return fmt.Errorf("stopping %s: %w", a.Name, err)
			}
		}
		for i := len(st.Folders) - 1; i >= 0; i-- {
			if f := st.Folders[i]; slices.Contains(jr.Touched, f.From) {
				if err := putBack(f); err != nil {
					// Don't start an app without its data.
					return fmt.Errorf("putting back %s: %w", f.From, err)
				}
			}
		}
		for _, a := range st.Apps {
			if def := jr.Prev[a.Name]; def != nil {
				if err := m.Apps.SaveDefinition(def); err != nil && !errors.Is(err, apps.ErrNotFound) {
					return fmt.Errorf("restoring %s's settings: %w", a.Name, err)
				}
			}
		}
		jr.Undone = true
		_ = m.saveJournal(jr)
	}
	// Whatever comes of it, this was the last step: from now on the user may
	// change these apps, and a later start must not undo that.
	m.bringBack(ctx, st, running, &problems)
	m.clearJournal()
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// waitReady waits until Docker answers and every folder is where it should
// be. After a power cut a disk or the pool can be mounted later than Procyon
// starts, and an app started before that would begin with empty folders.
func (m *Module) waitReady(ctx context.Context, jr *journal) error {
	ctx, cancel := context.WithTimeout(ctx, recoverTimeout)
	defer cancel()
	for {
		_, err := m.docker(ctx, "version", "--format", "{{.Server.Version}}")
		if err != nil {
			err = fmt.Errorf("Docker isn't running: %w", err)
		}
		for _, f := range jr.Step.Folders {
			there := exists(f.From) || !jr.Undone && f.Mode == "move" && slices.Contains(jr.Touched, f.From) && exists(f.To)
			if jr.Moved {
				there = exists(f.To)
			}
			if !there && err == nil {
				err = fmt.Errorf("%s isn't there; is its disk mounted? Restart Procyon once it is", f.From)
				if jr.Moved {
					err = fmt.Errorf("%s isn't there; is its disk mounted? Restart Procyon once it is", f.To)
				}
			}
		}
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(recoverRetry):
		}
	}
}
