package proxy

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

type fakeApps map[string]*apps.App

func (f fakeApps) Get(name string) (*apps.App, error) {
	if a, ok := f[name]; ok {
		return a, nil
	}
	return nil, apps.ErrNotFound
}

func newTest(t *testing.T, a fakeApps) *Module {
	t.Helper()
	m, err := New(t.TempDir(), a, ":0")
	if err != nil {
		t.Fatal(err)
	}
	m.ContainerIP = func(context.Context, string) (string, error) { return "", errors.New("not running") }
	return m
}

func TestValidateRoute(t *testing.T) {
	ok := []Route{
		{Hostname: "Jellyfin.Example.com.", App: "jellyfin", Port: 8096},
		{Hostname: "ha.lan", URL: "http://192.168.1.20:8123", TLS: TLSLocal},
		{Hostname: "nas", App: "files", Port: 80, TLS: TLSOff},
	}
	for _, r := range ok {
		r.Normalize()
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	bad := []Route{
		{Hostname: "", App: "a", Port: 1},
		{Hostname: "a b.com", App: "a", Port: 1},
		{Hostname: "*.example.com", App: "a", Port: 1},
		{Hostname: "192.168.1.5", App: "a", Port: 1},
		{Hostname: "x.example.com"},
		{Hostname: "x.example.com", App: "a", Port: 0},
		{Hostname: "x.example.com", App: "a", Port: 1, URL: "http://x"},
		{Hostname: "x.example.com", URL: "ftp://x"},
		{Hostname: "x.example.com", URL: "http://user:pw@x"},
		{Hostname: "x.lan", App: "a", Port: 1, TLS: TLSACME},
		{Hostname: "x.example.com", App: "a", Port: 1, TLS: "bogus"},
	}
	for _, r := range bad {
		r.Normalize()
		if err := r.Validate(); err == nil {
			t.Errorf("%+v: expected an error", r)
		}
	}
}

func TestEffectiveTLS(t *testing.T) {
	cases := map[string]string{"a.example.com": TLSACME, "a.lan": TLSLocal, "nas": TLSLocal, "x.home.arpa": TLSLocal, "x.local": TLSLocal}
	for h, want := range cases {
		if got := EffectiveTLS(TLSAuto, h); got != want {
			t.Errorf("%s: got %s want %s", h, got, want)
		}
	}
	if EffectiveTLS(TLSOff, "a.example.com") != TLSOff {
		t.Error("explicit mode should win")
	}
}

func TestSettingsValidate(t *testing.T) {
	s := Settings{}
	s.Normalize()
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	if s.HTTPPort != 80 || s.HTTPSPort != 443 || s.Challenge != ChallengeHTTP {
		t.Fatalf("defaults: %+v", s)
	}
	for _, bad := range []Settings{
		{HTTPPort: 80, HTTPSPort: 80, Challenge: ChallengeHTTP},
		{HTTPPort: 80, HTTPSPort: 443, Challenge: ChallengeCloudflare},
		{HTTPPort: 80, HTTPSPort: 443, Challenge: "dns"},
		{HTTPPort: 80, HTTPSPort: 443, Challenge: ChallengeHTTP, Email: "nope"},
		{HTTPPort: 80, HTTPSPort: 443, Challenge: ChallengeHTTP, Directory: "http://insecure/dir"},
		{HTTPPort: 80, HTTPSPort: 443, Challenge: ChallengeHTTP, Hostname: "procyon.lan", HostnameTLS: TLSACME},
	} {
		if err := bad.Validate(); err == nil {
			t.Errorf("%+v: expected an error", bad)
		}
	}
}

func TestSettingsKeepToken(t *testing.T) {
	m := newTest(t, fakeApps{})
	if err := m.SetSettings(Settings{Challenge: ChallengeCloudflare, CloudflareToken: "secret"}); err != nil {
		t.Fatal(err)
	}
	// The UI sends the settings back without the token.
	if err := m.SetSettings(Settings{Challenge: ChallengeCloudflare, Email: "me@example.com"}); err != nil {
		t.Fatal(err)
	}
	if m.Settings().CloudflareToken != "secret" {
		t.Fatal("token was lost")
	}
	if st := m.Status(context.Background()); st.Settings.CloudflareToken != "" || !st.Settings.CloudflareTokenSet {
		t.Fatal("status must hide the token")
	}
	// Reloads from disk.
	m2, err := New(strings.TrimSuffix(m.dir, "/proxy"), fakeApps{}, ":0")
	if err != nil || m2.Settings().Email != "me@example.com" {
		t.Fatalf("reload: %v %+v", err, m2.Settings())
	}
}

func TestPutRoute(t *testing.T) {
	m := newTest(t, fakeApps{})
	if _, err := m.PutRoute("", Route{Hostname: "a.lan", App: "a", Port: 80}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutRoute("", Route{Hostname: "A.lan", App: "b", Port: 80}); err == nil {
		t.Fatal("duplicate hostname accepted")
	}
	if _, err := m.PutRoute("a.lan", Route{Hostname: "b.lan", App: "a", Port: 81}); err != nil {
		t.Fatal(err)
	}
	if l := m.List(); len(l) != 1 || l[0].Hostname != "b.lan" || l[0].Port != 81 {
		t.Fatalf("rename: %+v", l)
	}
	if err := m.SetSettings(Settings{Hostname: "b.lan"}); err == nil {
		t.Fatal("Procyon hostname may not collide with a route")
	}
	if err := m.DeleteRoute("b.lan"); err != nil || len(m.List()) != 0 {
		t.Fatalf("delete: %v", err)
	}
}

func TestResolve(t *testing.T) {
	m := newTest(t, fakeApps{
		"pub":  {Name: "pub", Ports: []apps.Port{{Host: 8096, Container: 8096, Protocol: "tcp"}}},
		"host": {Name: "host", Network: "host"},
		"mac":  {Name: "mac", Network: "br0", IPv4: "192.168.1.200"},
		"priv": {Name: "priv"},
	})
	m.ContainerIP = func(_ context.Context, app string) (string, error) { return "172.18.0.5", nil }
	cases := []struct {
		r    Route
		want string
	}{
		{Route{App: "pub", Port: 8096}, "http://127.0.0.1:8096"},
		{Route{App: "host", Port: 32400}, "http://127.0.0.1:32400"},
		{Route{App: "mac", Port: 80}, "http://192.168.1.200:80"},
		{Route{App: "priv", Port: 3000, UpstreamTLS: true}, "https://172.18.0.5:3000"},
		{Route{URL: "http://10.0.0.2:81"}, "http://10.0.0.2:81"},
	}
	for _, c := range cases {
		u, err := m.resolve(context.Background(), c.r)
		if err != nil || u.String() != c.want {
			t.Errorf("%+v: got %v %v, want %s", c.r, u, err, c.want)
		}
	}
	if _, err := m.resolve(context.Background(), Route{App: "gone", Port: 1}); err == nil {
		t.Error("missing app should fail")
	}
}

func TestServeRoutes(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, "app:"+r.Host+":"+r.Header.Get("X-Forwarded-Proto")+":"+r.URL.Path)
	}))
	defer up.Close()
	port, _ := strconv.Atoi(up.URL[strings.LastIndex(up.URL, ":")+1:])
	m := newTest(t, fakeApps{"web": {Name: "web", Ports: []apps.Port{{Host: port, Container: 80, Protocol: "tcp"}}}})
	h := m.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "procyon") }))
	if _, err := m.PutRoute("", Route{Hostname: "web.lan", App: "web", Port: port}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutRoute("", Route{Hostname: "dead.lan", App: "nope", Port: 1}); err != nil {
		t.Fatal(err)
	}
	get := func(host, path string) (int, string, http.Header) {
		r := httptest.NewRequest("GET", "http://"+host+path, nil)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String(), w.Header()
	}
	if _, b, _ := get("web.lan", "/x"); b != "app:web.lan:http:/x" {
		t.Errorf("routed: %q", b)
	}
	if _, b, _ := get("WEB.lan:80", "/"); !strings.HasPrefix(b, "app:") {
		t.Errorf("host with port and case: %q", b)
	}
	if _, b, _ := get("192.168.1.10", "/"); b != "procyon" {
		t.Errorf("IP should reach Procyon: %q", b)
	}
	if c, _, _ := get("dead.lan", "/"); c != http.StatusBadGateway {
		t.Errorf("missing app: %d", c)
	}

	// Redirect to HTTPS only when HTTPS is on and redirect is set.
	if err := m.SetSettings(Settings{HTTPS: true, RedirectHTTP: true, HTTPSPort: 8443}); err != nil {
		t.Fatal(err)
	}
	if c, _, hd := get("web.lan", "/a?b=1"); c != http.StatusPermanentRedirect || hd.Get("Location") != "https://web.lan:8443/a?b=1" {
		t.Errorf("redirect: %d %q", c, hd.Get("Location"))
	}
	if _, b, _ := get("192.168.1.10", "/"); b != "procyon" {
		t.Errorf("IP must not redirect: %q", b)
	}
	// A Let's Encrypt name without a certificate yet stays on HTTP.
	if _, err := m.PutRoute("", Route{Hostname: "web.example.com", App: "web", Port: port}); err != nil {
		t.Fatal(err)
	}
	if c, _, _ := get("web.example.com", "/"); c != 200 {
		t.Errorf("no cert yet should not redirect: %d", c)
	}
}

