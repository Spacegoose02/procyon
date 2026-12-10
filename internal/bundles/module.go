package bundles

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/shares"
)

// AppStore is the part of apps.Manager bundles use.
type AppStore interface {
	List(ctx context.Context) ([]apps.Status, error)
	Save(ctx context.Context, a *apps.App, create bool) (string, error)
	Remove(ctx context.Context, name string) (string, error)
}

// ShareStore is the part of the shares module bundles use.
type ShareStore interface {
	List(ctx context.Context) (shares.Overview, error)
	SaveShare(ctx context.Context, oldName string, s shares.Share) (shares.Share, error)
}

// StateFile keeps which bundles were installed, in the Procyon state folder.
const StateFile = "bundles.json"

// Module implements server.Module and ai.ToolProvider.
type Module struct {
	Dir    string // Procyon state folder
	Apps   AppStore
	Shares ShareStore // nil: no SMB shares
	// AppData and Timezone are Procyon's settings.
	AppData  func() string
	Timezone func() string
	// PoolPath returns the mounted storage pool, or "" when there is none.
	PoolPath func() string
	// NetworkExists and CreateNetwork manage the bundle's bridge network.
	NetworkExists func(ctx context.Context, name string) bool
	CreateNetwork func(ctx context.Context, name string) error
	// NvidiaReady reports whether nvidia-container-toolkit is installed.
	NvidiaReady func() bool
	// PortFree reports whether a host port can be bound (a hint only).
	PortFree func(port int, proto string) bool
	// Chown sets a new folder's owner. Tests replace it.
	Chown func(path string, uid, gid int) error
	// Community returns the bundles published by the enabled App Store
	// sources (the "bundles" list of a Procyon index.json). nil: none.
	Community func(ctx context.Context) []Remote

	mu  sync.Mutex // state file
	job *Job
	jmu sync.Mutex
}

// New returns a module with production defaults.
func New(dir string, a AppStore) *Module {
	return &Module{Dir: dir, Apps: a, PortFree: portFree, Chown: defaultChown}
}

// Remote is a bundle definition from an App Store source.
type Remote struct {
	Source string          // the source's name
	Data   json.RawMessage // the bundle, as JSON
}

// Catalog returns the built-in bundles and the community bundles from the
// store sources, sorted by title. Built-in bundles come first. Community
// bundles that don't pass Validate, or whose id is already taken, are left
// out and described in problems.
func (m *Module) Catalog(ctx context.Context) (list []Bundle, problems []string, err error) {
	list, err = Builtin()
	if err != nil {
		return nil, nil, err
	}
	if m.Community == nil {
		return list, nil, nil
	}
	ids := map[string]string{}
	for _, b := range list {
		ids[b.ID] = "Built-in"
	}
	var extra []Bundle
	for _, r := range m.Community(ctx) {
		b, err := ParseCommunity(r.Source, r.Data)
		if err != nil {
			problems = append(problems, r.Source+": "+err.Error())
			continue
		}
		if other, ok := ids[b.ID]; ok {
			problems = append(problems, fmt.Sprintf("%s: bundle %s is skipped, %s already has a bundle with that id", r.Source, b.ID, other))
			continue
		}
		ids[b.ID] = r.Source
		extra = append(extra, *b)
	}
	slices.SortStableFunc(extra, func(a, b Bundle) int { return strings.Compare(a.Title, b.Title) })
	return append(list, extra...), problems, nil
}

// find returns the bundle with this id, built-in or community.
func (m *Module) find(ctx context.Context, id string) (*Bundle, error) {
	list, _, err := m.Catalog(ctx)
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// State is saved to StateFile.
type State struct {
	Installs map[string]*Install `json:"installs"`
}

// Install records one bundle on this server.
type Install struct {
	Apps    []string          `json:"apps"`
	Paths   map[string]string `json:"paths,omitempty"`
	PUID    int               `json:"puid,omitempty"`
	PGID    int               `json:"pgid,omitempty"`
	Network string            `json:"network,omitempty"`
	Shares  []string          `json:"shares,omitempty"`
	At      time.Time         `json:"at"`
}

func (m *Module) statePath() string { return filepath.Join(m.Dir, StateFile) }

func (m *Module) loadState() (State, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadLocked()
}

func (m *Module) loadLocked() (State, error) {
	st := State{Installs: map[string]*Install{}}
	b, err := os.ReadFile(m.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("reading %s: %w", StateFile, err)
	}
	if st.Installs == nil {
		st.Installs = map[string]*Install{}
	}
	return st, nil
}

func (m *Module) update(fn func(*State)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadLocked()
	if err != nil {
		return err
	}
	fn(&st)
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := m.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.statePath())
}

