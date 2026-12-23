package store

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseUnraid(t *testing.T) {
	tp, err := ParseUnraid(read(t, "unraid-bingebandit.xml"))
	if err != nil {
		t.Fatal(err)
	}
	if tp.Name != "bingebandit" || tp.Title != "BingeBandit" || tp.Image != "ghcr.io/spacegoose02/bingebandit:latest" {
		t.Fatalf("basics wrong: %+v", tp.App)
	}
	if tp.WebUIPort != 8484 || tp.Category != "Media" {
		t.Errorf("webui=%d category=%q", tp.WebUIPort, tp.Category)
	}
	if len(tp.Ports) != 1 || tp.Ports[0].Host != 8484 {
		t.Errorf("ports: %+v", tp.Ports)
	}
	var appdata, media bool
	for _, v := range tp.Volumes {
		if v.Container == "/config" && v.Host == "{{APPDATA}}/bingebandit" {
			appdata = true
		}
		if v.Container == "/media" && v.ReadOnly {
			media = true
		}
	}
	if !appdata || !media {
		t.Errorf("volumes: %+v", tp.Volumes)
	}
	for _, d := range tp.Devices {
		if strings.HasPrefix(d, "/dev/dri") {
			t.Errorf("/dev/dri should go to the GPU picker, got device %q", d)
		}
	}
}

func TestParseCasaOS(t *testing.T) {
	tp, err := ParseCompose(read(t, "casaos-jellyfin.yml"), "x")
	if err != nil {
		t.Fatal(err)
	}
	if tp.IsStack() {
		t.Fatalf("single service should not be a stack:\n%s", tp.Compose)
	}
	if tp.Name != "jellyfin" || tp.Title != "Jellyfin" || tp.WebUIPort != 8097 || tp.GPU != apps.GPUIntel {
		t.Errorf("basics: %+v", tp.App)
	}
	if tp.Volumes[0].Host != "{{APPDATA}}/jellyfin/config" {
		t.Errorf("volume: %+v", tp.Volumes[0])
	}
	env := map[string]string{}
	for _, e := range tp.Env {
		env[e.Key] = e.Value
	}
	if env["TZ"] != "{{TZ}}" || env["PUID"] != "1000" {
		t.Errorf("env: %+v", tp.Env)
	}
	if tp.Ports[0].Desc != "WebUI HTTP Port" {
		t.Errorf("port desc: %+v", tp.Ports[0])
	}
	tp.Normalize()
	tp.Volumes[0].Host = "/srv/appdata/jellyfin/config"
	tp.Env[len(tp.Env)-1].Value = "UTC"
	if err := tp.Validate(); err != nil {
		t.Errorf("parsed app should validate: %v", err)
	}
}

func TestParseComposeStack(t *testing.T) {
	tp, err := ParseCompose(read(t, "stack.yml"), "My App")
	if err != nil {
		t.Fatal(err)
	}
	if !tp.IsStack() || tp.Name != "my-app" || tp.WebUIPort != 3000 {
		t.Fatalf("stack: name=%q port=%d stack=%v", tp.Name, tp.WebUIPort, tp.IsStack())
	}
	if !strings.Contains(tp.Compose, "{{APPDATA}}/my-app/data:/data") {
		t.Errorf("relative bind should move to appdata:\n%s", tp.Compose)
	}
	a := tp.App
	a.Compose = strings.ReplaceAll(a.Compose, "{{APPDATA}}", "/srv/appdata")
	a.Normalize()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := a.RenderCompose(false)
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	for _, want := range []string{"name: procyon-my-app", "io.procyon.app: my-app", "redis:8-alpine"} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
}

func TestParseComposeKeepsUnknownKeys(t *testing.T) {
	src := "services:\n  a:\n    image: busybox\n    command: [sleep, infinity]\n"
	tp, err := ParseCompose([]byte(src), "a")
	if err != nil {
		t.Fatal(err)
	}
	if !tp.IsStack() || !strings.Contains(tp.Compose, "sleep") {
		t.Fatalf("service with command: should become a stack, got %+v", tp.App)
	}
}

