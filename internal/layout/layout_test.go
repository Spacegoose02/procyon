package layout

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	l := Layout{}
	if err := l.Validate(); err != nil || l.Density != DensityComfy || l.Nav != NavSide || l.Widgets == nil {
		t.Fatalf("empty layout: %+v %v", l, err)
	}
	l = Layout{Density: " TV ", Nav: "Top", Widgets: []Widget{{ID: "apps", W: 12}, {ID: "plugin-quick-links", W: 6, H: 4, Hidden: true}}}
	if err := l.Validate(); err != nil || l.Density != DensityTV || l.Nav != NavTop {
		t.Fatalf("good layout: %+v %v", l, err)
	}
	bad := []Layout{
		{Density: "huge"},
		{Nav: "bottom"},
		{Widgets: []Widget{{ID: "Apps"}}},
		{Widgets: []Widget{{ID: "<script>"}}},
		{Widgets: []Widget{{ID: "apps"}, {ID: "apps"}}},
		{Widgets: []Widget{{ID: "apps", W: 13}}},
		{Widgets: []Widget{{ID: "apps", W: -1}}},
		{Widgets: []Widget{{ID: "apps", H: 25}}},
		{Widgets: make([]Widget, MaxWidgets+1)},
	}
	for i, b := range bad {
		if err := b.Validate(); err == nil {
			t.Errorf("bad layout %d passed: %+v", i, b)
		}
	}
}

func TestStore(t *testing.T) {
	s := &Store{Dir: t.TempDir()}
	l, err := s.Get(User)
	if err != nil || l.Density != DensityComfy || len(l.Widgets) != 0 {
		t.Fatalf("default: %+v %v", l, err)
	}
	if _, err := s.Set(User, Layout{Density: "compact", Widgets: []Widget{{ID: "vms", Hidden: true}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set("other", Layout{Density: "tv"}); err != nil {
		t.Fatal(err)
	}
	if l, _ = s.Get(User); l.Density != DensityCompact || len(l.Widgets) != 1 || !l.Widgets[0].Hidden {
		t.Fatalf("saved: %+v", l)
	}
	if l, _ = s.Get("other"); l.Density != DensityTV {
		t.Fatalf("other user: %+v", l)
	}
	fi, err := os.Stat(filepath.Join(s.Dir, File))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("file: %v %v", fi, err)
	}
	if err := s.Reset(User); err != nil {
		t.Fatal(err)
	}
	if l, _ = s.Get(User); l.Density != DensityComfy {
		t.Fatalf("after reset: %+v", l)
	}
	if l, _ = s.Get("other"); l.Density != DensityTV {
		t.Fatalf("reset touched another user: %+v", l)
	}
	// A hand-edited file with a bad layout falls back to the default.
	os.WriteFile(filepath.Join(s.Dir, File), []byte(`{"users":{"root":{"density":"giant"}}}`), 0o600)
	if l, err = s.Get(User); err != nil || l.Density != DensityComfy {
		t.Fatalf("bad saved layout: %+v %v", l, err)
	}
}

func TestHTTP(t *testing.T) {
	m := New(t.TempDir())
	mux := http.NewServeMux()
	m.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })
	do := func(method, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, "/api/layout", strings.NewReader(body)))
		return w
	}
	if w := do("PUT", `{"density":"tv","nav":"top","widgets":[{"id":"apps","w":8,"h":6}]}`); w.Code != 200 {
		t.Fatalf("PUT: %d %s", w.Code, w.Body)
	}
	if w := do("PUT", `{"density":"nope"}`); w.Code != 400 {
		t.Fatalf("bad PUT: %d", w.Code)
	}
	w := do("GET", "")
	var l Layout
	json.Unmarshal(w.Body.Bytes(), &l)
	if l.Density != "tv" || l.Nav != "top" || l.Widgets[0].W != 8 {
		t.Fatalf("GET: %s", w.Body)
	}
	if w := do("DELETE", ""); w.Code != 200 {
		t.Fatalf("DELETE: %d", w.Code)
	}
	json.Unmarshal(do("GET", "").Body.Bytes(), &l)
	if l.Density != "comfy" || len(l.Widgets) != 0 {
		t.Fatalf("after reset: %+v", l)
	}
}

func TestAITools(t *testing.T) {
	m := New(t.TempDir())
	tools := map[string]func(context.Context, json.RawMessage) (any, error){}
	for _, tl := range m.AITools() {
		tools[tl.Name] = tl.Run
		if (tl.Name == "layout_set") != tl.Confirm {
			t.Errorf("%s: Confirm = %v", tl.Name, tl.Confirm)
		}
	}
	if _, err := tools["layout_set"](context.Background(), json.RawMessage(`{"density":"compact","hide":["vms","ups"]}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := tools["layout_set"](context.Background(), json.RawMessage(`{"show":["ups"],"nav":"top"}`)); err != nil {
		t.Fatal(err)
	}
	res, _ := tools["layout_get"](context.Background(), nil)
	l := res.(Layout)
	if l.Density != "compact" || l.Nav != "top" || len(l.Widgets) != 2 || !l.Widgets[0].Hidden || l.Widgets[1].Hidden {
		t.Fatalf("layout = %+v", l)
	}
	if _, err := tools["layout_set"](context.Background(), json.RawMessage(`{"density":"huge"}`)); err == nil {
		t.Error("bad density accepted")
	}
	res, _ = tools["layout_set"](context.Background(), json.RawMessage(`{"reset":true}`))
	if l = res.(Layout); l.Density != "comfy" || len(l.Widgets) != 0 {
		t.Fatalf("reset = %+v", l)
	}
}
