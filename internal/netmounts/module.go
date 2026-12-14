package netmounts

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"time"
)

// Routes registers /api/netmounts/*.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/netmounts", authed(m.hList))
	mux.Handle("POST /api/netmounts", authed(m.hCreate))
	mux.Handle("PUT /api/netmounts/{name}", authed(m.hUpdate))
	mux.Handle("DELETE /api/netmounts/{name}", authed(m.hDelete))
	mux.Handle("POST /api/netmounts/{name}/mount", authed(m.hMount(true)))
	mux.Handle("POST /api/netmounts/{name}/unmount", authed(m.hMount(false)))
	mux.Handle("POST /api/netmounts/scan", authed(m.hScan))
	mux.Handle("POST /api/netmounts/browse", authed(m.hBrowse))
	mux.Handle("POST /api/netmounts/tools/install", authed(m.hInstall))
}

// saveBody is a Remote plus an optional password (null keeps the saved one).
type saveBody struct {
	Remote
	Password *string `json:"password"`
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func reply(w http.ResponseWriter, v any, err error) {
	if err == nil {
		writeJSON(w, 200, v)
		return
	}
	code := 500
	switch {
	case errors.Is(err, ErrBad):
		code = 400
	case errors.Is(err, fs.ErrNotExist):
		code = 404
	}
	writeJSON(w, code, map[string]any{"error": err.Error(), "result": v})
}

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<16)).Decode(v); err != nil {
		return bad("bad request body: %v", err)
	}
	return nil
}

// opCtx outlives a closed browser tab so a mount isn't cut off halfway.
func opCtx(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), d)
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	ov, err := m.List()
	reply(w, ov, err)
}

func (m *Module) hCreate(w http.ResponseWriter, r *http.Request) { m.hSave(w, r, "") }
func (m *Module) hUpdate(w http.ResponseWriter, r *http.Request) {
	m.hSave(w, r, r.PathValue("name"))
}

func (m *Module) hSave(w http.ResponseWriter, r *http.Request, old string) {
	var b saveBody
	if err := readJSON(r, &b); err != nil {
		reply(w, nil, err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	res, err := m.Save(ctx, old, b.Remote, b.Password)
	if err != nil && res.Name != "" && !errors.Is(err, ErrBad) {
		// Saved but not mounted: say so, and still return the remote.
		writeJSON(w, 200, map[string]any{"remote": res, "warning": err.Error()})
		return
	}
	reply(w, map[string]any{"remote": res}, err)
}

func (m *Module) hDelete(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.Delete(ctx, r.PathValue("name")))
}

func (m *Module) hMount(on bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := opCtx(r, time.Minute)
		defer cancel()
		res, err := m.SetMounted(ctx, r.PathValue("name"), on)
		reply(w, res, err)
	}
}

func (m *Module) hScan(w http.ResponseWriter, r *http.Request) {
	list, err := m.Scan(r.Context())
	reply(w, list, err)
}

func (m *Module) hBrowse(w http.ResponseWriter, r *http.Request) {
	var req BrowseRequest
	if err := readJSON(r, &req); err != nil {
		reply(w, nil, err)
		return
	}
	list, err := m.Browse(r.Context(), req)
	reply(w, list, err)
}

func (m *Module) hInstall(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 10*time.Minute)
	defer cancel()
	out, err := m.InstallTools(ctx)
	reply(w, map[string]string{"output": out}, err)
}
