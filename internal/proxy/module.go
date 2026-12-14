package proxy

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/docker"
)

// AppSource is the part of apps.Manager the proxy uses.
type AppSource interface {
	Get(name string) (*apps.App, error)
}

// Module is the reverse proxy. Create it with New, wrap Procyon's handler
// with Wrap for the main listener, then call Start.
type Module struct {
	Apps AppSource
	// MainAddr is the address Procyon's own listener uses (PROCYON_LISTEN).
	MainAddr string
	// ContainerIP finds an app's container address for apps that publish no
	// port. Defaults to asking docker.
	ContainerIP func(ctx context.Context, app string) (string, error)

	dir    string
	certs  *certStore
	iss    *issuer
	kick   chan struct{}
	inner  http.Handler
	wrap   http.Handler
	tlsCfg *tls.Config

	mu        sync.RWMutex
	settings  Settings
	routes    []Route
	listeners map[string]*listener // "http" (extra) and "https"
	upstreams map[string]cachedUpstream
	proxies   map[string]*httputil.ReverseProxy
}

type cachedUpstream struct {
	url *url.URL
	err error
	at  time.Time
}

type listener struct {
	addr string
	srv  *http.Server
	err  error
}

type stored struct {
	Settings Settings `json:"settings"`
	Routes   []Route  `json:"routes"`
}

// New loads the proxy configuration from <data>/proxy.
func New(data string, mgr AppSource, mainAddr string) (*Module, error) {
	m := &Module{
		Apps: mgr, MainAddr: mainAddr, dir: filepath.Join(data, "proxy"),
		kick: make(chan struct{}, 1), listeners: map[string]*listener{},
		upstreams: map[string]cachedUpstream{}, proxies: map[string]*httputil.ReverseProxy{},
	}
	m.ContainerIP = dockerIP
	m.certs = newCertStore(m.dir, func() string { h, _ := os.Hostname(); return h }, hostIPs)
	m.iss = newIssuer(m.certs)
	b, err := os.ReadFile(filepath.Join(m.dir, "config.json"))
	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		var st stored
		if err := json.Unmarshal(b, &st); err != nil {
			return nil, fmt.Errorf("reading proxy config: %w", err)
		}
		m.settings, m.routes = st.Settings, st.Routes
	}
	m.settings.Normalize()
	m.tlsCfg = &tls.Config{
		MinVersion:     tls.VersionTLS12,
		NextProtos:     []string{"h2", "http/1.1", "acme-tls/1"},
		GetCertificate: m.getCertificate,
	}
	return m, nil
}

func (m *Module) saveLocked() error {
	b, _ := json.MarshalIndent(stored{Settings: m.settings, Routes: m.routes}, "", "  ")
	return writeFile(filepath.Join(m.dir, "config.json"), b, 0o600)
}

// Settings returns a copy of the settings.
func (m *Module) Settings() Settings {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.settings
}

// List returns a copy of the routes.
func (m *Module) List() []Route {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return slices.Clone(m.routes)
}

// SetSettings validates and saves settings, then reopens listeners.
func (m *Module) SetSettings(s Settings) error {
	s.Normalize()
	m.mu.Lock()
	if s.CloudflareToken == "" {
		s.CloudflareToken = m.settings.CloudflareToken // the UI never sees the token
	}
	if err := s.Validate(); err != nil {
		m.mu.Unlock()
		return err
	}
	if s.Hostname != "" && slices.ContainsFunc(m.routes, func(r Route) bool { return r.Hostname == s.Hostname }) {
		m.mu.Unlock()
		return fmt.Errorf("%s is already used by a route", s.Hostname)
	}
	m.settings = s
	err := m.saveLocked()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.applyListeners()
	m.Kick()
	return nil
}

