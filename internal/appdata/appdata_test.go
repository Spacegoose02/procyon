package appdata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

type fakeApps struct {
	mu    sync.Mutex
	defs  map[string]*apps.App
	state map[string]string
	calls []string
	fail  map[string]bool // action+" "+name fails
}

func (f *fakeApps) List(context.Context) ([]apps.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var res []apps.Status
	for _, n := range slices.Sorted(func(yield func(string) bool) {
		for k := range f.defs {
			if !yield(k) {
				return
			}
		}
	}) {
		res = append(res, apps.Status{App: *f.defs[n], State: f.state[n]})
	}
	return res, nil
}

func (f *fakeApps) Get(name string) (*apps.App, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	a, ok := f.defs[name]
	if !ok {
		return nil, apps.ErrNotFound
	}
	c := *a
	c.Volumes = append([]apps.Volume(nil), a.Volumes...)
	return &c, nil
}

func (f *fakeApps) SaveDefinition(a *apps.App) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "save "+a.Name)
	c := *a
	f.defs[a.Name] = &c
	return nil
}

func (f *fakeApps) Action(_ context.Context, name, action string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, action+" "+name)
	if f.fail[action+" "+name] {
		return "Error: boom", errors.New("exit status 1")
	}
	return "", nil
}

func (f *fakeApps) Compose(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "compose "+name+" "+strings.Join(args, " "))
	return "", nil
}

type env struct {
	m              *Module
	fa             *fakeApps
	src, dst, data string
	root           string
}

func setup(t *testing.T) *env {
	t.Helper()
	base := t.TempDir()
	e := &env{src: filepath.Join(base, "DATA", "AppData"), dst: filepath.Join(base, "srv", "appdata"), data: filepath.Join(base, "state")}
	for _, d := range []string{e.src, e.dst, e.data} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	e.root = e.dst
	e.fa = &fakeApps{defs: map[string]*apps.App{}, state: map[string]string{}, fail: map[string]bool{}}
	e.m = New(e.data, e.fa)
	e.m.Known = []string{e.dst, e.src}
	e.m.Root = func() string { return e.root }
	e.m.SetRoot = func(p string) error { e.root = p; return nil }
	e.m.Healthy = func(context.Context, string, time.Duration) (bool, string) { return true, "" }
	e.m.Docker = func(context.Context, ...string) (string, error) { return "", nil }
	return e
}

func (e *env) add(t *testing.T, name, state string, hosts ...string) {
	t.Helper()
	a := &apps.App{Name: name, Image: name + ":latest"}
	for i, h := range hosts {
		a.Volumes = append(a.Volumes, apps.Volume{Host: h, Container: "/c" + string(rune('a'+i))})
		if err := os.MkdirAll(h, 0o755); err != nil {
			t.Fatal(err)
		}
		_ = os.WriteFile(filepath.Join(h, "data.txt"), []byte(name), 0o644)
	}
	e.fa.defs[name], e.fa.state[name] = a, state
}

