package storage

import (
	"context"
	"strings"
	"testing"
)

type eventRec struct{ got []string }

func (e *eventRec) Notify(level, kind, subject, text string) {
	e.got = append(e.got, level+" "+kind+" "+subject+": "+text)
}

func TestCheckHealth(t *testing.T) {
	sdaFixture := "smart-ata.json"
	m := newTestModule(t, &fakeSystem{})
	m.Dir = t.TempDir()
	lsblk := read(t, "lsblk.json")
	m.Run = func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		switch name {
		case "lsblk":
			return lsblk, nil
		case "smartctl":
			if args[len(args)-1] == "/dev/sda" {
				return read(t, sdaFixture), nil
			}
			return read(t, "smart-standby.json"), nil
		}
		return nil, nil
	}
	ev := &eventRec{}
	m.Events = ev
	check := func() []string {
		ev.got = nil
		m.cmu.Lock()
		m.health = nil // skip the one-minute cache
		m.cmu.Unlock()
		m.checkHealth(context.Background())
		return ev.got
	}
	if got := check(); len(got) != 0 {
		t.Fatalf("healthy disks reported: %q", got)
	}
	sdaFixture = "smart-ata-bad.json"
	got := check()
	if len(got) != 1 || !strings.HasPrefix(got[0], "warn storage /dev/sda: Disk /dev/sda (ST16000NM001J-2TW113) has S.M.A.R.T. warnings: ") {
		t.Fatalf("worse: %q", got)
	}
	if got := check(); len(got) != 0 {
		t.Fatalf("reported twice: %q", got)
	}
	// A restart doesn't report it again (state is saved).
	if got := check(); len(got) != 0 {
		t.Fatalf("after reload: %q", got)
	}
	sdaFixture = "smart-ata.json"
	if got := check(); len(got) != 1 || !strings.HasPrefix(got[0], "info storage /dev/sda: ") {
		t.Fatalf("recovered: %q", got)
	}
}

func TestLogRun(t *testing.T) {
	ev := &eventRec{}
	m := &Module{Events: ev}
	m.logRun(ParityRun{Kind: "sync", Summary: "exit status 1"})
	m.logRun(ParityRun{Kind: "move", OK: true, Summary: "Moved 3 files"})
	m.logRun(ParityRun{Kind: "sync", Skipped: true, Summary: "Too many deletions"})
	want := []string{"err storage parity: Parity sync failed: exit status 1", "info storage mover: Mover finished: Moved 3 files",
		"warn storage parity: Parity sync skipped. Too many deletions"}
	if strings.Join(ev.got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %q", ev.got)
	}
}
