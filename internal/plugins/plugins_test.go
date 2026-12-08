package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

var update = flag.Bool("update", false, "rewrite the sha256 values in plugins/ (TestRepoIndex)")

type fakeRunner struct {
	up, down []string
	compose  map[string]string
	state    string
}

func (f *fakeRunner) Up(ctx context.Context, id string, b []byte) error {
	f.up = append(f.up, id)
	f.compose[id] = string(b)
	return nil
}
func (f *fakeRunner) Down(ctx context.Context, id string) error {
	f.down = append(f.down, id)
	return nil
}
func (f *fakeRunner) Status(ctx context.Context, id string) string {
	if f.state == "" {
		return "running"
	}
	return f.state
}

// web is a fake internet: URL -> body.
type web map[string]string

func (w web) fetch(ctx context.Context, u string, max int64) ([]byte, error) {
	b, ok := w[u]
	if !ok {
		return nil, fmt.Errorf("%s: 404 Not Found", u)
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("too large")
	}
	return []byte(b), nil
}

const srcURL = "https://plugins.test/index.json"

// publish puts a plugin (manifest + files) into the fake web and lists it in
// the index. It returns the manifest's sha256.
func (w web) publish(t *testing.T, mf Manifest, files map[string]string) string {
	t.Helper()
	mf.Files = map[string]string{}
	for p, body := range files {
		mf.Files[p] = sum([]byte(body))
		w["https://plugins.test/"+mf.ID+"/"+p] = body
	}
	b, _ := json.Marshal(mf)
	w["https://plugins.test/"+mf.ID+"/plugin.json"] = string(b)
	var idx Index
	_ = json.Unmarshal([]byte(w[srcURL]), &idx)
	entries := []IndexEntry{}
	for _, e := range idx.Plugins {
		if e.ID != mf.ID {
			entries = append(entries, e)
		}
	}
	entries = append(entries, IndexEntry{ID: mf.ID, Name: mf.Name, Version: mf.Version, Manifest: mf.ID + "/plugin.json", SHA256: sum(b)})
	ib, _ := json.Marshal(Index{Plugins: entries})
	w[srcURL] = string(ib)
	return sum(b)
}

func newTest(t *testing.T) (*Module, web, *fakeRunner) {
	t.Helper()
	dir := t.TempDir()
	w := web{}
	r := &fakeRunner{compose: map[string]string{}}
	m := New(dir, func() string { return filepath.Join(dir, "appdata") })
	m.Runner, m.Fetch = r, w.fetch
	if err := m.SetSources([]Source{{Name: "Test", URL: srcURL, Enabled: true}}); err != nil {
		t.Fatal(err)
	}
	return m, w, r
}