// PutRoute adds a route, or replaces the one named old (which may differ
// from r.Hostname to rename it).
func (m *Module) PutRoute(old string, r Route) (Route, error) {
	r.Normalize()
	old = normHost(old)
	if err := r.Validate(); err != nil {
		return r, err
	}
	m.mu.Lock()
	if r.Hostname == m.settings.Hostname {
		m.mu.Unlock()
		return r, fmt.Errorf("%s is Procyon's own hostname", r.Hostname)
	}
	routes := slices.Clone(m.routes)
	if old != "" {
		i := slices.IndexFunc(routes, func(x Route) bool { return x.Hostname == old })
		if i < 0 {
			m.mu.Unlock()
			return r, fmt.Errorf("no route for %s", old)
		}
		routes = slices.Delete(routes, i, i+1)
	}
	if slices.ContainsFunc(routes, func(x Route) bool { return x.Hostname == r.Hostname }) {
		m.mu.Unlock()
		return r, fmt.Errorf("%s already has a route", r.Hostname)
	}
	routes = append(routes, r)
	slices.SortFunc(routes, func(a, b Route) int { return strings.Compare(a.Hostname, b.Hostname) })
	prev := m.routes
	m.routes = routes
	if err := m.saveLocked(); err != nil {
		m.routes = prev
		m.mu.Unlock()
		return r, err
	}
	m.upstreams = map[string]cachedUpstream{}
	m.mu.Unlock()
	m.applyListeners()
	m.Kick()
	return r, nil
}

// DeleteRoute removes the route for host.
func (m *Module) DeleteRoute(host string) error {
	host = normHost(host)
	m.mu.Lock()
	defer m.mu.Unlock()
	i := slices.IndexFunc(m.routes, func(x Route) bool { return x.Hostname == host })
	if i < 0 {
		return fmt.Errorf("no route for %s", host)
	}
	prev := m.routes
	m.routes = slices.Delete(slices.Clone(m.routes), i, i+1)
	if err := m.saveLocked(); err != nil {
		m.routes = prev
		return err
	}
	delete(m.upstreams, host)
	go m.applyListeners()
	return nil
}

func (m *Module) route(host string) (Route, bool) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, r := range m.routes {
		if r.Hostname == host {
			return r, true
		}
	}
	return Route{}, false
}

// tlsMode returns the certificate mode for host, and whether Procyon knows
// the name at all (a route or its own hostname).
func (m *Module) tlsMode(host string) (string, bool) {
	if r, ok := m.route(host); ok {
		return EffectiveTLS(r.TLS, host), true
	}
	s := m.Settings()
	if s.Hostname != "" && host == s.Hostname {
		return EffectiveTLS(s.HostnameTLS, host), true
	}
	return "", false
}

// ---------- TLS ----------

func (m *Module) getCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	host := normHost(hello.ServerName)
	if slices.Contains(hello.SupportedProtos, "acme-tls/1") {
		if crt := m.iss.ALPNCert(host); crt != nil {
			return crt, nil
		}
		return nil, fmt.Errorf("no TLS-ALPN challenge pending for %q", host)
	}
	mode, known := m.tlsMode(host)
	switch {
	case !known || host == "":
		return m.certs.Local("")
	case mode == TLSACME:
		if crt := m.certs.ACME(host); crt != nil {
			return crt, nil
		}
		// Not issued yet: a local certificate keeps the site reachable
		// (with a browser warning) until Let's Encrypt comes through.
		return m.certs.Local(host)
	case mode == TLSLocal:
		return m.certs.Local(host)
	}
	return m.certs.Local("")
}

// certReady reports whether host has a certificate browsers will accept
// (for local ones, once the CA is trusted), so HTTP can redirect to HTTPS.
func (m *Module) certReady(host, mode string) bool {
	switch mode {
	case TLSLocal:
		return true
	case TLSACME:
		crt := m.certs.ACME(host)
		return crt != nil && crt.Leaf != nil && time.Now().Before(crt.Leaf.NotAfter)
	}
	return false
}

// ---------- HTTP ----------

// Wrap returns the handler for every Procyon listener: ACME challenges,
// routed hostnames, and Procyon's own UI and API for everything else.
func (m *Module) Wrap(inner http.Handler) http.Handler {
	m.inner = inner
	m.wrap = http.HandlerFunc(m.serveHTTP)
	return m.wrap
}

const challengePrefix = "/.well-known/acme-challenge/"

func stripPort(hostport string) string {
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		return h
	}
	return hostport
}

