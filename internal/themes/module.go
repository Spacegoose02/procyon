package themes

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
)

// StateFile keeps the chosen theme and the user's own themes, in the Procyon
// state folder (so it is part of configuration backups).
const StateFile = "themes.json"

// MaxCustom caps the themes a user can import or make.
const MaxCustom = 100

// ErrNotFound is returned for an unknown theme id.
var ErrNotFound = errors.New("theme not found")

// Remote is a theme published by an App Store source.
type Remote struct {
	Source string
	Data   json.RawMessage
}

// Module implements server.Module and ai.ToolProvider.
type Module struct {
	Dir string // Procyon state folder
	// Community returns the themes published by the enabled App Store sources
	// (the "themes" list of a Procyon index.json). nil: none.
	Community func(ctx context.Context) []Remote

	mu sync.Mutex
}

type state struct {
	// Active is the chosen theme's id.
	Active string `json:"active,omitempty"`
	// Snapshot is a copy of the chosen theme when it came from an App Store
	// source, so it keeps working if the source drops it or goes offline.
	Snapshot *Theme `json:"snapshot,omitempty"`
	// Custom are themes the user imported or made.
	Custom []Theme `json:"custom,omitempty"`
}

func (m *Module) path() string { return filepath.Join(m.Dir, StateFile) }

func (m *Module) load() (state, error) {
	var s state
	b, err := os.ReadFile(m.path())
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return s, fmt.Errorf("%s: %v", StateFile, err)
	}
	// The file is ours, but a restored backup could be old or hand-edited:
	// drop anything that no longer validates.
	s.Custom = slices.DeleteFunc(s.Custom, func(t Theme) bool { return Validate(&t) != nil })
	if s.Snapshot != nil && Validate(s.Snapshot) != nil {
		s.Snapshot = nil
	}
	return s, nil
}

func (m *Module) save(s state) error {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	tmp := m.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.path())
}

// Overview is the theme list for the Settings page.
type Overview struct {
	Active string  `json:"active"`
	Themes []Theme `json:"themes"`
	// Problems are community themes that were skipped, and why.
	Problems []string `json:"problems,omitempty"`
}

// List returns every theme: built-in, then the user's own, then community
// themes. A community theme whose id is taken is skipped.
func (m *Module) List(ctx context.Context) (Overview, error) {
	m.mu.Lock()
	s, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Overview{}, err
	}
	list, err := Builtin()
	if err != nil {
		return Overview{}, err
	}
	taken := map[string]string{}
	for _, t := range list {
		taken[t.ID] = "a built-in theme"
	}
	for _, t := range s.Custom {
		t.Source = "Custom"
		taken[t.ID] = "your own themes"
		list = append(list, t)
	}
	var problems []string
	var community []Theme
	if m.Community != nil {
		for _, r := range m.Community(ctx) {
			t, err := Parse(r.Data)
			if err != nil {
				problems = append(problems, r.Source+": "+err.Error())
				continue
			}
			if other, ok := taken[t.ID]; ok {
				problems = append(problems, fmt.Sprintf("%s: theme %s is skipped, %s already has a theme with that id", r.Source, t.ID, other))
				continue
			}
			taken[t.ID] = r.Source
			t.Source = r.Source
			community = append(community, *t)
		}
	}
	slices.SortStableFunc(community, func(a, b Theme) int { return strings.Compare(a.Name, b.Name) })
	list = append(list, community...)
	active := s.Active
	if active == "" || !slices.ContainsFunc(list, func(t Theme) bool { return t.ID == active }) {
		// A snapshot keeps a community theme that its source dropped.
		if s.Snapshot != nil && s.Snapshot.ID == active {
			snap := *s.Snapshot
			snap.Source = "Saved copy"
			list = append(list, snap)
		} else {
			active = DefaultID
		}
	}
	return Overview{Active: active, Themes: list, Problems: problems}, nil
}

// Active returns the chosen theme without contacting any store source, so it
// is fast enough for the login page.
func (m *Module) Active() Theme {
	m.mu.Lock()
	s, _ := m.load()
	m.mu.Unlock()
	builtin, _ := Builtin()
	for _, t := range builtin {
		if t.ID == s.Active {
			return t
		}
	}
	for _, t := range s.Custom {
		if t.ID == s.Active {
			t.Source = "Custom"
			return t
		}
	}
	if s.Snapshot != nil && s.Snapshot.ID == s.Active {
		return *s.Snapshot
	}
	for _, t := range builtin {
		if t.ID == DefaultID {
			return t
		}
	}
	return Theme{}
}

