package backups

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/backups", authed(m.hList))
	mux.Handle("GET /api/backups/password", authed(m.hGenPassword))
	mux.Handle("POST /api/backups/repos", authed(m.hSaveRepo))
	mux.Handle("PUT /api/backups/repos/{id}", authed(m.hSaveRepo))
	mux.Handle("DELETE /api/backups/repos/{id}", authed(m.hDeleteRepo))
	mux.Handle("GET /api/backups/repos/{id}/password", authed(m.hRepoPassword))
	mux.Handle("GET /api/backups/repos/{id}/snapshots", authed(m.hSnapshots))
	mux.Handle("GET /api/backups/repos/{id}/snapshots/{snap}/ls", authed(m.hBrowse))
	mux.Handle("POST /api/backups/repos/{id}/restore", authed(m.hRestore))
	mux.Handle("POST /api/backups/repos/{id}/cancel", authed(m.hCancelRepo))
	mux.Handle("POST /api/backups/jobs", authed(m.hSaveJob))
	mux.Handle("PUT /api/backups/jobs/{id}", authed(m.hSaveJob))
	mux.Handle("DELETE /api/backups/jobs/{id}", authed(m.hDeleteJob))
	mux.Handle("POST /api/backups/jobs/{id}/run", authed(m.hRun))
	mux.Handle("POST /api/backups/jobs/{id}/cancel", authed(m.hCancel))
	mux.Handle("POST /api/backups/jobs/{id}/pause", authed(m.hPause))
	mux.Handle("GET /api/backups/jobs/{id}/log", authed(m.hLog))
	mux.Handle("GET /api/backups/jobs/{id}/snapshots", authed(m.hJobSnapshots))
}

func opCtx(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), d)
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	ov, err := m.List(r.Context())
	reply(w, ov, err)
}

func (m *Module) hGenPassword(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]string{"password": GeneratePassword()})
}

func (m *Module) hSaveRepo(w http.ResponseWriter, r *http.Request) {
	var repo Repository
	if err := readJSON(r, &repo); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 3*time.Minute)
	defer cancel()
	view, created, err := m.SaveRepository(ctx, r.PathValue("id"), repo)
	reply(w, map[string]any{"repository": view, "initialized": created}, err)
}

func (m *Module) hDeleteRepo(w http.ResponseWriter, r *http.Request) {
	ok(w, m.DeleteRepository(r.PathValue("id")))
}

func (m *Module) hRepoPassword(w http.ResponseWriter, r *http.Request) {
	pw, err := m.RepoPassword(r.PathValue("id"))
	reply(w, map[string]string{"password": pw}, err)
}

func (m *Module) hSnapshots(w http.ResponseWriter, r *http.Request) {
	s, err := m.Snapshots(r.Context(), r.PathValue("id"), "")
	reply(w, s, err)
}

func (m *Module) hJobSnapshots(w http.ResponseWriter, r *http.Request) {
	s, err := m.Snapshots(r.Context(), "", r.PathValue("id"))
	reply(w, s, err)
}

func (m *Module) hBrowse(w http.ResponseWriter, r *http.Request) {
	e, err := m.Browse(r.Context(), r.PathValue("id"), r.PathValue("snap"), r.URL.Query().Get("path"))
	reply(w, e, err)
}

func (m *Module) hRestore(w http.ResponseWriter, r *http.Request) {
	var req RestoreRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err)
		return
	}
	ok(w, m.Restore(r.PathValue("id"), req))
}

func (m *Module) hCancelRepo(w http.ResponseWriter, r *http.Request) {
	ok(w, m.Cancel("repo:"+r.PathValue("id")))
}

func (m *Module) hSaveJob(w http.ResponseWriter, r *http.Request) {
	var j Job
	if err := readJSON(r, &j); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	v, err := m.SaveJob(ctx, r.PathValue("id"), j)
	reply(w, v, err)
}

func (m *Module) hDeleteJob(w http.ResponseWriter, r *http.Request) {
	ok(w, m.DeleteJob(r.PathValue("id")))
}

func (m *Module) hRun(w http.ResponseWriter, r *http.Request) {
	_, err := m.RunNow(r.PathValue("id"), "manual")
	ok(w, err)
}

func (m *Module) hCancel(w http.ResponseWriter, r *http.Request) { ok(w, m.Cancel(r.PathValue("id"))) }

func (m *Module) hPause(w http.ResponseWriter, r *http.Request) {
	var body struct{ Paused bool }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ok(w, m.SetPaused(r.PathValue("id"), body.Paused))
}

func (m *Module) hLog(w http.ResponseWriter, r *http.Request) {
	s, err := m.Log(r.PathValue("id"), 256<<10)
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(s))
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

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, v)
}

func ok(w http.ResponseWriter, err error) { reply(w, map[string]bool{"ok": true}, err) }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 256<<10)).Decode(v)
}
