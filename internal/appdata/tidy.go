package appdata

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Step and job states.
const (
	Pending = "pending"
	Working = "working"
	Done    = "done"
	Failed  = "failed"
	Skipped = "skipped"
)

// Folder is one app folder to move: a folder directly inside an app data
// folder, such as /DATA/AppData/jellyfin.
type Folder struct {
	From string `json:"from"`
	To   string `json:"to"`
	// Mode is "move" (same disk: a rename, instant, nothing left behind)
	// or "copy" (another disk: copied with owners, permissions and ACLs;
	// the original stays until removed by hand).
	Mode  string `json:"mode"`
	Bytes int64  `json:"bytes,omitempty"` // copies only
}

// StepApp is one app in a step.
type StepApp struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Icon  string `json:"icon,omitempty"`
	State string `json:"state"` // the app's state when planned (running, exited, ...)
}

// Step moves the folders of one app, or of a few apps that share a folder;
// they stop and start together.
type Step struct {
	Apps    []StepApp `json:"apps"`
	Folders []Folder  `json:"folders"`
	State   string    `json:"state"`
	Detail  string    `json:"detail,omitempty"`
}

// Plan is what a tidy-up would do.
type Plan struct {
	Target string `json:"target"`
	Steps  []Step `json:"steps"`
	// CopyBytes is the data that must be copied (folders on other disks);
	// Free is the space free where it goes.
	CopyBytes int64 `json:"copyBytes"`
	Free      int64 `json:"free"`
	// Refs are other settings that name a folder being moved (backup
	// sources, shares, scripts). They are not changed.
	Refs []string `json:"refs"`
}

