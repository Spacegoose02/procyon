package plugins

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/plugins", authed(m.hList))
	mux.Handle("GET /api/plugins/catalog", authed(m.hCatalog))
	mux.Handle("GET /api/plugins/ui", authed(m.hUI))
	mux.Handle("GET /api/plugins/sources", authed(m.hSources))
	mux.Handle("PUT /api/plugins/sources", authed(m.hSetSources))
	mux.Handle("POST /api/plugins/review", authed(m.hReview))
	mux.Handle("POST /api/plugins/install", authed(m.hInstall))
	mux.Handle("GET /api/plugins/{id}/review-update", authed(m.hReviewUpdate))
	mux.Handle("POST /api/plugins/{id}/enable", authed(m.hEnable))
	mux.Handle("DELETE /api/plugins/{id}", authed(m.hRemove))
	mux.Handle("GET /api/plugins/{id}/settings", authed(m.hSettings))
	mux.Handle("PUT /api/plugins/{id}/settings", authed(m.hSaveSettings))
	mux.Handle("GET /api/plugins/{id}/files/{path...}", authed(m.hFile))
	mux.Handle("GET /api/plugins/{id}/data", authed(m.hData))
	mux.Handle("PUT /api/plugins/{id}/data", authed(m.hSetData))
	mux.Handle("/api/plugins/{id}/api/{path...}", authed(m.hProxy))
}

func opCtx(r *http.Request, d time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), d)
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	l, err := m.List(r.Context())
	reply(w, l, err)
}

func (m *Module) hCatalog(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	l, s, err := m.Catalog(ctx, r.URL.Query().Get("refresh") == "1")
	reply(w, map[string]any{"plugins": l, "sources": s}, err)
}

func (m *Module) hUI(w http.ResponseWriter, r *http.Request) {
	l, err := m.UIScripts()
	reply(w, l, err)
}

func (m *Module) hSources(w http.ResponseWriter, r *http.Request) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	reply(w, st.Sources, err)
}

func (m *Module) hSetSources(w http.ResponseWriter, r *http.Request) {
	var list []Source
	if err := readJSON(r, &list); err != nil {
		writeErr(w, 400, err)
		return
	}
	ok(w, m.SetSources(list))
}

func (m *Module) hReview(w http.ResponseWriter, r *http.Request) {
	var ref Ref
	if err := readJSON(r, &ref); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	rv, err := m.Review(ctx, ref)
	reply(w, rv, err)
}

func (m *Module) hReviewUpdate(w http.ResponseWriter, r *http.Request) {
	ref, err := m.UpdateRef(r.PathValue("id"))
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	ctx, cancel := opCtx(r, time.Minute)
	defer cancel()
	rv, err := m.Review(ctx, ref)
	reply(w, map[string]any{"ref": ref, "review": rv}, err)
}

func (m *Module) hInstall(w http.ResponseWriter, r *http.Request) {
	var ref Ref
	if err := readJSON(r, &ref); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 15*time.Minute)
	defer cancel()
	p, err := m.Install(ctx, ref)
	reply(w, p, err)
}

func (m *Module) hEnable(w http.ResponseWriter, r *http.Request) {
	var body struct{ Enabled bool }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 10*time.Minute)
	defer cancel()
	ok(w, m.SetEnabled(ctx, r.PathValue("id"), body.Enabled))
}

func (m *Module) hRemove(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r, 5*time.Minute)
	defer cancel()
	ok(w, m.Remove(ctx, r.PathValue("id")))
}

func (m *Module) hSettings(w http.ResponseWriter, r *http.Request) {
	s, err := m.Settings(r.PathValue("id"))
	reply(w, s, err)
}

func (m *Module) hSaveSettings(w http.ResponseWriter, r *http.Request) {
	var vals map[string]string
	if err := readJSON(r, &vals); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r, 5*time.Minute)
	defer cancel()
	ok(w, m.SaveSettings(ctx, r.PathValue("id"), vals))
}

func (m *Module) hFile(w http.ResponseWriter, r *http.Request) {
	b, ct, err := m.File(r.PathValue("id"), r.PathValue("path"))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=3600")
	// SVGs are served as images, never as documents that run scripts.
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; sandbox")
	_, _ = w.Write(b)
}

func (m *Module) hData(w http.ResponseWriter, r *http.Request) {
	b, err := m.Data(r.PathValue("id"))
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(b)
}

func (m *Module) hSetData(w http.ResponseWriter, r *http.Request) {
	b, err := io.ReadAll(http.MaxBytesReader(w, r.Body, MaxDataBytes+1))
	if err != nil {
		writeErr(w, 400, fmt.Errorf("plugin data is larger than %d KB", MaxDataBytes>>10))
		return
	}
	ok(w, m.SetData(r.PathValue("id"), b))
}

// running returns an enabled plugin and its manifest, for the proxy and tools.
func (m *Module) running(id string) (Installed, *Manifest, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Installed{}, nil, err
	}
	i := find(st, id)
	if i < 0 || !st.Plugins[i].Enabled {
		return Installed{}, nil, ErrNotFound
	}
	mf, err := m.manifest(id)
	if err != nil {
		return Installed{}, nil, err
	}
	if mf.Service == nil {
		return Installed{}, nil, errors.New("this plugin has no service")
	}
	return st.Plugins[i], mf, nil
}

// hProxy forwards /api/plugins/<id>/api/<path> to the plugin's service. The
// session cookie is not passed on; the service gets X-Procyon-Plugin-Token
// instead, so it can tell requests from Procyon apart from anything else.
func (m *Module) hProxy(w http.ResponseWriter, r *http.Request) {
	p, mf, err := m.running(r.PathValue("id"))
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	target, _ := url.Parse(m.serviceURL(p, mf))
	rest := "/" + r.PathValue("path")
	proxy := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.URL.Path = rest
			pr.Out.URL.RawPath = ""
			pr.Out.Header.Del("Cookie")
			pr.Out.Header.Del("Authorization")
			pr.Out.Header.Set("X-Procyon-Plugin-Token", p.Token)
			pr.Out.Header.Set("X-Forwarded-Prefix", "/api/plugins/"+p.ID+"/api")
		},
		ModifyResponse: func(res *http.Response) error {
			res.Header.Del("Set-Cookie")
			return nil
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			writeErr(w, 502, errors.New("the plugin's service is not answering: "+strings.TrimPrefix(err.Error(), "dial tcp ")))
		},
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<20)
	proxy.ServeHTTP(w, r)
}

func code(err error) int {
	switch {
	case errors.Is(err, ErrNotFound):
		return 404
	case errors.Is(err, ErrChanged):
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
