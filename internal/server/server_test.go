package server

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/Spacegoose02/procyon/internal/config"
)

func newTestServer(t *testing.T) *Server {
	t.Helper()
	cfg, err := config.Load(t.TempDir(), "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	return &Server{Config: cfg, Web: fstest.MapFS{"index.html": {Data: []byte("<!doctype html>")}}}
}

func post(h http.Handler, path, body string, header bool) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", path, strings.NewReader(body))
	r.RemoteAddr = "192.0.2.7:5000"
	if header {
		r.Header.Set("X-Procyon", "1")
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

// A cross-site form post (no custom header) must not set the first password.
func TestSetupNeedsHeader(t *testing.T) {
	s := newTestServer(t)
	h := s.Handler()
	if w := post(h, "/api/setup", `{"password":"attacker-pw"}`, false); w.Code != http.StatusForbidden {
		t.Fatalf("setup without header: got %d", w.Code)
	}
	if !s.Config.NeedsSetup() {
		t.Fatal("password was set by a request without the header")
	}
	if w := post(h, "/api/setup", `{"password":"owner-password","setupCode":"`+s.Config.SetupCode()+`"}`, true); w.Code != 200 {
		t.Fatalf("setup with header: got %d %s", w.Code, w.Body)
	}
	if w := post(h, "/api/login", `{"username":"root","password":"owner-password"}`, false); w.Code != http.StatusForbidden {
		t.Fatalf("login without header: got %d", w.Code)
	}
}

// Someone on the network who doesn't know the setup code can't claim the
// server, can't learn the code, and is slowed down when guessing.
func TestSetupNeedsCode(t *testing.T) {
	setupFailDelay = 0
	s := newTestServer(t)
	done := 0
	s.SetupDone = func() { done++ }
	h := s.Handler()
	code := s.Config.SetupCode()
	w := httptest.NewRecorder()
	h.ServeHTTP(w, httptest.NewRequest("GET", "/api/status", nil))
	if b := w.Body.String(); strings.Contains(b, code) || !strings.Contains(b, `"setupCode":true`) {
		t.Fatalf("status: %s", b)
	}
	if w := post(h, "/api/setup", `{"password":"attacker-pw"}`, true); w.Code != http.StatusForbidden {
		t.Fatalf("no code: got %d", w.Code)
	}
	for i := 0; i < loginFreeTries; i++ {
		w := post(h, "/api/setup", `{"password":"attacker-pw","setupCode":"AAAA-AAAA"}`, true)
		if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), code) {
			t.Fatalf("wrong code %d: got %d %s", i, w.Code, w.Body)
		}
	}
	right := `{"password":"owner-password","setupCode":"` + strings.ToLower(code) + `"}`
	if w := post(h, "/api/setup", right, true); w.Code != http.StatusTooManyRequests {
		t.Fatalf("after %d wrong codes: got %d", loginFreeTries, w.Code)
	}
	if !s.Config.NeedsSetup() || done != 0 {
		t.Fatal("password was set without the code")
	}
	s.limiter().reset("192.0.2.7")
	if w := post(h, "/api/setup", strings.Replace(right, "owner-password", "short", 1), true); w.Code != 400 || s.Config.SetupCode() != code {
		t.Fatalf("short password: got %d, code %q", w.Code, s.Config.SetupCode())
	}
	if w := post(h, "/api/setup", right, true); w.Code != 200 || done != 1 {
		t.Fatalf("right code: got %d %s, done %d", w.Code, w.Body, done)
	}
	if w := post(h, "/api/setup", right, true); w.Code != http.StatusConflict {
		t.Fatalf("second setup: got %d", w.Code)
	}
}

func TestLoginThrottle(t *testing.T) {
	s := newTestServer(t)
	if err := s.Config.SetPassword("", "owner-password"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_000_000, 0)
	s.logins = newLoginLimiter()
	s.logins.now = func() time.Time { return now }
	ip := "192.0.2.7"
	for i := 0; i < loginFreeTries; i++ {
		if s.logins.blocked(ip) != 0 {
			t.Fatalf("blocked after %d failures", i)
		}
		s.logins.fail(ip)
	}
	if d := s.logins.blocked(ip); d != loginBaseWait {
		t.Fatalf("wait after %d failures = %v, want %v", loginFreeTries, d, loginBaseWait)
	}
	if s.logins.blocked("192.0.2.8") != 0 {
		t.Fatal("another address is blocked too")
	}
	// The handler refuses even the right password while blocked.
	h := s.Handler()
	if w := post(h, "/api/login", `{"username":"root","password":"owner-password"}`, true); w.Code != http.StatusTooManyRequests {
		t.Fatalf("login while blocked: got %d", w.Code)
	}
	// Doubling, capped.
	now = now.Add(time.Hour - time.Minute)
	for i := 0; i < 20; i++ {
		s.logins.fail(ip)
	}
	if d := s.logins.blocked(ip); d != loginMaxWait {
		t.Fatalf("capped wait = %v, want %v", d, loginMaxWait)
	}
	// After the block, the right password works and clears the count.
	now = now.Add(loginMaxWait)
	if w := post(h, "/api/login", `{"username":"root","password":"owner-password"}`, true); w.Code != 200 {
		t.Fatalf("login after block: got %d %s", w.Code, w.Body)
	}
	s.logins.fail(ip)
	if s.logins.blocked(ip) != 0 {
		t.Fatal("count not reset by a successful login")
	}
}

func TestClientIPGroupsIPv6(t *testing.T) {
	r := httptest.NewRequest("GET", "/", nil)
	r.RemoteAddr = "[2001:db8:1:2:aaaa::1]:443"
	a := clientIP(r)
	r.RemoteAddr = "[2001:db8:1:2:bbbb::9]:443"
	if b := clientIP(r); a != b || a != "2001:db8:1:2::/64" {
		t.Fatalf("got %q and %q", a, b)
	}
	r.RemoteAddr = "192.0.2.1:80"
	if got := clientIP(r); got != "192.0.2.1" {
		t.Fatalf("got %q", got)
	}
}

func TestUIHasCSP(t *testing.T) {
	s := newTestServer(t)
	w := httptest.NewRecorder()
	s.Handler().ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	if csp := w.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "script-src 'self'") {
		t.Fatalf("CSP = %q", csp)
	}
}