func TestPlanGroupsAndSkips(t *testing.T) {
	e := setup(t)
	e.add(t, "jellyfin", "running", e.src+"/jellyfin/config", filepath.Join(filepath.Dir(filepath.Dir(e.src)), "mnt", "media"))
	e.add(t, "sonarr", "running", e.src+"/sonarr", e.src+"/downloads")
	e.add(t, "radarr", "exited", e.src+"/radarr", e.src+"/downloads/movies")
	e.add(t, "trailmark", "running", e.dst+"/trailmark/data")
	e.add(t, "whole", "running", e.src)
	e.add(t, "taken", "running", e.src+"/taken")
	_ = os.MkdirAll(e.dst+"/taken/x", 0o755)

	p, err := e.m.Plan(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if p.Target != e.dst {
		t.Fatalf("target %s", p.Target)
	}
	got := map[string]Step{}
	for _, s := range p.Steps {
		var n []string
		for _, a := range s.Apps {
			n = append(n, a.Name)
		}
		got[strings.Join(n, "+")] = s
	}
	if len(got) != 4 {
		t.Fatalf("steps %v", got)
	}
	if s := got["jellyfin"]; s.State != Pending || len(s.Folders) != 1 || s.Folders[0].From != e.src+"/jellyfin" || s.Folders[0].To != e.dst+"/jellyfin" || s.Folders[0].Mode != "move" {
		t.Fatalf("jellyfin %+v", s)
	}
	if s := got["radarr+sonarr"]; s.State != Pending || len(s.Folders) != 3 {
		t.Fatalf("shared downloads should group radarr and sonarr: %+v", s)
	}
	if s := got["taken"]; s.State != Skipped || !strings.Contains(s.Detail, "isn't empty") {
		t.Fatalf("taken %+v", s)
	}
	if s := got["whole"]; s.State != Skipped || !strings.Contains(s.Detail, "mounts all of") {
		t.Fatalf("whole %+v", s)
	}
	if _, err := e.m.Plan(context.Background(), e.src+"/inner"); err == nil {
		t.Fatal("a target inside another app data folder should be refused")
	}
	if _, err := e.m.Plan(context.Background(), "/"); err == nil {
		t.Fatal("/ should be refused")
	}
}

func TestTidyMovesAndRepoints(t *testing.T) {
	e := setup(t)
	e.add(t, "jellyfin", "running", e.src+"/jellyfin/config")
	e.add(t, "radarr", "exited", e.src+"/radarr")
	// Backups name the old folder: the plan should say so.
	_ = os.MkdirAll(e.data+"/backups", 0o700)
	_ = os.WriteFile(e.data+"/backups/settings.json", []byte(`{"sources":["`+e.src+`/jellyfin"]}`), 0o600)

	j, err := e.m.Begin(context.Background(), "", "test")
	if err != nil {
		t.Fatal(err)
	}
	if len(j.Refs) != 1 || !strings.HasPrefix(j.Refs[0], "Backups: ") {
		t.Fatalf("refs %v", j.Refs)
	}
	e.m.Wait()
	cur := e.m.Current()
	if c := cur.Counts(); c[Done] != 2 {
		t.Fatalf("counts %v steps %+v", c, cur.Steps)
	}
	if b, err := os.ReadFile(e.dst + "/jellyfin/config/data.txt"); err != nil || string(b) != "jellyfin" {
		t.Fatalf("data not moved: %v", err)
	}
	if _, err := os.Stat(e.src + "/jellyfin"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a move on the same disk should leave nothing behind")
	}
	if h := e.fa.defs["jellyfin"].Volumes[0].Host; h != e.dst+"/jellyfin/config" {
		t.Fatalf("not repointed: %s", h)
	}
	want := []string{"stop jellyfin", "save jellyfin", "start jellyfin", "save radarr", "compose radarr up --no-start"}
	if !slices.Equal(e.fa.calls, want) {
		t.Fatalf("calls %v, want %v", e.fa.calls, want)
	}
	if _, err := e.m.Begin(context.Background(), "", "test"); !errors.Is(err, ErrNothing) {
		t.Fatalf("second run: %v", err)
	}
}

func TestTidyRollsBackUnhealthy(t *testing.T) {
	e := setup(t)
	e.add(t, "immich", "running", e.src+"/immich/upload", e.src+"/immich/pg")
	e.m.Healthy = func(context.Context, string, time.Duration) (bool, string) { return false, "immich keeps restarting" }
	e.root = e.dst
	if _, err := e.m.Begin(context.Background(), "", "test"); err != nil {
		t.Fatal(err)
	}
	e.m.Wait()
	st := e.m.Current().Steps[0]
	if st.State != Failed || !strings.Contains(st.Detail, "keeps restarting") || !strings.Contains(st.Detail, "put back") {
		t.Fatalf("step %+v", st)
	}
	if _, err := os.Stat(e.src + "/immich/upload/data.txt"); err != nil {
		t.Fatal("data should be back where it was")
	}
	if _, err := os.Stat(e.dst + "/immich"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("nothing should be left in the target")
	}
	if h := e.fa.defs["immich"].Volumes[0].Host; h != e.src+"/immich/upload" {
		t.Fatalf("settings not restored: %s", h)
	}
	if last := e.fa.calls[len(e.fa.calls)-1]; last != "start immich" {
		t.Fatalf("app not started again: %v", e.fa.calls)
	}
}

func TestCopyKeepsOriginalAndLeftover(t *testing.T) {
	e := setup(t)
	e.add(t, "plex", "running", e.src+"/plex")
	_ = os.Chmod(e.src+"/plex/data.txt", 0o640)
	f := Folder{From: e.src + "/plex", To: e.dst + "/plex", Mode: "copy"}
	if err := e.m.moveFolder(context.Background(), f); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(e.dst + "/plex/data.txt")
	if err != nil || fi.Mode().Perm() != 0o640 {
		t.Fatalf("copy lost permissions: %v %v", fi, err)
	}
	if _, err := os.Stat(e.src + "/plex/data.txt"); err != nil {
		t.Fatal("a copy must keep the original")
	}
	e.m.addLeftover(Leftover{Path: f.From, Moved: f.To, App: "plex"})
	if err := e.m.RemoveLeftover(context.Background(), f.From); err == nil || !strings.Contains(err.Error(), "still uses") {
		t.Fatalf("plex still points at the original: %v", err)
	}
	e.fa.defs["plex"].Volumes[0].Host = f.To
	if err := e.m.RemoveLeftover(context.Background(), f.From); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(f.From); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("leftover not removed")
	}
	if err := e.m.RemoveLeftover(context.Background(), e.dst+"/plex"); err == nil {
		t.Fatal("only recorded leftovers can be removed")
	}
}

