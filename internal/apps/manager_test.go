package apps

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestSlowInstallDoesNotBlockOthers installs one app whose image download
// hangs, and a second one meanwhile.
func TestSlowInstallDoesNotBlockOthers(t *testing.T) {
	dir := t.TempDir()
	gate := filepath.Join(dir, "gate")
	started := filepath.Join(dir, "started")
	// A docker that hangs on "up" for the project procyon-slow until the gate file exists.
	script := `#!/bin/sh
case "$*" in *procyon-slow*" up "*)
  : > "` + started + `"
  while [ ! -e "` + gate + `" ]; do sleep 0.02; done;;
esac
`
	bin := filepath.Join(dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	m := &Manager{Dir: filepath.Join(dir, "apps")}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	save := func(name string, create bool) chan error {
		ch := make(chan error, 1)
		go func() {
			_, err := m.Save(ctx, &App{Name: name, Image: "example/" + name + ":1"}, create)
			ch <- err
		}()
		return ch
	}
	slow := save("slow", true)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		select {
		case err := <-slow:
			t.Fatalf("the slow install ended early: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	select {
	case err := <-save("quick", true):
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the quick install waited for the slow one")
	}
	// Changes to the same app still take turns.
	again := save("slow", false)
	select {
	case err := <-again:
		t.Fatalf("an edit ran during the install of the same app: %v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if err := os.WriteFile(gate, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := <-slow; err != nil {
		t.Error(err)
	}
	if err := <-again; err != nil {
		t.Error(err)
	}
}
