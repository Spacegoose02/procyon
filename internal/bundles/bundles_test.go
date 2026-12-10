package bundles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/shares"
)

type fakeApps struct {
	mu      sync.Mutex
	list    []apps.Status
	saved   []apps.App
	removed []string
	failOn  string
	// gate, when set, holds every Save until it is closed, so a test can
	// act while an install is still running.
	gate chan struct{}
}

func (f *fakeApps) List(context.Context) ([]apps.Status, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.list), nil
}

func (f *fakeApps) Save(_ context.Context, a *apps.App, create bool) (string, error) {
	if f.gate != nil {
		<-f.gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if !create {
		return "", errors.New("bundles must only create apps")
	}
	if a.Name == f.failOn {
		return "pull access denied", errors.New("exit status 1")
	}
	a.Normalize()
	if err := a.Validate(); err != nil {
		return "", err
	}
	f.saved = append(f.saved, *a)
	f.list = append(f.list, apps.Status{App: *a, State: "running"})
	return "started " + a.Name, nil
}

func (f *fakeApps) Remove(_ context.Context, name string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.removed = append(f.removed, name)
	f.list = slices.DeleteFunc(f.list, func(s apps.Status) bool { return s.Name == name })
	return "", nil
}

type fakeShares struct {
	existing []shares.Share
	saved    []shares.Share
}

func (f *fakeShares) List(context.Context) (shares.Overview, error) {
	return shares.Overview{Shares: f.existing}, nil
}

func (f *fakeShares) SaveShare(_ context.Context, old string, s shares.Share) (shares.Share, error) {
	f.saved = append(f.saved, s)
	return s, nil
}

type chownCall struct {
	path     string
	uid, gid int
}

// newTest returns a module whose data folders live in a temp dir. /tmp is a
// forbidden root in production, so the test lifts that rule.
func newTest(t *testing.T) (*Module, *fakeApps, *fakeShares, string, *[]chownCall) {
	t.Helper()
	old := forbiddenRoots
	forbiddenRoots = slices.DeleteFunc(slices.Clone(old), func(s string) bool { return s == "/tmp" })
	t.Cleanup(func() { forbiddenRoots = old })
	root := t.TempDir()
	fa, fs := &fakeApps{}, &fakeShares{}
	var calls []chownCall
	var mu sync.Mutex
	nets := map[string]bool{}
	m := &Module{
		Dir: t.TempDir(), Apps: fa, Shares: fs,
		AppData:  func() string { return "/srv/appdata" },
		Timezone: func() string { return "Europe/London" },
		PoolPath: func() string { return "" },
		NetworkExists: func(_ context.Context, n string) bool {
			mu.Lock()
			defer mu.Unlock()
			return nets[n]
		},
		CreateNetwork: func(_ context.Context, n string) error {
			mu.Lock()
			defer mu.Unlock()
			nets[n] = true
			return nil
		},
		Chown: func(p string, uid, gid int) error {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, chownCall{p, uid, gid})
			return nil
		},
	}
	return m, fa, fs, root, &calls
}