func TestHTTPChallengeToken(t *testing.T) {
	m := newTest(t, fakeApps{})
	h := m.Wrap(http.NotFoundHandler())
	m.iss.tokens["tok"] = "tok.keyauth"
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "http://anything.example.com"+challengePrefix+"tok", nil))
	if w.Body.String() != "tok.keyauth" {
		t.Fatalf("got %q", w.Body.String())
	}
}

func TestCertificates(t *testing.T) {
	m := newTest(t, fakeApps{})
	m.certs.ips = func() []net.IP { return []net.IP{net.ParseIP("192.168.1.10")} }
	if _, err := m.PutRoute("", Route{Hostname: "web.lan", URL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	pemCA, fp, err := m.certs.CA()
	if err != nil || fp == "" {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pemCA)
	check := func(sni, name string) {
		t.Helper()
		crt, err := m.getCertificate(&tls.ClientHelloInfo{ServerName: sni})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := crt.Leaf.Verify(x509.VerifyOptions{DNSName: name, Roots: pool}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	check("web.lan", "web.lan")
	check("", "192.168.1.10")
	check("unknown.example.com", "localhost")

	// The default certificate is reissued when the server's IPs change.
	m.certs.ips = func() []net.IP { return []net.IP{net.ParseIP("10.0.0.7")} }
	check("", "10.0.0.7")

	// A Let's Encrypt name falls back to a local certificate until issued.
	if _, err := m.PutRoute("", Route{Hostname: "web.example.com", URL: "http://127.0.0.1:1"}); err != nil {
		t.Fatal(err)
	}
	check("web.example.com", "web.example.com")
	// The same CA comes back after a restart.
	m2, _ := New(strings.TrimSuffix(m.dir, "/proxy"), fakeApps{}, ":0")
	if _, fp2, _ := m2.certs.CA(); fp2 != fp {
		t.Error("CA changed after reload")
	}
}

func TestHTTPSListener(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, r.Header.Get("X-Forwarded-Proto"))
	}))
	defer up.Close()
	m := newTest(t, fakeApps{})
	m.Wrap(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "procyon") }))
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	port := freePort(t)
	if err := m.SetSettings(Settings{HTTPS: true, HTTPSPort: port, HTTPPort: freePort(t)}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.PutRoute("", Route{Hostname: "web.lan", URL: up.URL}); err != nil {
		t.Fatal(err)
	}
	if st := m.listenerStatus(); !st["https"].OK || !st["http"].OK {
		t.Fatalf("listeners: %+v", st)
	}
	pemCA, _, _ := m.certs.CA()
	pool := x509.NewCertPool()
	pool.AppendCertsFromPEM(pemCA)
	addr := "127.0.0.1:" + strconv.Itoa(port)
	cl := &http.Client{Transport: &http.Transport{
		TLSClientConfig: &tls.Config{RootCAs: pool},
		DialContext: func(ctx context.Context, n, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, n, addr)
		},
	}}
	for host, want := range map[string]string{"web.lan": "https", "localhost": "procyon"} {
		res, err := cl.Get("https://" + host + ":" + strconv.Itoa(port) + "/")
		if err != nil {
			t.Fatalf("%s: %v", host, err)
		}
		b, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if string(b) != want {
			t.Errorf("%s: got %q want %q", host, b, want)
		}
	}
	// Turning HTTPS off closes the port.
	if err := m.SetSettings(Settings{HTTPS: false, HTTPSPort: port}); err != nil {
		t.Fatal(err)
	}
	if _, err := tls.Dial("tcp", addr, &tls.Config{InsecureSkipVerify: true}); err == nil {
		t.Error("HTTPS port still open")
	}
}