func TestManifestValidate(t *testing.T) {
	h := strings.Repeat("a", 64)
	good := Manifest{ID: "my-plugin", Name: "Mine", Version: "1.0.0", Files: map[string]string{"ui/main.js": h, "icon.svg": h}, Web: []string{"ui/main.js"},
		Settings: []Setting{{Key: "url", Label: "URL"}, {Key: "mode", Label: "Mode", Type: "select", Options: []string{"a", "b"}, Default: "a"}},
		Service:  &Service{Image: "ghcr.io/x/y:1", Port: 8080, Volumes: nil},
		Tools:    []Tool{{Name: "status", Description: "Get status", Path: "/tools/status", Schema: map[string]any{"type": "object"}}}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(m *Manifest){
		"id":           func(m *Manifest) { m.ID = "Bad_ID" },
		"version":      func(m *Manifest) { m.Version = "1 0" },
		"traversal":    func(m *Manifest) { m.Files["../x.js"] = h },
		"abs":          func(m *Manifest) { m.Files["/etc/x.js"] = h },
		"ext":          func(m *Manifest) { m.Files["run.sh"] = h },
		"hash":         func(m *Manifest) { m.Files["ui/main.js"] = "nope" },
		"web unlisted": func(m *Manifest) { m.Web = []string{"other.js"} },
		"setting type": func(m *Manifest) { m.Settings[0].Type = "color" },
		"dup setting":  func(m *Manifest) { m.Settings[1].Key = "url" },
		"select def":   func(m *Manifest) { m.Settings[1].Default = "c" },
		"port":         func(m *Manifest) { m.Service.Port = 0 },
		"image":        func(m *Manifest) { m.Service.Image = "x; rm -rf /" },
		"network":      func(m *Manifest) { m.Service.Network = "macvlan0" },
		"volume":       func(m *Manifest) { m.Service.Volumes = append(m.Service.Volumes, appsVolume("relative", "/data")) },
		"tool path":    func(m *Manifest) { m.Tools[0].Path = "http://evil" },
		"no service":   func(m *Manifest) { m.Service = nil },
		"homepage":     func(m *Manifest) { m.Homepage = "javascript:alert(1)" },
	}
	for name, f := range bad {
		b, _ := json.Marshal(good)
		var m Manifest
		_ = json.Unmarshal(b, &m)
		f(&m)
		if err := m.Validate(); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	if _, err := ParseManifest([]byte(`{"id":"x","name":"x","version":"1","surprise":1}`)); err == nil {
		t.Error("unknown field accepted")
	}
}

func TestPermissions(t *testing.T) {
	m := Manifest{ID: "p", Web: []string{"a.js"}, Service: &Service{Image: "img", Privileged: true, Volumes: []appVolume{{Host: "/mnt/user", Container: "/data", ReadOnly: true}}},
		Tools: []Tool{{Name: "go", Confirm: true}}}
	got := strings.Join(m.Permissions(), "\n")
	for _, want := range []string{"JavaScript", "image img", "privileged", "read /mnt/user", "plugin_p_go (asks you first)"} {
		if !strings.Contains(got, want) {
			t.Errorf("permissions miss %q:\n%s", want, got)
		}
	}
}

func TestCompareVersions(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{{"1.10.0", "1.9.2", 1}, {"1.0", "1.0.0", 0}, {"v2", "1.9", 1}, {"0.9", "1.0", -1}} {
		if got := CompareVersions(c.a, c.b); got != c.want {
			t.Errorf("%s vs %s = %d", c.a, c.b, got)
		}
	}
}

func TestInstallUpdateRemove(t *testing.T) {
	m, w, r := newTest(t)
	mf := Manifest{ID: "hello", Name: "Hello", Version: "1.0.0", Web: []string{"hello.js"},
		Settings: []Setting{{Key: "greeting", Label: "Greeting", Default: "hi"}, {Key: "key", Label: "API key", Type: "secret"}}}
	sha := w.publish(t, mf, map[string]string{"hello.js": "console.log(1)"})

	cat, srcs, err := m.Catalog(context.Background(), false)
	if err != nil || len(cat) != 1 || srcs[0].Error != "" || cat[0].Manifest != "https://plugins.test/hello/plugin.json" {
		t.Fatalf("catalog: %v %+v %+v", err, cat, srcs)
	}
	ref := Ref{Source: "Test", ID: "hello"}
	if _, err := m.Install(context.Background(), ref); err == nil {
		t.Fatal("install without review accepted")
	}
	rv, err := m.Review(context.Background(), ref)
	if err != nil || rv.SHA256 != sha || rv.Installed != "" {
		t.Fatalf("review: %v %+v", err, rv)
	}
	if _, err := m.Install(context.Background(), Ref{Source: "Test", ID: "hello", SHA256: strings.Repeat("0", 64)}); !errors.Is(err, ErrChanged) {
		t.Fatalf("changed manifest: %v", err)
	}
	ref.SHA256 = sha
	if _, err := m.Install(context.Background(), ref); err != nil {
		t.Fatal(err)
	}
	if len(r.up) != 0 {
		t.Fatal("service started for a plugin without one")
	}
	ui, _ := m.UIScripts()
	if len(ui) != 1 || ui[0].URL != "/api/plugins/hello/files/hello.js?v=1.0.0" {
		t.Fatalf("ui: %+v", ui)
	}
	if b, ct, err := m.File("hello", "hello.js"); err != nil || string(b) != "console.log(1)" || !strings.HasPrefix(ct, "text/javascript") {
		t.Fatalf("file: %v %q %q", err, b, ct)
	}
	if _, _, err := m.File("hello", "plugin.json"); err == nil {
		t.Fatal("unlisted file served")
	}

	// Settings: secrets are hidden and kept when left empty.
	if err := m.SaveSettings(context.Background(), "hello", map[string]string{"greeting": "yo", "key": "s3cret"}); err != nil {
		t.Fatal(err)
	}
	if err := m.SaveSettings(context.Background(), "hello", map[string]string{"greeting": "hey", "key": ""}); err != nil {
		t.Fatal(err)
	}
	sv, _ := m.Settings("hello")
	if sv[0].Value != "hey" || sv[1].Value != "" || !sv[1].Set {
		t.Fatalf("settings view: %+v", sv)
	}
	st, _ := m.load()
	if st.Plugins[0].Settings["key"] != "s3cret" {
		t.Fatal("secret lost")
	}
	if err := m.SaveSettings(context.Background(), "hello", map[string]string{"nope": "x"}); err == nil {
		t.Fatal("unknown setting accepted")
	}

	// Data survives removal.
	if err := m.SetData("hello", []byte(`{"links":[1]}`)); err != nil {
		t.Fatal(err)
	}
	if err := m.SetData("hello", []byte(`{bad`)); err == nil {
		t.Fatal("bad JSON stored")
	}

	// A tampered file is refused.
	mf.Version = "1.1.0"
	sha2 := w.publish(t, mf, map[string]string{"hello.js": "console.log(2)"})
	w["https://plugins.test/hello/hello.js"] = "tampered"
	if _, err := m.Install(context.Background(), Ref{Source: "Test", ID: "hello", SHA256: sha2}); err == nil || !strings.Contains(err.Error(), "sha256") {
		t.Fatalf("tampered file: %v", err)
	}
	w["https://plugins.test/hello/hello.js"] = "console.log(2)"
	// Review reads a stale cached index again instead of failing.
	if rv, err := m.Review(context.Background(), Ref{Source: "Test", ID: "hello"}); err != nil || rv.SHA256 != sha2 {
		t.Fatalf("review with a stale index: %v", err)
	}
	cat, _, _ = m.Catalog(context.Background(), true)
	if !cat[0].Update || cat[0].Installed != "1.0.0" {
		t.Fatalf("update not offered: %+v", cat[0])
	}
	uref, _ := m.UpdateRef("hello")
	uref.SHA256 = sha2
	if _, err := m.Install(context.Background(), uref); err != nil {
		t.Fatal(err)
	}
	if l, _ := m.List(context.Background()); l[0].Version != "1.1.0" || l[0].Settings[0].Value != "hey" {
		t.Fatalf("after update: %+v", l)
	}

	// Disabled plugins load no UI.
	if err := m.SetEnabled(context.Background(), "hello", false); err != nil {
		t.Fatal(err)
	}
	if ui, _ := m.UIScripts(); len(ui) != 0 {
		t.Fatal("disabled plugin UI loaded")
	}
	if err := m.Remove(context.Background(), "hello"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.pluginDir("hello")); !os.IsNotExist(err) {
		t.Fatal("plugin folder kept")
	}
	if _, err := os.Stat(m.dataFile("hello")); err != nil {
		t.Fatal("plugin data deleted")
	}
}

func TestServiceProxyAndTools(t *testing.T) {
	m, w, r := newTest(t)
	var gotToken, gotCookie, gotPath string
	svc := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		gotToken, gotCookie, gotPath = req.Header.Get("X-Procyon-Plugin-Token"), req.Header.Get("Cookie"), req.URL.Path
		if req.URL.Path == "/tools/echo" {
			b, _ := io.ReadAll(req.Body)
			rw.Header().Set("Content-Type", "application/json")
			fmt.Fprintf(rw, `{"you_sent":%s}`, b)
			return
		}
		http.SetCookie(rw, &http.Cookie{Name: "x", Value: "y"})
		fmt.Fprint(rw, "pong")
	}))
	defer svc.Close()

	mf := Manifest{ID: "svc", Name: "Svc", Version: "1", Settings: []Setting{{Key: "level", Label: "Level", Type: "number", Default: "3"}},
		Service: &Service{Image: "ghcr.io/x/svc:1", Port: 9000, Volumes: []appVolume{{Host: "{{DATA}}", Container: "/data"}}},
		Tools:   []Tool{{Name: "echo", Description: "Echo", Path: "/tools/echo", Confirm: true}}}
	sha := w.publish(t, mf, nil)
	if _, err := m.Install(context.Background(), Ref{Source: "Test", ID: "svc", SHA256: sha}); err != nil {
		t.Fatal(err)
	}
	compose := r.compose["svc"]
	st, _ := m.load()
	p := st.Plugins[0]
	for _, want := range []string{"image: ghcr.io/x/svc:1", "127.0.0.1:" + strconv.Itoa(p.HostPort) + ":9000", "io.procyon.plugin: svc",
		"PROCYON_SETTING_LEVEL: \"3\"", "PROCYON_PLUGIN_TOKEN: " + p.Token, filepath.Join(m.appdata(), "plugins", "svc") + ":/data"} {
		if !strings.Contains(compose, want) {
			t.Errorf("compose misses %q:\n%s", want, compose)
		}
	}
	// Point the plugin at the test server.
	port, _ := strconv.Atoi(svc.URL[strings.LastIndex(svc.URL, ":")+1:])
	st.Plugins[0].HostPort = port
	_ = m.save(st)

	mux := http.NewServeMux()
	m.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })
	req := httptest.NewRequest("GET", "/api/plugins/svc/api/ping", nil)
	req.Header.Set("Cookie", "procyon_session=secret")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Body.String() != "pong" || gotPath != "/ping" || gotToken != p.Token || gotCookie != "" || rec.Header().Get("Set-Cookie") != "" {
		t.Fatalf("proxy: %d %q path=%q token=%q cookie=%q setcookie=%q", rec.Code, rec.Body, gotPath, gotToken, gotCookie, rec.Header().Get("Set-Cookie"))
	}

	tools := m.AIDynamicTools()
	if len(tools) != 1 || tools[0].Name != "plugin_svc_echo" || !tools[0].Confirm {
		t.Fatalf("tools: %+v", tools)
	}
	out, err := tools[0].Run(context.Background(), json.RawMessage(`{"a":1}`))
	if b, _ := json.Marshal(out); err != nil || string(b) != `{"you_sent":{"a":1}}` {
		t.Fatalf("tool: %v %s", err, b)
	}

	if err := m.SaveSettings(context.Background(), "svc", map[string]string{"level": "x"}); err == nil {
		t.Fatal("bad number accepted")
	}
	if err := m.SaveSettings(context.Background(), "svc", map[string]string{"level": "5"}); err != nil || !strings.Contains(r.compose["svc"], `PROCYON_SETTING_LEVEL: "5"`) {
		t.Fatalf("settings not applied: %v", err)
	}
	if err := m.SetEnabled(context.Background(), "svc", false); err != nil || len(r.down) != 1 || len(m.AIDynamicTools()) != 0 {
		t.Fatalf("disable: %v %v", err, r.down)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/plugins/svc/api/ping", nil))
	if rec.Code != 404 {
		t.Fatalf("proxy to a disabled plugin: %d", rec.Code)
	}
}

