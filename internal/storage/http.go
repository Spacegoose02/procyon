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
	mux.Handle("GET /api/storage/pool", authed(m.hPool))
	mux.Handle("POST /api/storage/pool/disks", authed(m.hAddDisk))
	mux.Handle("DELETE /api/storage/pool/disks/{name}", authed(m.hRemoveDisk))
	mux.Handle("PUT /api/storage/pool/settings", authed(m.hPoolSettings))
	mux.Handle("PUT /api/storage/pool/system", authed(m.hPoolSystem))
	mux.Handle("PUT /api/storage/pool/cache", authed(m.hSetCache))
	mux.Handle("DELETE /api/storage/pool/cache", authed(m.hRemoveCache))
	mux.Handle("POST /api/storage/rebuild", authed(m.hRebuild))
	mux.Handle("POST /api/storage/rebuild/resume", authed(m.hRebuildResume))
	mux.Handle("POST /api/storage/rebuild/accept", authed(m.hRebuildAccept))
	mux.Handle("POST /api/storage/mover", authed(m.hMover))
	mux.Handle("POST /api/storage/parity/{kind}", authed(m.hParity))
	mux.Handle("GET /api/storage/parity/status", authed(m.hParityStatus))
	mux.Handle("POST /api/storage/tools/install", authed(m.hInstallTools))
}

func (m *Module) hPool(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	p, err := m.GetPool(ctx)
	reply(w, p, err)
}

func (m *Module) hAddDisk(w http.ResponseWriter, r *http.Request) {
	var body struct{ Partition, Role string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	mb, err := m.AddDisk(ctx, body.Partition, body.Role)
	reply(w, mb, err)
}

func (m *Module) hRemoveDisk(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.RemoveDisk(ctx, r.PathValue("name")))
}

func (m *Module) hPoolSettings(w http.ResponseWriter, r *http.Request) {
	var s PoolSettings
	if err := readJSON(r, &s); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	out, err := m.SetPoolSettings(ctx, s)
	reply(w, out, err)
}

func (m *Module) hPoolSystem(w http.ResponseWriter, r *http.Request) {
	var body struct {
		InPool    bool `json:"inPool"`
		ReserveGB int  `json:"reserveGB"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	_, err := m.SetSystemInPool(ctx, body.InPool, body.ReserveGB)
	reply(w, map[string]bool{"ok": true}, err)
}

func (m *Module) hSetCache(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Partition string `json:"partition"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	c, err := m.SetCache(ctx, body.Partition)
	reply(w, c, err)
}

func (m *Module) hRemoveCache(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.RemoveCache(ctx))
}

func (m *Module) hRebuild(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Disk      string `json:"disk"`      // disk2, parity1
		Partition string `json:"partition"` // the replacement, sdd1
		ReadOnly  bool   `json:"readOnly"`
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 5*time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.StartRebuild(ctx, body.Disk, body.Partition, body.ReadOnly))
}

func (m *Module) hRebuildResume(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 5*time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.ResumeRebuild(ctx))
}

func (m *Module) hRebuildAccept(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 2*time.Minute)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.AcceptRebuild(ctx))
}

func (m *Module) hMover(w http.ResponseWriter, r *http.Request) {
	reply(w, map[string]bool{"ok": true}, m.StartMover())
}

func (m *Module) hParity(w http.ResponseWriter, r *http.Request) {
	reply(w, map[string]bool{"ok": true}, m.StartParity(r.PathValue("kind")))
}

func (m *Module) hParityStatus(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	out, err := m.ParityStatus(ctx)
	reply(w, map[string]string{"output": out}, err)
}

func (m *Module) hInstallTools(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 10*time.Minute)
	defer cancel()
	out, err := m.InstallTools(ctx)
	reply(w, map[string]string{"output": out}, err)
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