// Job is a running or finished bundle install. Image pulls take minutes, so
// installs run in the background and the page polls the job.
type Job struct {
	Bundle   string    `json:"bundle"`
	Title    string    `json:"title"`
	Running  bool      `json:"running"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Steps    []Step    `json:"steps"`
	Error    string    `json:"error,omitempty"`
	Notes    []string  `json:"notes,omitempty"`
}

// Step is one part of a job.
type Step struct {
	Label  string `json:"label"`
	State  string `json:"state"` // pending, running, done, failed, skipped
	Output string `json:"output,omitempty"`
}

// CurrentJob returns a copy of the last job, or nil.
func (m *Module) CurrentJob() *Job {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	if m.job == nil {
		return nil
	}
	j := *m.job
	j.Steps = slices.Clone(m.job.Steps)
	return &j
}

func (m *Module) setStep(i int, state, out string) {
	m.jmu.Lock()
	defer m.jmu.Unlock()
	m.job.Steps[i].State = state
	if out != "" {
		m.job.Steps[i].Output = tail(out, 2000)
	}
}

func tail(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return "…" + s[len(s)-n:]
	}
	return s
}

// ErrBusy is returned when an install is already running.
var ErrBusy = errors.New("a bundle install is already running")

// Start plans the install and runs it in the background. The returned job
// is a snapshot; poll CurrentJob for progress.
func (m *Module) Start(ctx context.Context, id string, req Request) (*Job, error) {
	m.jmu.Lock()
	if m.job != nil && m.job.Running {
		m.jmu.Unlock()
		return nil, ErrBusy
	}
	// Reserve the slot before planning so two clicks can't both start.
	m.job = &Job{Bundle: id, Running: true, Started: time.Now().UTC()}
	m.jmu.Unlock()

	p, err := m.Plan(ctx, id, req)
	if err != nil {
		m.jmu.Lock()
		m.job = nil
		m.jmu.Unlock()
		return nil, err
	}
	steps := []Step{}
	if p.Network != "" && !p.NetworkExists {
		steps = append(steps, Step{Label: "Create network " + p.Network})
	}
	steps = append(steps, Step{Label: "Create folders"})
	for _, a := range p.Apps {
		steps = append(steps, Step{Label: "Install " + title(a)})
	}
	for _, s := range p.Shares {
		steps = append(steps, Step{Label: "Share " + s.Name + " over SMB"})
	}
	for i := range steps {
		steps[i].State = "pending"
	}
	m.jmu.Lock()
	m.job.Title, m.job.Steps = p.Title, steps
	m.jmu.Unlock()

	go m.run(p)
	return m.CurrentJob(), nil
}

func title(a apps.App) string {
	if a.Title != "" {
		return a.Title
	}
	return a.Name
}

// run carries out a plan. It stops at the first app that fails to install
// and keeps what was installed: running the bundle again skips those apps.
func (m *Module) run(p *Plan) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	step := 0
	fail := func(err error) {
		m.setStep(step, "failed", err.Error())
		m.jmu.Lock()
		for i := step + 1; i < len(m.job.Steps); i++ {
			m.job.Steps[i].State = "skipped"
		}
		m.job.Error = err.Error()
		m.jmu.Unlock()
	}
	installed := []string{}
	shared := []string{}
	defer func() {
		_ = m.update(func(st *State) {
			if len(installed) == 0 && len(shared) == 0 {
				return
			}
			in := st.Installs[p.Bundle]
			if in == nil {
				in = &Install{}
				st.Installs[p.Bundle] = in
			}
			for _, n := range append(slices.Clone(p.Skipped), installed...) {
				if !slices.Contains(in.Apps, n) {
					in.Apps = append(in.Apps, n)
				}
			}
			for _, s := range shared {
				if !slices.Contains(in.Shares, s) {
					in.Shares = append(in.Shares, s)
				}
			}
			in.Paths, in.PUID, in.PGID, in.Network, in.At = p.Paths, p.PUID, p.PGID, p.Network, time.Now().UTC()
		})
		m.jmu.Lock()
		m.job.Running, m.job.Finished = false, time.Now().UTC()
		if m.job.Error == "" {
			m.job.Notes = p.Notes
		}
		m.jmu.Unlock()
	}()

	if p.Network != "" && !p.NetworkExists {
		m.setStep(step, "running", "")
		if m.CreateNetwork == nil {
			fail(errors.New("networks are not available"))
			return
		}
		if err := m.CreateNetwork(ctx, p.Network); err != nil && (m.NetworkExists == nil || !m.NetworkExists(ctx, p.Network)) {
			fail(err)
			return
		}
		m.setStep(step, "done", "")
		step++
	}

	m.setStep(step, "running", "")
	var made []string
	for _, f := range p.Folders {
		// Checked again here: a symlink may have appeared since the plan.
		if err := checkResolved(f.Path); err != nil {
			fail(err)
			return
		}
		created, err := mkdirOwned(f.Path, p.PUID, p.PGID, m.Chown)
		if err != nil {
			fail(err)
			return
		}
		made = append(made, created...)
	}
	out := "All folders already existed; they were left as they are."
	if len(made) > 0 {
		out = fmt.Sprintf("Created %d folders owned by %d:%d:\n%s", len(made), p.PUID, p.PGID, strings.Join(made, "\n"))
	}
	m.setStep(step, "done", out)
	step++

	for i := range p.Apps {
		a := p.Apps[i]
		m.setStep(step, "running", "")
		out, err := m.Apps.Save(ctx, &a, true)
		if err != nil {
			fail(fmt.Errorf("%s: %v\n\n%s", a.Name, err, out))
			return
		}
		installed = append(installed, a.Name)
		m.setStep(step, "done", out)
		step++
	}

	for _, s := range p.Shares {
		m.setStep(step, "running", "")
		if _, err := m.Shares.SaveShare(ctx, "", s); err != nil {
			// The apps are installed; a share is a nice-to-have.
			m.setStep(step, "failed", "The apps are installed, but the share wasn't created: "+err.Error())
			step++
			continue
		}
		shared = append(shared, s.Name)
		m.setStep(step, "done", "Private: give users access on the Shares or Users page.")
		step++
	}
}

// mkdirOwned creates dir and any missing parents, giving only the folders it
// creates to uid:gid (0775). Existing folders are never changed.
func mkdirOwned(dir string, uid, gid int, chown func(string, int, int) error) ([]string, error) {
	var missing []string
	for p := dir; p != "/" && p != "."; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		if err == nil {
			if !fi.IsDir() && fi.Mode()&os.ModeSymlink == 0 {
				return nil, fmt.Errorf("%s exists and is not a folder", p)
			}
			break
		}
		if !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		missing = append(missing, p)
	}
	var made []string
	for i := len(missing) - 1; i >= 0; i-- {
		p := missing[i]
		if err := os.Mkdir(p, 0o775); err != nil {
			if errors.Is(err, os.ErrExist) {
				continue
			}
			return made, err
		}
		made = append(made, p)
		if chown != nil {
			if err := chown(p, uid, gid); err != nil {
				return made, fmt.Errorf("setting the owner of %s: %w", p, err)
			}
		}
		_ = os.Chmod(p, 0o775) // the umask may have cut group write
	}
	return made, nil
}

// checkResolved follows symlinks in the part of dir that exists and checks
// the real path, so a symlink inside the data folder can't steer new
// folders (and their owner change) into a system folder.
func checkResolved(dir string) error {
	existing, rest := dir, ""
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			break
		}
		rest = filepath.Join(filepath.Base(existing), rest)
		existing = parent
	}
	real, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return err
	}
	if real == "/" && rest == "" {
		return validPath("/")
	}
	full := filepath.Join(real, rest)
	if full == dir {
		return nil
	}
	if err := validPath(full); err != nil {
		return fmt.Errorf("%s leads to %s through a symlink: %v", dir, full, err)
	}
	return nil
}

// Remove removes the apps a bundle installed. Their data folders, the
// bundle's folders, network and shares are kept.
func (m *Module) Remove(ctx context.Context, id string) ([]string, error) {
	if j := m.CurrentJob(); j != nil && j.Running {
		return nil, ErrBusy
	}
	st, err := m.loadState()
	if err != nil {
		return nil, err
	}
	in := st.Installs[id]
	if in == nil {
		return nil, ErrNotFound
	}
	var removed []string
	var errs []string
	for _, n := range slices.Backward(in.Apps) {
		if _, err := m.Apps.Remove(ctx, n); err != nil && !errors.Is(err, apps.ErrNotFound) {
			errs = append(errs, n+": "+err.Error())
			continue
		}
		removed = append(removed, n)
	}
	err = m.update(func(st *State) {
		if len(errs) == 0 {
			delete(st.Installs, id)
			return
		}
		if in := st.Installs[id]; in != nil {
			in.Apps = slices.DeleteFunc(in.Apps, func(n string) bool { return slices.Contains(removed, n) })
		}
	})
	if len(errs) > 0 {
		return removed, errors.New(strings.Join(errs, "; "))
	}
	return removed, err
}

// View is a bundle with its install state on this server.
type View struct {
	Bundle
	// Defaults are the folders the form starts with.
	Defaults map[string]string `json:"defaults"`
	// Installed lists the bundle's apps on this server (empty if none).
	Installed []string `json:"installed,omitempty"`
	Notes     []string `json:"notes,omitempty"`
	Install   *Install `json:"install,omitempty"`
	// Missing is true for an installed bundle that is no longer offered
	// (its store source was removed or disabled). It can only be removed.
	Missing bool `json:"missing,omitempty"`
}

// List returns every bundle with what is installed, and the problems with
// community bundles that were left out.
func (m *Module) List(ctx context.Context) ([]View, []string, error) {
	list, problems, err := m.Catalog(ctx)
	if err != nil {
		return nil, nil, err
	}
	st, err := m.loadState()
	if err != nil {
		return nil, nil, err
	}
	have := map[string]bool{}
	if as, err := m.Apps.List(ctx); err == nil {
		for _, a := range as {
			have[a.Name] = true
		}
	}
	res := []View{}
	for _, b := range list {
		v := View{Bundle: b, Defaults: map[string]string{}}
		for _, p := range b.Paths {
			v.Defaults[p.Key] = m.defaultPath(p.Default)
		}
		if in := st.Installs[b.ID]; in != nil {
			v.Install = in
			on := map[string]bool{}
			for _, n := range in.Apps {
				if have[n] {
					v.Installed = append(v.Installed, n)
					on[n] = true
				}
			}
			v.Notes = notesFor(&b, on)
		}
		res = append(res, v)
	}
	// Installed bundles whose definition is gone still need a Remove button.
	var gone []string
	for id := range st.Installs {
		if !slices.ContainsFunc(list, func(b Bundle) bool { return b.ID == id }) {
			gone = append(gone, id)
		}
	}
	slices.Sort(gone)
	for _, id := range gone {
		in := st.Installs[id]
		v := View{Bundle: Bundle{ID: id, Title: id, Description: "This bundle is no longer offered by any App Store source. Its apps keep running; you can remove them here or one by one on the dashboard."},
			Defaults: map[string]string{}, Install: in, Missing: true}
		for _, n := range in.Apps {
			v.Apps = append(v.Apps, Member{App: apps.App{Name: n}})
			if have[n] {
				v.Installed = append(v.Installed, n)
			}
		}
		res = append(res, v)
	}
	return res, problems, nil
}

// portFree tries to bind the port on all addresses.
func portFree(port int, proto string) bool {
	addr := ":" + strconv.Itoa(port)
	if proto == "udp" {
		c, err := net.ListenPacket("udp", addr)
		if err != nil {
			return false
		}
		_ = c.Close()
		return true
	}
	l, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	_ = l.Close()
	return true
}