// Find returns a theme by id from List.
func (m *Module) Find(ctx context.Context, id string) (Theme, error) {
	ov, err := m.List(ctx)
	if err != nil {
		return Theme{}, err
	}
	for _, t := range ov.Themes {
		if t.ID == id {
			return t, nil
		}
	}
	return Theme{}, fmt.Errorf("%w: %s", ErrNotFound, id)
}

// Apply makes a theme the active one.
func (m *Module) Apply(ctx context.Context, id string) (Theme, error) {
	t, err := m.Find(ctx, id)
	if err != nil {
		return Theme{}, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load()
	if err != nil {
		return Theme{}, err
	}
	s.Active, s.Snapshot = t.ID, nil
	if t.Source != "Built-in" && t.Source != "Custom" {
		snap := t
		s.Snapshot = &snap
	}
	return t, m.save(s)
}

// Import adds or replaces one of the user's own themes. It can't replace a
// built-in theme. The theme is applied when apply is true.
func (m *Module) Import(raw []byte, apply bool) (Theme, error) {
	t, err := Parse(raw)
	if err != nil {
		return Theme{}, err
	}
	builtin, err := Builtin()
	if err != nil {
		return Theme{}, err
	}
	if slices.ContainsFunc(builtin, func(b Theme) bool { return b.ID == t.ID }) {
		return Theme{}, fmt.Errorf("%s is a built-in theme's id: give your theme another id", t.ID)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load()
	if err != nil {
		return Theme{}, err
	}
	if i := slices.IndexFunc(s.Custom, func(c Theme) bool { return c.ID == t.ID }); i >= 0 {
		s.Custom[i] = *t
	} else {
		if len(s.Custom) >= MaxCustom {
			return Theme{}, fmt.Errorf("you have %d themes, the most Procyon keeps: delete one first", MaxCustom)
		}
		s.Custom = append(s.Custom, *t)
	}
	if apply {
		s.Active, s.Snapshot = t.ID, nil
	}
	t.Source = "Custom"
	return *t, m.save(s)
}

// Delete removes one of the user's own themes. If it was active, Procyon
// goes back to the default theme.
func (m *Module) Delete(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, err := m.load()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(s.Custom, func(c Theme) bool { return c.ID == id })
	if i < 0 {
		return fmt.Errorf("%w: %s is not one of your themes (built-in and store themes can't be deleted)", ErrNotFound, id)
	}
	s.Custom = slices.Delete(s.Custom, i, i+1)
	if s.Active == id {
		s.Active = ""
	}
	return m.save(s)
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	// Public: the login page is themed too. It shows only colors and the
	// theme's name.
	mux.HandleFunc("GET /api/themes/active", m.hActive)
	mux.Handle("GET /api/themes", authed(m.hList))
	mux.Handle("PUT /api/themes/active", authed(m.hApply))
	mux.Handle("POST /api/themes", authed(m.hImport))
	mux.Handle("GET /api/themes/{id}/export", authed(m.hExport))
	mux.Handle("DELETE /api/themes/{id}", authed(m.hDelete))
}

func (m *Module) hActive(w http.ResponseWriter, r *http.Request) {
	t := m.Active()
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, t)
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	ov, err := m.List(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, ov)
}

func (m *Module) hApply(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID string `json:"id"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	t, err := m.Apply(r.Context(), body.ID)
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, t)
}

// hImport takes a theme file as the body. ?apply=1 also applies it.
func (m *Module) hImport(w http.ResponseWriter, r *http.Request) {
	raw, err := readAll(w, r, 32<<10)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	t, err := m.Import(raw, r.URL.Query().Get("apply") == "1")
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, t)
}

func (m *Module) hExport(w http.ResponseWriter, r *http.Request) {
	t, err := m.Find(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s.procyon-theme.json"`, t.ID))
	_, _ = w.Write(Export(t))
}

func (m *Module) hDelete(w http.ResponseWriter, r *http.Request) {
	if err := m.Delete(r.PathValue("id")); err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func readAll(w http.ResponseWriter, r *http.Request, limit int64) ([]byte, error) {
	return io.ReadAll(http.MaxBytesReader(w, r.Body, limit))
}

func code(err error) int {
	if errors.Is(err, ErrNotFound) {
		return 404
	}
	return 400
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
