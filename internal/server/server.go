// Package server is Procyon's HTTP API and static web UI.
package server

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/docker"
	"github.com/Spacegoose02/procyon/internal/gpu"
	"github.com/Spacegoose02/procyon/internal/store"
	"github.com/Spacegoose02/procyon/internal/upgrade"
)

const cookieName = "procyon_session"

// Module is an optional feature (terminal, files, widgets, migration...)
// that adds its own routes. Keep each module in its own package so features
// can be developed independently.
type Module interface {
	// Routes registers the module's handlers. Wrap every handler with authed
	// unless it must be public. Use paths under /api/<module>/.
	Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler)
}

// Server wires everything together.
type Server struct {
	Modules []Module
	Version string
	Apps    *apps.Manager
	Config  *config.Store
	Catalog *store.Catalog
	Web     fs.FS
	// Restart is called after a successful self-upgrade. Defaults to exiting
	// so systemd (Restart=always) starts the new binary.
	Restart func()
	// SetupDone is called once the first password is set. Optional.
	SetupDone func()

	loginOnce sync.Once
	logins    *loginLimiter
}

// Handler returns the root HTTP handler.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	// Public. The writes still need the X-Procyon header: without it, any
	// web page the owner visits could set the first password with a
	// cross-site form post before the owner does. Setup also needs the
	// one-time setup code (see SetupAllowed).
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("POST /api/setup", csrf(s.setup))
	mux.HandleFunc("POST /api/login", csrf(s.login))
	mux.HandleFunc("POST /api/logout", csrf(s.logout))
	// Authenticated
	a := s.authed
	mux.Handle("GET /api/apps", a(s.listApps))
	mux.Handle("POST /api/apps", a(s.createApp))
	mux.Handle("GET /api/apps/{name}", a(s.getApp))
	mux.Handle("PUT /api/apps/{name}", a(s.updateApp))
	mux.Handle("DELETE /api/apps/{name}", a(s.removeApp))
	mux.Handle("GET /api/apps/{name}/logs", a(s.appLogs))
	mux.Handle("GET /api/apps/{name}/compose", a(s.appCompose))
	mux.Handle("POST /api/apps/{name}/{action}", a(s.appAction))
	mux.Handle("GET /api/templates", a(s.templates))
	mux.Handle("POST /api/store/import", a(s.storeImport))
	mux.Handle("GET /api/store/sources", a(s.getSources))
	mux.Handle("PUT /api/store/sources", a(s.putSources))
	mux.Handle("POST /api/compose/services", a(s.composeServices))
	mux.Handle("GET /api/system", a(s.system))
	mux.Handle("GET /api/settings", a(s.getSettings))
	mux.Handle("PUT /api/settings", a(s.putSettings))
	mux.Handle("POST /api/password", a(s.changePassword))
	mux.Handle("GET /api/upgrade", a(s.upgradeCheck))
	mux.Handle("POST /api/upgrade", a(s.upgradeApply))
	for _, m := range s.Modules {
		m.Routes(mux, s.authed)
	}
	// UI
	mux.Handle("/", uiCSP(http.FileServerFS(s.Web)))
	return securityHeaders(mux)
}

// uiCSP sets a Content-Security-Policy on the static UI. Scripts only load
// from this origin (app.js, module scripts, vendored libraries and installed
// plugins' files), so an injected javascript: link or inline script can't
// run even if some text slips past h(). Styles stay open because the UI sets
// style attributes; frames and connections stay open for iframe widgets,
// noVNC and the terminal.
func uiCSP(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy",
			"script-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'")
		h.ServeHTTP(w, r)
	})
}

// csrf requires the X-Procyon header on a public write. Browsers can't add
// a custom header to a cross-site request without a CORS preflight, which
// Procyon never allows.
func csrf(fn http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-Procyon") != "1" {
			writeErr(w, http.StatusForbidden, errors.New("missing X-Procyon header"))
			return
		}
		fn(w, r)
	}
}

