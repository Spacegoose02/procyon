package updates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/upgrade"
)

func TestCheckSystem(t *testing.T) {
	var ran []string
	out, fail := `NOTE: This is only a simulation!
Inst zlib1g [1:1.2.13-1] (1:1.2.13-2 Debian:12.9/stable [amd64])
Inst libc6 [2.36-9] (2.36-10 Debian:12.9/stable, Debian-Security:12/stable-security [amd64]) []
Inst linux-image-6.1.0-30-amd64 (6.1.124-1 Debian-Security:12/stable-security [amd64])
Conf zlib1g (1:1.2.13-2 Debian:12.9/stable [amd64])
`, error(nil)
	m := &Module{Host: func(_ context.Context, name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return out, fail
	}, Self: func(context.Context) (*upgrade.Check, error) {
		return &upgrade.Check{Current: "v1.0.0", Latest: "v1.1.0", Available: true, Notes: "long"}, nil
	}, AptLists: t.TempDir()}
	s := m.CheckSystem(context.Background())
	want := []Package{{"libc6", "2.36-9", "2.36-10", true}, {"linux-image-6.1.0-30-amd64", "", "6.1.124-1", true}, {"zlib1g", "1:1.2.13-1", "1:1.2.13-2", false}}
	if s.Count != 3 || s.Security != 2 || !slices.Equal(s.Packages, want) || s.ListsUpdated == nil {
		t.Errorf("got %+v", s)
	}
	if s.Procyon == nil || !s.Procyon.Available || s.Procyon.Notes != "" {
		t.Errorf("procyon %+v", s.Procyon)
	}
	if len(ran) != 1 || !strings.HasPrefix(ran[0], "apt-get -s ") {
		t.Errorf("a check must only simulate: %v", ran)
	}
	fail = errors.New("exit status 100")
	m.Self = func(context.Context) (*upgrade.Check, error) { return nil, errors.New("offline") }
	if s = m.CheckSystem(context.Background()); s.PackagesError == "" || s.ProcyonError != "offline" || s.Packages == nil {
		t.Errorf("failures aren't reported: %+v", s)
	}
}

func TestRefreshLists(t *testing.T) {
	now := time.Now()
	var ran []string
	m := &Module{Now: func() time.Time { return now }, AptLists: filepath.Join(t.TempDir(), "lists"), Host: func(_ context.Context, name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return "", nil
	}}
	m.refreshLists(context.Background()) // not a Debian server
	if err := os.Mkdir(m.AptLists, 0o755); err != nil {
		t.Fatal(err)
	}
	m.refreshLists(context.Background()) // fresh
	if len(ran) != 0 {
		t.Fatalf("ran %v", ran)
	}
	now = now.Add(25 * time.Hour)
	m.refreshLists(context.Background())
	m.refreshLists(context.Background()) // no second try on the same day
	if len(ran) != 1 || ran[0] != "apt-get update -q" {
		t.Errorf("ran %v", ran)
	}
}