func (m *Module) serveHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil && strings.HasPrefix(r.URL.Path, challengePrefix) {
		if v, ok := m.iss.HTTPToken(strings.TrimPrefix(r.URL.Path, challengePrefix)); ok {
			w.Header().Set("Content-Type", "text/plain")
			_, _ = w.Write([]byte(v))
			return
		}
	}
	host := normHost(stripPort(r.Host))
	s := m.Settings()
	rt, isRoute := m.route(host)
	if r.TLS == nil && s.HTTPS && s.RedirectHTTP {
		if mode, known := m.tlsMode(host); known && mode != TLSOff && m.certReady(host, mode) {
			target := "https://" + host
			if s.HTTPSPort != 443 {
				target += ":" + strconv.Itoa(s.HTTPSPort)
			}
			http.Redirect(w, r, target+r.URL.RequestURI(), http.StatusPermanentRedirect)
			return
		}
	}
	if !isRoute {
		m.inner.ServeHTTP(w, r)
		return
	}
	target, err := m.upstream(r.Context(), rt)
	if err != nil {
		badGateway(w, rt.Hostname, err)
		return
	}
	m.reverseProxy(target, rt.UpstreamTLS).ServeHTTP(w, r)
}

func badGateway(w http.ResponseWriter, host string, err error) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusBadGateway)
	fmt.Fprintf(w, "Procyon can't reach the app for %s: %v\n\nCheck that the app is running and that the route's port is right (Proxy page in Procyon).\n", host, err)
}

func (m *Module) reverseProxy(target *url.URL, insecure bool) *httputil.ReverseProxy {
	key := target.String()
	m.mu.RLock()
	p := m.proxies[key]
	m.mu.RUnlock()
	if p != nil {
		return p
	}
	tr := http.DefaultTransport.(*http.Transport).Clone()
	if insecure {
		tr.TLSClientConfig = &tls.Config{InsecureSkipVerify: true} // the app's own self-signed certificate
	}
	tr.ResponseHeaderTimeout = 0
	p = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host // apps build links from the name the browser used
			pr.SetXForwarded()
		},
		Transport:     tr,
		FlushInterval: -1, // stream (logs, server-sent events, media)
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			badGateway(w, normHost(stripPort(r.Host)), err)
		},
	}
	m.mu.Lock()
	m.proxies[key] = p
	m.mu.Unlock()
	return p
}

// Upstream returns where a route sends requests.
func (m *Module) upstream(ctx context.Context, rt Route) (*url.URL, error) {
	m.mu.RLock()
	c, ok := m.upstreams[rt.Hostname]
	m.mu.RUnlock()
	ttl := 15 * time.Second
	if c.err != nil {
		ttl = 3 * time.Second // an app that is starting should be reachable soon
	}
	if ok && time.Since(c.at) < ttl {
		return c.url, c.err
	}
	u, err := m.resolve(ctx, rt)
	m.mu.Lock()
	m.upstreams[rt.Hostname] = cachedUpstream{url: u, err: err, at: time.Now()}
	m.mu.Unlock()
	return u, err
}

func (m *Module) resolve(ctx context.Context, rt Route) (*url.URL, error) {
	if rt.URL != "" {
		return url.Parse(rt.URL)
	}
	a, err := m.Apps.Get(rt.App)
	if err != nil {
		return nil, fmt.Errorf("app %s is not installed", rt.App)
	}
	scheme := "http"
	if rt.UpstreamTLS {
		scheme = "https"
	}
	hostPort := func(h string) *url.URL {
		return &url.URL{Scheme: scheme, Host: net.JoinHostPort(h, strconv.Itoa(rt.Port))}
	}
	if a.Network == "host" {
		return hostPort("127.0.0.1"), nil
	}
	for _, p := range a.Ports {
		if p.Host == rt.Port && p.Protocol != "udp" {
			return hostPort("127.0.0.1"), nil
		}
	}
	if a.IPv4 != "" {
		return hostPort(a.IPv4), nil
	}
	ip, err := m.ContainerIP(ctx, rt.App)
	if err != nil {
		return nil, err
	}
	return hostPort(ip), nil
}