func securityHeaders(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("X-Frame-Options", "DENY")
		w.Header().Set("Referrer-Policy", "same-origin")
		h.ServeHTTP(w, r)
	})
}

// authed requires a valid session and, for writes, the X-Procyon header
// (a simple CSRF guard: browsers can't add custom headers cross-site).
// Authed is exported for modules and tests.
func (s *Server) Authed(fn http.HandlerFunc) http.Handler { return s.authed(fn) }

// SessionValid reports whether the request carries a live session. Modules
// that upgrade to websockets use it (they can't use the X-Procyon header).
func (s *Server) SessionValid(r *http.Request) bool { return s.loggedIn(r) }

func (s *Server) authed(fn http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !s.Config.Valid(c.Value) {
			writeErr(w, http.StatusUnauthorized, errors.New("not logged in"))
			return
		}
		if r.Method != http.MethodGet && r.Header.Get("X-Procyon") != "1" {
			writeErr(w, http.StatusForbidden, errors.New("missing X-Procyon header"))
			return
		}
		fn(w, r)
	})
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
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 1<<20))
	return dec.Decode(v)
}

func (s *Server) setCookie(w http.ResponseWriter, r *http.Request, tok string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: tok, Path: "/", MaxAge: maxAge,
		HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil,
	})
}

func (s *Server) loggedIn(r *http.Request) bool {
	c, err := r.Cookie(cookieName)
	return err == nil && s.Config.Valid(c.Value)
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	needsSetup := s.Config.NeedsSetup()
	resp := map[string]any{
		"version":    s.Version,
		"hostname":   host,
		"needsSetup": needsSetup,
		"setupCode":  needsSetup, // setup asks for the one-time code (older releases leave this out)
		"loggedIn":   s.loggedIn(r),
		"docker":     true,
		"modules":    s.webModules(),
	}
	if err := docker.Available(); err != nil {
		resp["docker"] = false
		resp["dockerError"] = err.Error()
	}
	writeJSON(w, 200, resp)
}

// webModules lists the UI feature modules: every top-level .js file except
// app.js, sorted so load order is stable.
func (s *Server) webModules() []string {
	entries, _ := fs.ReadDir(s.Web, ".")
	var mods []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && strings.HasSuffix(n, ".js") && n != "app.js" {
			mods = append(mods, n)
		}
	}
	return mods
}

