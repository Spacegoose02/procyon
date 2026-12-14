package updates

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/updates", authed(m.overview))
	mux.Handle("GET /api/updates/history", authed(m.history))
	mux.Handle("PUT /api/updates/settings", authed(m.putSettings))
	mux.Handle("POST /api/updates/check", authed(m.checkAll))
	mux.Handle("POST /api/updates/update-all", authed(m.updateAll))
	mux.Handle("POST /api/updates/apps/{name}/check", authed(m.checkOne))
	mux.Handle("POST /api/updates/apps/{name}/update", authed(m.updateOne))
	mux.Handle("POST /api/updates/apps/{name}/rollback", authed(m.rollbackOne))
	mux.Handle("POST /api/updates/apps/{name}/start", authed(m.startOne))
	mux.Handle("GET /api/updates/apps/{name}/progress", authed(m.progressOne))
	mux.Handle("POST /api/updates/cleanup", authed(m.cleanup))
}

// opCtx detaches long operations from the browser connection.
func opCtx(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), d)
}

func (m *Module) overview(w http.ResponseWriter, r *http.Request) {
	o, err := m.Overview(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, o)
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	h := append([]Result{}, m.load().History...)
	m.mu.Unlock()
	writeJSON(w, 200, h)
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	var s Settings
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(&s); err != nil {
		writeErr(w, 400, err)
		return
	}
	s, err := m.SaveSettings(s)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, s)
}

func (m *Module) checkAll(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 10*time.Minute)
	defer cancel()
	if _, err := m.CheckAll(ctx); err != nil {
		writeErr(w, 409, err)
		return
	}
	m.overview(w, r)
}

func (m *Module) checkOne(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	v, err := m.CheckApp(ctx, r.PathValue("name"))
	if errors.Is(err, apps.ErrNotFound) {
		writeErr(w, 404, err)
		return
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, v)
}

func (m *Module) updateOne(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 30*time.Minute)
	defer cancel()
	res, err := m.Update(ctx, r.PathValue("name"), "manual")
	m.result(w, res, err)
}

// startOne starts an update in the background for the update dialog, which
// follows it with GET .../progress. A busy app answers 409 with its current
// progress, so the dialog can follow an update that is already running.
func (m *Module) startOne(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	err := m.Start(name, "manual")
	switch {
	case errors.Is(err, apps.ErrNotFound):
		writeErr(w, 404, err)
	case err != nil:
		writeJSON(w, 409, map[string]any{"error": err.Error(), "progress": m.GetProgress(name)})
	default:
		writeJSON(w, 202, m.GetProgress(name))
	}
}

func (m *Module) progressOne(w http.ResponseWriter, r *http.Request) {
	p := m.GetProgress(r.PathValue("name"))
	if p == nil {
		writeErr(w, 404, errors.New("no update has run for this app since Procyon started"))
		return
	}
	writeJSON(w, 200, p)
}

func (m *Module) rollbackOne(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 30*time.Minute)
	defer cancel()
	res, err := m.Rollback(ctx, r.PathValue("name"), "manual")
	m.result(w, res, err)
}

func (m *Module) cleanup(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 30*time.Minute)
	defer cancel()
	c, err := m.Cleanup(ctx, "manual")
	switch {
	case errors.Is(err, errCleaning):
		writeErr(w, 409, err)
	case err != nil:
		writeJSON(w, 500, map[string]any{"error": err.Error(), "cleanup": c})
	default:
		writeJSON(w, 200, c)
	}
}

func (m *Module) result(w http.ResponseWriter, res Result, err error) {
	switch {
	case errors.Is(err, apps.ErrNotFound):
		writeErr(w, 404, err)
	case err != nil && res.Outcome == "":
		writeErr(w, 409, err) // busy, nothing to roll back
	case err != nil:
		writeJSON(w, 400, map[string]any{"error": err.Error(), "output": res.Output, "result": res})
	default:
		writeJSON(w, 200, map[string]any{"output": res.Output, "result": res})
	}
}

// updateAll updates every app with an update in the background, one at a
// time. The page polls GET /api/updates to follow it.
func (m *Module) updateAll(w http.ResponseWriter, r *http.Request) {
	o, err := m.Overview(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	var names []string
	for _, a := range o.Apps {
		if a.Available && a.Busy == "" {
			names = append(names, a.Name)
		}
	}
	m.mu.Lock()
	if m.batch {
		m.mu.Unlock()
		writeErr(w, 409, errors.New("updates are already running"))
		return
	}
	m.batch = true
	m.mu.Unlock()
	go func() {
		defer func() { m.mu.Lock(); m.batch = false; m.mu.Unlock() }()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Hour)
		defer cancel()
		m.UpdateMany(ctx, names, "manual")
	}()
	writeJSON(w, 202, map[string]any{"apps": names})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