func wait(t *testing.T, m *Module) *Job {
	t.Helper()
	for i := 0; i < 500; i++ {
		if j := m.CurrentJob(); j != nil && !j.Running {
			return j
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("job did not finish")
	return nil
}

func TestBuiltinBundlesAreValid(t *testing.T) {
	list, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 6 {
		t.Fatalf("want at least 6 built-in bundles, got %d", len(list))
	}
	m, _, _, root, _ := newTest(t)
	for _, b := range list {
		if err := Validate(&b); err != nil {
			t.Error(err)
		}
		var all []string
		for _, a := range b.Apps {
			all = append(all, a.Name)
		}
		paths := map[string]string{}
		for _, p := range b.Paths {
			paths[p.Key] = filepath.Join(root, strings.ToLower(p.Key))
		}
		p, err := m.Plan(context.Background(), b.ID, Request{Apps: all, Paths: paths})
		if err != nil {
			t.Fatalf("%s: %v", b.ID, err)
		}
		if len(p.Apps) != len(b.Apps) {
			t.Fatalf("%s: planned %d apps, want %d", b.ID, len(p.Apps), len(b.Apps))
		}
		for _, a := range p.Apps {
			if !a.IsStack() && a.Network != "host" && a.Network != b.Network {
				t.Errorf("%s/%s: network %q, want %q", b.ID, a.Name, a.Network, b.Network)
			}
			if strings.Contains(a.Image, "{{") || placeholderRe.MatchString(a.Compose) {
				t.Errorf("%s/%s: placeholder left", b.ID, a.Name)
			}
		}
	}
}

func TestPlanDefaults(t *testing.T) {
	m, _, _, _, _ := newTest(t)
	p, err := m.Plan(context.Background(), "media-server", Request{GPU: "intel"})
	if err != nil {
		t.Fatal(err)
	}
	if p.Paths["DATA"] != "/srv/data" {
		t.Errorf("default DATA without a pool = %q", p.Paths["DATA"])
	}
	var names []string
	for _, a := range p.Apps {
		names = append(names, a.Name)
		if a.Name == "jellyfin" && a.GPU != "intel" {
			t.Errorf("jellyfin GPU = %q, want intel", a.GPU)
		}
		if a.Name != "jellyfin" && a.GPU != "" {
			t.Errorf("%s got a GPU", a.Name)
		}
	}
	if want := []string{"jellyfin", "sonarr", "radarr", "prowlarr", "qbittorrent"}; !slices.Equal(names, want) {
		t.Errorf("default apps = %v, want %v", names, want)
	}
	// Sonarr and qBittorrent see downloads at the same container path, so
	// Sonarr can hardlink them without a remote path mapping.
	vol := func(app, container string) string {
		for _, a := range p.Apps {
			if a.Name == app {
				for _, v := range a.Volumes {
					if v.Container == container {
						return v.Host
					}
				}
			}
		}
		return ""
	}
	if vol("sonarr", "/data") != "/srv/data" || vol("qbittorrent", "/data/torrents") != "/srv/data/torrents" {
		t.Errorf("data paths not wired: sonarr %q, qbittorrent %q", vol("sonarr", "/data"), vol("qbittorrent", "/data/torrents"))
	}
	env := map[string]string{}
	for _, e := range p.Apps[1].Env {
		env[e.Key] = e.Value
	}
	if env["PUID"] != "1000" || env["PGID"] != "1000" || env["TZ"] != "Europe/London" {
		t.Errorf("env = %v", env)
	}
	if len(p.Shares) != 1 || p.Shares[0].Path != "/srv/data/media" || p.Shares[0].Security != shares.Private {
		t.Errorf("shares = %+v", p.Shares)
	}
	if p.Network != "media" || p.NetworkExists {
		t.Errorf("network = %q exists=%v", p.Network, p.NetworkExists)
	}
	// The Lidarr note needs Lidarr, which isn't selected.
	for _, n := range p.Notes {
		if strings.Contains(n, "lidarr") {
			t.Errorf("note for an app not installed: %s", n)
		}
	}

	m.PoolPath = func() string { return "/mnt/user" }
	p, err = m.Plan(context.Background(), "media-server", Request{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Paths["DATA"] != "/mnt/user/data" {
		t.Errorf("default DATA with a pool = %q", p.Paths["DATA"])
	}
}

func TestPlanRejects(t *testing.T) {
	m, fa, _, _, _ := newTest(t)
	fa.list = []apps.Status{
		{App: apps.App{Name: "other", Image: "x", Ports: []apps.Port{{Host: 8080, Container: 80, Protocol: "tcp"}}}},
		{App: apps.App{Name: "sonarr", Image: "my/sonarr"}},
	}
	cases := []struct {
		req  Request
		want string
	}{
		{Request{Paths: map[string]string{"DATA": "/etc/media"}}, "system folder"},
		{Request{Paths: map[string]string{"DATA": "/var/lib/procyon/x"}}, "system folder"},
		{Request{Paths: map[string]string{"DATA": "data"}}, "absolute"},
		{Request{Paths: map[string]string{"DATA": "/srv/../etc"}}, "clean"},
		{Request{Paths: map[string]string{"DATA": "/srv/a:/etc"}}, "can't contain"},
		{Request{Paths: map[string]string{"DATA": "/mnt"}}, "top-level"},
		{Request{Paths: map[string]string{"DATA": "/srv/{{APPDATA}}"}}, "can't contain"},
		{Request{Paths: map[string]string{"OTHER": "/srv/x"}}, "unknown folder"},
		{Request{Apps: []string{"nginx"}}, "not part of"},
		{Request{Apps: []string{"qbittorrent"}}, "8080/tcp is already used by other"},
		{Request{Apps: []string{"sonarr"}}, "sonarr is already installed"},
		{Request{Apps: []string{"radarr"}, PUID: -1}, "IDs"},
		{Request{Apps: []string{"radarr"}, GPU: "voodoo"}, "gpu"},
		{Request{Apps: []string{"radarr"}, Ports: map[string]int{"sonarr": 9000}}, "isn't being installed"},
		{Request{Apps: []string{"radarr"}, Ports: map[string]int{"radarr": 70000}}, "out of range"},
	}
	for _, c := range cases {
		_, err := m.Plan(context.Background(), "media-server", c.req)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%+v: err = %v, want %q", c.req, err, c.want)
		}
	}
	if _, err := m.Plan(context.Background(), "nope", Request{}); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown bundle: %v", err)
	}
	// Moving qBittorrent's web UI clears the conflict.
	p, err := m.Plan(context.Background(), "media-server", Request{Apps: []string{"qbittorrent"}, Ports: map[string]int{"qbittorrent": 8081}})
	if err != nil {
		t.Fatal(err)
	}
	if a := p.Apps[0]; a.WebUIPort != 8081 || a.Ports[0].Host != 8081 || a.Ports[0].Container != 8080 {
		t.Errorf("moved port: %+v", a.Ports)
	}
}

func TestInstallRunsAndResumes(t *testing.T) {
	m, fa, fs, root, calls := newTest(t)
	data := filepath.Join(root, "pool", "data")
	if err := os.MkdirAll(filepath.Join(data, "media"), 0o755); err != nil { // existing: must not be chowned
		t.Fatal(err)
	}
	fa.failOn = "prowlarr"
	fa.gate = make(chan struct{}) // keep the job running until the second Start is checked
	req := Request{Paths: map[string]string{"DATA": data}, PUID: 99, PGID: 100}
	j, err := m.Start(context.Background(), "media-server", req)
	if err != nil {
		close(fa.gate)
		t.Fatal(err)
	}
	_, err = m.Start(context.Background(), "media-server", req)
	close(fa.gate)
	if !errors.Is(err, ErrBusy) {
		t.Fatalf("second start while the first runs: %v, want ErrBusy", err)
	}
	if len(j.Steps) != 1+1+5+1 {
		t.Fatalf("steps = %+v", j.Steps)
	}
	j = wait(t, m)
	if j.Error == "" || !strings.Contains(j.Error, "prowlarr") {
		t.Fatalf("want prowlarr failure, got %q", j.Error)
	}
	states := []string{}
	for _, s := range j.Steps {
		states = append(states, s.State)
	}
	if want := []string{"done", "done", "done", "done", "done", "failed", "skipped", "skipped"}; !slices.Equal(states, want) {
		t.Errorf("states = %v, want %v", states, want)
	}
	for _, c := range *calls {
		if c.path == data || c.path == filepath.Join(data, "media") || !strings.HasPrefix(c.path, data) {
			t.Errorf("chowned %s, which existed or is outside the data folder", c.path)
		}
		if c.uid != 99 || c.gid != 100 {
			t.Errorf("chown %s to %d:%d", c.path, c.uid, c.gid)
		}
	}
	if fi, err := os.Stat(filepath.Join(data, "torrents", "tv")); err != nil || !fi.IsDir() {
		t.Errorf("torrents/tv not created: %v", err)
	}
	if len(fs.saved) != 0 {
		t.Errorf("share created after a failed install")
	}

	// Second run: the three installed apps are skipped, the rest installed.
	fa.failOn = ""
	p, err := m.Plan(context.Background(), "media-server", req)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(p.Skipped, []string{"jellyfin", "sonarr", "radarr"}) {
		t.Errorf("skipped = %v", p.Skipped)
	}
	if _, err := m.Start(context.Background(), "media-server", req); err != nil {
		t.Fatal(err)
	}
	j = wait(t, m)
	if j.Error != "" {
		t.Fatal(j.Error)
	}
	if len(j.Notes) == 0 {
		t.Error("no finishing notes")
	}
	if len(fs.saved) != 1 || fs.saved[0].Name != "media" {
		t.Errorf("shares = %+v", fs.saved)
	}
	st, _ := m.loadState()
	in := st.Installs["media-server"]
	if in == nil || len(in.Apps) != 5 || in.PUID != 99 {
		t.Fatalf("state = %+v", in)
	}

	views, _, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range views {
		if v.ID == "media-server" && len(v.Installed) != 5 {
			t.Errorf("installed = %v", v.Installed)
		}
	}

	removed, err := m.Remove(context.Background(), "media-server")
	if err != nil {
		t.Fatal(err)
	}
	if len(removed) != 5 || removed[0] != "qbittorrent" {
		t.Errorf("removed = %v (want reverse order)", removed)
	}
	if _, err := os.Stat(filepath.Join(data, "media", "movies")); err != nil {
		t.Errorf("remove touched the data folder: %v", err)
	}
	if st, _ := m.loadState(); st.Installs["media-server"] != nil {
		t.Error("state kept after remove")
	}
}

func TestExistingShareIsLeftAlone(t *testing.T) {
	m, _, fs, root, _ := newTest(t)
	fs.existing = []shares.Share{{Name: "Media", Path: "/srv/media"}}
	p, err := m.Plan(context.Background(), "media-server", Request{Paths: map[string]string{"DATA": filepath.Join(root, "d")}})
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Shares) != 0 || !slices.Equal(p.SharesExisting, []string{"media"}) {
		t.Errorf("shares %v, existing %v", p.Shares, p.SharesExisting)
	}
	p, _ = m.Plan(context.Background(), "media-server", Request{NoShares: true})
	if len(p.Shares) != 0 {
		t.Error("NoShares ignored")
	}
}

func TestMkdirOwnedThroughSymlink(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "target")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("no symlinks:", err)
	}
	var chowned []string
	made, err := mkdirOwned(filepath.Join(link, "a", "b"), 1, 1, func(p string, _, _ int) error { chowned = append(chowned, p); return nil })
	if err != nil {
		t.Fatal(err)
	}
	// Only the two new folders are touched; the symlink and its target are not.
	if !slices.Equal(made, chowned) || len(made) != 2 || slices.Contains(chowned, link) {
		t.Errorf("made %v, chowned %v", made, chowned)
	}
	if _, err := os.Stat(filepath.Join(target, "a", "b")); err != nil {
		t.Error(err)
	}
	f := filepath.Join(root, "file")
	_ = os.WriteFile(f, nil, 0o644)
	if _, err := mkdirOwned(filepath.Join(f, "x"), 1, 1, nil); err == nil {
		t.Error("want an error for a file in the way")
	}
}