func TestOverviewSplit(t *testing.T) {
	e := setup(t)
	e.add(t, "trailmark", "running", e.dst+"/trailmark/data")
	ov, _ := e.m.Overview(context.Background())
	if ov.Split {
		t.Fatal("one folder is not split")
	}
	e.add(t, "jellyfin", "running", e.src+"/jellyfin")
	ov, _ = e.m.Overview(context.Background())
	if !ov.Split || len(ov.Roots) != 2 || ov.Roots[1].Apps[0] != "jellyfin" {
		t.Fatalf("overview %+v", ov)
	}
}

func TestRunAs(t *testing.T) {
	m := &Module{Docker: func(_ context.Context, args ...string) (string, error) {
		if args[0] == "exec" && args[3] == "-u" {
			return "1001\n", nil
		}
		if args[0] == "exec" {
			return "1002\n", nil
		}
		return "", errors.New("no")
	}}
	c := func(user string, running bool, env ...string) container {
		var x container
		x.Name, x.Config.User, x.Config.Env, x.State.Running = "/app", user, env, running
		return x
	}
	cases := []struct {
		c        container
		uid, gid int
		ok       bool
	}{
		{c("", true), 0, 0, true},
		{c("root", true, "PUID=1000", "PGID=100"), 1000, 100, true},
		{c("", true, "PUID=99"), 99, 99, true},
		{c("1000", true), 1000, 1000, true},
		{c("1000:1001", true), 1000, 1001, true},
		{c("app", true), 1001, 1002, true},
		{c("app", false), 0, 0, false},
	}
	for i, tc := range cases {
		u, g, ok := m.runAs(context.Background(), tc.c, false)
		if u != tc.uid || g != tc.gid || ok != tc.ok {
			t.Errorf("case %d: got %d:%d %v", i, u, g, ok)
		}
	}
}

