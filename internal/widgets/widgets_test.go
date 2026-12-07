package widgets

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func TestParse(t *testing.T) {
	base, _ := url.Parse("http://myserver:8080/widget.json")
	d, err := Parse([]byte(`{
		"type": "SCORES", "title": "  NFL  ", "link": "/games", "refresh": 5,
		"items": [
			{"away": {"name": "BUF", "score": 21, "logo": "/l/buf.png"}, "home": {"name": "KC", "score": "24"}, "sub": "Q4", "status": "LIVE"},
			{"label": "bad link", "link": "javascript:alert(1)", "image": "data:image/png;base64,xx", "status": "weird"},
			{"label": 72.50, "value": true},
			{"sub": "no label, value or image: dropped"}
		]}`), base)
	if err != nil {
		t.Fatal(err)
	}
	if d.Type != TypeScoreboard || d.Title != "NFL" || d.Refresh != MinRefresh || d.Version != 1 {
		t.Fatalf("top level: %+v", d)
	}
	if d.Link != "http://myserver:8080/games" {
		t.Errorf("link = %q", d.Link)
	}
	if len(d.Items) != 3 {
		t.Fatalf("items = %d", len(d.Items))
	}
	g := d.Items[0]
	if g.Away.Score != "21" || g.Away.Logo != "http://myserver:8080/l/buf.png" || g.Home.Score != "24" || g.Status != "live" {
		t.Errorf("game: %+v %+v %+v", g, g.Away, g.Home)
	}
	if b := d.Items[1]; b.Link != "" || b.Image != "" || b.Status != "" {
		t.Errorf("unsafe values kept: %+v", b)
	}
	if n := d.Items[2]; n.Label != "72.5" || n.Value != "true" {
		t.Errorf("number formatting: %+v", n)
	}
}

func TestParseLimits(t *testing.T) {
	items := make([]map[string]string, 80)
	for i := range items {
		items[i] = map[string]string{"label": strings.Repeat("x", 500)}
	}
	b, _ := json.Marshal(map[string]any{"type": "nope", "items": items})
	d, err := Parse(b, nil)
	if err != nil {
		t.Fatal(err)
	}
	if d.Type != TypeList || len(d.Items) != MaxItems || len([]rune(d.Items[0].Label)) != MaxText || d.Refresh != DefaultRefresh {
		t.Errorf("limits not applied: type=%s items=%d label=%d", d.Type, len(d.Items), len([]rune(d.Items[0].Label)))
	}
	if _, err := Parse([]byte(`{"version": 2}`), nil); err == nil {
		t.Error("expected error for version 2")
	}
	if _, err := Parse([]byte(`<html>`), nil); err == nil {
		t.Error("expected error for non-JSON")
	}
}

func TestFetcherCacheAndErrors(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/ok":
			w.Write([]byte(`{"type":"stat","refresh":600,"items":[{"label":"Temp","value":41,"icon":"/i.png"}]}`))
		case "/big":
			w.Write([]byte(`{"items":[{"label":"` + strings.Repeat("x", MaxBody) + `"}]}`))
		default:
			http.Error(w, "nope", 500)
		}
	}))
	defer srv.Close()
	var f Fetcher
	ctx := t.Context()
	for range 3 {
		d, err := f.Get(ctx, Source{URL: srv.URL + "/ok", Public: "http://nas.local:9999"})
		if err != nil {
			t.Fatal(err)
		}
		if d.Items[0].Icon != "http://nas.local:9999/i.png" {
			t.Errorf("public rewrite: %q", d.Items[0].Icon)
		}
	}
	if hits.Load() != 1 {
		t.Errorf("expected 1 fetch (cached), got %d", hits.Load())
	}
	if _, err := f.Get(ctx, Source{URL: srv.URL + "/big"}); err == nil || !strings.Contains(err.Error(), "larger") {
		t.Errorf("big: %v", err)
	}
	if _, err := f.Get(ctx, Source{URL: srv.URL + "/500"}); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("500: %v", err)
	}
	if _, err := f.Get(ctx, Source{URL: "file:///etc/passwd"}); err == nil {
		t.Error("file URL accepted")
	}
}

func TestModule(t *testing.T) {
	app := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"type":"media","items":[{"label":"Dune","image":"/p/dune.jpg"}]}`))
	}))
	defer app.Close()
	_, port, _ := strings.Cut(strings.TrimPrefix(app.URL, "http://"), ":")
	p, _ := strconv.Atoi(port)

	dir := t.TempDir()
	appDir := filepath.Join(dir, "apps", "cinemask")
	os.MkdirAll(appDir, 0o755)
	js, _ := json.Marshal(apps.App{Name: "cinemask", Image: "x", WebUIPort: p, Widget: &apps.Widget{Path: "/procyon-widget.json"}})
	os.WriteFile(filepath.Join(appDir, "app.json"), js, 0o644)

	m := &Module{Dir: dir, Apps: &apps.Manager{Dir: filepath.Join(dir, "apps")}}
	mux := http.NewServeMux()
	m.Routes(mux, func(fn http.HandlerFunc) http.Handler { return fn })
	do := func(method, path, body string) (int, string) {
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Host = "nas.local"
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Code, rec.Body.String()
	}

	code, body := do("GET", "/api/widgets/app.cinemask", "")
	if code != 200 || !strings.Contains(body, `"image":"http://nas.local:`+port+`/p/dune.jpg"`) {
		t.Fatalf("app widget: %d %s", code, body)
	}
	if code, _ := do("POST", "/api/widgets/custom", `{"title":"x","url":"ftp://a"}`); code != 400 {
		t.Errorf("bad custom accepted: %d", code)
	}
	code, body = do("POST", "/api/widgets/custom", `{"title":"Local","url":"`+app.URL+`/w"}`)
	if code != 200 {
		t.Fatalf("create: %d %s", code, body)
	}
	var c Custom
	json.Unmarshal([]byte(body), &c)
	code, body = do("GET", "/api/widgets/"+c.ID, "")
	if code != 200 || !strings.Contains(body, "nas.local:"+port) {
		t.Errorf("custom loopback rewrite: %d %s", code, body)
	}
	code, body = do("GET", "/api/widgets", "")
	if code != 200 || !strings.Contains(body, `"id":"app.cinemask"`) || !strings.Contains(body, c.ID) {
		t.Errorf("list: %d %s", code, body)
	}
	if code, body := do("PUT", "/api/widgets/custom/"+c.ID, `{"title":"Frame","kind":"iframe","url":"https://example.com"}`); code != 200 || !strings.Contains(body, `"height":300`) {
		t.Errorf("update: %d %s", code, body)
	}
	if code, _ := do("DELETE", "/api/widgets/custom/"+c.ID, ""); code != 200 {
		t.Errorf("delete: %d", code)
	}
	if code, _ := do("DELETE", "/api/widgets/custom/"+c.ID, ""); code != 404 {
		t.Errorf("second delete: %d", code)
	}
	if code, _ := do("GET", "/api/widgets/app.nope", ""); code != 404 {
		t.Errorf("unknown app: %d", code)
	}
}