func TestPortBusy(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	m := newTest(t, fakeApps{})
	m.Wrap(http.NotFoundHandler())
	if err := m.SetSettings(Settings{HTTPS: true, HTTPSPort: port, HTTPPort: freePort(t)}); err != nil {
		t.Fatal(err)
	}
	st := m.listenerStatus()["https"]
	if st.OK || !strings.Contains(st.Error, "in use") {
		t.Fatalf("expected port in use: %+v", st)
	}
	ln.Close()
	m.retryListeners()
	if st := m.listenerStatus()["https"]; !st.OK {
		t.Fatalf("not taken over after the port freed: %+v", st)
	}
	m.SetSettings(Settings{})
}

func TestMainListenerPorts(t *testing.T) {
	m := newTest(t, fakeApps{})
	m.MainAddr = ":80"
	_ = m.SetSettings(Settings{HTTPS: true})
	w := m.wanted()
	if _, ok := w["http"]; ok {
		t.Error("Procyon already serves port 80; no extra listener")
	}
	if w["https"] != ":443" {
		t.Errorf("https: %v", w)
	}
	m.MainAddr = ":8080" // CasaOS had port 80 at install time
	if m.wanted()["http"] != ":80" {
		t.Error("the proxy should take port 80 when Procyon is elsewhere")
	}
}