func (s *Server) setup(w http.ResponseWriter, r *http.Request) {
	if !s.Config.NeedsSetup() {
		writeErr(w, http.StatusConflict, errors.New("already set up"))
		return
	}
	var body struct{ Password, SetupCode string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if !s.SetupAllowed(w, r, body.SetupCode) {
		return
	}
	if err := s.Config.SetPassword("", body.Password); err != nil {
		writeErr(w, 400, err)
		return
	}
	if s.SetupDone != nil {
		s.SetupDone()
	}
	s.setCookie(w, r, s.Config.NewSession(), int(config.SessionTTL.Seconds()))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// setupFailDelay is how long a wrong setup code takes to answer.
var setupFailDelay = time.Second

// SetupAllowed checks the one-time setup code, which proves that the person
// in front of the browser can also read the server's console or installer
// output. Anyone else on the network, and a web page using DNS rebinding,
// can't. On a wrong code it writes the error and returns false. Wrong codes
// are throttled per address like wrong passwords.
func (s *Server) SetupAllowed(w http.ResponseWriter, r *http.Request, code string) bool {
	ip := clientIP(r)
	if wait := s.limiter().blocked(ip); wait > 0 {
		writeErr(w, http.StatusTooManyRequests,
			errors.New("too many wrong setup codes from this address; try again in "+wait.Round(time.Second).String()))
		return false
	}
	if strings.TrimSpace(code) == "" {
		writeErr(w, http.StatusForbidden, errors.New("enter the setup code; to see it, run on the server: sudo procyon setup-code"))
		return false
	}
	if !s.Config.CheckSetupCode(code) {
		s.limiter().fail(ip)
		time.Sleep(setupFailDelay) // slow down guessing
		writeErr(w, http.StatusForbidden, errors.New("wrong setup code; to see it, run on the server: sudo procyon setup-code"))
		return false
	}
	s.limiter().reset(ip)
	return true
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Username, Password, Code string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ip := clientIP(r)
	if wait := s.limiter().blocked(ip); wait > 0 {
		writeJSON(w, http.StatusTooManyRequests, map[string]string{
			"error": "too many wrong passwords from this address; try again in " + wait.Round(time.Second).String()})
		return
	}
	tok, err := s.Config.Login(body.Username, body.Password, body.Code)
	if errors.Is(err, config.ErrCodeRequired) {
		// Right password: ask for the code without the guessing delay.
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": err.Error(), "twoFactor": true})
		return
	}
	if err != nil {
		s.limiter().fail(ip)
		time.Sleep(time.Second) // slow down guessing
		writeErr(w, http.StatusUnauthorized, err)
		return
	}
	s.limiter().reset(ip)
	s.setCookie(w, r, tok, int(config.SessionTTL.Seconds()))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.Config.Logout(c.Value)
	}
	s.setCookie(w, r, "", -1)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func opCtx(r *http.Request) (context.Context, context.CancelFunc) {
	// Image pulls can be slow; don't tie them to a flaky browser connection.
	return context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Minute)
}

func (s *Server) listApps(w http.ResponseWriter, r *http.Request) {
	list, err := s.Apps.List(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, list)
}

func (s *Server) getApp(w http.ResponseWriter, r *http.Request) {
	a, err := s.Apps.Get(r.PathValue("name"))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	writeJSON(w, 200, a)
}

func (s *Server) appCompose(w http.ResponseWriter, r *http.Request) {
	a, err := s.Apps.Get(r.PathValue("name"))
	if err != nil {
		writeErr(w, 404, err)
		return
	}
	b, err := a.RenderCompose(gpu.Detect().AMDCompute)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	w.Header().Set("Content-Type", "text/yaml; charset=utf-8")
	_, _ = w.Write(b)
}

func (s *Server) saveApp(w http.ResponseWriter, r *http.Request, create bool) {
	var a apps.App
	if err := readJSON(r, &a); err != nil {
		writeErr(w, 400, err)
		return
	}
	if !create {
		a.Name = r.PathValue("name")
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	out, err := s.Apps.Save(ctx, &a, create)
	if errors.Is(err, apps.ErrNotFound) {
		writeErr(w, 404, err)
		return
	}
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error(), "output": out})
		return
	}
	writeJSON(w, 200, map[string]string{"output": out})
}

// composeServices lists the services in compose YAML, so the form can offer
// limits for each one. It saves nothing.
func (s *Server) composeServices(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Compose string `json:"compose"`
	}
	if err := readJSON(r, &in); err != nil {
		writeErr(w, 400, err)
		return
	}
	list, err := apps.ComposeServices(in.Compose)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, list)
}

func (s *Server) createApp(w http.ResponseWriter, r *http.Request) { s.saveApp(w, r, true) }
func (s *Server) updateApp(w http.ResponseWriter, r *http.Request) { s.saveApp(w, r, false) }

func (s *Server) appAction(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r)
	defer cancel()
	out, err := s.Apps.Action(ctx, r.PathValue("name"), r.PathValue("action"))
	s.opResult(w, out, err)
}

func (s *Server) removeApp(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r)
	defer cancel()
	out, err := s.Apps.Remove(ctx, r.PathValue("name"))
	s.opResult(w, out, err)
}

func (s *Server) appLogs(w http.ResponseWriter, r *http.Request) {
	out, err := s.Apps.Logs(r.Context(), r.PathValue("name"))
	s.opResult(w, out, err)
}

