package network

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// WebPort moves Procyon's own web UI to another port. The port lives in
// PROCYON_LISTEN in the installer's settings file, so the installer keeps it
// on upgrade, and Procyon restarts to open it.
type WebPort struct {
	// EnvFile is /etc/procyon/procyon.env. Without it the port can't be changed.
	EnvFile string
	// Addr is the address Procyon listens on now.
	Addr string
	// Wanted is the address Procyon was asked to listen on, when it had to
	// fall back to another port at startup because that one was taken.
	Wanted string
	// Check reports whether Procyon already holds port itself besides Addr
	// (the proxy's port 80 handover), or why the port can't be used (the
	// proxy's HTTPS port). Optional.
	Check func(port int) (ours bool, conflict string)
	// Restart restarts Procyon (systemd starts it again). Called a second
	// after the response so it reaches the browser.
	Restart func()
	// free reports whether a port can be opened (tests replace it).
	free func(addr string) error
}

// WebPortState is what GET /api/network/webport returns.
type WebPortState struct {
	// Port is the port the web UI answers on now.
	Port int `json:"port"`
	// Saved is the port in the settings file (used from the next restart).
	Saved int `json:"saved,omitempty"`
	// Fallback explains why Procyon isn't on the port it was given.
	Fallback string `json:"fallback,omitempty"`
	// CanChange is false when Procyon wasn't installed with the installer.
	CanChange bool   `json:"canChange"`
	Reason    string `json:"reason,omitempty"`
	EnvFile   string `json:"envFile,omitempty"`
}

func (m *Module) webPortState() WebPortState {
	wp := m.WebPort
	if wp == nil {
		return WebPortState{Reason: "Procyon's port can't be changed here"}
	}
	st := WebPortState{Port: addrPort(wp.Addr), EnvFile: wp.EnvFile}
	if wp.Wanted != "" && wp.Wanted != wp.Addr {
		st.Fallback = fmt.Sprintf("Port %d was in use by another program when Procyon started, so Procyon is on port %d for now. "+
			"Free port %d and restart Procyon, or pick another port.", addrPort(wp.Wanted), st.Port, addrPort(wp.Wanted))
	}
	b, err := os.ReadFile(wp.EnvFile)
	if wp.EnvFile == "" || err != nil {
		st.Reason = "Procyon wasn't installed with the installer (no " + orDefault(wp.EnvFile, "settings file") +
			"), so start it with -listen or PROCYON_LISTEN to choose the port"
		return st
	}
	if v, ok := envValue(b, "PROCYON_LISTEN"); ok {
		st.Saved = addrPort(v)
	}
	st.CanChange = true
	return st
}

// SetWebPort checks that port can be opened, saves it to the settings file
// and restarts Procyon on it. It returns the new state; the restart happens
// a second later.
func (m *Module) SetWebPort(port int) (WebPortState, error) {
	st := m.webPortState()
	if !st.CanChange {
		return st, errors.New(st.Reason)
	}
	if port < 1 || port > 65535 {
		return st, errors.New("the port must be a number from 1 to 65535")
	}
	wp := m.WebPort
	if port == st.Port && (st.Saved == 0 || st.Saved == port) {
		return st, fmt.Errorf("Procyon already uses port %d", port)
	}
	if port != st.Port {
		ours, conflict := false, ""
		if wp.Check != nil {
			ours, conflict = wp.Check(port)
		}
		if conflict != "" {
			return st, errors.New(conflict)
		}
		if !ours {
			free := wp.free
			if free == nil {
				free = portFree
			}
			if err := free(withPort(wp.Addr, port)); err != nil {
				return st, portTaken(port, err)
			}
		}
	}
	b, _ := os.ReadFile(wp.EnvFile)
	if err := writeFileAtomic(wp.EnvFile, setEnvValue(b, "PROCYON_LISTEN", withPort(wp.Addr, port)), 0o600); err != nil {
		return st, fmt.Errorf("saving %s: %w", wp.EnvFile, err)
	}
	st.Saved = port
	if wp.Restart != nil {
		go func() {
			time.Sleep(time.Second)
			wp.Restart()
		}()
	}
	return st, nil
}

func (m *Module) getWebPort(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, m.webPortState())
}

func (m *Module) putWebPort(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Port int `json:"port"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeErr(w, 400, fmt.Errorf("bad request: %v", err))
		return
	}
	st, err := m.SetWebPort(body.Port)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"state": st, "restarting": true})
}

func portFree(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	return ln.Close()
}

func portTaken(port int, err error) error {
	switch {
	case strings.Contains(err.Error(), "address already in use"):
		return fmt.Errorf("port %d is in use by another program (an app, CasaOS, nginx…). Stop it first, or pick another port", port)
	case strings.Contains(err.Error(), "permission denied"):
		return fmt.Errorf("Procyon isn't allowed to open port %d (ports below 1024 need root)", port)
	}
	return fmt.Errorf("can't open port %d: %v", port, err)
}

// addrPort returns the port of ":8080" or "0.0.0.0:8080", or 0.
func addrPort(addr string) int {
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

// withPort keeps the host part of addr (usually empty) and sets the port.
func withPort(addr string, port int) string {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = ""
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}

// envValue reads KEY=value from a systemd environment file.
func envValue(b []byte, key string) (string, bool) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		k, v, ok := strings.Cut(strings.TrimSpace(sc.Text()), "=")
		if ok && strings.TrimSpace(k) == key {
			return strings.Trim(strings.TrimSpace(v), `"'`), true
		}
	}
	return "", false
}

// setEnvValue replaces KEY=... in an environment file, or adds it, and
// keeps every other line as it was.
func setEnvValue(b []byte, key, value string) []byte {
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(b) == 0 {
		lines = nil
	}
	var out []string
	found := false
	for _, l := range lines {
		if k, _, ok := strings.Cut(strings.TrimSpace(l), "="); ok && strings.TrimSpace(k) == key {
			if found {
				continue // a duplicate would win; drop it
			}
			l, found = key+"="+value, true
		}
		out = append(out, l)
	}
	if !found {
		out = append(out, key+"="+value)
	}
	return []byte(strings.Join(out, "\n") + "\n")
}

func writeFileAtomic(path string, b []byte, mode os.FileMode) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
