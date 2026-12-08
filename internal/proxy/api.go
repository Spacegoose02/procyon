package proxy

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"time"
)

// Routes registers /api/proxy/*.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/proxy", authed(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, m.Status(r.Context())) }))
	mux.Handle("PUT /api/proxy/settings", authed(m.putSettings))
	mux.Handle("POST /api/proxy/routes", authed(m.putRoute))
	mux.Handle("PUT /api/proxy/routes/{host}", authed(m.putRoute))
	mux.Handle("DELETE /api/proxy/routes/{host}", authed(func(w http.ResponseWriter, r *http.Request) {
		reply(w, map[string]bool{"ok": true}, m.DeleteRoute(r.PathValue("host")))
	}))
	mux.Handle("POST /api/proxy/renew/{host}", authed(func(w http.ResponseWriter, r *http.Request) {
		host := r.PathValue("host")
		// Validation can take a minute or two; the UI polls the status.
		errc := make(chan error, 1)
		go func() { errc <- m.Renew(context.Background(), host) }()
		select {
		case err := <-errc:
			reply(w, map[string]string{"state": "ok"}, err)
		case <-time.After(3 * time.Second):
			writeJSON(w, 202, map[string]string{"state": "pending"})
		}
	}))
	// Public, so a phone can fetch it before logging in. It's a public key.
	mux.HandleFunc("GET /api/proxy/ca.crt", func(w http.ResponseWriter, r *http.Request) {
		pem, _, err := m.certs.CA()
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		w.Header().Set("Content-Type", "application/x-x509-ca-cert")
		w.Header().Set("Content-Disposition", `attachment; filename="procyon-local-ca.crt"`)
		_, _ = w.Write(pem)
	})
}

// RouteStatus is a route plus what the proxy knows about it.
type RouteStatus struct {
	Route
	EffectiveTLS  string      `json:"effectiveTls"`
	Address       string      `json:"address"` // the URL to open
	Upstream      string      `json:"upstream,omitempty"`
	UpstreamError string      `json:"upstreamError,omitempty"`
	Cert          *CertInfo   `json:"cert,omitempty"`
	CertStatus    *CertStatus `json:"certStatus,omitempty"`
}

// PublicSettings are the settings without the Cloudflare token.
type PublicSettings struct {
	Settings
	CloudflareTokenSet bool `json:"cloudflareTokenSet"`
}

// Status is GET /api/proxy.
type Status struct {
	Settings  PublicSettings            `json:"settings"`
	Procyon   *RouteStatus              `json:"procyon,omitempty"`
	Routes    []RouteStatus             `json:"routes"`
	Listeners map[string]ListenerStatus `json:"listeners"`
	MainAddr  string                    `json:"mainAddr"`
	CA        string                    `json:"caFingerprint,omitempty"`
	IPs       []string                  `json:"ips"`
	Hostname  string                    `json:"serverName"`
}

func (m *Module) address(host, mode string, s Settings) string {
	if s.HTTPS && mode != TLSOff {
		u := "https://" + host
		if s.HTTPSPort != 443 {
			u += ":" + strconv.Itoa(s.HTTPSPort)
		}
		return u + "/"
	}
	u := "http://" + host
	if s.HTTPPort != 80 {
		u += ":" + strconv.Itoa(s.HTTPPort)
	}
	return u + "/"
}

func (m *Module) certFor(host, mode string) *CertInfo {
	switch mode {
	case TLSACME:
		return info(m.certs.ACME(host))
	case TLSLocal:
		crt, err := m.certs.Local(host)
		if err == nil {
			return info(crt)
		}
	}
	return nil
}

// Status reports settings, routes, certificates and listeners.
func (m *Module) Status(ctx context.Context) Status {
	s := m.Settings()
	pub := s
	pub.CloudflareToken = ""
	st := Status{
		Settings: PublicSettings{Settings: pub, CloudflareTokenSet: s.CloudflareToken != ""},
		Routes:   []RouteStatus{}, Listeners: m.listenerStatus(), MainAddr: m.MainAddr, IPs: []string{},
	}
	st.Hostname, _ = os.Hostname()
	if _, fp, err := m.certs.CA(); err == nil {
		st.CA = fp
	}
	for _, ip := range hostIPs() {
		st.IPs = append(st.IPs, ip.String())
	}
	if s.Hostname != "" {
		mode := EffectiveTLS(s.HostnameTLS, s.Hostname)
		st.Procyon = &RouteStatus{
			Route: Route{Hostname: s.Hostname, TLS: s.HostnameTLS}, EffectiveTLS: mode,
			Address: m.address(s.Hostname, mode, s), CertStatus: m.iss.Status(s.Hostname),
		}
		if s.HTTPS {
			st.Procyon.Cert = m.certFor(s.Hostname, mode)
		}
	}
	for _, r := range m.List() {
		mode := EffectiveTLS(r.TLS, r.Hostname)
		rs := RouteStatus{Route: r, EffectiveTLS: mode, Address: m.address(r.Hostname, mode, s), CertStatus: m.iss.Status(r.Hostname)}
		if s.HTTPS {
			rs.Cert = m.certFor(r.Hostname, mode)
		}
		if u, err := m.upstream(ctx, r); err != nil {
			rs.UpstreamError = err.Error()
		} else {
			rs.Upstream = u.String()
		}
		st.Routes = append(st.Routes, rs)
	}
	return st
}

func (m *Module) putSettings(w http.ResponseWriter, r *http.Request) {
	var s Settings
	if err := readJSON(r, &s); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := m.SetSettings(s); err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, m.Status(r.Context()))
}

func (m *Module) putRoute(w http.ResponseWriter, r *http.Request) {
	var rt Route
	if err := readJSON(r, &rt); err != nil {
		writeErr(w, 400, err)
		return
	}
	old, _ := url.PathUnescape(r.PathValue("host"))
	rt, err := m.PutRoute(old, rt)
	reply(w, rt, err)
}

func reply(w http.ResponseWriter, v any, err error) {
	if err != nil {
		writeErr(w, 400, err)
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
