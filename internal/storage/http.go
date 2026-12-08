package storage

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/storage/disks", authed(m.hDisks))
	mux.Handle("GET /api/storage/disks/{name}/smart", authed(m.hSmart))
	mux.Handle("POST /api/storage/disks/{name}/selftest", authed(m.hSelfTest))
	mux.Handle("POST /api/storage/disks/{name}/format", authed(m.hFormat))
	mux.Handle("GET /api/storage/mounts", authed(m.hMounts))
	mux.Handle("POST /api/storage/mount", authed(m.hMount))
	mux.Handle("POST /api/storage/unmount", authed(m.hUnmount))
}

// opCtx detaches from the request so a closed browser tab doesn't abort a
// format halfway.
func opCtx(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), d)
}

func (m *Module) hDisks(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	ov, err := m.Disks(ctx)
	reply(w, ov, err)
}

func (m *Module) hSmart(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), time.Minute)
	defer cancel()
	rep, err := m.Smart(ctx, r.PathValue("name"))
	reply(w, rep, err)
}

func (m *Module) hSelfTest(w http.ResponseWriter, r *http.Request) {
	var body struct{ Type string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.SelfTest(ctx, r.PathValue("name"), body.Type))
}

func (m *Module) hFormat(w http.ResponseWriter, r *http.Request) {
	var req FormatRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 30*time.Minute)
	defer cancel()
	p, err := m.Format(ctx, r.PathValue("name"), req)
	reply(w, p, err)
}

func (m *Module) hMounts(w http.ResponseWriter, r *http.Request) {
	ms, err := m.Mounts(r.Context())
	if ms == nil {
		ms = []Mount{}
	}
	reply(w, ms, err)
}

func (m *Module) hMount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Device string `json:"device"`
		Name   string `json:"name"`
		AtBoot bool   `json:"atBoot"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	p, err := m.Mount(ctx, body.Device, body.Name, body.AtBoot)
	reply(w, p, err)
}

func (m *Module) hUnmount(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Target string `json:"target"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.Unmount(ctx, body.Target))
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		code := 400
		if errors.Is(err, ErrNotFound) {
			code = 404
		}
		writeErr(w, code, err)
		return
	}
	writeJSON(w, 200, v)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(v)
}