func TestCloudflare(t *testing.T) {
	var created, deleted string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(403)
			_, _ = io.WriteString(w, `{"success":false,"errors":[{"code":9109,"message":"Invalid access token"}]}`)
			return
		}
		switch {
		case r.Method == "GET" && r.URL.Path == "/zones":
			if r.URL.Query().Get("name") == "example.com" {
				_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"z1"}]}`)
			} else {
				_, _ = io.WriteString(w, `{"success":true,"result":[]}`)
			}
		case r.Method == "POST" && r.URL.Path == "/zones/z1/dns_records":
			b, _ := io.ReadAll(r.Body)
			created = string(b)
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"r1"}}`)
		case r.Method == "DELETE":
			deleted = r.URL.Path
			_, _ = io.WriteString(w, `{"success":true,"result":{}}`)
		}
	}))
	defer srv.Close()
	cf := newCloudflare("tok")
	cf.base = srv.URL
	done, err := cf.AddTXT(context.Background(), "_acme-challenge.a.b.example.com", "v")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(created, `"_acme-challenge.a.b.example.com"`) || !strings.Contains(created, `"TXT"`) {
		t.Errorf("created %s", created)
	}
	done()
	if deleted != "/zones/z1/dns_records/r1" {
		t.Errorf("deleted %q", deleted)
	}
	bad := newCloudflare("wrong")
	bad.base = srv.URL
	if _, err := bad.AddTXT(context.Background(), "_acme-challenge.x.example.com", "v"); err == nil || !strings.Contains(err.Error(), "Invalid access token") {
		t.Errorf("bad token: %v", err)
	}
}

func TestBackoff(t *testing.T) {
	is := newIssuer(newCertStore(t.TempDir(), func() string { return "" }, func() []net.IP { return nil }))
	if ok, _ := is.begin("a.example.com", false); !ok {
		t.Fatal("first try should start")
	}
	if ok, running := is.begin("a.example.com", true); ok || running == nil {
		t.Fatal("a second attempt must wait for the first")
	}
	is.finish("a.example.com", errors.New("boom"))
	if ok, _ := is.begin("a.example.com", false); ok {
		t.Fatal("should back off after a failure")
	}
	if ok, _ := is.begin("a.example.com", true); !ok {
		t.Fatal("forced retry should start")
	}
	is.finish("a.example.com", nil)
	if st := is.Status("a.example.com"); st.State != "ok" || st.Error != "" {
		t.Fatalf("%+v", st)
	}
}

func freePort(t *testing.T) int {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}
