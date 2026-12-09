// Package registries saves logins for private container registries, so apps
// (and CasaOS migrations) can pull images that need a sign-in.
//
// Logins are made with `docker login --password-stdin`, so they live where
// the docker CLI keeps them (config.json in the docker config folder, or a
// credential helper if one is set up there). Every docker pull and compose
// run Procyon starts then uses them. Procyon keeps no copy of the password,
// and the API never returns one.
package registries

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/user"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/Spacegoose02/procyon/internal/docker"
)

// DockerHub is how Docker Hub's login is keyed in docker's config.json.
const DockerHub = "https://index.docker.io/v1/"

// Login is one saved registry login, without its secret.
type Login struct {
	Server   string `json:"server"`             // "" for Docker Hub
	Label    string `json:"label"`              // what to show
	Username string `json:"username,omitempty"` // empty when a credential helper holds it
	Helper   bool   `json:"helper,omitempty"`   // stored by a credential helper
}

// Module serves /api/registries.
type Module struct {
	// ConfigDir is docker's config folder. Empty means what the docker
	// CLI uses: $DOCKER_CONFIG, else ~/.docker of the user Procyon runs as.
	ConfigDir string

	run func(ctx context.Context, stdin string, args ...string) (string, error) // tests
	mu  sync.Mutex
}

// New returns the module using the real docker CLI.
func New() *Module { return &Module{} }

func (m *Module) docker(ctx context.Context, stdin string, args ...string) (string, error) {
	if m.run != nil {
		return m.run(ctx, stdin, args...)
	}
	return docker.RunInput(ctx, stdin, args...)
}

func (m *Module) configPath() string {
	dir := m.ConfigDir
	if dir == "" {
		dir = os.Getenv("DOCKER_CONFIG")
	}
	if dir == "" {
		home := os.Getenv("HOME")
		if home == "" {
			// systemd doesn't set HOME for root services; the docker CLI
			// falls back to the user's home folder the same way.
			if u, err := user.Current(); err == nil {
				home = u.HomeDir
			}
		}
		dir = filepath.Join(home, ".docker")
	}
	return filepath.Join(dir, "config.json")
}

// List returns the registries docker has a login for, including ones made
// on the command line.
func (m *Module) List() ([]Login, error) {
	b, err := os.ReadFile(m.configPath())
	if errors.Is(err, os.ErrNotExist) {
		return []Login{}, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg struct {
		Auths       map[string]struct{ Auth string } `json:"auths"`
		CredsStore  string                           `json:"credsStore"`
		CredHelpers map[string]string                `json:"credHelpers"`
	}
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, errors.New("docker's config.json can't be read: " + err.Error())
	}
	out := []Login{}
	for key, a := range cfg.Auths {
		l := Login{Server: displayServer(key)}
		l.Label = l.Server
		if l.Server == "" {
			l.Label = "Docker Hub"
		}
		if raw, err := base64.StdEncoding.DecodeString(a.Auth); err == nil && a.Auth != "" {
			if u, _, ok := strings.Cut(string(raw), ":"); ok {
				l.Username = u
			}
		} else {
			l.Helper = cfg.CredsStore != "" || cfg.CredHelpers[key] != ""
		}
		out = append(out, l)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Label < out[j].Label })
	return out, nil
}

// displayServer turns a config.json key into what the user typed.
func displayServer(key string) string {
	if isHub(key) {
		return ""
	}
	key = strings.TrimPrefix(strings.TrimPrefix(key, "https://"), "http://")
	return strings.TrimSuffix(key, "/")
}

func isHub(s string) bool {
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"), "/")
	switch s {
	case "", "docker.io", "index.docker.io", "index.docker.io/v1", "registry-1.docker.io", "hub.docker.com":
		return true
	}
	return false
}

var serverRe = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?(:[0-9]{1,5})?(/[A-Za-z0-9._-]+)*$`)

// NormalizeServer validates a registry address and returns it in the form
// docker login takes ("" for Docker Hub).
func NormalizeServer(s string) (string, error) {
	s = strings.TrimSpace(s)
	if isHub(s) {
		return "", nil
	}
	s = strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://"), "/")
	if len(s) > 300 || !serverRe.MatchString(s) {
		return "", errors.New("registry must be a host name like ghcr.io or registry.example.com:5000")
	}
	return s, nil
}

func cleanText(s string, max int) bool {
	if s == "" || len(s) > max {
		return false
	}
	for _, r := range s {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// Add signs in to a registry. docker checks the login with the registry
// before saving it, so a wrong password is reported here.
func (m *Module) Add(ctx context.Context, server, username, password string) (string, error) {
	srv, err := NormalizeServer(server)
	if err != nil {
		return "", err
	}
	if !cleanText(username, 256) {
		return "", errors.New("enter a user name (no line breaks)")
	}
	if !cleanText(password, 8192) {
		return "", errors.New("enter a password or access token (no line breaks)")
	}
	args := []string{"login", "--username=" + username, "--password-stdin"}
	if srv != "" {
		args = append(args, srv)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out, err := m.docker(ctx, password, args...)
	if err != nil {
		return "", errors.New("sign-in failed: " + lastLine(out, err))
	}
	return out, nil
}

// Remove forgets a registry login.
func (m *Module) Remove(ctx context.Context, server string) error {
	srv, err := NormalizeServer(server)
	if err != nil {
		return err
	}
	args := []string{"logout"}
	if srv != "" {
		args = append(args, srv)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	out, err := m.docker(ctx, "", args...)
	if err != nil {
		return errors.New("sign-out failed: " + lastLine(out, err))
	}
	return nil
}

func lastLine(out string, err error) string {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" && !strings.HasPrefix(l, "WARNING") {
			return l
		}
	}
	return err.Error()
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/registries", authed(m.handleList))
	mux.Handle("POST /api/registries", authed(m.handleAdd))
	mux.Handle("DELETE /api/registries", authed(m.handleRemove))
}

func (m *Module) handleList(w http.ResponseWriter, r *http.Request) {
	list, err := m.List()
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"logins": list, "configPath": m.configPath()})
}

func (m *Module) handleAdd(w http.ResponseWriter, r *http.Request) {
	var in struct{ Server, Username, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil {
		writeJSON(w, 400, map[string]string{"error": "bad request"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 60*time.Second)
	defer cancel()
	if _, err := m.Add(ctx, in.Server, in.Username, in.Password); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) handleRemove(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := m.Remove(ctx, r.URL.Query().Get("server")); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