// Job is a tidy-up run.
type Job struct {
	Plan
	Trigger  string    `json:"trigger"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Done     bool      `json:"done"`
}

// Counts returns how many steps ended in each state.
func (j Job) Counts() map[string]int {
	c := map[string]int{}
	for _, s := range j.Steps {
		c[s.State]++
	}
	return c
}

var (
	// ErrBusy means a tidy-up is running.
	ErrBusy = errors.New("a tidy-up is already running; wait for it to finish")
	// ErrNothing means every app already keeps its data in the target.
	ErrNothing = errors.New("nothing to move: every app already keeps its data in that folder")
)

// checkTarget validates the folder to gather app data in.
func checkTarget(target string, roots []string) (string, error) {
	target = strings.TrimSpace(target)
	if !filepath.IsAbs(target) || strings.ContainsAny(target, ":\n\t") {
		return "", errors.New("the app data folder must be an absolute path, like /srv/appdata")
	}
	target = filepath.Clean(target)
	for _, bad := range []string{"/", "/etc", "/usr", "/bin", "/boot", "/dev", "/proc", "/sys", "/var", "/var/lib", "/var/lib/docker", "/root", "/home", "/tmp", "/run"} {
		if target == bad {
			return "", fmt.Errorf("%s can't be the app data folder", target)
		}
	}
	for _, r := range roots {
		if r != target && (apps.Under(target, r) || apps.Under(r, target)) {
			return "", fmt.Errorf("%s and %s are inside each other; pick a folder that is neither", target, r)
		}
	}
	return target, nil
}

// Plan works out what gathering every app's data into target would do.
// An empty target means the current app data folder.
func (m *Module) Plan(ctx context.Context, target string) (*Plan, error) {
	if strings.TrimSpace(target) == "" {
		target = m.root()
	}
	target, err := checkTarget(target, m.Roots())
	if err != nil {
		return nil, err
	}
	var sources []string
	for _, r := range m.Roots() {
		if r != target {
			sources = append(sources, r)
		}
	}
	list, err := m.Apps.List(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]apps.Status{}
	// folder (From) -> apps using it
	users := map[string]map[string]bool{}
	whole := map[string]string{} // app -> app data folder it mounts whole
	for _, s := range list {
		byName[s.Name] = s
		for _, p := range s.HostPaths() {
			for _, src := range sources {
				if !apps.Under(p, src) {
					continue
				}
				if p == src {
					whole[s.Name] = src
					continue
				}
				first, _, _ := strings.Cut(strings.TrimPrefix(p, src+"/"), "/")
				f := filepath.Join(src, first)
				if users[f] == nil {
					users[f] = map[string]bool{}
				}
				users[f][s.Name] = true
			}
		}
	}
	// Group apps that share a folder (union-find over app names).
	parent := map[string]string{}
	var find func(string) string
	find = func(x string) string {
		if parent[x] == "" || parent[x] == x {
			parent[x] = x
			return x
		}
		parent[x] = find(parent[x])
		return parent[x]
	}
	folders := sorted(boolKeys(users))
	for _, f := range folders {
		names := sorted(users[f])
		for _, n := range names[1:] {
			a, b := find(names[0]), find(n)
			if a != b {
				if a > b {
					a, b = b, a
				}
				parent[b] = a
			}
		}
	}
	groups := map[string][]string{} // group root -> folders
	for _, f := range folders {
		for n := range users[f] {
			g := find(n)
			if !slices.Contains(groups[g], f) {
				groups[g] = append(groups[g], f)
			}
			break
		}
	}
	p := &Plan{Target: target, Steps: []Step{}, Refs: []string{}}
	claimed := map[string]string{} // To -> From, so two sources can't land in one folder
	keys := sorted(boolKeys(groups))
	for _, g := range keys {
		fs := groups[g]
		sort.Strings(fs)
		st := Step{State: Pending}
		names := map[string]bool{}
		for _, f := range fs {
			for n := range users[f] {
				names[n] = true
			}
		}
		for _, n := range sorted(names) {
			s := byName[n]
			st.Apps = append(st.Apps, StepApp{Name: n, Title: s.Title, Icon: s.Icon, State: s.State})
			if src, ok := whole[n]; ok && st.Detail == "" {
				st.State, st.Detail = Skipped, fmt.Sprintf("%s mounts all of %s; move it by hand", n, src)
			}
			if m.Busy != nil && m.Busy(n) && st.Detail == "" {
				st.State, st.Detail = Skipped, n+" is being updated; run the tidy-up again afterwards"
			}
		}
		for _, f := range fs {
			to := filepath.Join(target, filepath.Base(f))
			fo := Folder{From: f, To: to, Mode: "move"}
			if !sameDevice(f, target) {
				fo.Mode = "copy"
				fo.Bytes = m.size(ctx, f)
				if st.State == Pending {
					p.CopyBytes += fo.Bytes
				}
			}
			switch {
			case claimed[to] != "" && st.Detail == "":
				st.State, st.Detail = Skipped, fmt.Sprintf("%s and %s would both become %s; rename one app's folder first", claimed[to], f, to)
			case !emptyOrMissing(to) && st.Detail == "":
				st.State, st.Detail = Skipped, to+" already exists and isn't empty; move or rename it first"
			}
			if _, err := os.Stat(f); err != nil && st.Detail == "" {
				st.State, st.Detail = Skipped, f+" doesn't exist on the server"
			}
			claimed[to] = f
			st.Folders = append(st.Folders, fo)
		}
		p.Steps = append(p.Steps, st)
	}
	// Apps that mount a whole app data folder can't be moved one app at a time.
	for _, n := range sorted(boolKeys(whole)) {
		inStep := false
		for _, st := range p.Steps {
			for _, a := range st.Apps {
				inStep = inStep || a.Name == n
			}
		}
		if !inStep {
			s := byName[n]
			p.Steps = append(p.Steps, Step{Apps: []StepApp{{Name: n, Title: s.Title, Icon: s.Icon, State: s.State}}, Folders: []Folder{},
				State: Skipped, Detail: fmt.Sprintf("%s mounts all of %s; move it by hand", n, whole[n])})
		}
	}
	p.Free = freeBytes(existingParent(target))
	var froms []string
	for _, st := range p.Steps {
		for _, f := range st.Folders {
			froms = append(froms, f.From)
		}
	}
	p.Refs = m.references(froms)
	return p, nil
}

func boolKeys[V any](mp map[string]V) map[string]bool {
	res := make(map[string]bool, len(mp))
	for k := range mp {
		res[k] = true
	}
	return res
}

// emptyOrMissing reports whether dir doesn't exist or is an empty folder.
func emptyOrMissing(dir string) bool {
	es, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return true
	}
	return err == nil && len(es) == 0
}

func existingParent(p string) string {
	for p != "/" {
		if _, err := os.Stat(p); err == nil {
			return p
		}
		p = filepath.Dir(p)
	}
	return "/"
}

// size returns the bytes used under dir (du), or 0 if unknown.
func (m *Module) size(ctx context.Context, dir string) int64 {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := m.exec(ctx, "du", "-sb", "--", dir)
	if err != nil {
		return 0
	}
	f := strings.Fields(out)
	if len(f) == 0 {
		return 0
	}
	n, _ := strconv.ParseInt(f[0], 10, 64)
	return n
}

// references finds Procyon settings outside the apps that name one of the
// folders, so the user can update them (backup sources, shares, scripts).
func (m *Module) references(folders []string) []string {
	if m.StateDir == "" || len(folders) == 0 {
		return []string{}
	}
	found := map[string]bool{}
	_ = filepath.WalkDir(m.StateDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(m.StateDir, p)
		if d.IsDir() {
			switch {
			case rel == ".":
				return nil
			case strings.Count(rel, string(filepath.Separator)) >= 2, rel == "apps", rel == "appdata", rel == "store-cache",
				rel == "config-backups", strings.HasSuffix(rel, "logs"), strings.HasSuffix(rel, "cache"):
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(p, ".json") && !strings.HasSuffix(p, ".sh") {
			return nil
		}
		if fi, err := d.Info(); err != nil || fi.Size() > 4<<20 {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, f := range folders {
			if strings.Contains(string(b), f) {
				found[featureName(rel)+": "+f] = true
			}
		}
		return nil
	})
	return sorted(found)
}

// featureName turns a state file path into the page it belongs to.
func featureName(rel string) string {
	top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
	top = strings.TrimSuffix(top, ".json")
	names := map[string]string{"backups": "Backups", "shares": "Shares", "scripts": "User Scripts", "plugins": "Plugins",
		"bundles": "App Bundles", "netmounts": "Network shares", "widgets": "Widgets", "files": "Files"}
	if n, ok := names[top]; ok {
		return n
	}
	return rel
}

// Begin plans a tidy-up into target and runs it in the background. The
// target becomes the app data folder for new apps.
func (m *Module) Begin(ctx context.Context, target, trigger string) (Job, error) {
	p, err := m.Plan(ctx, target)
	if err != nil {
		return Job{}, err
	}
	todo := 0
	for _, s := range p.Steps {
		if s.State == Pending {
			todo++
		}
	}
	if p.CopyBytes > 0 && p.Free > 0 && p.CopyBytes > p.Free-(1<<30) {
		return Job{}, fmt.Errorf("copying needs %s but only %s is free in %s", human(p.CopyBytes), human(p.Free), p.Target)
	}
	m.mu.Lock()
	if m.job != nil && !m.job.Done {
		m.mu.Unlock()
		return Job{}, ErrBusy
	}
	if exists(m.journalFile()) {
		m.mu.Unlock()
		return Job{}, errors.New("an earlier tidy-up was interrupted and couldn't be cleaned up; see Monitoring → Events, then restart Procyon to try again")
	}
	if err := os.MkdirAll(p.Target, 0o755); err != nil {
		m.mu.Unlock()
		return Job{}, err
	}
	if m.SetRoot != nil && p.Target != m.root() {
		if err := m.SetRoot(p.Target); err != nil {
			m.mu.Unlock()
			return Job{}, err
		}
	}
	if todo == 0 {
		m.mu.Unlock()
		if len(p.Steps) == 0 {
			return Job{}, ErrNothing
		}
		return Job{}, errors.New("nothing can be moved: " + p.Steps[0].Detail)
	}
	j := &Job{Plan: *p, Trigger: trigger, Started: time.Now()}
	m.job = j
	snap := m.snapshot()
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.run(j)
	}()
	return snap, nil
}

// Wait blocks until the current run ends (tests).
func (m *Module) Wait() { m.wg.Wait() }

// Current returns the last run, or nil.
func (m *Module) Current() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return nil
	}
	j := m.snapshot()
	return &j
}

func (m *Module) snapshot() Job {
	j := *m.job
	j.Steps = append([]Step(nil), m.job.Steps...)
	return j
}

func (m *Module) set(j *Job, i int, state, detail string) {
	m.mu.Lock()
	j.Steps[i].State, j.Steps[i].Detail = state, detail
	m.mu.Unlock()
}

func (m *Module) run(j *Job) {
	for i := range j.Steps {
		m.mu.Lock()
		st := j.Steps[i]
		m.mu.Unlock()
		if st.State != Pending {
			continue
		}
		m.set(j, i, Working, "Stopping")
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute+time.Duration(len(st.Folders))*time.Hour)
		err := m.step(ctx, j, i, st)
		cancel()
		names := make([]string, len(st.Apps))
		for k, a := range st.Apps {
			names[k] = a.Name
		}
		if err != nil {
			m.set(j, i, Failed, err.Error())
			m.notify("warning", strings.Join(names, ", "), "App data tidy-up couldn't move "+strings.Join(names, ", ")+": "+err.Error())
			continue
		}
		m.set(j, i, Done, "")
	}
	_ = m.ApplyAccess(context.Background())
	m.mu.Lock()
	j.Done, j.Finished = true, time.Now()
	c := j.Counts()
	m.mu.Unlock()
	if c[Done] > 0 {
		m.notify("info", "App data", fmt.Sprintf("App data tidy-up moved %d app folder group(s) into %s.", c[Done], j.Target))
	}
}

func (m *Module) notify(level, subject, text string) {
	if m.Notify != nil {
		m.Notify.Notify(level, "apps", subject, text)
	}
}

// moved is a folder already moved in a step, for rollback.
type moved struct {
	Folder
}

// step moves one group: stop, move, repoint, start, check. On any failure
// it puts the folders and settings back and starts the apps again.
func (m *Module) step(ctx context.Context, j *Job, i int, st Step) (err error) {
	prev := map[string]*apps.App{}
	running := map[string]bool{}
	for _, a := range st.Apps {
		def, err := m.Apps.Get(a.Name)
		if err != nil {
			return err
		}
		prev[a.Name] = def
		if isRunning(a.State) {
			running[a.Name] = true
		}
	}
	// From here on Recover can undo or finish the step if Procyon stops.
	jr := &journal{Target: j.Target, Step: st, Prev: prev}
	if err := m.saveJournal(jr); err != nil {
		return err
	}
	var done []moved
	var started []string
	rollback := func(cause error) error {
		m.set(j, i, Working, "Putting things back: "+cause.Error())
		if jr.Moved {
			jr.Moved = false
			_ = m.saveJournal(jr)
		}
		var problems []string
		for _, n := range started {
			if _, err := m.Apps.Action(ctx, n, "stop"); err != nil {
				problems = append(problems, "stopping "+n+": "+err.Error())
			}
		}
		for _, a := range st.Apps {
			if err := m.Apps.SaveDefinition(prev[a.Name]); err != nil {
				problems = append(problems, "restoring "+a.Name+"'s settings: "+err.Error())
			}
		}
		for k := len(done) - 1; k >= 0; k-- {
			f := done[k]
			if err := putBack(f.Folder); err != nil {
				problems = append(problems, "putting back "+f.From+": "+err.Error())
			}
		}
		if len(problems) == 0 {
			jr.Undone = true
			_ = m.saveJournal(jr)
		}
		m.bringBack(ctx, st, running, &problems)
		m.clearJournal()
		msg := cause.Error() + "; everything was put back as it was"
		if len(problems) > 0 {
			msg = cause.Error() + "; putting things back also failed (" + strings.Join(problems, "; ") + ")"
		}
		return errors.New(msg)
	}

	for _, a := range st.Apps {
		if running[a.Name] {
			if out, err := m.Apps.Action(ctx, a.Name, "stop"); err != nil {
				return rollback(fmt.Errorf("stopping %s: %s", a.Name, firstNonEmpty(lastLine(out), err.Error())))
			}
		}
	}
	for _, f := range st.Folders {
		if f.Mode == "move" {
			m.set(j, i, Working, "Moving "+f.From)
		} else {
			m.set(j, i, Working, fmt.Sprintf("Copying %s (%s)", f.From, human(f.Bytes)))
		}
		if emptyOrMissing(f.To) { // otherwise moveFolder refuses, and To isn't ours
			jr.Touched = append(jr.Touched, f.From)
			if err := m.saveJournal(jr); err != nil {
				return rollback(err)
			}
		}
		if err := m.moveFolder(ctx, f); err != nil {
			return rollback(err)
		}
		done = append(done, moved{f})
	}
	m.set(j, i, Working, "Updating app settings")
	for _, a := range st.Apps {
		def := *prev[a.Name]
		for _, f := range st.Folders {
			def = def.Repoint(f.From, f.To)
		}
		if err := m.Apps.SaveDefinition(&def); err != nil {
			return rollback(fmt.Errorf("saving %s: %w", a.Name, err))
		}
	}
	jr.Moved = true
	if err := m.saveJournal(jr); err != nil {
		return rollback(err)
	}
	m.set(j, i, Working, "Starting")
	for _, a := range st.Apps {
		if !running[a.Name] {
			// Recreate the stopped container so it doesn't keep the old
			// folder (Docker would recreate that empty, as root, at boot).
			if a.State != "missing" {
				if out, err := m.Apps.Compose(ctx, a.Name, "up", "--no-start"); err != nil {
					return rollback(fmt.Errorf("recreating %s: %s", a.Name, firstNonEmpty(lastLine(out), err.Error())))
				}
			}
			continue
		}
		started = append(started, a.Name)
		if out, err := m.Apps.Action(ctx, a.Name, "start"); err != nil {
			return rollback(fmt.Errorf("starting %s: %s", a.Name, firstNonEmpty(lastLine(out), err.Error())))
		}
	}
	for _, n := range started {
		m.set(j, i, Working, "Checking "+n+" is healthy")
		if m.Healthy != nil {
			if ok, why := m.Healthy(ctx, n, m.HealthWait); !ok {
				return rollback(fmt.Errorf("%s didn't come up after the move: %s", n, why))
			}
		}
	}
	m.addLeftovers(st)
	m.clearJournal()
	return nil
}

// addLeftovers records the originals of a moved step's copies.
func (m *Module) addLeftovers(st Step) {
	for _, f := range st.Folders {
		if f.Mode == "copy" {
			m.addLeftover(Leftover{Path: f.From, Moved: f.To, App: st.Apps[0].Name, Time: time.Now(), Bytes: f.Bytes})
		}
	}
}

// bringBack starts the apps that were running and recreates the others
// with their old settings, after a rollback.
func (m *Module) bringBack(ctx context.Context, st Step, running map[string]bool, problems *[]string) {
	for _, a := range st.Apps {
		var err error
		if running[a.Name] {
			_, err = m.Apps.Action(ctx, a.Name, "start")
		} else if a.State != "missing" {
			_, err = m.Apps.Compose(ctx, a.Name, "up", "--no-start")
		}
		if err != nil {
			*problems = append(*problems, "starting "+a.Name+": "+err.Error())
		}
	}
}

// moveFolder renames a folder on the same disk, or copies it (owners,
// permissions, ACLs, hard links) to another disk under a temporary name
// first, so a half-done copy never looks finished.
func (m *Module) moveFolder(ctx context.Context, f Folder) error {
	if err := os.MkdirAll(filepath.Dir(f.To), 0o755); err != nil {
		return err
	}
	if !emptyOrMissing(f.To) {
		return fmt.Errorf("%s already exists and isn't empty", f.To)
	}
	_ = os.Remove(f.To) // an empty folder in the way
	if f.Mode == "move" {
		if err := os.Rename(f.From, f.To); err != nil {
			return fmt.Errorf("moving %s: %w", f.From, err)
		}
		return nil
	}
	tmp := copyTmp(f)
	_ = os.RemoveAll(tmp) // a copy that an earlier run didn't finish
	if out, err := m.exec(ctx, "cp", "-a", "--", f.From, tmp); err != nil {
		_ = os.RemoveAll(tmp)
		return fmt.Errorf("copying %s: %s", f.From, firstNonEmpty(lastLine(out), err.Error()))
	}
	if err := os.Rename(tmp, f.To); err != nil {
		_ = os.RemoveAll(tmp)
		return err
	}
	return nil
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if strings.TrimSpace(x) != "" {
			return x
		}
	}
	return ""
}

func human(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for x := n / unit; x >= unit; x /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}
