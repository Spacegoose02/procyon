package scripts

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/scripts", authed(m.hList))
	mux.Handle("POST /api/scripts", authed(m.hSave))
	mux.Handle("GET /api/scripts/{id}", authed(m.hGet))
	mux.Handle("PUT /api/scripts/{id}", authed(m.hSave))
	mux.Handle("DELETE /api/scripts/{id}", authed(m.hDelete))
	mux.Handle("POST /api/scripts/{id}/run", authed(m.hRun))
	mux.Handle("POST /api/scripts/{id}/cancel", authed(m.hCancel))
	mux.Handle("POST /api/scripts/{id}/pause", authed(m.hPause))
	mux.Handle("GET /api/scripts/{id}/output", authed(m.hOutput))
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	l, err := m.List()
	reply(w, map[string]any{"scripts": l, "defaultBody": DefaultBody, "poolPath": m.PoolPath}, err)
}

func (m *Module) hGet(w http.ResponseWriter, r *http.Request) {
	d, err := m.Get(r.PathValue("id"))
	reply(w, d, err)
}

func (m *Module) hSave(w http.ResponseWriter, r *http.Request) {
	var in Input
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, MaxScriptBytes+64<<10)).Decode(&in); err != nil {
		writeErr(w, 400, err)
		return
	}
	d, err := m.Save(r.PathValue("id"), in)
	reply(w, d, err)
}

func (m *Module) hDelete(w http.ResponseWriter, r *http.Request) { ok(w, m.Delete(r.PathValue("id"))) }

func (m *Module) hRun(w http.ResponseWriter, r *http.Request) {
	id, err := m.RunNow(r.PathValue("id"), "manual")
	reply(w, map[string]string{"run": id}, err)
}

func (m *Module) hCancel(w http.ResponseWriter, r *http.Request) { ok(w, m.Cancel(r.PathValue("id"))) }

func (m *Module) hPause(w http.ResponseWriter, r *http.Request) {
	var body struct{ Paused bool }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ok(w, m.SetPaused(r.PathValue("id"), body.Paused))
}

// hOutput serves live output: GET ?run=<id>&offset=<n> returns what was
// written since offset. Without offset it returns the last 256 KB.
func (m *Module) hOutput(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	var (
		o   Output
		err error
	)
	if s := q.Get("offset"); s != "" {
		off, perr := strconv.ParseInt(s, 10, 64)
		if perr != nil {
			writeErr(w, 400, errors.New("bad offset"))
			return
		}
		o, err = m.ReadOutput(r.PathValue("id"), q.Get("run"), off, 256<<10)
	} else {
		o, err = m.Tail(r.PathValue("id"), q.Get("run"), 256<<10)
	}
	reply(w, o, err)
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
