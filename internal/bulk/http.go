package bulk

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/bulk", authed(m.current))
	mux.Handle("GET /api/bulk/plan/{action}", authed(m.plan))
	mux.Handle("POST /api/bulk/{action}", authed(m.begin))
}

// current answers the last run ({"job": null} before the first).
func (m *Module) current(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"job": m.Current()})
}

// plan lists what a run would do, in order, without doing it.
func (m *Module) plan(w http.ResponseWriter, r *http.Request) {
	items, err := m.Plan(r.Context(), r.PathValue("action"), nil)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"items": items})
}

// begin starts a run. The body may limit it: {"apps": ["a", "b"]}.
func (m *Module) begin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Apps []string `json:"apps"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&body); err != nil && !errors.Is(err, io.EOF) {
		writeErr(w, 400, err)
		return
	}
	for i, a := range body.Apps {
		body.Apps[i] = strings.TrimSpace(a)
	}
	j, err := m.Begin(r.Context(), r.PathValue("action"), body.Apps, "manual")
	switch {
	case errors.Is(err, ErrBusy):
		writeJSON(w, 409, map[string]any{"error": err.Error(), "job": m.Current()})
	case errors.Is(err, ErrNothing):
		writeErr(w, 409, err)
	case err != nil:
		writeErr(w, 400, err)
	default:
		writeJSON(w, 202, map[string]any{"job": j})
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
