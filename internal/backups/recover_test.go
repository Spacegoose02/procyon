package backups

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// flakyApps fails the first starts, like Docker while it's still coming up.
type flakyApps struct {
	fakeApps
	failStarts int
	err        error
}

func (f *flakyApps) Action(ctx context.Context, name, action string) (string, error) {
	_, _ = f.fakeApps.Action(ctx, name, action)
	f.mu.Lock()
	defer f.mu.Unlock()
	if action == "start" && f.failStarts > 0 {
		f.failStarts--
		return "", f.err
	}
	return "", nil
}

func seedJob(t *testing.T, dir string) {
	t.Helper()
	m := New(dir, nil)
	must(t, m.save(State{Jobs: []Job{{ID: "aaaaaaaa", Name: "Nightly", Repository: "bbbbbbbb", Apps: []string{"db"}}}}))
}

func waitRecovered(t *testing.T, m *Module) {
	t.Helper()
	select {
	case <-m.recovered:
	case <-time.After(10 * time.Second):
		t.Fatal("recovery didn't finish")
	}
}

func TestRecoverInterruptedBackup(t *testing.T) {
	defer func(d time.Duration) { recoverRetry = d }(recoverRetry)
	recoverRetry = time.Millisecond
	dir := t.TempDir()
	seedJob(t, dir)

	// Procyon dies after it stopped db.
	old := New(dir, &fakeApps{})
	id := old.track(inflight{Kind: "backup", Name: "Nightly", Job: "aaaaaaaa", Trigger: "schedule", Start: time.Now()})
	old.stopApps(context.Background(), id, []string{"db", "idle"}, io.Discard)
	if fi, err := os.Stat(old.runningFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("running.json: %v %v", fi, err)
	}

	fa := &flakyApps{failStarts: 2, err: errors.New("cannot connect to the Docker daemon")}
	ev := &eventRec{}
	m := New(dir, fa)
	m.Events = ev
	m.Recover(context.Background())
	waitRecovered(t, m)
	if want := []string{"start db", "start db", "start db"}; !slices.Equal(fa.calls, want) {
		t.Errorf("calls = %v, want %v", fa.calls, want)
	}
	st, _ := m.load()
	if h := st.Jobs[0].History; len(h) != 1 || h[0].Status != "failed" || h[0].Trigger != "schedule" || !strings.Contains(h[0].Error, "Procyon stopped") {
		t.Errorf("history = %+v", h)
	}
	if len(ev.got) != 1 || !strings.HasPrefix(ev.got[0], "err backup Nightly") {
		t.Errorf("events = %v", ev.got)
	}
	if _, err := os.Stat(m.runningFile()); !errors.Is(err, os.ErrNotExist) {
		t.Error("running.json is still there")
	}
	// Nothing to do the next time.
	m = New(dir, fa)
	m.Recover(context.Background())
	if m.recovered != nil {
		t.Error("recovered twice")
	}
}

// Stopping again before the apps are up keeps the entry, without a second
// history item.
func TestRecoverInterruptedAgain(t *testing.T) {
	defer func(d time.Duration) { recoverRetry = d }(recoverRetry)
	recoverRetry = time.Millisecond
	dir := t.TempDir()
	seedJob(t, dir)
	old := New(dir, &fakeApps{})
	id := old.track(inflight{Kind: "restore", Name: "Nightly", Job: "aaaaaaaa", Start: time.Now()})
	old.trackStopped(id, "db")

	ctx, cancel := context.WithCancel(context.Background())
	m := New(dir, &flakyApps{failStarts: 1 << 30, err: errors.New("no docker")})
	m.Recover(ctx)
	cancel()
	waitRecovered(t, m)

	fa := &fakeApps{}
	m = New(dir, fa)
	m.Recover(context.Background())
	waitRecovered(t, m)
	if !slices.Equal(fa.calls, []string{"start db"}) {
		t.Errorf("calls = %v", fa.calls)
	}
	st, _ := m.load()
	if h := st.Jobs[0].History; len(h) != 1 || h[0].Kind != "restore" || !strings.Contains(h[0].Error, "Run the restore again") {
		t.Errorf("history = %+v", h)
	}
}

func TestRecoverGivesUp(t *testing.T) {
	defer func(r, d time.Duration) { recoverRetry, recoverTimeout = r, d }(recoverRetry, recoverTimeout)
	recoverRetry, recoverTimeout = time.Millisecond, 20*time.Millisecond
	dir := t.TempDir()
	old := New(dir, &fakeApps{})
	old.trackStopped(old.track(inflight{Kind: "backup", Name: "Nightly"}), "db")
	ev := &eventRec{}
	m := New(dir, &flakyApps{failStarts: 1 << 30, err: errors.New("no such image")})
	m.Events = ev
	m.Recover(context.Background())
	waitRecovered(t, m)
	if len(ev.got) != 2 || !strings.Contains(ev.got[1], "Couldn't start db") {
		t.Errorf("events = %v", ev.got)
	}

	// A removed app isn't an error.
	old = New(dir, &fakeApps{})
	old.trackStopped(old.track(inflight{Kind: "backup", Name: "Nightly"}), "gone")
	ev = &eventRec{}
	m = New(dir, &flakyApps{failStarts: 1, err: apps.ErrNotFound})
	m.Events = ev
	m.Recover(context.Background())
	waitRecovered(t, m)
	if len(ev.got) != 1 {
		t.Errorf("events = %v", ev.got)
	}
	// Nor is a damaged file.
	must(t, os.WriteFile(filepath.Join(dir, "backups", "running.json"), []byte("{oops"), 0o600))
	m = New(dir, nil)
	m.Recover(context.Background())
	if m.recovered != nil {
		t.Error("recovered from a damaged file")
	}
}

// A new backup waits for the apps, or it would take them for stopped on purpose.
func TestStopAppsWaitsForRecovery(t *testing.T) {
	fa := &fakeApps{}
	m := New(t.TempDir(), fa)
	ch := make(chan struct{})
	m.recovered = ch
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m.stopApps(ctx, "x", []string{"db"}, io.Discard)
	if len(fa.calls) != 0 {
		t.Errorf("stopped before recovery finished: %v", fa.calls)
	}
	close(ch)
	m.stopApps(context.Background(), "x", []string{"db"}, io.Discard)()
	if !slices.Equal(fa.calls, []string{"stop db", "start db"}) {
		t.Errorf("calls = %v", fa.calls)
	}
}
