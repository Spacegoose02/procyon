// Package terminal is Procyon's web terminal: a root shell on the host, a
// console into app containers (docker exec) and SSH to saved hosts. Every
// session is a process in a PTY, streamed to xterm.js over a websocket.
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/creack/pty"
	"golang.org/x/net/websocket"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/docker"
)

// MaxSessions caps concurrent terminal sessions.
const MaxSessions = 32

var errNotFound = errors.New("not found")

// Module implements server.Module.
type Module struct {
	// Dir holds hosts.json and Procyon's SSH key (default /var/lib/procyon/ssh).
	Dir    string
	hosts  hostStore
	active atomic.Int32
}

// New returns the terminal module storing its state under dataDir/ssh.
func New(dataDir string) *Module {
	if abs, err := filepath.Abs(dataDir); err == nil {
		dataDir = abs
	}
	dir := filepath.Join(dataDir, "ssh")
	return &Module{Dir: dir, hosts: hostStore{path: filepath.Join(dir, "hosts.json")}}
}

// Routes registers the terminal API under /api/terminal/.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/terminal/info", authed(m.info))
	mux.Handle("GET /api/terminal/hosts", authed(m.listHosts))
	mux.Handle("POST /api/terminal/hosts", authed(m.putHost))
	mux.Handle("PUT /api/terminal/hosts/{id}", authed(m.putHost))
	mux.Handle("DELETE /api/terminal/hosts/{id}", authed(m.deleteHost))
	mux.Handle("POST /api/terminal/key", authed(m.genKey))
	// authed checks the session cookie on GET; websockets can't send the
	// X-Procyon header, so ws() checks Origin instead.
	mux.Handle("GET /api/terminal/ws", authed(m.ws))
}

func (m *Module) keyPath() string { return filepath.Join(m.Dir, "id_ed25519") }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	code := http.StatusBadRequest
	if errors.Is(err, errNotFound) {
		code = http.StatusNotFound
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func (m *Module) info(w http.ResponseWriter, r *http.Request) {
	_, sshErr := exec.LookPath("ssh")
	_, keygenErr := exec.LookPath("ssh-keygen")
	pub, _ := os.ReadFile(m.keyPath() + ".pub")
	sh, _ := loginShell()
	writeJSON(w, 200, map[string]any{
		"shell":      sh,
		"ssh":        sshErr == nil,
		"sshKeygen":  keygenErr == nil,
		"publicKey":  strings.TrimSpace(string(pub)),
		"keyPath":    m.keyPath(),
		"sessions":   m.active.Load(),
		"maxSession": MaxSessions,
	})
}

func (m *Module) listHosts(w http.ResponseWriter, r *http.Request) {
	hs, err := m.hosts.list()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, hs)
}

func (m *Module) putHost(w http.ResponseWriter, r *http.Request) {
	var h Host
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&h); err != nil {
		writeErr(w, err)
		return
	}
	h.ID = r.PathValue("id") // empty on POST
	h, err := m.hosts.put(h)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, h)
}

func (m *Module) deleteHost(w http.ResponseWriter, r *http.Request) {
	if err := m.hosts.remove(r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// genKey creates Procyon's ed25519 key if it doesn't exist and returns the
// public half, which the user adds to ~/.ssh/authorized_keys on other machines.
func (m *Module) genKey(w http.ResponseWriter, r *http.Request) {
	if _, err := os.Stat(m.keyPath()); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(m.Dir, 0o700); err != nil {
			writeErr(w, err)
			return
		}
		host, _ := os.Hostname()
		ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(ctx, "ssh-keygen", "-q", "-t", "ed25519", "-N", "",
			"-C", "procyon@"+host, "-f", m.keyPath()).CombinedOutput()
		if err != nil {
			writeErr(w, errors.New("ssh-keygen: "+strings.TrimSpace(string(out))+" ("+err.Error()+")"))
			return
		}
	}
	pub, err := os.ReadFile(m.keyPath() + ".pub")
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"publicKey": strings.TrimSpace(string(pub))})
}

// sameOrigin rejects cross-site websocket hijacking: browsers always send
// Origin on websocket requests, and it must match the host we're served on.
// (SameSite cookies don't help here because other ports on the same host are
// "same-site", and apps run on other ports of this host.)
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return false
	}
	u, err := url.Parse(o)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && strings.EqualFold(u.Host, r.Host)
}