func TestProblemsAndFix(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root to own a folder as root")
	}
	e := setup(t)
	e.add(t, "trailmark", "running", e.dst+"/trailmark/data")
	e.add(t, "mine", "running", e.dst+"/mine")
	_ = os.Chown(e.dst+"/mine", 1000, 1000)
	inspect := func(name, user, src string) string {
		b, _ := json.Marshal([]map[string]any{{"Name": "/" + name, "Config": map[string]any{"User": user}, "State": map[string]any{"Running": true},
			"Mounts": []map[string]any{{"Type": "bind", "Source": src, "RW": true}}}})
		return string(b)
	}
	e.m.Docker = func(_ context.Context, args ...string) (string, error) {
		switch {
		case args[0] == "ps":
			return strings.TrimPrefix(args[len(args)-1], "label=io.procyon.app="), nil
		case args[0] == "inspect" && args[len(args)-1] == "trailmark":
			return inspect("trailmark", "1000", e.dst+"/trailmark/data"), nil
		case args[0] == "inspect":
			return inspect("mine", "1000:1000", e.dst+"/mine"), nil
		}
		return "", nil
	}
	var ran []string
	e.m.Exec = func(_ context.Context, name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return "", nil
	}
	ps, err := e.m.Problems(context.Background())
	if err != nil || len(ps) != 1 || ps[0].App != "trailmark" || ps[0].Want != "1000:1000" || ps[0].Owner != "0:0" {
		t.Fatalf("problems %+v %v", ps, err)
	}
	if _, err := e.m.FixOwner(context.Background(), "/etc"); err == nil {
		t.Fatal("only reported folders can be fixed")
	}
	msg, err := e.m.FixOwner(context.Background(), e.dst+"/trailmark/data")
	if err != nil || !strings.Contains(msg, "Restarted trailmark") {
		t.Fatalf("fix: %s %v", msg, err)
	}
	if len(ran) != 1 || ran[0] != "chown -R 1000:1000 -- "+e.dst+"/trailmark/data" {
		t.Fatalf("ran %v", ran)
	}

	// A new install: the folder Procyon created goes to the container's user.
	_ = os.MkdirAll(e.dst+"/fresh", 0o755)
	ran = nil
	a := &apps.App{Name: "trailmark", Env: []apps.Env{{Key: "TZ", Value: "UTC"}}}
	if !e.m.NewFolders(context.Background(), a, []string{e.dst + "/fresh"}) || ran[0] != "chown -R 1000:1000 -- "+e.dst+"/fresh" {
		t.Fatalf("new folder: %v", ran)
	}
	ran = nil
	a = &apps.App{Name: "x", Env: []apps.Env{{Key: "PUID", Value: "911"}, {Key: "PGID", Value: "912"}}}
	if !e.m.NewFolders(context.Background(), a, []string{e.dst + "/fresh"}) || ran[0] != "chown -R 911:912 -- "+e.dst+"/fresh" {
		t.Fatalf("PUID folder: %v", ran)
	}
}

func TestAccessSkipsPrivateAndDatabases(t *testing.T) {
	e := setup(t)
	_ = os.MkdirAll(e.dst+"/app/config", 0o755)
	_ = os.WriteFile(e.dst+"/app/config/settings.yml", []byte("x"), 0o644)
	_ = os.WriteFile(e.dst+"/app/config/ssh_host_key", []byte("x"), 0o600)
	_ = os.MkdirAll(e.dst+"/db/pg", 0o750)
	_ = os.WriteFile(e.dst+"/db/pg/PG_VERSION", []byte("16"), 0o640)
	_ = os.MkdirAll(e.dst+"/secret", 0o700)
	_ = os.WriteFile(e.dst+"/secret/inside", []byte("x"), 0o644)
	var ran []string
	e.m.Exec = func(_ context.Context, name string, args ...string) (string, error) {
		ran = append(ran, name+" "+strings.Join(args, " "))
		return "", nil
	}
	if err := writeJSON(e.m.settingsPath(), Access{Users: []string{"alex"}, Write: true}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.ApplyAccess(context.Background()); err != nil {
		t.Fatal(err)
	}
	all := strings.Join(ran, "\n")
	for _, bad := range []string{"ssh_host_key", "/secret"} {
		if strings.Contains(all, bad) {
			t.Errorf("%s should be left alone:\n%s", bad, all)
		}
	}
	has := func(spec, p string) bool {
		for _, r := range ran {
			if strings.HasPrefix(r, "setfacl -m "+spec+" -- ") && slices.Contains(strings.Fields(r), p) {
				return true
			}
		}
		return false
	}
	if !has("u:alex:rwX,d:u:alex:rwX", e.dst+"/app/config") || !has("u:alex:rwX", e.dst+"/app/config/settings.yml") {
		t.Errorf("app folder should get read and write:\n%s", all)
	}
	if !has("u:alex:rX,d:u:alex:rX", e.dst+"/db/pg") || !has("u:alex:rX", e.dst+"/db/pg/PG_VERSION") {
		t.Errorf("database folder should be read only:\n%s", all)
	}
	if a := e.m.loadAccess(); !slices.Equal(a.Applied, []string{"alex"}) {
		t.Errorf("applied %v", a.Applied)
	}
	if _, err := e.m.SetAccess(context.Background(), []string{"no-such-user-xyz"}, false); err == nil {
		t.Error("unknown users should be refused")
	}
	if _, err := e.m.SetAccess(context.Background(), []string{"root"}, false); err == nil {
		t.Error("root should be refused")
	}
	ran = nil
	if _, err := e.m.SetAccess(context.Background(), nil, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(ran, "\n"), "setfacl -R -x u:alex,d:u:alex -- "+e.dst) {
		t.Errorf("removing a user should take their entries off:\n%s", strings.Join(ran, "\n"))
	}
}