func (s *Server) opResult(w http.ResponseWriter, out string, err error) {
	switch {
	case errors.Is(err, apps.ErrNotFound):
		writeErr(w, 404, err)
	case err != nil:
		writeJSON(w, 500, map[string]string{"error": err.Error(), "output": out})
	default:
		writeJSON(w, 200, map[string]string{"output": out})
	}
}

func (s *Server) templates(w http.ResponseWriter, r *http.Request) {
	set := s.Config.Get()
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	list, statuses := s.Catalog.Load(ctx, set.StoreSources, r.URL.Query().Get("refresh") == "1")
	for i := range list {
		store.Fill(&list[i].App, set.AppDataRoot, set.Timezone)
	}
	writeJSON(w, 200, map[string]any{"templates": list, "sources": statuses})
}

// storeImport turns a pasted Unraid XML, compose file or template URL into a
// template the install form can open.
func (s *Server) storeImport(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL, Text string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	data, name := []byte(body.Text), "app"
	if u := strings.TrimSpace(body.URL); u != "" {
		if !strings.HasPrefix(u, "https://") && !strings.HasPrefix(u, "http://") {
			writeErr(w, 400, errors.New("URL must start with http:// or https://"))
			return
		}
		b, err := store.Download(r.Context(), nil, store.RawURL(u), 2<<20)
		if err != nil {
			writeErr(w, 502, err)
			return
		}
		data, name = b, store.NameFromURL(u)
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		writeErr(w, 400, errors.New("paste a template or enter a URL"))
		return
	}
	t, err := store.ParseAny(data, name)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	set := s.Config.Get()
	store.Fill(&t.App, set.AppDataRoot, set.Timezone)
	t.Source, t.ID = "Imported", "imported/"+t.Name
	writeJSON(w, 200, t)
}

func (s *Server) getSources(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, s.Config.Get().StoreSources)
}

func (s *Server) putSources(w http.ResponseWriter, r *http.Request) {
	var src []store.Source
	if err := readJSON(r, &src); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := s.Config.SetSources(src); err != nil {
		writeErr(w, 400, err)
		return
	}
	s.getSources(w, r)
}

func (s *Server) system(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	set := s.Config.Get()
	writeJSON(w, 200, map[string]any{
		"hostname": host,
		"version":  s.Version,
		"gpu":      gpu.Detect(),
		"memory":   memInfo(),
		"cpus":     runtime.NumCPU(),
		"load":     loadAvg(),
		"uptime":   uptime(),
		"disks":    disks("/", set.AppDataRoot),
	})
}

func (s *Server) getSettings(w http.ResponseWriter, r *http.Request) {
	set := s.Config.Get()
	set.PasswordHash = ""
	writeJSON(w, 200, set)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	var body config.Settings
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := s.Config.Update(body.AppDataRoot, body.Timezone); err != nil {
		writeErr(w, 400, err)
		return
	}
	s.getSettings(w, r)
}

func (s *Server) changePassword(w http.ResponseWriter, r *http.Request) {
	var body struct{ Current, Next string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := s.Config.SetPassword(body.Current, body.Next); err != nil {
		writeErr(w, 400, err)
		return
	}
	s.setCookie(w, r, s.Config.NewSession(), int(config.SessionTTL.Seconds()))
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) upgradeCheck(w http.ResponseWriter, r *http.Request) {
	c, err := upgrade.CheckFor(r.Context(), s.Version)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	writeJSON(w, 200, c)
}

func (s *Server) upgradeApply(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r)
	defer cancel()
	tag, err := upgrade.Apply(ctx, s.Version)
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]string{"version": tag})
	go func() {
		time.Sleep(time.Second)
		log.Printf("upgraded to %s, restarting", tag)
		if s.Restart != nil {
			s.Restart()
			return
		}
		os.Exit(0)
	}()
}
