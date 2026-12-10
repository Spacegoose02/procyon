package layout

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// User is the account whose layout the web UI reads and writes. Only root
// signs in to the web UI today (see docs/USERS.md); the file is keyed by
// user so more accounts can get their own layouts later.
const User = "root"

// Module serves /api/layout.
type Module struct {
	Store *Store
}

// New returns the layout module for a state folder.
func New(dir string) *Module { return &Module{Store: &Store{Dir: dir}} }

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/layout", authed(m.get))
	mux.Handle("PUT /api/layout", authed(m.put))
	mux.Handle("DELETE /api/layout", authed(m.reset))
}

func (m *Module) get(w http.ResponseWriter, r *http.Request) {
	l, err := m.Store.Get(User)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, l)
}

func (m *Module) put(w http.ResponseWriter, r *http.Request) {
	var l Layout
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&l); err != nil {
		writeErr(w, 400, err)
		return
	}
	l, err := m.Store.Set(User, l)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, l)
}

func (m *Module) reset(w http.ResponseWriter, r *http.Request) {
	if err := m.Store.Reset(User); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, Default())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// AITools lets the assistant read and change the dashboard layout.
func (m *Module) AITools() []ai.Tool {
	ids := "Built-in widget ids: stat-apps, stat-memory, stat-disks, stat-gpu, stat-load (server stats), assistant (the ask box), " +
		"ups, widgets (custom widgets), vms, apps (the app cards). Plugin widgets start with plugin-."
	return []ai.Tool{
		{
			Name: "layout_get",
			Description: "Read the dashboard layout: density (compact, comfy or tv), navigation (side = sidebar, top = top bar) and the " +
				"widgets in display order with their width (1 to 12 columns, 0 = default), height (rows of 40 px, 0 = fit) and hidden flag. " + ids,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.Store.Get(User) },
		},
		{
			Name: "layout_set",
			Description: "Change the dashboard layout. Every field is optional: density (compact, comfy or tv for a wall screen), nav " +
				"(side or top), hide and show (lists of widget ids), and widgets (the whole ordered list, replacing the current one). " +
				"reset: true goes back to the default layout first. The change shows the next time the dashboard opens. " + ids,
			Confirm: true,
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"density": map[string]any{"type": "string", "enum": []string{DensityCompact, DensityComfy, DensityTV}},
				"nav":     map[string]any{"type": "string", "enum": []string{NavSide, NavTop}},
				"hide":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"show":    map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"widgets": map[string]any{"type": "array", "items": map[string]any{"type": "object", "properties": map[string]any{
					"id": map[string]any{"type": "string"}, "w": map[string]any{"type": "integer"}, "h": map[string]any{"type": "integer"},
					"hidden": map[string]any{"type": "boolean"}}, "required": []string{"id"}}},
				"reset": map[string]any{"type": "boolean"},
			}},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					Density, Nav string
					Hide, Show   []string
					Widgets      *[]Widget
					Reset        bool
				}
				if len(in) > 0 {
					if err := json.Unmarshal(in, &p); err != nil {
						return nil, err
					}
				}
				return m.Apply(p.Reset, p.Density, p.Nav, p.Widgets, p.Hide, p.Show)
			},
		},
	}
}

// Apply changes the layout the way layout_set describes and saves it.
func (m *Module) Apply(reset bool, density, nav string, widgets *[]Widget, hide, show []string) (Layout, error) {
	l := Default()
	if !reset {
		var err error
		if l, err = m.Store.Get(User); err != nil {
			return l, err
		}
	}
	if density != "" {
		l.Density = density
	}
	if nav != "" {
		l.Nav = nav
	}
	if widgets != nil {
		l.Widgets = *widgets
	}
	setHidden := func(id string, hidden bool) {
		for i := range l.Widgets {
			if l.Widgets[i].ID == id {
				l.Widgets[i].Hidden = hidden
				return
			}
		}
		if hidden {
			l.Widgets = append(l.Widgets, Widget{ID: id, Hidden: true})
		}
	}
	for _, id := range hide {
		setHidden(id, true)
	}
	for _, id := range show {
		setHidden(id, false)
	}
	return m.Store.Set(User, l)
}
