// Package appdata keeps app data in one place and readable by the right
// people. It has three parts:
//
//   - Tidy-up: apps migrated from CasaOS keep their data in /DATA/AppData
//     while apps installed by Procyon use /srv/appdata. Tidy-up moves every
//     app's folders into one app data folder, one app (or group of apps that
//     share a folder) at a time: stop, move or copy, repoint app.json, start,
//     health check, and put everything back if the check fails. Nothing is
//     deleted: a copy across disks leaves the original behind until the user
//     removes it.
//   - Folder owners: a folder created as root for a container that runs as
//     another user (PermissionError on start). New installs give the folders
//     they create to the container's user, and existing ones can be fixed.
//   - Access: server users (such as the admin's own login) who get read or
//     read and write access to all app data, through ACLs that new folders
//     inherit.
//
// It implements server.Module and ai.ToolProvider.
package appdata

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/docker"
)

// AppStore is the part of apps.Manager this module uses.
type AppStore interface {
	List(ctx context.Context) ([]apps.Status, error)
	Get(name string) (*apps.App, error)
	SaveDefinition(a *apps.App) error
	Action(ctx context.Context, name, action string) (string, error)
	Compose(ctx context.Context, name string, args ...string) (string, error)
}

// Notifier receives events (monitor.Module implements it).
type Notifier interface {
	Notify(level, kind, subject, text string)
}

// KnownRoots are the app data folders Procyon and CasaOS use by default.
var KnownRoots = []string{"/srv/appdata", "/DATA/AppData"}

// Module is the App data feature.
type Module struct {
	Dir  string // <state>/appdata
	Apps AppStore
	// Root returns the app data folder new apps use; SetRoot changes it.
	Root    func() string
	SetRoot func(string) error
	// StateDir is Procyon's state folder, searched for settings that name
	// a folder being moved (backup sources, shares).
	StateDir string
	// Healthy checks an app after its folders moved (updates.WaitHealthy).
	Healthy func(ctx context.Context, name string, wait time.Duration) (bool, string)
	// Busy reports apps another feature is working on (an update).
	Busy   func(name string) bool
	Notify Notifier
	// Docker runs the docker CLI; Exec runs other commands (cp, chown,
	// setfacl). Both return combined output. Tests replace them.
	Docker func(ctx context.Context, args ...string) (string, error)
	Exec   func(ctx context.Context, name string, args ...string) (string, error)
	// Known are the default app data folders to look in (KnownRoots).
	Known []string
	// HealthWait is how long an app has to come up after a move.
	HealthWait time.Duration

	mu  sync.Mutex
	job *Job
	wg  sync.WaitGroup
	// smu guards settings.json and state.json.
	smu sync.Mutex
}

// New returns the module.
func New(data string, a AppStore) *Module {
	return &Module{Dir: filepath.Join(data, "appdata"), StateDir: data, Apps: a, Known: KnownRoots, HealthWait: 2 * time.Minute}
}

func (m *Module) docker(ctx context.Context, args ...string) (string, error) {
	if m.Docker != nil {
		return m.Docker(ctx, args...)
	}
	return docker.Run(ctx, args...)
}

func (m *Module) exec(ctx context.Context, name string, args ...string) (string, error) {
	if m.Exec != nil {
		return m.Exec(ctx, name, args...)
	}
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	s := strings.TrimSpace(string(out))
	if err != nil && s != "" {
		return s, errors.New(lastLine(s))
	}
	return s, err
}

func (m *Module) root() string {
	if m.Root != nil {
		return filepath.Clean(m.Root())
	}
	return "/srv/appdata"
}

// Roots returns the app data folders to look at: the current one, the
// known defaults, and any other folder a tidy-up recorded.
func (m *Module) Roots() []string {
	seen := map[string]bool{}
	var res []string
	for _, r := range append([]string{m.root()}, m.Known...) {
		r = filepath.Clean(r)
		if !seen[r] {
			seen[r] = true
			res = append(res, r)
		}
	}
	return res
}

// RootInfo is one app data folder and the apps that keep data in it.
type RootInfo struct {
	Path    string   `json:"path"`
	Current bool     `json:"current"` // new apps go here
	Exists  bool     `json:"exists"`
	Apps    []string `json:"apps"`
	Folders int      `json:"folders"` // app folders directly inside it
}

