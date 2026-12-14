package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func TestParseRef(t *testing.T) {
	cases := []struct{ in, reg, repo, tag, dg string }{
		{"nginx", "registry-1.docker.io", "library/nginx", "latest", ""},
		{"nginx:1.27", "registry-1.docker.io", "library/nginx", "1.27", ""},
		{"linuxserver/plex", "registry-1.docker.io", "linuxserver/plex", "latest", ""},
		{"docker.io/library/redis:7", "registry-1.docker.io", "library/redis", "7", ""},
		{"ghcr.io/spacegoose02/trailmark:latest", "ghcr.io", "spacegoose02/trailmark", "latest", ""},
		{"localhost:5000/app", "localhost:5000", "app", "latest", ""},
		{"git.sgiu.net/underwood02/racky:v1.2", "git.sgiu.net", "underwood02/racky", "v1.2", ""},
		{"nginx@sha256:" + strings.Repeat("a", 64), "registry-1.docker.io", "library/nginx", "", "sha256:" + strings.Repeat("a", 64)},
	}
	for _, c := range cases {
		r, err := ParseRef(c.in)
		if err != nil {
			t.Fatalf("%s: %v", c.in, err)
		}
		if r.Registry != c.reg || r.Repo != c.repo || r.Tag != c.tag || r.Digest != c.dg {
			t.Errorf("%s: got %+v", c.in, r)
		}
	}
	for _, bad := range []string{"", "-x", "Nginx", "a b", "nginx:bad tag", "x/../y", "nginx@sha256:zz", "${IMAGE}", "-o.x/foo:1"} {
		if _, err := ParseRef(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
}

// fakeRegistry serves one manifest digest with an anonymous token flow, like
// Docker Hub and ghcr.io.
func fakeRegistry(t *testing.T, digest *string, realmOverride string) *httptest.Server {
	var srv *httptest.Server
	srv = httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/token":
			if r.URL.Query().Get("scope") != "repository:owner/app:pull" {
				http.Error(w, "bad scope", 400)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"token": "tok"})
		case strings.HasPrefix(r.URL.Path, "/v2/owner/app/manifests/"):
			if r.Header.Get("Authorization") != "Bearer tok" {
				realm := srv.URL + "/token"
				if realmOverride != "" {
					realm = realmOverride
				}
				w.Header().Set("Www-Authenticate", fmt.Sprintf(`Bearer realm="%s",service="reg",scope="repository:owner/app:pull"`, realm))
				w.WriteHeader(401)
				return
			}
			if !strings.Contains(r.Header.Get("Accept"), "manifest.list") {
				http.Error(w, "accept", 400)
				return
			}
			w.Header().Set("Docker-Content-Digest", *digest)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func host(srv *httptest.Server) string { return strings.TrimPrefix(srv.URL, "https://") }

func TestRegistryDigest(t *testing.T) {
	d := "sha256:" + strings.Repeat("1", 64)
	srv := fakeRegistry(t, &d, "")
	g := &Registry{Client: srv.Client()}
	ref, _ := ParseRef(host(srv) + "/owner/app:latest")
	got, err := g.Digest(context.Background(), ref)
	if err != nil || got != d {
		t.Fatalf("got %q, %v", got, err)
	}
	missing, _ := ParseRef(host(srv) + "/owner/other:latest")
	if _, err := g.Digest(context.Background(), missing); err == nil {
		t.Fatal("expected not found")
	}
}

func TestRegistryRejectsPlainHTTPRealm(t *testing.T) {
	d := "sha256:" + strings.Repeat("1", 64)
	srv := fakeRegistry(t, &d, "http://169.254.169.254/latest/meta-data")
	g := &Registry{Client: srv.Client()}
	ref, _ := ParseRef(host(srv) + "/owner/app:latest")
	if _, err := g.Digest(context.Background(), ref); err == nil || !strings.Contains(err.Error(), "unusable sign-in") {
		t.Fatalf("expected the realm to be refused, got %v", err)
	}
}

func TestParseChallenge(t *testing.T) {
	p := parseChallenge(`realm="https://auth.docker.io/token",service="registry.docker.io",scope="repository:a/b:pull,push"`)
	if p["realm"] != "https://auth.docker.io/token" || p["service"] != "registry.docker.io" || p["scope"] != "repository:a/b:pull,push" {
		t.Fatalf("%v", p)
	}
}

// fakeApps is an AppStore with one app whose compose commands are logged.
type fakeApps struct {
	mu    sync.Mutex
	app   apps.App
	state string
	log   []string
	d     *fakeDocker
}

func (f *fakeApps) Get(name string) (*apps.App, error) {
	if name != f.app.Name {
		return nil, apps.ErrNotFound
	}
	a := f.app
	return &a, nil
}

func (f *fakeApps) List(context.Context) ([]apps.Status, error) {
	return []apps.Status{{App: f.app, State: f.state}}, nil
}

func (f *fakeApps) Compose(_ context.Context, name string, args ...string) (string, error) {
	f.mu.Lock()
	f.log = append(f.log, strings.Join(args, " "))
	f.mu.Unlock()
	if args[0] == "pull" {
		f.d.pull()
	}
	if args[0] == "up" {
		f.d.recreate()
	}
	return "ok", nil
}

// fakeDocker models one image tag: the tag points at an image ID, each ID has
// a registry digest, and the app's one container runs the tagged image.
type fakeDocker struct {
	mu       sync.Mutex
	image    string
	tags     map[string]string // tag -> image ID
	digests  map[string]string // image ID -> registry digest
	next     string            // image ID a pull gets
	healthy  map[string]bool   // image ID -> container runs healthy
	running  string            // image ID of the container
	restarts int
	calls    []string
	dangling map[string]bool // untagged image IDs
	psFails  bool
}

func (d *fakeDocker) pull() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.tags[d.image] = d.next
}

func (d *fakeDocker) recreate() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.running = d.tags[d.image]
	d.restarts = 0
}