// target describes what a session runs. It comes from the ws query string:
//
//	?kind=shell
//	?kind=app&app=<name>[&container=<name>]
//	?kind=ssh&id=<saved host id>
//	?kind=ssh&host=<host>[&user=<user>][&port=<port>]
func (m *Module) command(ctx context.Context, q url.Values) (*exec.Cmd, error) {
	switch q.Get("kind") {
	case "shell", "":
		return shellCmd()
	case "app":
		c, err := appContainer(ctx, q.Get("app"), q.Get("container"))
		if err != nil {
			return nil, err
		}
		// docker exec allocates the container-side TTY; our PTY feeds it.
		cmd := exec.Command("docker", "exec", "-it", "-e", "TERM=xterm-256color", c,
			"sh", "-c", "if command -v bash >/dev/null 2>&1; then exec bash; else exec sh; fi")
		cmd.Env = termEnv("", "")
		return cmd, nil
	case "ssh":
		var h Host
		if id := q.Get("id"); id != "" {
			var err error
			if h, err = m.hosts.get(id); err != nil {
				return nil, err
			}
		} else {
			port, _ := strconv.Atoi(q.Get("port"))
			h = Host{Host: q.Get("host"), User: q.Get("user"), Port: port}
		}
		if err := h.Validate(); err != nil {
			return nil, err
		}
		return exec.Command("ssh", m.sshArgs(h)...), nil
	}
	return nil, errors.New("unknown terminal kind")
}

func (m *Module) sshArgs(h Host) []string {
	args := []string{"-p", strconv.Itoa(h.Port), "-o", "ServerAliveInterval=30"}
	// Passing -i turns off ssh's default identities, so list them too.
	idents := []string{m.keyPath()}
	if home := homeDir(); home != "" {
		for _, f := range []string{"id_ed25519", "id_ecdsa", "id_rsa"} {
			idents = append(idents, filepath.Join(home, ".ssh", f))
		}
	}
	for _, f := range idents {
		if _, err := os.Stat(f); err == nil {
			args = append(args, "-i", f)
		}
	}
	return append(args, "--", h.Dest())
}

// appContainer finds a container belonging to app. If container is given it
// must carry the app's label; otherwise the container named after the app,
// or the first running one, is used.
func appContainer(ctx context.Context, app, container string) (string, error) {
	if app == "" {
		return "", errors.New("missing app name")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cs, err := docker.ListByLabel(ctx, apps.LabelApp)
	if err != nil {
		return "", err
	}
	var pick string
	for _, c := range cs {
		if c.App != app || c.State != "running" || strings.HasPrefix(c.Name, "-") {
			continue
		}
		switch {
		case container != "":
			if c.Name == container {
				return c.Name, nil
			}
		case c.Name == app:
			return c.Name, nil
		case pick == "":
			pick = c.Name
		}
	}
	if pick == "" || container != "" {
		return "", errors.New("no running container for " + app + " (start the app first)")
	}
	return pick, nil
}

func homeDir() string {
	if u, err := user.Current(); err == nil && u.HomeDir != "" {
		return u.HomeDir
	}
	return os.Getenv("HOME")
}

// loginShell returns the current user's shell from /etc/passwd, falling back
// to bash, then sh.
func loginShell() (string, error) {
	uid := strconv.Itoa(os.Getuid())
	if b, err := os.ReadFile("/etc/passwd"); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			f := strings.Split(line, ":")
			if len(f) == 7 && f[2] == uid && !strings.HasSuffix(f[6], "nologin") && !strings.HasSuffix(f[6], "false") {
				if _, err := os.Stat(f[6]); err == nil {
					return f[6], nil
				}
			}
		}
	}
	for _, sh := range []string{"/bin/bash", "/bin/sh"} {
		if _, err := os.Stat(sh); err == nil {
			return sh, nil
		}
	}
	return "", errors.New("no shell found")
}

func shellCmd() (*exec.Cmd, error) {
	sh, err := loginShell()
	if err != nil {
		return nil, err
	}
	home := homeDir()
	cmd := exec.Command(sh, "-l")
	if st, err := os.Stat(home); err == nil && st.IsDir() {
		cmd.Dir = home
	} else {
		cmd.Dir = "/"
	}
	cmd.Env = termEnv(home, sh)
	return cmd, nil
}

