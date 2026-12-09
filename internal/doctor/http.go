package doctor

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// maxAge is how old a report can be before GET /api/doctor runs the checks
// again.
const maxAge = 10 * time.Minute

// Routes implements server.Module.
//
//	GET  /api/doctor        the latest report (runs the checks if it's old)
//	POST /api/doctor/run    run every check now
//	POST /api/doctor/fix    {id, action, target}: run a fix the report offers
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/doctor", authed(m.hGet))
	mux.Handle("POST /api/doctor/run", authed(m.hRun))
	mux.Handle("POST /api/doctor/fix", authed(m.hFix))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (m *Module) hGet(w http.ResponseWriter, r *http.Request) {
	rep := m.Last()
	// ?cached=1 never waits for a run (the dashboard uses it).
	if r.URL.Query().Get("cached") == "1" {
		writeJSON(w, 200, map[string]any{"report": rep})
		return
	}
	if rep == nil || m.now().Sub(rep.Time) > maxAge {
		var err error
		if rep, err = m.Run(r.Context()); err != nil {
			writeErr(w, 500, err)
			return
		}
	}
	writeJSON(w, 200, map[string]any{"report": rep})
}

func (m *Module) hRun(w http.ResponseWriter, r *http.Request) {
	rep, err := m.Run(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"report": rep})
}

func (m *Module) hFix(w http.ResponseWriter, r *http.Request) {
	var body struct{ ID, Action, Target string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	out, rep, err := m.ApplyFix(r.Context(), body.ID, body.Action, body.Target)
	if errors.Is(err, ErrNotOffered) {
		writeErr(w, 409, err)
		return
	}
	if err != nil {
		writeJSON(w, 502, map[string]any{"error": err.Error(), "output": out})
		return
	}
	writeJSON(w, 200, map[string]any{"output": out, "report": rep})
}