func (d *fakeDocker) run(_ context.Context, args ...string) (string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls = append(d.calls, strings.Join(args, " "))
	switch {
	case args[0] == "image" && args[1] == "inspect":
		id, ok := d.tags[args[len(args)-1]]
		if _, isID := d.digests[args[len(args)-1]]; isID {
			id, ok = args[len(args)-1], true
		}
		if !ok {
			return "Error: No such image", errors.New("no such image")
		}
		if args[3] == "{{.Id}}" {
			return id, nil
		}
		b, _ := json.Marshal([]string{"repo@" + d.digests[id]})
		return string(b), nil
	case args[0] == "tag":
		d.tags[args[3]] = args[2]
		return "", nil
	case args[0] == "image" && args[1] == "ls" && args[2] == "--no-trunc":
		var lines []string
		for t, id := range d.tags {
			r, tag, _ := strings.Cut(t[strings.LastIndex(t, "/")+1:], ":")
			lines = append(lines, id+"|"+t[:strings.LastIndex(t, "/")+1]+r+"|"+tag)
		}
		for id := range d.dangling {
			lines = append(lines, id+"|<none>|<none>")
		}
		return strings.Join(lines, "\n"), nil
	case args[0] == "image" && args[1] == "rm" && args[2] == "--":
		ref := args[3]
		if d.dangling[ref] {
			delete(d.dangling, ref)
			return "", nil
		}
		id, ok := d.tags[ref]
		if !ok {
			return "Error: No such image", errors.New("no such image")
		}
		others := 0
		for _, v := range d.tags {
			if v == id {
				others++
			}
		}
		if id == d.running && others == 1 {
			return "Error: conflict: container is using its referenced image", errors.New("conflict")
		}
		delete(d.tags, ref)
		return "", nil
	case args[0] == "ps" && slices.Contains(args, "--no-trunc"):
		if d.psFails {
			return "Cannot connect to the Docker daemon", errors.New("no daemon")
		}
		return "abc123", nil
	case args[0] == "inspect" && args[4] == "{{.Image}}":
		return d.running, nil
	case args[0] == "image" && args[1] == "ls":
		var tags []string
		for t := range d.tags {
			if r, tag, ok := strings.Cut(t, ":"); ok && r == rollbackRepo {
				tags = append(tags, tag)
			}
		}
		return strings.Join(tags, "\n"), nil
	case args[0] == "image" && args[1] == "rm":
		delete(d.tags, args[2])
		return "", nil
	case args[0] == "ps":
		return "abc123", nil
	case args[0] == "inspect" && args[4] == "{{.Config.Image}}|{{.Image}}":
		return d.image + "|" + d.running, nil
	case args[0] == "inspect":
		if d.healthy[d.running] {
			return "/web|running|healthy|0|0", nil
		}
		d.restarts++
		return fmt.Sprintf("/web|running|starting|%d|0", d.restarts), nil
	}
	return "", fmt.Errorf("unexpected docker %v", args)
}

const (
	oldID = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000001"
	newID = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000002"
)

