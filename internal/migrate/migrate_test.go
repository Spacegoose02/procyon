package migrate

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func TestConvertSingleServiceBecomesFormApp(t *testing.T) {
	c, err := Convert("testdata/apps/jellyfin/docker-compose.yml", nil)
	if err != nil {
		t.Fatal(err)
	}
	a := c.App
	if c.Mode != ModeApp || a.IsStack() {
		t.Fatalf("mode = %s, want app (compose: %s)", c.Mode, a.Compose)
	}
	if a.Name != "jellyfin" || a.Title != "Jellyfin" || a.Image != "linuxserver/jellyfin:10.8.13" {
		t.Errorf("basics wrong: %+v", a)
	}
	if a.WebUIPort != 8097 || a.WebUIPath != "" {
		t.Errorf("web UI = %d %q", a.WebUIPort, a.WebUIPath)
	}
	wantVols := map[string]string{"/config": "/DATA/AppData/jellyfin/config", "/Media": "/DATA/Media"}
	if len(a.Volumes) != len(wantVols) {
		t.Fatalf("volumes = %+v", a.Volumes)
	}
	for _, v := range a.Volumes {
		if wantVols[v.Container] != v.Host {
			t.Errorf("volume %s -> %s, want %s (data paths must not move)", v.Container, v.Host, wantVols[v.Container])
		}
	}
	env := map[string]string{}
	for _, e := range a.Env {
		env[e.Key] = e.Value
	}
	if env["TZ"] != "Europe/London" || env["PUID"] != "1000" || env["JELLYFIN_PublishedServerUrl"] != "192.168.1.20" {
		t.Errorf("env = %v", env)
	}
	ports := map[string]int{}
	for _, p := range a.Ports {
		ports[p.Protocol+"/"+itoa(p.Container)] = p.Host
	}
	if ports["tcp/8096"] != 8097 || ports["udp/7359"] != 7359 {
		t.Errorf("ports = %v", ports)
	}
	if a.GPU != apps.GPUIntel {
		t.Errorf("gpu = %q, want intel for /dev/dri", a.GPU)
	}
	a.Normalize()
	if err := a.Validate(); err != nil {
		t.Errorf("converted app doesn't validate: %v", err)
	}
}

func TestConvertMultiServiceBecomesStackOnSameVolumes(t *testing.T) {
	exists := func(name string) bool { return name == "immich_pgdata" }
	c, err := Convert("testdata/apps/immich/docker-compose.yml", exists)
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeStack || c.App.Name != "immich" || c.App.Title != "Immich" || c.App.WebUIPort != 2283 {
		t.Fatalf("got %+v", c)
	}
	if c.App.Image != "ghcr.io/immich-app/immich-server:v1.120.0" {
		t.Errorf("main image = %q", c.App.Image)
	}
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(c.App.Compose), &doc); err != nil {
		t.Fatal(err)
	}
	if _, ok := doc["x-casaos"]; ok {
		t.Error("x-casaos metadata should be stripped")
	}
	if _, ok := doc["name"]; ok {
		t.Error("project name should be left to Procyon")
	}
	vols := doc["volumes"].(map[string]any)
	pg := vols["pgdata"].(map[string]any)
	if pg["name"] != "immich_pgdata" || pg["external"] != true {
		t.Errorf("existing volume not reused: %v", pg)
	}
	if cache := vols["cache"].(map[string]any); cache["name"] != "immich_cache" || cache["external"] == true {
		t.Errorf("missing volume should be pinned by name only: %v", cache)
	}
	if def := doc["networks"].(map[string]any)["default"]; def != nil {
		t.Errorf("default network should be left to the new project: %v", def)
	}
	if len(c.Warnings) == 0 || !strings.Contains(c.Warnings[0], "immich_pgdata") {
		t.Errorf("warnings = %v", c.Warnings)
	}
	a := c.App
	a.Normalize()
	if err := a.Validate(); err != nil {
		t.Errorf("stack doesn't validate: %v", err)
	}
	if _, err := a.RenderCompose(false); err != nil {
		t.Error(err)
	}
}