// dockerIP returns the first IP address of a running container of app.
func dockerIP(ctx context.Context, app string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	ids, err := docker.Run(ctx, "ps", "-q", "--filter", "label="+apps.LabelApp+"="+app)
	if err != nil {
		return "", err
	}
	for _, id := range strings.Fields(ids) {
		out, err := docker.Run(ctx, "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}} {{end}}", id)
		if err != nil {
			continue
		}
		for _, ip := range strings.Fields(out) {
			if net.ParseIP(ip) != nil {
				return ip, nil
			}
		}
	}
	return "", fmt.Errorf("app %s is not running", app)
}

// ---------- listeners ----------

func portOf(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// Start opens the listeners and keeps certificates fresh until ctx ends.
func (m *Module) Start(ctx context.Context) {
	m.applyListeners()
	go m.renewLoop(ctx)
	go func() {
		<-ctx.Done()
		m.mu.Lock()
		for _, l := range m.listeners {
			if l.srv != nil {
				_ = l.srv.Close()
			}
		}
		m.mu.Unlock()
	}()
}

// wanted returns the extra listeners the settings ask for.
func (m *Module) wanted() map[string]string {
	s := m.Settings()
	w := map[string]string{}
	m.mu.RLock()
	active := s.HTTPS || len(m.routes) > 0 || s.Hostname != ""
	m.mu.RUnlock()
	if active && s.HTTPPort != portOf(m.MainAddr) {
		w["http"] = ":" + strconv.Itoa(s.HTTPPort)
	}
	if s.HTTPS && s.HTTPSPort != portOf(m.MainAddr) {
		w["https"] = ":" + strconv.Itoa(s.HTTPSPort)
	}
	return w
}

// applyListeners opens, moves or closes the extra listeners. A port that is
// taken is retried by the renew loop, so the proxy picks up port 80 as soon
// as the old web server (CasaOS, say) is gone.
func (m *Module) applyListeners() {
	if m.wrap == nil {
		return // Wrap not called yet (tests that don't serve)
	}
	want := m.wanted()
	m.mu.Lock()
	defer m.mu.Unlock()
	for name, l := range m.listeners {
		if want[name] != l.addr || l.srv == nil {
			if l.srv != nil {
				_ = l.srv.Close()
			}
			delete(m.listeners, name)
		}
	}
	for name, addr := range want {
		if _, ok := m.listeners[name]; ok {
			continue
		}
		ln, err := net.Listen("tcp", addr)
		l := &listener{addr: addr, err: err}
		m.listeners[name] = l
		if err != nil {
			continue
		}
		l.srv = &http.Server{Handler: m.wrap, ReadHeaderTimeout: 10 * time.Second}
		if name == "https" {
			l.srv.TLSConfig = m.tlsCfg
			ln = tls.NewListener(ln, m.tlsCfg)
		}
		go func(srv *http.Server, ln net.Listener, name string) {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
				log.Printf("proxy: %s listener: %v", name, err)
			}
		}(l.srv, ln, name)
	}
}

// ListenerStatus describes one port.
type ListenerStatus struct {
	Addr  string `json:"addr"`
	OK    bool   `json:"ok"`
	Error string `json:"error,omitempty"`
	// Procyon is true when this is Procyon's own main listener.
	Procyon bool `json:"procyon,omitempty"`
}

func (m *Module) listenerStatus() map[string]ListenerStatus {
	s := m.Settings()
	res := map[string]ListenerStatus{}
	main := portOf(m.MainAddr)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for name, port := range map[string]int{"http": s.HTTPPort, "https": s.HTTPSPort} {
		switch {
		case port == main && name == "http":
			res[name] = ListenerStatus{Addr: m.MainAddr, OK: true, Procyon: true}
		case port == main:
			res[name] = ListenerStatus{Addr: m.MainAddr, Error: "Procyon's web UI already uses this port for plain HTTP; choose another HTTPS port", Procyon: true}
		case m.listeners[name] != nil:
			l := m.listeners[name]
			st := ListenerStatus{Addr: l.addr, OK: l.err == nil}
			if l.err != nil {
				st.Error = portError(port, l.err)
			}
			res[name] = st
		}
	}
	return res
}

func portError(port int, err error) string {
	if strings.Contains(err.Error(), "address already in use") {
		return fmt.Sprintf("port %d is in use by another program (an app container, CasaOS, nginx…). Procyon keeps trying and takes it over once it's free", port)
	}
	if strings.Contains(err.Error(), "permission denied") {
		return fmt.Sprintf("no permission to open port %d (Procyon must run as root, as the installer sets up)", port)
	}
	return err.Error()
}

