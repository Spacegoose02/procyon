package appdata

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// dyingApps ends the tidy-up's goroutine right after one call, as if
// Procyon was killed there.
type dyingApps struct {
	*fakeApps
	dieAt string
}

func (d *dyingApps) last() {
	d.mu.Lock()
	hit := d.calls[len(d.calls)-1] == d.dieAt
	d.mu.Unlock()
	if hit {
		runtime.Goexit()
	}
}

func (d *dyingApps) Action(ctx context.Context, name, action string) (string, error) {
	defer d.last()
	return d.fakeApps.Action(ctx, name, action)
}

func (d *dyingApps) SaveDefinition(a *apps.App) error {
	defer d.last()
	return d.fakeApps.SaveDefinition(a)
}

// restart returns a new module on the same state, as after a restart.
func (e *env) restart() {
	m := New(e.data, e.fa)
	m.Known, m.Root, m.SetRoot, m.Healthy, m.Docker = e.m.Known, e.m.Root, e.m.SetRoot, e.m.Healthy, func(context.Context, ...string) (string, error) { return "", nil }
	e.m = m
	e.fa.calls = nil
}

// tidyAndDie moves db and web (one step, they share a folder) and dies at
// the given call. idle is stopped, and must stay so.
func tidyAndDie(t *testing.T, mode, dieAt string) *env {
	t.Helper()
	e := setup(t)
	e.add(t, "db", "running", e.src+"/db")
	e.add(t, "idle", "exited", e.src+"/shared")
	e.add(t, "web", "running", e.src+"/shared", e.src+"/db")
	e.m.Apps = &dyingApps{e.fa, dieAt}
	if dieAt == "cp" {
		e.m.Exec = func(_ context.Context, _ string, args ...string) (string, error) {
			_ = os.MkdirAll(args[len(args)-1], 0o755) // half a copy
			runtime.Goexit()
			return "", nil
		}
	}
	p, err := e.m.Plan(context.Background(), "")
	if err != nil || len(p.Steps) != 1 {
		t.Fatalf("plan %+v %v", p, err)
	}
	for i := range p.Steps[0].Folders {
		p.Steps[0].Folders[i].Mode = mode
	}
	done := make(chan struct{})
	go func() { defer close(done); e.m.run(&Job{Plan: *p}) }()
	<-done
	if !exists(e.m.journalFile()) {
		t.Fatalf("died at %s without a journal; calls %v", dieAt, e.fa.calls)
	}
	return e
}

func TestRecoverInterruptedTidy(t *testing.T) {
	for _, tc := range []struct {
		mode, dieAt string
		moved       bool // the step was finished instead of undone
	}{
		{"move", "stop db", false},
		{"move", "stop web", false},
		{"move", "save db", false}, // all folders moved, one app's settings changed
		{"move", "start db", true},
		{"move", "start web", true},
		{"copy", "stop web", false},
		{"copy", "cp", false},
		{"copy", "save idle", false},
		{"copy", "start db", true},
	} {
		t.Run(tc.mode+" "+tc.dieAt, func(t *testing.T) {
			e := tidyAndDie(t, tc.mode, tc.dieAt)
			e.restart()
			e.m.Recover(context.Background())
			e.m.wg.Wait()
			at, gone := e.src, e.dst
			if tc.moved {
				at, gone = e.dst, e.src
			}
			for _, n := range []string{"db", "shared"} {
				if _, err := os.Stat(filepath.Join(at, n, "data.txt")); err != nil {
					t.Errorf("data of %s: %v", n, err)
				}
				if exists(filepath.Join(gone, n)) != (tc.moved && tc.mode == "copy") {
					t.Errorf("%s/%s: exists = %v", gone, n, exists(filepath.Join(gone, n)))
				}
			}
			for _, n := range []string{"db", "idle", "web"} {
				if h := e.fa.defs[n].Volumes[0].Host; !strings.HasPrefix(h, at+"/") {
					t.Errorf("%s uses %s, want it in %s", n, h, at)
				}
			}
			for _, c := range []string{"start db", "start web", "compose idle up --no-start"} {
				if !slices.Contains(e.fa.calls, c) {
					t.Errorf("no %q in %v", c, e.fa.calls)
				}
			}
			if slices.Contains(e.fa.calls, "start idle") {
				t.Error("started an app the user had stopped")
			}
			if es, _ := filepath.Glob(e.dst + "/.procyon-copy-*"); len(es) > 0 {
				t.Errorf("left %v", es)
			}
			if got := len(e.m.leftovers()); got != map[bool]int{true: 2}[tc.moved && tc.mode == "copy"] {
				t.Errorf("%d leftovers", got)
			}
			if exists(e.m.journalFile()) {
				t.Error("the journal is still there")
			}
		})
	}
}

// A folder that was in the way before the move isn't Procyon's to delete.
func TestRecoverKeepsForeignFolder(t *testing.T) {
	e := tidyAndDie(t, "copy", "stop web")
	_ = os.MkdirAll(e.dst+"/shared", 0o755)
	_ = os.WriteFile(e.dst+"/shared/mine", nil, 0o644)
	e.restart()
	e.m.Recover(context.Background())
	e.m.wg.Wait()
	if !exists(e.dst + "/shared/mine") {
		t.Fatal("deleted a folder the tidy-up didn't make")
	}
}

// With the disk not mounted, the app must not start on empty folders.
func TestRecoverWaitsForDisk(t *testing.T) {
	defer func(r, d time.Duration) { recoverRetry, recoverTimeout = r, d }(recoverRetry, recoverTimeout)
	recoverRetry, recoverTimeout = time.Millisecond, 20*time.Millisecond
	e := tidyAndDie(t, "move", "start db")
	if err := os.Rename(e.dst, e.dst+".off"); err != nil {
		t.Fatal(err)
	}
	e.restart()
	e.m.Recover(context.Background())
	e.m.wg.Wait()
	if len(e.fa.calls) != 0 || !strings.Contains(e.m.Current().Steps[0].Detail, "is its disk mounted") {
		t.Fatalf("calls %v, %+v", e.fa.calls, e.m.Current().Steps)
	}
	if err := os.Rename(e.dst+".off", e.dst); err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Begin(context.Background(), "", "test"); err == nil || errors.Is(err, ErrBusy) {
		t.Errorf("a new tidy-up over an unfinished one: %v", err)
	}
	e.restart()
	e.m.Recover(context.Background())
	e.m.wg.Wait()
	if !slices.Contains(e.fa.calls, "start db") {
		t.Errorf("calls %v", e.fa.calls)
	}
}

func TestNoTidyDuringRecovery(t *testing.T) {
	e := tidyAndDie(t, "move", "stop db")
	e.restart()
	gate := make(chan struct{})
	e.m.Docker = func(context.Context, ...string) (string, error) { <-gate; return "", nil }
	e.m.Recover(context.Background())
	if _, err := e.m.Begin(context.Background(), "", "test"); !errors.Is(err, ErrBusy) {
		t.Errorf("Begin = %v, want ErrBusy", err)
	}
	close(gate)
	e.m.Wait()
}
