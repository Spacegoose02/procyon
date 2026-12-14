package network

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSetEnvValue(t *testing.T) {
	in := "# SGIU Procyon settings\nPROCYON_LISTEN=:8080\nPROCYON_DATA=/var/lib/procyon\n"
	got := string(setEnvValue([]byte(in), "PROCYON_LISTEN", ":80"))
	want := "# SGIU Procyon settings\nPROCYON_LISTEN=:80\nPROCYON_DATA=/var/lib/procyon\n"
	if got != want {
		t.Fatalf("replace:\n%q\nwant\n%q", got, want)
	}
	got = string(setEnvValue([]byte("PROCYON_DATA=/x\n"), "PROCYON_LISTEN", ":80"))
	if got != "PROCYON_DATA=/x\nPROCYON_LISTEN=:80\n" {
		t.Fatalf("append: %q", got)
	}
	got = string(setEnvValue([]byte("PROCYON_LISTEN=:1\nA=b\nPROCYON_LISTEN=:2\n"), "PROCYON_LISTEN", ":3"))
	if got != "PROCYON_LISTEN=:3\nA=b\n" {
		t.Fatalf("duplicate: %q", got)
	}
	if v, ok := envValue([]byte("X=1\n PROCYON_LISTEN = \":8081\"\n"), "PROCYON_LISTEN"); !ok || v != ":8081" {
		t.Fatalf("envValue = %q %v", v, ok)
	}
}

func webPortModule(t *testing.T, env string) (*Module, string, chan struct{}) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "procyon.env")
	if env != "" {
		if err := os.WriteFile(path, []byte(env), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	restarted := make(chan struct{}, 1)
	m := &Module{WebPort: &WebPort{EnvFile: path, Addr: ":8080", Wanted: ":8080",
		Restart: func() { restarted <- struct{}{} },
		free:    func(string) error { return nil }}}
	return m, path, restarted
}

func TestSetWebPort(t *testing.T) {
	m, path, restarted := webPortModule(t, "# settings\nPROCYON_LISTEN=:8080\nPROCYON_DATA=/var/lib/procyon\n")
	st := m.webPortState()
	if !st.CanChange || st.Port != 8080 || st.Saved != 8080 || st.Fallback != "" {
		t.Fatalf("state = %+v", st)
	}
	for _, p := range []int{0, -1, 70000, 8080} {
		if _, err := m.SetWebPort(p); err == nil {
			t.Fatalf("port %d accepted", p)
		}
	}
	st, err := m.SetWebPort(80)
	if err != nil || st.Saved != 80 {
		t.Fatalf("SetWebPort(80) = %+v, %v", st, err)
	}
	b, _ := os.ReadFile(path)
	if string(b) != "# settings\nPROCYON_LISTEN=:80\nPROCYON_DATA=/var/lib/procyon\n" {
		t.Fatalf("env file = %q", b)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v", fi.Mode())
	}
	select {
	case <-restarted:
	case <-time.After(3 * time.Second):
		t.Fatal("no restart")
	}
}

func TestSetWebPortChecks(t *testing.T) {
	m, path, _ := webPortModule(t, "PROCYON_LISTEN=:8080\n")
	m.WebPort.free = func(addr string) error {
		if addr != ":80" {
			t.Fatalf("checked %q", addr)
		}
		return errors.New("listen tcp :80: bind: address already in use")
	}
	if _, err := m.SetWebPort(80); err == nil || !strings.Contains(err.Error(), "in use by another program") {
		t.Fatalf("taken port: %v", err)
	}
	// The proxy already holds port 80 (handover): no free check needed.
	m.WebPort.Check = func(p int) (bool, string) { return p == 80, "" }
	if _, err := m.SetWebPort(80); err != nil {
		t.Fatalf("proxy-held port: %v", err)
	}
	m.WebPort.Check = func(p int) (bool, string) { return false, "port 443 is the reverse proxy's HTTPS port" }
	if _, err := m.SetWebPort(443); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("https port: %v", err)
	}
	if b, _ := os.ReadFile(path); string(b) != "PROCYON_LISTEN=:80\n" {
		t.Fatalf("env file = %q", b)
	}
}

func TestWebPortFallbackAndNoEnvFile(t *testing.T) {
	m, _, _ := webPortModule(t, "PROCYON_LISTEN=:80\n")
	m.WebPort.Addr, m.WebPort.Wanted = ":8081", ":80"
	st := m.webPortState()
	if st.Port != 8081 || st.Saved != 80 || !strings.Contains(st.Fallback, "Port 80 was in use") {
		t.Fatalf("state = %+v", st)
	}
	// Keeping the fallback port for good is allowed without a free check.
	m.WebPort.free = func(string) error { return errors.New("address already in use") }
	if _, err := m.SetWebPort(8081); err != nil {
		t.Fatalf("keep fallback port: %v", err)
	}

	m, _, _ = webPortModule(t, "")
	if st := m.webPortState(); st.CanChange || st.Reason == "" {
		t.Fatalf("no env file: %+v", st)
	}
	if _, err := m.SetWebPort(80); err == nil {
		t.Fatal("changed without an env file")
	}
}