var (
	oldDigest = "sha256:" + strings.Repeat("a", 64)
	newDigest = "sha256:" + strings.Repeat("b", 64)
)

func setup(t *testing.T, newHealthy bool) (*Module, *fakeApps, *fakeDocker, *httptest.Server) {
	t.Helper()
	remote := newDigest
	srv := fakeRegistry(t, &remote, "")
	img := host(srv) + "/owner/app:latest"
	d := &fakeDocker{
		image:   img,
		tags:    map[string]string{img: oldID},
		digests: map[string]string{oldID: oldDigest, newID: newDigest},
		next:    newID,
		healthy: map[string]bool{oldID: true, newID: newHealthy},
		running: oldID,
	}
	fa := &fakeApps{app: apps.App{Name: "web", Image: img}, state: "running", d: d}
	m := New(t.TempDir(), fa)
	m.Reg = &Registry{Client: srv.Client()}
	m.Docker = d.run
	clock := time.Date(2026, 12, 9, 4, 0, 0, 0, time.Local)
	var cmu sync.Mutex
	m.Now = func() time.Time { cmu.Lock(); defer cmu.Unlock(); return clock }
	m.Sleep = func(_ context.Context, dur time.Duration) error {
		cmu.Lock()
		clock = clock.Add(dur)
		cmu.Unlock()
		return nil
	}
	return m, fa, d, srv
}