func TestConvertKeepsUnsupportedKeysAndFixesRelativePaths(t *testing.T) {
	c, err := Convert("testdata/apps/custom-app/docker-compose.yml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.Mode != ModeStack {
		t.Fatalf("a service with command: must stay a stack, got %s", c.Mode)
	}
	if c.App.Name != "custom-app" || !strings.Contains(c.App.Compose, "--port") {
		t.Errorf("got %+v", c.App)
	}
	abs, _ := filepath.Abs("testdata/apps/custom-app/data")
	if !strings.Contains(c.App.Compose, filepath.Clean(filepath.Join("testdata/apps/custom-app", "data"))+":/data") && !strings.Contains(c.App.Compose, abs) {
		t.Errorf("relative bind not anchored to the CasaOS folder:\n%s", c.App.Compose)
	}
}

// stubHost makes Convert see only the given paths, in time zone Europe/London.
func stubHost(t *testing.T, existing ...string) {
	t.Helper()
	oldExists, oldTZ := pathExists, hostTimezone
	t.Cleanup(func() { pathExists, hostTimezone = oldExists, oldTZ })
	pathExists = func(p string) bool {
		for _, e := range existing {
			if p == e {
				return true
			}
		}
		return false
	}
	hostTimezone = func() string { return "Europe/London" }
}