// Overview says where app data lives now.
type Overview struct {
	Current string     `json:"current"`
	Roots   []RootInfo `json:"roots"`
	// Split is true when some app keeps data outside the current folder.
	Split     bool        `json:"split"`
	Leftovers []Leftover  `json:"leftovers"`
	Access    AccessState `json:"access"`
}

// Overview lists the app data folders and the apps in each.
func (m *Module) Overview(ctx context.Context) (Overview, error) {
	list, err := m.Apps.List(ctx)
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Current: m.root(), Leftovers: m.leftovers(), Access: m.accessState()}
	for _, r := range m.Roots() {
		ri := RootInfo{Path: r, Current: r == ov.Current, Apps: []string{}}
		if fi, err := os.Stat(r); err == nil && fi.IsDir() {
			ri.Exists = true
			if es, err := os.ReadDir(r); err == nil {
				for _, e := range es {
					if e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
						ri.Folders++
					}
				}
			}
		}
		for _, s := range list {
			for _, p := range s.HostPaths() {
				if p != r && apps.Under(p, r) {
					ri.Apps = append(ri.Apps, s.Name)
					break
				}
			}
		}
		if len(ri.Apps) > 0 && !ri.Current {
			ov.Split = true
		}
		if ri.Exists || len(ri.Apps) > 0 || ri.Current {
			ov.Roots = append(ov.Roots, ri)
		}
	}
	return ov, nil
}

// ---- state.json: copies left behind by a tidy-up ----

// Leftover is an app folder that was copied to another disk. The original
// stays until the user removes it.
type Leftover struct {
	Path  string    `json:"path"`
	Moved string    `json:"moved"` // where it is now
	App   string    `json:"app"`
	Time  time.Time `json:"time"`
	Bytes int64     `json:"bytes,omitempty"`
}

type stateFile struct {
	Leftovers []Leftover `json:"leftovers"`
}

func (m *Module) loadState() stateFile {
	var st stateFile
	b, err := os.ReadFile(filepath.Join(m.Dir, "state.json"))
	if err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (m *Module) saveState(st stateFile) error {
	return writeJSON(filepath.Join(m.Dir, "state.json"), st)
}

func (m *Module) leftovers() []Leftover {
	m.smu.Lock()
	defer m.smu.Unlock()
	var res []Leftover
	for _, l := range m.loadState().Leftovers {
		if _, err := os.Lstat(l.Path); err == nil {
			res = append(res, l)
		}
	}
	if res == nil {
		res = []Leftover{}
	}
	return res
}

func (m *Module) addLeftover(l Leftover) {
	m.smu.Lock()
	defer m.smu.Unlock()
	st := m.loadState()
	st.Leftovers = append(slices.DeleteFunc(st.Leftovers, func(o Leftover) bool { return o.Path == l.Path }), l)
	_ = m.saveState(st)
}

// RemoveLeftover deletes an original folder left behind by a copy, once no
// app uses it.
func (m *Module) RemoveLeftover(ctx context.Context, path string) error {
	path = filepath.Clean(path)
	m.smu.Lock()
	st := m.loadState()
	idx := -1
	for i, l := range st.Leftovers {
		if l.Path == path {
			idx = i
		}
	}
	m.smu.Unlock()
	if idx < 0 {
		return errors.New("that folder is not a copy left behind by a tidy-up")
	}
	list, err := m.Apps.List(ctx)
	if err != nil {
		return err
	}
	for _, s := range list {
		for _, p := range s.HostPaths() {
			if apps.Under(p, path) || apps.Under(path, p) {
				return errors.New(s.Name + " still uses " + p + "; nothing was removed")
			}
		}
	}
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	m.smu.Lock()
	defer m.smu.Unlock()
	st = m.loadState()
	var keep []Leftover
	for _, l := range st.Leftovers {
		if l.Path != path {
			keep = append(keep, l)
		}
	}
	st.Leftovers = keep
	return m.saveState(st)
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(v, "", "  ")
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return l
		}
	}
	return ""
}

func sorted(set map[string]bool) []string {
	res := make([]string, 0, len(set))
	for k := range set {
		res = append(res, k)
	}
	sort.Strings(res)
	return res
}
