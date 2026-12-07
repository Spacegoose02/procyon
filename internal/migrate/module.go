package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/docker"
)

// Module serves /api/migrate/*.
type Module struct {
	Apps      *apps.Manager
	CasaOSDir string // default DefaultCasaOSDir
	StateDir  string // where migration records are kept, e.g. /var/lib/procyon/migrate

	// Hooks for tests. Nil means the real docker CLI and Apps.
	run    func(ctx context.Context, args ...string) (string, error)
	save   func(ctx context.Context, a *apps.App) (string, error)
	action func(ctx context.Context, name, action string) (string, error)

	mu sync.Mutex // one migration at a time
}

// Candidate is one CasaOS app as shown in the migration checklist.
type Candidate struct {
	Name       string    `json:"name"` // Procyon app name it becomes
	Title      string    `json:"title"`
	Icon       string    `json:"icon,omitempty"`
	Image      string    `json:"image,omitempty"`
	Source     string    `json:"source"`  // CasaOS compose file
	Project    string    `json:"project"` // CasaOS compose project
	Services   []string  `json:"services,omitempty"`
	Mode       string    `json:"mode,omitempty"` // app or stack
	State      string    `json:"state"`          // running, exited, partial, none
	Containers []string  `json:"containers,omitempty"`
	Status     string    `json:"status"` // ready, migrated, conflict, error
	Error      string    `json:"error,omitempty"`
	Warnings   []string  `json:"warnings,omitempty"`
	App        *apps.App `json:"app,omitempty"`
}

// Record is written to StateDir/<name>.json after a successful migration.
type Record struct {
	Name     string    `json:"name"`
	Source   string    `json:"source"`
	Project  string    `json:"project"`
	Migrated time.Time `json:"migrated"`
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/migrate/casaos", authed(m.handleScan))
	mux.Handle("POST /api/migrate/casaos/{name}", authed(m.handleMigrate))
}

func (m *Module) casaDir() string {
	if m.CasaOSDir != "" {
		return m.CasaOSDir
	}
	return DefaultCasaOSDir
}

func (m *Module) docker(ctx context.Context, args ...string) (string, error) {
	if m.run != nil {
		return m.run(ctx, args...)
	}
	return docker.Run(ctx, args...)
}

func (m *Module) saveApp(ctx context.Context, a *apps.App) (string, error) {
	if m.save != nil {
		return m.save(ctx, a)
	}
	return m.Apps.Save(ctx, a, true)
}

func (m *Module) appAction(ctx context.Context, name, action string) (string, error) {
	if m.action != nil {
		return m.action(ctx, name, action)
	}
	return m.Apps.Action(ctx, name, action)
}

// Scan lists the CasaOS apps on this machine. found is false when CasaOS
// isn't installed here.
func (m *Module) Scan(ctx context.Context) (found bool, list []Candidate, err error) {
	entries, err := os.ReadDir(m.casaDir())
	if errors.Is(err, os.ErrNotExist) {
		return false, []Candidate{}, nil
	}
	if err != nil {
		return false, nil, err
	}
	list = []Candidate{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(m.casaDir(), e.Name(), composeFileName)
		if _, err := os.Stat(path); err != nil {
			continue
		}
		list = append(list, m.inspect(ctx, path))
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return true, list, nil
}

// inspect converts one CasaOS app and works out whether it can be migrated.
func (m *Module) inspect(ctx context.Context, path string) Candidate {
	dirName := filepath.Base(filepath.Dir(path))
	c := Candidate{Name: appName(dirName), Title: dirName, Source: path, Status: "ready", State: "none"}
	conv, err := Convert(path, func(name string) bool {
		_, err := m.docker(ctx, "volume", "inspect", "--format", "{{.Name}}", name)
		return err == nil
	})
	if err != nil {
		c.Status, c.Error = "error", err.Error()
		return c
	}
	c.Name, c.Project, c.Services, c.Mode = conv.App.Name, conv.Project, conv.Services, conv.Mode
	c.Title, c.Icon, c.Image, c.Warnings = conv.App.Title, conv.App.Icon, conv.App.Image, conv.Warnings
	if c.Title == "" {
		c.Title = c.Name
	}
	c.App = &conv.App
	c.State, c.Containers = m.casaState(ctx, conv.Project)

	if rec, ok := m.record(c.Name); ok && rec.Source == path {
		c.Status = "migrated"
		return c
	}
	if _, err := m.Apps.Get(c.Name); err == nil {
		c.Status, c.Error = "conflict", fmt.Sprintf("Procyon already has an app named %q", c.Name)
		return c
	}
	a := conv.App
	a.Normalize()
	if err := a.Validate(); err != nil {
		c.Status, c.Error = "error", err.Error()
	}
	return c
}

// casaState reports the CasaOS project's containers and a summary state.
func (m *Module) casaState(ctx context.Context, project string) (string, []string) {
	out, err := m.docker(ctx, "ps", "-a", "--filter", "label=com.docker.compose.project="+project,
		"--format", "{{.Names}}\t{{.State}}")
	if err != nil || strings.TrimSpace(out) == "" {
		return "none", nil
	}
	var names []string
	running := 0
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		name, st, _ := strings.Cut(line, "\t")
		names = append(names, name)
		if st == "running" {
			running++
		}
	}
	sort.Strings(names)
	switch running {
	case len(names):
		return "running", names
	case 0:
		return "stopped", names
	}
	return "partial", names
}