func TestCheckFindsUpdate(t *testing.T) {
	m, _, _, _ := setup(t, true)
	list, err := m.CheckAll(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || !list[0].Available || list[0].Images[0].Status != "available" || list[0].Images[0].Remote != newDigest {
		t.Fatalf("%+v", list)
	}
}

func TestUpdateHealthy(t *testing.T) {
	m, fa, d, _ := setup(t, true)
	_, _ = m.CheckAll(context.Background())
	r, err := m.Update(context.Background(), "web", "manual")
	if err != nil || r.Outcome != "updated" {
		t.Fatalf("%+v %v", r, err)
	}
	if d.running != newID {
		t.Fatal("container not on the new image")
	}
	if got := d.tags[rollbackRepo+":web.0"]; got != oldID {
		t.Fatalf("old image not kept for a rollback: %v", d.tags)
	}
	o, _ := m.Overview(context.Background())
	if o.Apps[0].Available || !o.Apps[0].CanRollback {
		t.Fatalf("%+v", o.Apps[0])
	}
	if !slices.Contains(fa.log, "up -d --remove-orphans") {
		t.Fatalf("%v", fa.log)
	}

	// Going back by hand restores the old image and drops the kept tag.
	r, err = m.Rollback(context.Background(), "web", "manual")
	if err != nil || r.Outcome != "rollback" {
		t.Fatalf("%+v %v", r, err)
	}
	if d.running != oldID || d.tags[d.image] != oldID {
		t.Fatal("not rolled back")
	}
	if _, ok := d.tags[rollbackRepo+":web.0"]; ok {
		t.Fatal("rollback tag left behind")
	}
}

func TestUpdateUnhealthyRollsBack(t *testing.T) {
	m, _, d, _ := setup(t, false)
	_, _ = m.CheckAll(context.Background())
	r, err := m.Update(context.Background(), "web", "schedule")
	if err == nil || r.Outcome != "rolled-back" {
		t.Fatalf("%+v %v", r, err)
	}
	if d.running != oldID || d.tags[d.image] != oldID {
		t.Fatalf("not rolled back: running %s, tag %s", d.running, d.tags[d.image])
	}
	if !strings.Contains(r.Text, "keeps restarting") {
		t.Fatalf("%q", r.Text)
	}
	// The bad version is skipped by the next check and automatic updates.
	list, _ := m.CheckAll(context.Background())
	if list[0].Available || !list[0].Skipped {
		t.Fatalf("%+v", list[0])
	}
	if res := m.AutoUpdate(context.Background(), Settings{AutoAll: true, HealthSeconds: 30}); len(res) != 0 {
		t.Fatalf("auto update retried a bad version: %+v", res)
	}
}

func TestUpdateStoppedAppStaysStopped(t *testing.T) {
	m, fa, d, _ := setup(t, true)
	fa.state = "exited"
	r, err := m.Update(context.Background(), "web", "manual")
	if err != nil || r.Outcome != "updated" {
		t.Fatalf("%+v %v", r, err)
	}
	if !slices.Contains(fa.log, "up --no-start --remove-orphans") || slices.Contains(fa.log, "up -d --remove-orphans") {
		t.Fatalf("%v", fa.log)
	}
	for _, c := range d.calls {
		if strings.HasPrefix(c, "inspect") && strings.Contains(c, "{{.Name}}") {
			t.Fatal("health checked a stopped app")
		}
	}
}

func TestTickRunsSchedule(t *testing.T) {
	m, _, d, _ := setup(t, true)
	if _, err := m.SaveSettings(Settings{CheckHours: 12, AutoSchedule: "0 4 * * *", AutoApps: []string{"web"}, HealthSeconds: 30}); err != nil {
		t.Fatal(err)
	}
	m.Tick(context.Background(), time.Date(2026, 12, 9, 3, 0, 0, 0, time.Local))
	if d.running != oldID {
		t.Fatal("updated outside the schedule")
	}
	m.Tick(context.Background(), time.Date(2026, 12, 9, 4, 0, 0, 0, time.Local))
	if d.running != newID {
		t.Fatal("scheduled update did not run")
	}
}

func TestSettingsValidate(t *testing.T) {
	known := func(n string) bool { return n == "web" }
	for _, s := range []Settings{
		{CheckHours: -1, HealthSeconds: 60},
		{CheckHours: 12, HealthSeconds: 5},
		{CheckHours: 12, HealthSeconds: 60, AutoSchedule: "every day"},
		{CheckHours: 12, HealthSeconds: 60, AutoApps: []string{"nope"}},
	} {
		if err := s.Validate(known); err == nil {
			t.Errorf("%+v: expected an error", s)
		}
	}
	s := Settings{CheckHours: 6, HealthSeconds: 60, AutoSchedule: " @daily ", AutoApps: []string{"web", "web"}}
	if err := s.Validate(known); err != nil || s.AutoSchedule != "@daily" || len(s.AutoApps) != 1 {
		t.Fatalf("%+v %v", s, err)
	}
}

func TestVerdict(t *testing.T) {
	base := map[string]int{"a": 0}
	cases := []struct {
		cs              []container
		failed, settled bool
	}{
		{nil, true, false},
		{[]container{{Name: "a", Status: "running"}}, false, true},
		{[]container{{Name: "a", Status: "running", Health: "starting"}}, false, false},
		{[]container{{Name: "a", Status: "running", Health: "unhealthy"}}, true, false},
		{[]container{{Name: "a", Status: "restarting"}}, true, false},
		{[]container{{Name: "a", Status: "running", Restarts: 1}}, true, false},
		{[]container{{Name: "a", Status: "exited", Exit: 0}}, false, true},
		{[]container{{Name: "a", Status: "exited", Exit: 137}}, true, false},
		{[]container{{Name: "a", Status: "created"}}, false, false},
	}
	for i, c := range cases {
		f, s, _ := verdict(c.cs, base)
		if f != c.failed || s != c.settled {
			t.Errorf("case %d: failed %v settled %v", i, f, s)
		}
	}
}

// Another app sharing the image pulled the tag forward: the app still runs
// the old image, so it still has an update, and updating it is health
// checked and rolled back like any other.
func TestSharedImagePulledElsewhere(t *testing.T) {
	m, _, d, _ := setup(t, false)
	d.pull() // the tag now points at the new image; the container doesn't
	list, _ := m.CheckAll(context.Background())
	if !list[0].Available {
		t.Fatalf("%+v", list[0])
	}
	r, err := m.Update(context.Background(), "web", "manual")
	if err == nil || r.Outcome != "rolled-back" || d.running != oldID {
		t.Fatalf("%+v %v running %s", r, err, d.running)
	}
}

const (
	danglingID = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000003"
	otherID    = "sha256:" + "0000000000000000000000000000000000000000000000000000000000000004"
)

func freeCounter() func(context.Context) (int64, error) {
	var free int64 = 1 << 30
	return func(context.Context) (int64, error) { free += 300 << 20; return free, nil }
}

// A successful update removes unused images afterwards, but keeps the
// running image and the one kept for a rollback.
func TestCleanupAfterUpdate(t *testing.T) {
	m, _, d, _ := setup(t, true)
	m.FreeSpace = freeCounter()
	d.dangling = map[string]bool{danglingID: true}
	d.tags["redis:7"] = otherID
	d.tags["redis:latest"] = otherID
	r, err := m.Update(context.Background(), "web", "manual")
	if err != nil || r.Outcome != "updated" {
		t.Fatalf("%+v %v", r, err)
	}
	if d.dangling[danglingID] {
		t.Fatal("untagged image not removed")
	}
	if _, ok := d.tags["redis:7"]; ok {
		t.Fatal("unused image not removed")
	}
	if d.tags[d.image] != newID || d.tags[rollbackRepo+":web.0"] != oldID {
		t.Fatalf("removed an image it had to keep: %v", d.tags)
	}
	o, _ := m.Overview(context.Background())
	c := o.Cleanup
	if c == nil || c.Count != 2 || c.Kept != 1 || c.Trigger != "update" || c.Freed != 300<<20 {
		t.Fatalf("%+v", c)
	}
	if !strings.Contains(c.Text, "Removed 2 unused images and freed 300.0 MB") || !strings.Contains(c.Text, "Kept 1") {
		t.Fatalf("%q", c.Text)
	}
	if !o.Apps[0].CanRollback {
		t.Fatal("rollback lost")
	}
}

// A failed update leaves everything alone.
func TestNoCleanupAfterRollback(t *testing.T) {
	m, _, d, _ := setup(t, false)
	d.dangling = map[string]bool{danglingID: true}
	_, _ = m.Update(context.Background(), "web", "manual")
	if !d.dangling[danglingID] {
		t.Fatal("cleaned up after a failed update")
	}
}

func TestCleanupAfterUpdateOff(t *testing.T) {
	m, _, d, _ := setup(t, true)
	s := m.Settings()
	s.CleanupAfterUpdate = false
	if _, err := m.SaveSettings(s); err != nil {
		t.Fatal(err)
	}
	d.dangling = map[string]bool{danglingID: true}
	_, _ = m.Update(context.Background(), "web", "manual")
	if !d.dangling[danglingID] {
		t.Fatal("cleaned up with the setting off")
	}
}

// When Docker can't say which images are in use, nothing is removed.
func TestCleanupNeedsContainerList(t *testing.T) {
	m, _, d, _ := setup(t, true)
	d.psFails = true
	d.tags["redis:7"] = otherID
	c, err := m.Cleanup(context.Background(), "manual")
	if err == nil || c.Error == "" {
		t.Fatalf("%+v", c)
	}
	if _, ok := d.tags["redis:7"]; !ok {
		t.Fatal("removed an image without knowing what is in use")
	}
	for _, call := range d.calls {
		if strings.HasPrefix(call, "image rm") {
			t.Fatalf("ran %s", call)
		}
	}
}

func TestCleanupOnSchedule(t *testing.T) {
	m, _, d, _ := setup(t, true)
	m.FreeSpace = freeCounter()
	d.tags["redis:7"] = otherID
	s := m.Settings()
	s.CheckHours = 0
	if s.CleanupSchedule != DefaultCleanupSchedule || !s.CleanupAfterUpdate {
		t.Fatalf("defaults: %+v", s)
	}
	m.Tick(context.Background(), time.Date(2026, 12, 12, 3, 30, 0, 0, time.Local)) // a Saturday
	if _, ok := d.tags["redis:7"]; !ok {
		t.Fatal("cleaned up outside the schedule")
	}
	m.Tick(context.Background(), time.Date(2026, 12, 13, 3, 30, 0, 0, time.Local)) // Sunday
	if _, ok := d.tags["redis:7"]; ok {
		t.Fatal("scheduled cleanup did not run")
	}
	if d.tags[d.image] != oldID {
		t.Fatal("removed the running image")
	}
	o, _ := m.Overview(context.Background())
	if o.Cleanup == nil || o.Cleanup.Trigger != "schedule" || o.NextCleanup.IsZero() {
		t.Fatalf("%+v", o)
	}
}

func TestCleanupSettings(t *testing.T) {
	known := func(string) bool { return true }
	s := Settings{CheckHours: 12, HealthSeconds: 60, CleanupSchedule: "weekly"}
	if err := s.Validate(known); err == nil {
		t.Fatal("bad cleanup schedule accepted")
	}
	s.CleanupSchedule = " 0 2 * * * "
	if err := s.Validate(known); err != nil || s.CleanupSchedule != "0 2 * * *" {
		t.Fatalf("%+v %v", s, err)
	}
	// A settings file from before the cleanup existed gets the defaults.
	m := New(t.TempDir(), &fakeApps{})
	if err := writeFile(m.Dir+"/settings.json", []byte(`{"checkHours":6,"healthSeconds":60}`)); err != nil {
		t.Fatal(err)
	}
	if got := m.Settings(); got.CleanupSchedule != DefaultCleanupSchedule || !got.CleanupAfterUpdate || got.CheckHours != 6 {
		t.Fatalf("%+v", got)
	}
}