func TestParseUnraidRepoZip(t *testing.T) {
	good, err := os.ReadFile("testdata/unraid-bingebandit.xml")
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, b []byte) {
		w, _ := zw.Create(name)
		w.Write(b)
	}
	add("templates-main/unraid/bingebandit.xml", good)
	add("templates-main/unraid/copy.xml", good) // duplicate name: skipped
	add("templates-main/unraid/deprecated/old.xml", bytes.Replace(good, []byte("BingeBandit"), []byte("OldApp"), 1))
	add("templates-main/unraid/_template.xml", bytes.Replace(good, []byte("BingeBandit"), []byte("Placeholder"), 1))
	add("templates-main/unraid/retired.xml", bytes.Replace(bytes.Replace(good, []byte("BingeBandit"), []byte("Retired"), 1),
		[]byte("</Container>"), []byte("<Deprecated>true</Deprecated></Container>"), 1))
	add("templates-main/README.md", []byte("hi"))
	zw.Close()

	list, _, err := parseSource(KindUnraidRepo, buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "bingebandit" {
		t.Fatalf("got %+v", list)
	}
	if _, _, err := parseSource(KindUnraidRepo, []byte("not a zip")); err == nil {
		t.Fatal("bad zip accepted")
	}
}

func TestSafeLink(t *testing.T) {
	for in, want := range map[string]string{
		"https://example.com":     "https://example.com",
		" HTTP://example.com/x ":  "HTTP://example.com/x",
		"javascript:alert(1)":     "",
		" JavaScript:alert(1)":    "",
		"data:text/html,<script>": "",
		"//example.com":           "",
	} {
		if got := SafeLink(in); got != want {
			t.Errorf("SafeLink(%q) = %q, want %q", in, got, want)
		}
	}
	tpl, err := ParseAny([]byte(`{"name":"x","title":"X","image":"nginx","project":"javascript:alert(document.cookie)"}`), "x")
	if err != nil {
		t.Fatal(err)
	}
	if tpl.Project != "" {
		t.Fatalf("imported template kept project %q", tpl.Project)
	}
}

func TestCatalogBundles(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":1,"apps":[],"bundles":[{"id":"one"},{"id":"two"}]}`))
	}))
	defer srv.Close()
	c := &Catalog{}
	got := c.Bundles(context.Background(), []Source{
		{Name: "Friends", URL: srv.URL, Kind: KindProcyon, Enabled: true},
		{Name: "Off", URL: srv.URL + "/off", Kind: KindProcyon},
		{Name: "Unraid", URL: srv.URL + "/x.xml", Kind: KindUnraid, Enabled: true},
	})
	if len(got) != 2 || got[0].Source != "Friends" || string(got[1].Data) != `{"id":"two"}` {
		t.Fatalf("bundles = %+v", got)
	}
}

func TestCatalogThemes(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"version":1,"apps":[],"bundles":[{"id":"b"}],"themes":[{"id":"t1"}]}`))
	}))
	defer srv.Close()
	c := &Catalog{}
	src := []Source{{Name: "Friends", URL: srv.URL, Kind: KindProcyon, Enabled: true}}
	got := c.Themes(context.Background(), src)
	if len(got) != 1 || got[0].Source != "Friends" || string(got[0].Data) != `{"id":"t1"}` {
		t.Fatalf("themes = %+v", got)
	}
	// Bundles still come from the same cached download.
	if b := c.Bundles(context.Background(), src); len(b) != 1 || string(b[0].Data) != `{"id":"b"}` {
		t.Fatalf("bundles = %+v", b)
	}
}

func TestParseComposeKeepsLimits(t *testing.T) {
	for _, src := range []string{
		"services:\n  a:\n    image: busybox\n    cpus: 1.5\n    mem_limit: 1g\n",
		"services:\n  a:\n    image: busybox\n    deploy: {resources: {limits: {cpus: '1.5', memory: 1024M}}}\n",
	} {
		tp, err := ParseCompose([]byte(src), "a")
		if err != nil {
			t.Fatal(err)
		}
		if tp.IsStack() || tp.Limits == nil || tp.Limits.CPUs != 1.5 || tp.Limits.MemoryMiB != 1024 {
			t.Errorf("limits lost: stack=%v %+v", tp.IsStack(), tp.Limits)
		}
	}
	tp, err := ParseCompose([]byte("services:\n  a:\n    image: busybox\n    mem_limit: lots\n"), "a")
	if err != nil || !tp.IsStack() {
		t.Errorf("a limit the form can't show should keep the compose text: %+v %v", tp, err)
	}
}
