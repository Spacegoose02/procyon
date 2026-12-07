package terminal

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/websocket"
)

func TestHostValidate(t *testing.T) {
	good := []Host{
		{Host: "nas.lan"}, {Host: "192.168.1.10", User: "pi", Port: 2222}, {Host: "::1"},
		{Host: "fe80::1%eth0", User: "root"}, {Host: "[2001:db8::1]"}, {Host: "my_host", User: "first.last"},
	}
	for _, h := range good {
		if err := h.Validate(); err != nil {
			t.Errorf("%+v: unexpected error %v", h, err)
		}
		if h.Port != 22 && h.Port != 2222 {
			t.Errorf("%+v: port not defaulted", h)
		}
	}
	bad := []Host{
		{Host: ""}, {Host: "-oProxyCommand=touch /tmp/x"}, {Host: "a b"}, {Host: "host;rm -rf /"},
		{Host: "ok", User: "-l"}, {Host: "ok", User: "a@b"}, {Host: "ok", Port: 70000}, {Host: "ok", Port: -1},
		{Host: "ok", Name: strings.Repeat("x", 65)}, {Host: "a$(id)"},
	}
	for _, h := range bad {
		if err := h.Validate(); err == nil {
			t.Errorf("%+v: expected an error", h)
		}
	}
	h := Host{Host: "[2001:db8::1]", User: "me"}
	if d := h.Dest(); d != "me@2001:db8::1" {
		t.Errorf("Dest = %q", d)
	}
}

func TestHostStore(t *testing.T) {
	m := New(t.TempDir())
	hs, err := m.hosts.list()
	if err != nil || len(hs) != 0 {
		t.Fatalf("empty list: %v %v", hs, err)
	}
	a, err := m.hosts.put(Host{Name: "NAS", Host: "nas.lan", User: "admin"})
	if err != nil || a.ID == "" || a.Port != 22 {
		t.Fatalf("put: %+v %v", a, err)
	}
	if _, err := m.hosts.put(Host{Host: "-bad"}); err == nil {
		t.Fatal("put accepted a bad host")
	}
	a.Port = 2222
	if _, err := m.hosts.put(a); err != nil {
		t.Fatal(err)
	}
	if _, err := m.hosts.put(Host{ID: "nope", Host: "x"}); err != errNotFound {
		t.Fatalf("update of missing id: %v", err)
	}
	got, err := m.hosts.get(a.ID)
	if err != nil || got.Port != 2222 {
		t.Fatalf("get: %+v %v", got, err)
	}
	if st, _ := os.Stat(filepath.Join(m.Dir, "hosts.json")); st.Mode().Perm() != 0o600 {
		t.Errorf("hosts.json mode %v", st.Mode().Perm())
	}
	if err := m.hosts.remove(a.ID); err != nil {
		t.Fatal(err)
	}
	if err := m.hosts.remove(a.ID); err != errNotFound {
		t.Fatalf("second remove: %v", err)
	}
}

func TestSSHArgs(t *testing.T) {
	m := New(t.TempDir())
	h := Host{Host: "nas.lan", User: "admin", Port: 2200}
	args := m.sshArgs(h)
	n := len(args)
	if args[0] != "-p" || args[1] != "2200" || args[n-2] != "--" || args[n-1] != "admin@nas.lan" {
		t.Fatalf("args = %q", args)
	}
}

func TestSameOrigin(t *testing.T) {
	cases := map[string]bool{
		"http://srv:80":       true,
		"https://SRV:80":      true,
		"http://srv:8080":     false, // an app on another port of the same host
		"http://evil.example": false,
		"":                    false,
		"null":                false,
	}
	for origin, want := range cases {
		r := httptest.NewRequest("GET", "http://srv:80/api/terminal/ws", nil)
		r.Host = "srv:80"
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		if got := sameOrigin(r); got != want {
			t.Errorf("Origin %q: got %v want %v", origin, got, want)
		}
	}
}

// --- end-to-end over a real websocket ---

func testServer(t *testing.T) (*Module, *httptest.Server) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("no PTYs on Windows")
	}
	m := New(t.TempDir())
	mux := http.NewServeMux()
	m.Routes(mux, func(fn http.HandlerFunc) http.Handler { return fn })
	ts := httptest.NewServer(mux)
	t.Cleanup(ts.Close)
	return m, ts
}

func dial(t *testing.T, ts *httptest.Server, query string) *websocket.Conn {
	t.Helper()
	cfg, err := websocket.NewConfig("ws"+strings.TrimPrefix(ts.URL, "http")+"/api/terminal/ws?"+query, ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	c, err := websocket.DialConfig(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

// readUntil reads frames until out contains want, returning everything read.
func readUntil(t *testing.T, c *websocket.Conn, want string) string {
	t.Helper()
	var out strings.Builder
	_ = c.SetReadDeadline(time.Now().Add(10 * time.Second))
	for !strings.Contains(out.String(), want) {
		var b []byte
		if err := websocket.Message.Receive(c, &b); err != nil {
			t.Fatalf("waiting for %q: %v\nso far: %q", want, err, out.String())
		}
		out.Write(b)
	}
	return out.String()
}

func TestShellSession(t *testing.T) {
	m, ts := testServer(t)
	c := dial(t, ts, "kind=shell&cols=100&rows=30")
	send := func(s string) {
		if err := websocket.Message.Send(c, s); err != nil {
			t.Fatal(err)
		}
	}
	send(`1{"cols":120,"rows":40}`)
	send("0stty size; echo $((6*7))x\r")
	out := readUntil(t, c, "42x")
	if !strings.Contains(out, "40 120") {
		t.Errorf("resize not applied, output: %q", out)
	}
	if m.active.Load() != 1 {
		t.Errorf("active = %d", m.active.Load())
	}
	send("0exit 3\r")
	readUntil(t, c, `{"exit":3}`)
}

func TestSessionKilledOnDisconnect(t *testing.T) {
	m, ts := testServer(t)
	c := dial(t, ts, "kind=shell")
	_ = websocket.Message.Send(c, "0echo ready; exec sleep 300\r")
	readUntil(t, c, "ready")
	c.Close()
	deadline := time.Now().Add(6 * time.Second)
	for m.active.Load() != 0 {
		if time.Now().After(deadline) {
			t.Fatal("session still active after the browser disconnected")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestBadRequests(t *testing.T) {
	_, ts := testServer(t)
	// Cross-origin websocket is refused before the upgrade.
	cfg, _ := websocket.NewConfig("ws"+strings.TrimPrefix(ts.URL, "http")+"/api/terminal/ws", "http://evil.example")
	if _, err := websocket.DialConfig(cfg); err == nil {
		t.Fatal("cross-origin websocket was accepted")
	}
	// A bad target is reported in-band.
	c := dial(t, ts, "kind=ssh&host=-oProxyCommand=id")
	var msg string
	_ = c.SetReadDeadline(time.Now().Add(5 * time.Second))
	if err := websocket.Message.Receive(c, &msg); err != nil {
		t.Fatal(err)
	}
	var ctl map[string]string
	if json.Unmarshal([]byte(msg), &ctl) != nil || !strings.Contains(ctl["error"], "invalid host") {
		t.Fatalf("got %q", msg)
	}
}
