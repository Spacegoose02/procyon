package bundles

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/bundles", authed(m.hList))
	mux.Handle("GET /api/bundles/job", authed(m.hJob))
	mux.Handle("POST /api/bundles/{id}/plan", authed(m.hPlan))
	mux.Handle("POST /api/bundles/{id}/install", authed(m.hInstall))
	mux.Handle("DELETE /api/bundles/{id}", authed(m.hRemove))
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	l, problems, err := m.List(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]any{"bundles": l, "problems": problems, "job": m.CurrentJob()})
}

func (m *Module) hJob(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"job": m.CurrentJob()})
}

func decodeReq(w http.ResponseWriter, r *http.Request) (Request, error) {
	var req Request
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	err := dec.Decode(&req)
	return req, err
}

func (m *Module) hPlan(w http.ResponseWriter, r *http.Request) {
	req, err := decodeReq(w, r)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	p, err := m.Plan(ctx, r.PathValue("id"), req)
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, p.Redacted())
}

func (m *Module) hInstall(w http.ResponseWriter, r *http.Request) {
	req, err := decodeReq(w, r)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	j, err := m.Start(ctx, r.PathValue("id"), req)
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 202, map[string]any{"job": j})
}

func (m *Module) hRemove(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
	defer cancel()
	removed, err := m.Remove(ctx, r.PathValue("id"))
	if err != nil {
		writeJSON(w, code(err), map[string]any{"error": err.Error(), "removed": removed})
		return
	}
	writeJSON(w, 200, map[string]any{"removed": removed})
}

func code(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrBusy):
		return 409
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
