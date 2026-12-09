package upgrade

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestWatchDev(t *testing.T) {
	called := false
	// Dev builds return at once without checking.
	Watch(context.Background(), "dev", filepath.Join(t.TempDir(), "u.json"), func(context.Context, string) (*Check, error) {
		called = true
		return nil, nil
	}, func(*Check) { called = true })
	if called {
		t.Fatal("dev build checked for updates")
	}
}

func TestWatchReportsOnce(t *testing.T) {
	watchDelay = 0
	defer func() { watchDelay = 2 * time.Minute }()
	state := filepath.Join(t.TempDir(), "notify", "update.json")
	check := func(context.Context, string) (*Check, error) {
		return &Check{Current: "v0.2.1", Latest: "v0.3.0", Available: true}, nil
	}
	found := 0
	run := func() {
		ctx, cancel := context.WithCancel(context.Background())
		Watch(ctx, "v0.2.1", state, check, func(c *Check) { found++; cancel() })
		if found == 0 {
			t.Fatal("not reported")
		}
	}
	run()
	// Second start: the same release is not reported again.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	Watch(ctx, "v0.2.1", state, check, func(*Check) { found++ })
	if found != 1 {
		t.Fatalf("reported %d times", found)
	}
}