// ---------- certificates ----------

// Kick asks the renew loop to check certificates now.
func (m *Module) Kick() {
	select {
	case m.kick <- struct{}{}:
	default:
	}
}

// acmeHosts lists the names that should have a Let's Encrypt certificate.
func (m *Module) acmeHosts() []string {
	s := m.Settings()
	var hosts []string
	if s.Hostname != "" && EffectiveTLS(s.HostnameTLS, s.Hostname) == TLSACME {
		hosts = append(hosts, s.Hostname)
	}
	for _, r := range m.List() {
		if EffectiveTLS(r.TLS, r.Hostname) == TLSACME {
			hosts = append(hosts, r.Hostname)
		}
	}
	return hosts
}

func (m *Module) renewLoop(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	lastCheck := time.Time{}
	for {
		forced := false
		select {
		case <-ctx.Done():
			return
		case <-m.kick:
			forced = true
		case <-t.C:
		}
		m.retryListeners()
		if !forced && time.Since(lastCheck) < time.Hour {
			continue
		}
		lastCheck = time.Now()
		m.renewAll(ctx)
	}
}

// retryListeners reopens listeners that failed (the port may be free now).
func (m *Module) retryListeners() {
	m.mu.Lock()
	failed := false
	for name, l := range m.listeners {
		if l.err != nil {
			delete(m.listeners, name)
			failed = true
		}
	}
	m.mu.Unlock()
	if failed {
		m.applyListeners()
	}
}

func (m *Module) renewAll(ctx context.Context) {
	s := m.Settings()
	if !s.HTTPS {
		return
	}
	for _, host := range m.acmeHosts() {
		if crt := m.certs.ACME(host); fresh(crt) {
			continue
		}
		if st := m.iss.Status(host); st != nil && st.State == "error" && time.Now().Before(st.NextTry) {
			continue // backing off after a failure
		}
		if err := m.canValidate(s); err != nil {
			m.iss.setError(host, err)
			continue
		}
		if err := m.iss.Issue(ctx, s, host, false); err != nil {
			log.Printf("proxy: certificate for %s: %v", host, err)
		}
	}
}

// canValidate checks that the port the challenge needs is open here.
func (m *Module) canValidate(s Settings) error {
	ls := m.listenerStatus()
	switch s.Challenge {
	case ChallengeHTTP:
		if st, ok := ls["http"]; !ok || !st.OK {
			return fmt.Errorf("the HTTP challenge needs port %d open on this server: %s", s.HTTPPort, st.Error)
		}
	case ChallengeTLS:
		if st, ok := ls["https"]; !ok || !st.OK {
			return fmt.Errorf("the TLS challenge needs port %d open on this server: %s", s.HTTPSPort, st.Error)
		}
	}
	return nil
}

// Renew gets a new certificate for host now, ignoring the retry backoff.
func (m *Module) Renew(ctx context.Context, host string) error {
	host = normHost(host)
	s := m.Settings()
	mode, known := m.tlsMode(host)
	if !known {
		return fmt.Errorf("no route for %s", host)
	}
	if mode != TLSACME {
		return fmt.Errorf("%s uses the local certificate, which renews itself", host)
	}
	if !s.HTTPS {
		return errors.New("turn on HTTPS first")
	}
	if err := m.canValidate(s); err != nil {
		return err
	}
	return m.iss.Issue(ctx, s, host, true)
}

// Listeners reports the ports the proxy and Procyon listen on (for Doctor).
func (m *Module) Listeners() map[string]ListenerStatus { return m.listenerStatus() }

// PortUse reports whether Procyon already holds port through the proxy (its
// port 80 handover), or why Procyon's web UI can't move there.
func (m *Module) PortUse(port int) (ours bool, conflict string) {
	s := m.Settings()
	if port == s.HTTPSPort {
		return false, fmt.Sprintf("port %d is the reverse proxy's HTTPS port. Pick another port, or change the HTTPS port on the Proxy page first", port)
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if l := m.listeners["http"]; l != nil && l.err == nil && portOf(l.addr) == port {
		return true, ""
	}
	return false, ""
}