// Migrate moves one CasaOS app (by its Procyon name) into Procyon: it stops
// and removes the CasaOS containers, then creates the Procyon app on the same
// data. If the Procyon app fails to start, the CasaOS copy is brought back.
// CasaOS's own files are left untouched.
func (m *Module) Migrate(ctx context.Context, name string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, list, err := m.Scan(ctx)
	if err != nil {
		return "", err
	}
	var c *Candidate
	for i := range list {
		if list[i].Name == name {
			c = &list[i]
		}
	}
	switch {
	case c == nil:
		return "", apps.ErrNotFound
	case c.Status != "ready":
		return "", fmt.Errorf("%s can't be migrated: %s", name, firstNonEmpty(c.Error, c.Status))
	}
	wasRunning := c.State == "running" || c.State == "partial"
	var log strings.Builder
	step := func(title, out string) {
		fmt.Fprintf(&log, "== %s\n", title)
		if out != "" {
			log.WriteString(out + "\n")
		}
	}

	// 1. Stop the CasaOS copy so the ports and container names are free.
	if len(c.Containers) > 0 {
		out, err := m.docker(ctx, "compose", "-p", c.Project, "-f", c.Source, "down")
		step("Stopping the CasaOS copy", out)
		if err != nil {
			// The file may use something this compose version rejects;
			// remove the containers directly instead. Volumes are kept.
			out, err = m.docker(ctx, append([]string{"rm", "-f"}, c.Containers...)...)
			step("Removing the CasaOS containers", out)
			if err != nil {
				return log.String(), fmt.Errorf("couldn't stop the CasaOS copy: %w", err)
			}
		}
	}

	// 2. Create the Procyon app on the same data.
	app := *c.App
	out, err := m.saveApp(ctx, &app)
	step("Starting the Procyon app", out)
	if err != nil {
		// 3. Roll back: bring the CasaOS copy back as it was.
		if len(c.Containers) > 0 {
			verb := "create"
			if wasRunning {
				verb = "up"
			}
			args := []string{"compose", "-p", c.Project, "-f", c.Source, verb}
			if verb == "up" {
				args = append(args, "-d")
			}
			rout, rerr := m.docker(ctx, args...)
			step("Restoring the CasaOS copy", rout)
			if rerr != nil {
				return log.String(), fmt.Errorf("%v; restoring the CasaOS copy also failed: %v", err, rerr)
			}
		}
		return log.String(), fmt.Errorf("%v (the CasaOS copy was restored)", err)
	}
	if !wasRunning {
		out, _ := m.appAction(ctx, app.Name, "stop")
		step("Leaving it stopped, as it was in CasaOS", out)
	}
	if err := m.writeRecord(Record{Name: app.Name, Source: c.Source, Project: c.Project, Migrated: time.Now().UTC()}); err != nil {
		step("Couldn't write the migration record", err.Error())
	}
	return log.String(), nil
}

func (m *Module) recordPath(name string) string {
	return filepath.Join(m.StateDir, name+".json")
}

func (m *Module) record(name string) (Record, bool) {
	var r Record
	if m.StateDir == "" {
		return r, false
	}
	b, err := os.ReadFile(m.recordPath(name))
	if err != nil || json.Unmarshal(b, &r) != nil {
		return r, false
	}
	return r, true
}

func (m *Module) writeRecord(r Record) error {
	if m.StateDir == "" {
		return nil
	}
	if err := os.MkdirAll(m.StateDir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(r, "", "  ")
	return os.WriteFile(m.recordPath(r.Name), b, 0o644)
}

func (m *Module) handleScan(w http.ResponseWriter, r *http.Request) {
	found, list, err := m.Scan(r.Context())
	if err != nil {
		writeJSON(w, 500, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"found": found, "dir": m.casaDir(), "apps": list})
}

func (m *Module) handleMigrate(w http.ResponseWriter, r *http.Request) {
	// Image pulls can be slow; don't tie them to a flaky browser connection.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 20*time.Minute)
	defer cancel()
	out, err := m.Migrate(ctx, r.PathValue("name"))
	switch {
	case errors.Is(err, apps.ErrNotFound):
		writeJSON(w, 404, map[string]string{"error": "no CasaOS app with that name"})
	case err != nil:
		writeJSON(w, 500, map[string]string{"error": err.Error(), "output": out})
	default:
		writeJSON(w, 200, map[string]string{"output": out})
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}