func TestSymlinkIntoSystemFolderIsRefused(t *testing.T) {
	m, _, _, root, _ := newTest(t)
	data := filepath.Join(root, "data")
	if err := os.Mkdir(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/etc", filepath.Join(data, "media")); err != nil {
		t.Skip("no symlinks:", err)
	}
	_, err := m.Plan(context.Background(), "media-server", Request{Paths: map[string]string{"DATA": data}})
	if err == nil || !strings.Contains(err.Error(), "through a symlink") {
		t.Fatalf("err = %v", err)
	}
	if err := checkResolved(filepath.Join(data, "torrents", "tv")); err != nil {
		t.Errorf("plain folder refused: %v", err)
	}
}

func TestSecretsAreGeneratedAndHidden(t *testing.T) {
	m, _, _, root, _ := newTest(t)
	req := Request{Paths: map[string]string{"DATA": filepath.Join(root, "data")}}
	p1, err := m.Plan(context.Background(), "cloud", req)
	if err != nil {
		t.Fatal(err)
	}
	p2, err := m.Plan(context.Background(), "cloud", req)
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := p1.Apps[0].Compose, p2.Apps[0].Compose
	if strings.Contains(c1, "SECRET") || c1 == c2 {
		t.Fatalf("secrets not filled or not random:\n%s", c1)
	}
	if len(p1.secrets) != 2 {
		t.Fatalf("secrets = %d, want 2 (database and root)", len(p1.secrets))
	}
	for _, s := range p1.secrets {
		if len(s) < 26 || !strings.Contains(c1, s) {
			t.Errorf("secret %q is weak or unused", s)
		}
	}
	// The same secret is used for the app and its database.
	if strings.Count(c1, p1.secrets[0])+strings.Count(c1, p1.secrets[1]) != 3 {
		t.Errorf("want the database password twice and the root password once:\n%s", c1)
	}
	r := p1.Redacted()
	for _, s := range p1.secrets {
		if strings.Contains(r.Apps[0].Compose, s) {
			t.Error("Redacted shows a secret")
		}
	}
	if !strings.Contains(p1.Apps[0].Compose, p1.secrets[0]) {
		t.Error("Redacted changed the original plan")
	}
}