func TestURLInstall(t *testing.T) {
	m, w, _ := newTest(t)
	mf := Manifest{ID: "solo", Name: "Solo", Version: "1"}
	w.publish(t, mf, nil)
	rv, err := m.Review(context.Background(), Ref{URL: "https://plugins.test/solo/"})
	if err != nil || rv.Source != "" || rv.ManifestURL != "https://plugins.test/solo/plugin.json" {
		t.Fatalf("%v %+v", err, rv)
	}
	if _, err := m.Review(context.Background(), Ref{URL: "file:///etc/passwd"}); err == nil {
		t.Fatal("file URL accepted")
	}
}

// TestRepoIndex checks the plugins published from this repository
// (plugins/index.json). Run with -update after changing a plugin's files to
// rewrite the sha256 values.
func TestRepoIndex(t *testing.T) {
	root := filepath.Join("..", "..", "plugins")
	ib, err := os.ReadFile(filepath.Join(root, "index.json"))
	if err != nil {
		t.Fatal(err)
	}
	var idx Index
	if err := json.Unmarshal(ib, &idx); err != nil {
		t.Fatal(err)
	}
	changed := false
	for i, e := range idx.Plugins {
		mpath := filepath.Join(root, filepath.FromSlash(e.Manifest))
		mb, err := os.ReadFile(mpath)
		if err != nil {
			t.Fatal(err)
		}
		mf, err := ParseManifest(mb)
		if err != nil {
			t.Fatalf("%s: %v", e.ID, err)
		}
		dirty := false
		for p, h := range mf.Files {
			fb, err := os.ReadFile(filepath.Join(filepath.Dir(mpath), filepath.FromSlash(p)))
			if err != nil {
				t.Fatal(err)
			}
			if sum(fb) != h {
				if !*update {
					t.Errorf("%s/%s: sha256 is %s (run go test ./internal/plugins -run TestRepoIndex -update)", e.ID, p, sum(fb))
				}
				mf.Files[p], dirty = sum(fb), true
			}
		}
		if dirty && *update {
			var raw map[string]any
			_ = json.Unmarshal(mb, &raw)
			raw["files"] = mf.Files
			mb, _ = json.MarshalIndent(raw, "", "  ")
			mb = append(mb, '\n')
			_ = os.WriteFile(mpath, mb, 0o644)
		}
		if mf.ID != e.ID || mf.Version != e.Version || mf.Name != e.Name {
			t.Errorf("%s: index id, name or version differs from plugin.json", e.ID)
		}
		if sum(mb) != e.SHA256 {
			if !*update {
				t.Errorf("%s: manifest sha256 is %s (run with -update)", e.ID, sum(mb))
			}
			idx.Plugins[i].SHA256, changed = sum(mb), true
		}
	}
	if changed && *update {
		b, _ := json.MarshalIndent(idx, "", "  ")
		_ = os.WriteFile(filepath.Join(root, "index.json"), append(b, '\n'), 0o644)
	}
}

type appVolume = apps.Volume

func appsVolume(host, container string) appVolume { return appVolume{Host: host, Container: container} }
