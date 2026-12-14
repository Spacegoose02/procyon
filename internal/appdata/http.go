package appdata

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/appdata", authed(m.hOverview))
	mux.Handle("GET /api/appdata/plan", authed(m.hPlan))
	mux.Handle("GET /api/appdata/tidy", authed(m.hCurrent))
	mux.Handle("POST /api/appdata/tidy", authed(m.hBegin))
	mux.Handle("POST /api/appdata/leftovers/remove", authed(m.hRemoveLeftover))
	mux.Handle("GET /api/appdata/owners", authed(m.hProblems))
	mux.Handle("POST /api/appdata/owners/fix", authed(m.hFix))
	mux.Handle("PUT /api/appdata/access", authed(m.hAccess))
	mux.Handle("POST /api/appdata/access/apply", authed(m.hApply))
}

func (m *Module) hOverview(w http.ResponseWriter, r *http.Request) {
	ov, err := m.Overview(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSONResp(w, 200, map[string]any{"overview": ov, "job": m.Current()})
}

func (m *Module) hPlan(w http.ResponseWriter, r *http.Request) {
	p, err := m.Plan(r.Context(), r.URL.Query().Get("target"))
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSONResp(w, 200, p)
}

func (m *Module) hCurrent(w http.ResponseWriter, r *http.Request) {
	writeJSONResp(w, 200, map[string]any{"job": m.Current()})
}

func decode(r *http.Request, v any) error {
	err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v)
	if errors.Is(err, io.EOF) {
		return nil
	}
	return err
}

func (m *Module) hBegin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	j, err := m.Begin(r.Context(), body.Target, "manual")
	switch {
	case errors.Is(err, ErrBusy):
		writeJSONResp(w, 409, map[string]any{"error": err.Error(), "job": m.Current()})
	case err != nil:
		writeErr(w, 400, err)
	default:
		writeJSONResp(w, 202, map[string]any{"job": j})
	}
}

func (m *Module) hRemoveLeftover(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := m.RemoveLeftover(r.Context(), body.Path); err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSONResp(w, 200, map[string]any{"leftovers": m.leftovers()})
}

func (m *Module) hProblems(w http.ResponseWriter, r *http.Request) {
	ps, err := m.Problems(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSONResp(w, 200, map[string]any{"problems": ps})
}

func (m *Module) hFix(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Path string `json:"path"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	msg, err := m.FixOwner(r.Context(), body.Path)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSONResp(w, 200, map[string]any{"message": msg})
}

func (m *Module) hAccess(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Users []string `json:"users"`
		Write bool     `json:"write"`
	}
	if err := decode(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	st, err := m.SetAccess(r.Context(), body.Users, body.Write)
	if err != nil && st.Users == nil {
		writeErr(w, 400, err)
		return
	}
	writeJSONResp(w, 200, st)
}

func (m *Module) hApply(w http.ResponseWriter, r *http.Request) {
	_ = m.ApplyAccess(r.Context())
	writeJSONResp(w, 200, m.accessState())
}

func writeJSONResp(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSONResp(w, code, map[string]string{"error": err.Error()})
}
