package themes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func sample(id string) Theme {
	return Theme{ID: id, Name: "Sample", Base: "dark", Font: "mono", Effects: []string{"glow"}, Colors: Colors{
		Bg: "#000000", Panel: "#111111", Panel2: "#222", Line: "#333333", Text: "#ffffff", Muted: "#aaaaaa",
		Accent: "#ff00ff", Accent2: "#00ffff", OnAccent: "#000000", Red: "#ff0000", Amber: "#ffaa00", Green: "#00ff00cc",
	}}
}

func raw(t Theme) []byte { b, _ := json.Marshal(t); return b }

func TestBuiltin(t *testing.T) {
	list, err := Builtin()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) < 9 || list[0].ID != DefaultID || list[1].ID != "light" {
		t.Fatalf("builtin order: %v", list)
	}
	for _, th := range list {
		c := th.Colors
		// Built-in themes meet stricter readability checks than imports.
		if r := Contrast(c.Muted, c.Panel); r < 3 {
			t.Errorf("%s: muted on panel contrast %.2f", th.ID, r)
		}
		// Primary buttons are an accent → accent2 gradient.
		if r1, r2 := Contrast(c.OnAccent, c.Accent), Contrast(c.OnAccent, c.Accent2); max(r1, r2) < 4.5 || min(r1, r2) < 3 {
			t.Errorf("%s: button text on the accents contrast %.2f and %.2f", th.ID, r1, r2)
		}
		if r := Contrast(c.Text, c.Panel2); r < 4.5 {
			t.Errorf("%s: text on panel2 contrast %.2f", th.ID, r)
		}
	}
}

func TestValidateRejectsInjection(t *testing.T) {
	bad := []func(*Theme){
		func(t *Theme) { t.Colors.Bg = "red" },
		func(t *Theme) { t.Colors.Bg = "#000;}body{display:none" },
		func(t *Theme) { t.Colors.Accent = "url(https://evil.example/x.png)" },
		func(t *Theme) { t.Colors.Text = "var(--bg)" },
		func(t *Theme) { t.Colors.Line = "" },
		func(t *Theme) { t.Font = "Comic Sans\"; src:url(x)" },
		func(t *Theme) { t.Effects = []string{"marquee"} },
		func(t *Theme) { t.Effects = []string{"glow", "glow"} },
		func(t *Theme) { t.ID = "../etc" },
		func(t *Theme) { t.ID = "Big" },
		func(t *Theme) { t.Name = "" },
		func(t *Theme) { t.Name = strings.Repeat("x", 41) },
		func(t *Theme) { t.Description = "line\nbreak" },
		func(t *Theme) { t.Base = "dim" },
		func(t *Theme) { t.Version = 2 },
		func(t *Theme) { t.Colors.Text = "#111111" }, // unreadable on #000
	}
	for i, f := range bad {
		th := sample("x")
		f(&th)
		if err := Validate(&th); err == nil {
			t.Errorf("case %d: accepted %+v", i, th)
		}
	}
	th := sample("ok-1")
	if err := Validate(&th); err != nil {
		t.Fatal(err)
	}
}

func TestParseStrict(t *testing.T) {
	if _, err := Parse([]byte(`{"id":"a","name":"A","base":"dark","css":"body{}"}`)); err == nil {
		t.Error("unknown key accepted")
	}
	th := sample("a")
	th.Source = "Built-in"
	if _, err := Parse(raw(th)); err == nil {
		t.Error("source accepted")
	}
	got, err := Parse(Export(sample("a")))
	if err != nil || got.Version != 1 || got.ID != "a" {
		t.Fatalf("round trip: %+v %v", got, err)
	}
}

