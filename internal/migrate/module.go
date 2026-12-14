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

	"gopkg.in/yaml.v3"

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
	sleep  func(time.Duration) // between pull attempts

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
	// LastError is why the last attempt failed, and LastStage where:
	// "pull" (the CasaOS copy was never touched) or "start" (it was put
	// back). The app can be tried again; a success clears both.
	LastError   string     `json:"lastError,omitempty"`
	LastStage   string     `json:"lastStage,omitempty"`
	LastAttempt *time.Time `json:"lastAttempt,omitempty"`
}

// Attempt is written to StateDir/attempts/<name>.json when a migration fails.
type Attempt struct {
	Stage string    `json:"stage"`
	Error string    `json:"error"`
	At    time.Time `json:"at"`
}

// PullError means an image couldn't be downloaded. Nothing was changed:
// the CasaOS copy is still as it was, and the app can be retried.
type PullError struct {
	Image string
	Err   error
}

func (e *PullError) Error() string {
	return fmt.Sprintf("couldn't download %s: %v. The CasaOS copy was left as it was; try again later, "+
		"or add a registry login in Settings if the image is private", e.Image, e.Err)
}

func (e *PullError) Unwrap() error { return e.Err }

// pullDelays are the waits before each pull try: a flaky connection gets three.
var pullDelays = []time.Duration{0, 3 * time.Second, 10 * time.Second}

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
		list = append(list, m.inspect(ctx, path, false))
	}
	// Two CasaOS apps with the same title would get the same name: keep
	// their project names instead, which are unique.
	count := map[string]int{}
	for _, c := range list {
		count[c.Name]++
	}
	for i, c := range list {
		if count[c.Name] > 1 && c.Status != "error" {
			list[i] = m.inspect(ctx, c.Source, true)
		}
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return true, list, nil
}

// inspect converts one CasaOS app and works out whether it can be migrated.
// byProject names it after its compose project instead of its title.
func (m *Module) inspect(ctx context.Context, path string, byProject bool) Candidate {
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
	if byProject {
		conv.App.Name = appName(conv.Project)
	}
	// An app migrated before keeps the name it was migrated under.
	if rec, ok := m.recordFor(path); ok {
		conv.App.Name = rec.Name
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
	if at, ok := m.attempt(c.Name); ok {
		c.LastError, c.LastStage, c.LastAttempt = at.Error, at.Stage, &at.At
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
	out, err := m.migrate(ctx, c)
	if err != nil {
		stage := "start"
		var pe *PullError
		if errors.As(err, &pe) {
			stage = "pull"
		}
		_ = m.writeAttempt(c.Name, Attempt{Stage: stage, Error: err.Error(), At: time.Now().UTC()})
		return out, err
	}
	m.clearAttempt(c.Name)
	return out, nil
}

func (m *Module) migrate(ctx context.Context, c *Candidate) (string, error) {
	wasRunning := c.State == "running" || c.State == "partial"
	var log strings.Builder
	step := func(title, out string) {
		fmt.Fprintf(&log, "== %s\n", title)
		if out != "" {
			log.WriteString(out + "\n")
		}
	}

	// 0. Make sure every image is on this server before CasaOS is touched,
	// so a failed download costs no downtime.
	if err := m.ensureImages(ctx, imagesOf(c.App), step); err != nil {
		return log.String(), err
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

// imagesOf lists the images an app needs: its image, or every service's
// image in a stack, in order and without repeats.
func imagesOf(a *apps.App) []string {
	if a == nil {
		return nil
	}
	if !a.IsStack() {
		if a.Image == "" {
			return nil
		}
		return []string{a.Image}
	}
	var doc struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if yaml.Unmarshal([]byte(a.Compose), &doc) != nil {
		return nil // compose up reports it with a better message
	}
	seen := map[string]bool{}
	var out []string
	for _, name := range sortedServiceNames(doc.Services) {
		img := strings.TrimSpace(doc.Services[name].Image)
		if img != "" && !seen[img] {
			seen[img] = true
			out = append(out, img)
		}
	}
	return out
}

func sortedServiceNames[V any](m map[string]V) []string {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Strings(names)
	return names
}

// ensureImages pulls each image that isn't on this server yet, with a few
// tries. Registry logins saved in Settings apply, because the docker CLI
// reads them.
func (m *Module) ensureImages(ctx context.Context, images []string, step func(title, out string)) error {
	for _, img := range images {
		if strings.HasPrefix(img, "-") {
			return &PullError{Image: img, Err: errors.New("not a valid image name")}
		}
		if _, err := m.docker(ctx, "image", "inspect", "--format", "{{.Id}}", img); err == nil {
			continue
		}
		var last error
		for i, d := range pullDelays {
			if d > 0 {
				m.wait(d)
			}
			if ctx.Err() != nil {
				return &PullError{Image: img, Err: ctx.Err()}
			}
			out, err := m.docker(ctx, "pull", img)
			title := "Downloading " + img
			if i > 0 {
				title += fmt.Sprintf(" (try %d of %d)", i+1, len(pullDelays))
			}
			step(title, tail(out, 5))
			if err == nil {
				last = nil
				break
			}
			last = err
		}
		if last != nil {
			return &PullError{Image: img, Err: last}
		}
	}
	return nil
}

func (m *Module) wait(d time.Duration) {
	if m.sleep != nil {
		m.sleep(d)
		return
	}
	time.Sleep(d)
}

// tail keeps the last n lines of pull progress output.
func tail(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (m *Module) attemptPath(name string) string {
	return filepath.Join(m.StateDir, "attempts", name+".json")
}

func (m *Module) attempt(name string) (Attempt, bool) {
	var a Attempt
	if m.StateDir == "" {
		return a, false
	}
	b, err := os.ReadFile(m.attemptPath(name))
	if err != nil || json.Unmarshal(b, &a) != nil {
		return a, false
	}
	return a, true
}

func (m *Module) writeAttempt(name string, a Attempt) error {
	if m.StateDir == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(m.attemptPath(name)), 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(a, "", "  ")
	return os.WriteFile(m.attemptPath(name), b, 0o644)
}

func (m *Module) clearAttempt(name string) {
	if m.StateDir != "" {
		_ = os.Remove(m.attemptPath(name))
	}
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

// recordFor finds the migration record of a CasaOS compose file.
func (m *Module) recordFor(source string) (Record, bool) {
	if m.StateDir == "" {
		return Record{}, false
	}
	files, _ := filepath.Glob(filepath.Join(m.StateDir, "*.json"))
	for _, f := range files {
		var r Record
		if b, err := os.ReadFile(f); err == nil && json.Unmarshal(b, &r) == nil && r.Source == source && r.Name != "" {
			return r, true
		}
	}
	return Record{}, false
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
	var pe *PullError
	switch {
	case errors.Is(err, apps.ErrNotFound):
		writeJSON(w, 404, map[string]string{"error": "no CasaOS app with that name"})
	case errors.As(err, &pe):
		// 502: the registry, not Procyon, failed. stage tells the UI that
		// CasaOS was never touched, so the app can simply be retried.
		writeJSON(w, 502, map[string]string{"error": err.Error(), "output": out, "stage": "pull", "image": pe.Image})
	case err != nil:
		writeJSON(w, 500, map[string]string{"error": err.Error(), "output": out, "stage": "start"})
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