// termEnv builds a sane interactive environment. systemd services start with
// almost nothing set (no HOME, TERM or LANG).
func termEnv(home, shell string) []string {
	drop := map[string]bool{"TERM": true, "COLORTERM": true, "INVOCATION_ID": true, "JOURNAL_STREAM": true,
		"NOTIFY_SOCKET": true, "LISTEN_FDS": true, "LISTEN_PID": true}
	set := map[string]string{"TERM": "xterm-256color", "COLORTERM": "truecolor"}
	if home != "" {
		set["HOME"] = home
	}
	if shell != "" {
		set["SHELL"] = shell
	}
	if u, err := user.Current(); err == nil {
		set["USER"], set["LOGNAME"] = u.Username, u.Username
	}
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if drop[k] || set[k] != "" || strings.HasPrefix(k, "PROCYON_") {
			continue
		}
		env = append(env, kv)
	}
	if os.Getenv("PATH") == "" {
		set["PATH"] = "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
	}
	if os.Getenv("LANG") == "" {
		set["LANG"] = "C.UTF-8"
	}
	for k, v := range set {
		env = append(env, k+"="+v)
	}
	return env
}

// Wire protocol. Client to server: text frames whose first byte is '0'
// (input, the rest is written to the PTY) or '1' (JSON {"cols":n,"rows":n}).
// Server to client: binary frames are terminal output; one text frame
// {"exit":code} or {"error":msg} is sent when the session ends.
func (m *Module) ws(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "bad origin"})
		return
	}
	q := r.URL.Query()
	cols, _ := strconv.Atoi(q.Get("cols"))
	rows, _ := strconv.Atoi(q.Get("rows"))
	srv := websocket.Server{
		Handshake: func(*websocket.Config, *http.Request) error { return nil }, // Origin checked above
		Handler: func(c *websocket.Conn) {
			defer c.Close()
			c.PayloadType = websocket.BinaryFrame
			c.MaxPayloadBytes = 1 << 20
			if m.active.Add(1) > MaxSessions {
				m.active.Add(-1)
				sendCtl(c, map[string]any{"error": "too many terminal sessions are open"})
				return
			}
			defer m.active.Add(-1)
			cmd, err := m.command(r.Context(), q)
			if err != nil {
				sendCtl(c, map[string]any{"error": err.Error()})
				return
			}
			if err := run(c, cmd, cols, rows); err != nil {
				sendCtl(c, map[string]any{"error": err.Error()})
			}
		},
	}
	srv.ServeHTTP(w, r)
}

func sendCtl(c *websocket.Conn, v any) {
	b, _ := json.Marshal(v)
	_ = websocket.Message.Send(c, string(b))
}

func clamp(v, lo, hi, def int) uint16 {
	if v < lo || v > hi {
		return uint16(def)
	}
	return uint16(v)
}

// run connects cmd to the websocket through a PTY until either side ends.
func run(c *websocket.Conn, cmd *exec.Cmd, cols, rows int) error {
	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Cols: clamp(cols, 10, 1000, 80), Rows: clamp(rows, 4, 500, 24)})
	if err != nil {
		return err
	}
	defer ptmx.Close()

	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	outDone := make(chan struct{})
	go func() { // PTY -> browser
		defer close(outDone)
		buf := make([]byte, 32<<10)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 && websocket.Message.Send(c, buf[:n]) != nil {
				return
			}
			if err != nil {
				return // EIO once the process side closes
			}
		}
	}()

	inDone := make(chan struct{})
	go func() { // browser -> PTY
		defer close(inDone)
		for {
			var msg string
			if err := websocket.Message.Receive(c, &msg); err != nil {
				return
			}
			if msg == "" {
				continue
			}
			switch msg[0] {
			case '0':
				if _, err := ptmx.Write([]byte(msg[1:])); err != nil {
					return
				}
			case '1':
				var sz struct{ Cols, Rows int }
				if json.Unmarshal([]byte(msg[1:]), &sz) == nil {
					_ = pty.Setsize(ptmx, &pty.Winsize{Cols: clamp(sz.Cols, 10, 1000, 80), Rows: clamp(sz.Rows, 4, 500, 24)})
				}
			}
		}
	}()

	select {
	case err := <-waitCh:
		// Let the last output drain, then report the exit code.
		select {
		case <-outDone:
		case <-time.After(500 * time.Millisecond):
		}
		code := 0
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
		sendCtl(c, map[string]any{"exit": code})
	case <-inDone:
		// Browser went away: hang up the session's process group.
		hangup(cmd, false)
		select {
		case <-waitCh:
		case <-time.After(3 * time.Second):
			hangup(cmd, true)
			<-waitCh
		}
	}
	return nil
}