func TestModuleFlow(t *testing.T) {
	ctx := context.Background()
	good := sample("friends-theme")
	good.Name = "Friends"
	m := &Module{Dir: t.TempDir(), Community: func(context.Context) []Remote {
		return []Remote{
			{Source: "Friends", Data: raw(good)},
			{Source: "Friends", Data: raw(sample("phosphor"))},                       // id taken by a built-in
			{Source: "Friends", Data: []byte(`{"id":"x","colors":{"bg":"url(x)"}}`)}, // invalid
		}
	}}
	if a := m.Active(); a.ID != DefaultID {
		t.Fatalf("default active = %s", a.ID)
	}
	ov, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(ov.Problems) != 2 || ov.Themes[len(ov.Themes)-1].ID != "friends-theme" || ov.Themes[len(ov.Themes)-1].Source != "Friends" {
		t.Fatalf("list: %+v", ov)
	}

	// A built-in.
	if _, err := m.Apply(ctx, "arcade"); err != nil || m.Active().ID != "arcade" {
		t.Fatalf("apply arcade: %v", err)
	}
	// A community theme is kept as a snapshot when the source drops it.
	if _, err := m.Apply(ctx, "friends-theme"); err != nil {
		t.Fatal(err)
	}
	m.Community = nil
	if a := m.Active(); a.ID != "friends-theme" || a.Colors.Accent != "#ff00ff" {
		t.Fatalf("snapshot active = %+v", a)
	}
	if ov, _ := m.List(ctx); ov.Active != "friends-theme" {
		t.Fatalf("list active = %s", ov.Active)
	}
	if _, err := m.Apply(ctx, "nope"); err == nil {
		t.Fatal("unknown theme applied")
	}

	// Import, replace, delete.
	if _, err := m.Import(raw(sample("procyon")), false); err == nil {
		t.Fatal("import replaced a built-in")
	}
	mine := sample("mine")
	if _, err := m.Import(raw(mine), true); err != nil || m.Active().ID != "mine" {
		t.Fatalf("import: %v", err)
	}
	mine.Name = "Mine v2"
	if _, err := m.Import(raw(mine), false); err != nil {
		t.Fatal(err)
	}
	if a := m.Active(); a.Name != "Mine v2" || a.Source != "Custom" {
		t.Fatalf("replaced = %+v", a)
	}
	if err := m.Delete("phosphor"); err == nil {
		t.Fatal("deleted a built-in")
	}
	if err := m.Delete("mine"); err != nil || m.Active().ID != DefaultID {
		t.Fatalf("delete: %v, active %s", err, m.Active().ID)
	}
}

func TestRoutes(t *testing.T) {
	m := &Module{Dir: t.TempDir()}
	mux := http.NewServeMux()
	authed := func(fn http.HandlerFunc) http.Handler { return fn }
	m.Routes(mux, authed)
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	if w := do("PUT", "/api/themes/active", `{"id":"wasteland"}`); w.Code != 200 {
		t.Fatalf("apply: %d %s", w.Code, w.Body)
	}
	w := do("GET", "/api/themes/active", "")
	var got Theme
	_ = json.Unmarshal(w.Body.Bytes(), &got)
	if got.ID != "wasteland" || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("active: %s", w.Body)
	}
	w = do("GET", "/api/themes/wasteland/export", "")
	if !strings.Contains(w.Header().Get("Content-Disposition"), "wasteland.procyon-theme.json") || strings.Contains(w.Body.String(), "source") {
		t.Fatalf("export: %v %s", w.Header(), w.Body)
	}
	exported := strings.Replace(w.Body.String(), `"wasteland"`, `"my-wasteland"`, 1)
	if w := do("POST", "/api/themes?apply=1", exported); w.Code != 200 {
		t.Fatalf("import: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/themes", `{"id":"x","css":"*{}"}`); w.Code != 400 {
		t.Fatalf("bad import: %d", w.Code)
	}
	if w := do("DELETE", "/api/themes/my-wasteland", ""); w.Code != 200 {
		t.Fatalf("delete: %d %s", w.Code, w.Body)
	}
	if w := do("DELETE", "/api/themes/my-wasteland", ""); w.Code != 404 {
		t.Fatalf("delete again: %d", w.Code)
	}
}