func TestMemberFoldersOnlyWhenSelected(t *testing.T) {
	m, _, _, _, _ := newTest(t)
	has := func(p *Plan, f string) bool {
		return slices.ContainsFunc(p.Folders, func(x Folder) bool { return x.Path == f })
	}
	p, err := m.Plan(context.Background(), "home-automation", Request{})
	if err != nil {
		t.Fatal(err)
	}
	if has(p, "/srv/appdata/node-red") {
		t.Error("Node-RED's folder is planned without Node-RED")
	}
	p, err = m.Plan(context.Background(), "home-automation", Request{Apps: []string{"homeassistant", "node-red"}, PUID: 1001})
	if err != nil {
		t.Fatal(err)
	}
	if !has(p, "/srv/appdata/node-red") {
		t.Errorf("folders = %+v", p.Folders)
	}
	if !strings.Contains(p.Apps[1].Compose, `"1001:1000"`) {
		t.Errorf("Node-RED doesn't run as PUID:PGID:\n%s", p.Apps[1].Compose)
	}
	if p.Apps[0].Network != "host" || p.Network != "smarthome" {
		t.Errorf("Home Assistant network %q, bundle network %q", p.Apps[0].Network, p.Network)
	}
}

func TestCheckRules(t *testing.T) {
	base := func() Bundle {
		return Bundle{ID: "x", Title: "X", Paths: []PathVar{{Key: "DATA", Label: "Data", Default: "{{POOL}}/data"}},
			Apps: []Member{{App: apps.App{Name: "a", Title: "A", Image: "nginx"}}, {App: apps.App{Name: "b", Title: "B", Image: "nginx"}}}}
	}
	ok := base()
	ok.Folders = []string{"{{DATA}}/x", "{{APPDATA}}/a"}
	ok.Shares = []ShareSpec{{Name: "x", Path: "{{DATA}}/x"}}
	if err := Validate(&ok); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(b *Bundle){
		"folder outside":        func(b *Bundle) { b.Folders = []string{"/home/me/.ssh"} },
		"folder with ..":        func(b *Bundle) { b.Folders = []string{"{{DATA}}/../../etc"} },
		"member folder outside": func(b *Bundle) { b.Apps[0].Folders = []string{"/opt/x"} },
		"share in appdata":      func(b *Bundle) { b.Shares = []ShareSpec{{Name: "x", Path: "{{APPDATA}}/x"}} },
		"share name":            func(b *Bundle) { b.Shares = []ShareSpec{{Name: "a b;", Path: "{{DATA}}"}} },
		"host network":          func(b *Bundle) { b.Network = "host" },
		"system default":        func(b *Bundle) { b.Paths[0].Default = "/etc/data" },
		"secret in two apps": func(b *Bundle) {
			b.Apps[0].Env = []apps.Env{{Key: "P", Value: "{{SECRET_DB}}"}}
			b.Apps[1].Env = []apps.Env{{Key: "P", Value: "{{SECRET_DB}}"}}
		},
		"secret in a folder": func(b *Bundle) {
			b.Apps[0].Volumes = []apps.Volume{{Host: "/srv/{{SECRET_X}}", Container: "/x"}}
		},
		"unknown placeholder": func(b *Bundle) { b.Apps[0].Env = []apps.Env{{Key: "P", Value: "{{NOPE}}"}} },
		"invalid app":         func(b *Bundle) { b.Apps[0].Image = "bad image" },
		"no title":            func(b *Bundle) { b.Apps[0].Title = "" },
	}
	for name, change := range bad {
		b := base()
		change(&b)
		if err := Validate(&b); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

func TestCommunityBundles(t *testing.T) {
	m, _, _, _, _ := newTest(t)
	good := `{"id":"notes","title":"Notes","apps":[{"name":"memos","title":"Memos","default":true,"image":"neosmemo/memos:stable","ports":[{"host":5230,"container":5230}],"volumes":[{"host":"{{APPDATA}}/memos","container":"/var/opt/memos"}]}]}`
	m.Community = func(context.Context) []Remote {
		return []Remote{
			{Source: "Friends", Data: []byte(good)},
			{Source: "Friends", Data: []byte(`{"id":"media-server","title":"Mine","apps":[{"name":"x","title":"X","image":"nginx"}]}`)},
			{Source: "Evil", Data: []byte(`{"id":"evil","title":"Evil","folders":["/root/.ssh"],"apps":[{"name":"x","title":"X","image":"nginx"}]}`)},
			{Source: "Evil", Data: []byte(`{"id":"sneaky","title":"S","source":"Built-in","apps":[{"name":"x","title":"X","image":"nginx"}]}`)},
		}
	}
	views, problems, err := m.List(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(problems) != 3 {
		t.Errorf("problems = %q", problems)
	}
	var found *View
	for i := range views {
		switch views[i].ID {
		case "notes":
			found = &views[i]
		case "evil":
			t.Error("an invalid community bundle is listed")
		case "media-server":
			if views[i].Source != "" {
				t.Error("a community bundle replaced a built-in one")
			}
		}
	}
	if found == nil || found.Source != "Friends" {
		t.Fatalf("community bundle missing: %+v", found)
	}
	p, err := m.Plan(context.Background(), "notes", Request{Paths: nil})
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != "Friends" || p.Apps[0].Name != "memos" {
		t.Errorf("plan = %+v", p)
	}
	if _, err := m.Start(context.Background(), "notes", Request{}); err != nil {
		t.Fatal(err)
	}
	if j := wait(t, m); j.Error != "" {
		t.Fatal(j.Error)
	}

	// The source goes away: the install is still listed so it can be removed.
	m.Community = nil
	views, _, _ = m.List(context.Background())
	i := slices.IndexFunc(views, func(v View) bool { return v.ID == "notes" })
	if i < 0 || !views[i].Missing || len(views[i].Installed) != 1 {
		t.Fatalf("orphaned install not listed: %+v", views)
	}
	if _, err := m.Remove(context.Background(), "notes"); err != nil {
		t.Fatal(err)
	}
}