func TestConvertFillsCasaOSVariables(t *testing.T) {
	// The data lives under the store app id, not the generated project name.
	stubHost(t, "/DATA/AppData/big-bear-immich/upload", "/DATA/AppData/big-bear-immich/pgdata")
	c, err := Convert("testdata/apps/excellent_tanthep/docker-compose.yml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if c.App.Name != "immich" || c.Project != "excellent_tanthep" || c.Mode != ModeStack {
		t.Fatalf("got name %q project %q mode %q", c.App.Name, c.Project, c.Mode)
	}
	for _, want := range []string{
		"source: /DATA/AppData/big-bear-immich/upload",
		"/DATA/AppData/big-bear-immich/pgdata:/var/lib/postgresql/data",
		"TZ: Europe/London",
		"PUID: 1000",
	} {
		if !strings.Contains(c.App.Compose, want) {
			t.Errorf("compose lacks %q:\n%s", want, c.App.Compose)
		}
	}
	if strings.Contains(c.App.Compose, "$") {
		t.Errorf("unfilled variable left:\n%s", c.App.Compose)
	}

	// With no data folders to go by, $AppID is the project, as CasaOS sets it.
	stubHost(t)
	c, err = Convert("testdata/apps/excellent_tanthep/docker-compose.yml", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(c.App.Compose, "/DATA/AppData/excellent_tanthep/upload") {
		t.Errorf("want the project as $AppID:\n%s", c.App.Compose)
	}
}

func TestFillCasaVarsLeavesOtherVariables(t *testing.T) {
	stubHost(t)
	got := string(fillCasaVars([]byte("a: $AppID/${AppID} $TZ_X $TZ ${PGID} $APPID $PUIDX"), "x"))
	if want := "a: x/x $TZ_X Europe/London 1000 $APPID $PUIDX"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestNameFor(t *testing.T) {
	for _, tc := range [][3]string{
		{"Immich", "excellent_tanthep", "immich"},
		{"Home Assistant", "big-bear-ha", "home-assistant"},
		{"", "excellent_tanthep", "excellent_tanthep"},
		{"相册", "photos", "photos"},
	} {
		if got := nameFor(tc[0], tc[1]); got != tc[2] {
			t.Errorf("nameFor(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}

func TestConvertBroken(t *testing.T) {
	if _, err := Convert("testdata/apps/broken/docker-compose.yml", nil); err == nil {
		t.Error("want error for invalid YAML")
	}
}

func TestAppName(t *testing.T) {
	for in, want := range map[string]string{"Jellyfin": "jellyfin", "big bear.app": "big-bear-app", "--x--": "x", "": "app"} {
		if got := appName(in); got != want {
			t.Errorf("appName(%q) = %q, want %q", in, got, want)
		}
	}
}

// fakeDocker records docker CLI calls and answers ps/volume queries.
type fakeDocker struct {
	calls   []string
	running map[string]string // project -> "name\tstate" lines
	fail    map[string]bool   // command prefix -> fail
}

func (f *fakeDocker) run(_ context.Context, args ...string) (string, error) {
	cmd := strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	for p := range f.fail {
		if strings.HasPrefix(cmd, p) {
			return "boom", errors.New("boom")
		}
	}
	switch args[0] {
	case "ps":
		for proj, out := range f.running {
			if strings.Contains(cmd, "project="+proj+" ") {
				return out, nil
			}
		}
		return "", nil
	case "volume":
		return "", errors.New("no such volume")
	}
	return "ok", nil
}

func newTestModule(t *testing.T, fd *fakeDocker) (*Module, *[]string) {
	t.Helper()
	tmp := t.TempDir()
	var saved []string
	m := &Module{
		Apps:      &apps.Manager{Dir: filepath.Join(tmp, "apps")},
		CasaOSDir: "testdata/apps",
		StateDir:  filepath.Join(tmp, "migrate"),
		run:       fd.run,
		action: func(_ context.Context, name, action string) (string, error) {
			saved = append(saved, action+" "+name)
			return "", nil
		},
	}
	m.save = func(_ context.Context, a *apps.App) (string, error) {
		if err := os.MkdirAll(filepath.Join(m.Apps.Dir, a.Name), 0o755); err != nil {
			return "", err
		}
		saved = append(saved, "save "+a.Name)
		return "started", os.WriteFile(filepath.Join(m.Apps.Dir, a.Name, "app.json"), []byte(`{"name":"`+a.Name+`","image":"x"}`), 0o644)
	}
	return m, &saved
}

func TestScan(t *testing.T) {
	fd := &fakeDocker{running: map[string]string{"jellyfin": "jellyfin\trunning"}}
	m, _ := newTestModule(t, fd)
	found, list, err := m.Scan(context.Background())
	if err != nil || !found {
		t.Fatal(found, err)
	}
	got := map[string]Candidate{}
	for _, c := range list {
		got[c.Name] = c
	}
	if len(list) != 5 {
		t.Fatalf("want 5 candidates, got %d: %+v", len(list), list)
	}
	// Both Immich installs are titled Immich, so each keeps its project name.
	if got["excellent_tanthep"].Status != "ready" || got["immich"].Project != "immich" {
		t.Errorf("duplicate titles: %+v", list)
	}
	if j := got["jellyfin"]; j.Status != "ready" || j.State != "running" || j.Mode != ModeApp {
		t.Errorf("jellyfin = %+v", j)
	}
	if got["immich"].State != "none" || got["immich"].Mode != ModeStack {
		t.Errorf("immich = %+v", got["immich"])
	}
	if got["broken"].Status != "error" {
		t.Errorf("broken = %+v", got["broken"])
	}

	m.CasaOSDir = filepath.Join(t.TempDir(), "nope")
	if found, list, err := m.Scan(context.Background()); found || err != nil || len(list) != 0 {
		t.Errorf("missing CasaOS: %v %v %v", found, list, err)
	}
}

func TestMigrateSuccess(t *testing.T) {
	fd := &fakeDocker{running: map[string]string{"jellyfin": "jellyfin\trunning"}}
	m, saved := newTestModule(t, fd)
	out, err := m.Migrate(context.Background(), "jellyfin")
	if err != nil {
		t.Fatal(err, out)
	}
	src := filepath.Join("testdata/apps", "jellyfin", "docker-compose.yml")
	if !contains(fd.calls, "compose -p jellyfin -f "+src+" down") {
		t.Errorf("CasaOS copy not stopped: %v", fd.calls)
	}
	if strings.Join(*saved, ",") != "save jellyfin" {
		t.Errorf("saved = %v", *saved)
	}
	// Now it shows as migrated and can't be migrated twice.
	_, list, _ := m.Scan(context.Background())
	for _, c := range list {
		if c.Name == "jellyfin" && c.Status != "migrated" {
			t.Errorf("status after migrate = %s", c.Status)
		}
	}
	if _, err := m.Migrate(context.Background(), "jellyfin"); err == nil {
		t.Error("second migrate should fail")
	}
}

func TestMigrateStoppedAppStaysStopped(t *testing.T) {
	fd := &fakeDocker{running: map[string]string{"jellyfin": "jellyfin\texited"}}
	m, saved := newTestModule(t, fd)
	if _, err := m.Migrate(context.Background(), "jellyfin"); err != nil {
		t.Fatal(err)
	}
	if strings.Join(*saved, ",") != "save jellyfin,stop jellyfin" {
		t.Errorf("calls = %v", *saved)
	}
}

func TestMigrateRollsBack(t *testing.T) {
	fd := &fakeDocker{running: map[string]string{"jellyfin": "jellyfin\trunning"}}
	m, _ := newTestModule(t, fd)
	m.save = func(context.Context, *apps.App) (string, error) { return "port in use", errors.New("start failed") }
	out, err := m.Migrate(context.Background(), "jellyfin")
	if err == nil || !strings.Contains(err.Error(), "restored") {
		t.Fatalf("err = %v", err)
	}
	src := filepath.Join("testdata/apps", "jellyfin", "docker-compose.yml")
	if !contains(fd.calls, "compose -p jellyfin -f "+src+" up -d") {
		t.Errorf("CasaOS copy not restored: %v", fd.calls)
	}
	if !strings.Contains(out, "port in use") {
		t.Errorf("output should include the failure: %s", out)
	}
	if _, ok := m.record("jellyfin"); ok {
		t.Error("no record should be written on failure")
	}
}

func TestMigrateFallsBackToRemovingContainers(t *testing.T) {
	fd := &fakeDocker{running: map[string]string{"jellyfin": "jellyfin\trunning"}, fail: map[string]bool{"compose -p jellyfin": true}}
	m, _ := newTestModule(t, fd)
	if _, err := m.Migrate(context.Background(), "jellyfin"); err != nil {
		t.Fatal(err)
	}
	if !contains(fd.calls, "rm -f jellyfin") {
		t.Errorf("calls = %v", fd.calls)
	}
}

func TestMigrateRefusesConflictsAndErrors(t *testing.T) {
	m, _ := newTestModule(t, &fakeDocker{})
	dir := filepath.Join(m.Apps.Dir, "immich")
	_ = os.MkdirAll(dir, 0o755)
	_ = os.WriteFile(filepath.Join(dir, "app.json"), []byte(`{"name":"immich","image":"x"}`), 0o644)
	if _, err := m.Migrate(context.Background(), "immich"); err == nil || !strings.Contains(err.Error(), "already has") {
		t.Errorf("conflict: %v", err)
	}
	if _, err := m.Migrate(context.Background(), "broken"); err == nil {
		t.Error("broken should fail")
	}
	if _, err := m.Migrate(context.Background(), "nope"); !errors.Is(err, apps.ErrNotFound) {
		t.Errorf("unknown: %v", err)
	}
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func itoa(n int) string { return strconv.Itoa(n) }

func TestMigrateSkipsFailedPullAndRetries(t *testing.T) {
	fd := &fakeDocker{
		running: map[string]string{"jellyfin": "jellyfin\trunning"},
		fail:    map[string]bool{"image inspect": true, "pull ": true},
	}
	m, saved := newTestModule(t, fd)
	var waits []time.Duration
	m.sleep = func(d time.Duration) { waits = append(waits, d) }

	out, err := m.Migrate(context.Background(), "jellyfin")
	var pe *PullError
	if !errors.As(err, &pe) || pe.Image != "linuxserver/jellyfin:10.8.13" {
		t.Fatalf("err = %v", err)
	}
	if n := countPrefix(fd.calls, "pull "); n != 3 {
		t.Errorf("pull tries = %d, want 3 (%v)", n, fd.calls)
	}
	if len(waits) != 2 {
		t.Errorf("waits = %v", waits)
	}
	// CasaOS was never touched and nothing was created.
	if countPrefix(fd.calls, "compose") != 0 || countPrefix(fd.calls, "rm ") != 0 || len(*saved) != 0 {
		t.Errorf("CasaOS touched after a failed pull: %v %v", fd.calls, *saved)
	}
	if !strings.Contains(out, "try 3 of 3") {
		t.Errorf("log = %s", out)
	}

	// It stays ready, with the failure shown, so it can be retried.
	c := findCandidate(t, m, "jellyfin")
	if c.Status != "ready" || c.LastStage != "pull" || !strings.Contains(c.LastError, "couldn't download") || c.LastAttempt == nil {
		t.Fatalf("candidate after failed pull = %+v", c)
	}

	// The registry comes back: retry works and clears the failure.
	fd.fail = map[string]bool{"image inspect": true}
	if _, err := m.Migrate(context.Background(), "jellyfin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.attempt("jellyfin"); ok {
		t.Error("failure record should be cleared after a success")
	}
	if c := findCandidate(t, m, "jellyfin"); c.Status != "migrated" || c.LastError != "" {
		t.Errorf("after retry = %+v", c)
	}
}

func TestMigrateRecordsStartFailure(t *testing.T) {
	fd := &fakeDocker{running: map[string]string{"jellyfin": "jellyfin\trunning"}}
	m, _ := newTestModule(t, fd)
	m.save = func(context.Context, *apps.App) (string, error) { return "", errors.New("start failed") }
	if _, err := m.Migrate(context.Background(), "jellyfin"); err == nil {
		t.Fatal("want error")
	}
	if c := findCandidate(t, m, "jellyfin"); c.LastStage != "start" || c.Status != "ready" {
		t.Errorf("candidate = %+v", c)
	}
	if countPrefix(fd.calls, "pull ") != 0 {
		t.Error("an image already on the server must not be pulled")
	}
}

func TestImagesOfStack(t *testing.T) {
	a := &apps.App{Name: "s", Compose: "services:\n  web:\n    image: nginx:1\n  db:\n    image: postgres:16\n  worker:\n    image: nginx:1\n  built:\n    build: .\n"}
	if got := strings.Join(imagesOf(a), ","); got != "postgres:16,nginx:1" {
		t.Errorf("images = %s", got)
	}
	if got := imagesOf(&apps.App{Name: "x", Image: "redis:7"}); len(got) != 1 || got[0] != "redis:7" {
		t.Errorf("images = %v", got)
	}
}

func countPrefix(calls []string, p string) int {
	n := 0
	for _, c := range calls {
		if strings.HasPrefix(c, p) {
			n++
		}
	}
	return n
}

func findCandidate(t *testing.T, m *Module, name string) Candidate {
	t.Helper()
	_, list, err := m.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("%s not found", name)
	return Candidate{}
}

func TestScanKeepsTheNameOfAnAlreadyMigratedApp(t *testing.T) {
	m, _ := newTestModule(t, &fakeDocker{})
	src := filepath.Join("testdata/apps", "jellyfin", "docker-compose.yml")
	if err := m.writeRecord(Record{Name: "old-jellyfin", Source: src}); err != nil {
		t.Fatal(err)
	}
	_, list, err := m.Scan(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range list {
		if c.Source == src && (c.Name != "old-jellyfin" || c.Status != "migrated") {
			t.Errorf("got %+v", c)
		}
	}
}

func TestDropHostSizedLimit(t *testing.T) {
	for mib, keep := range map[int]bool{7800: false, 8000: false, 2048: true} {
		a := apps.App{Limits: &apps.Limits{MemoryMiB: mib}}
		dropHostSizedLimit(&a, 8000)
		if (a.Limits != nil) != keep {
			t.Errorf("%d MiB of 8000: kept %v, want %v", mib, a.Limits != nil, keep)
		}
	}
}
