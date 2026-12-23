package backups

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Errors that map to HTTP status codes.
var (
	ErrNotFound = errors.New("not found")
	ErrBusy     = errors.New("already running")
)

// AppControl is the part of apps.Manager backups need: stop apps during a
// backup and start them again.
type AppControl interface {
	List(ctx context.Context) ([]apps.Status, error)
	Action(ctx context.Context, name, action string) (string, error)
}

// Module serves /api/backups/* and runs the scheduler. It implements
// server.Module and ai.ToolProvider.
type Module struct {
	Dir    string // Procyon state folder: backups.json and backups/
	Apps   AppControl
	Restic *Restic
	// Events, when set, gets an event for each finished backup and restore
	// (Monitoring's event log, which also sends notifications).
	Events EventLog
	// Now is swapped in tests.
	Now func() time.Time

	mu     sync.Mutex // guards backups.json
	opsMu  sync.Mutex
	ops    map[string]*Progress // key: job ID or "repo:<id>"
	repoMu sync.Map             // repo ID -> *sync.Mutex; one restic operation per repository

	runMu     sync.Mutex // guards inflight and running.json
	inflight  []inflight
	recovered chan struct{} // closed when Recover has started the apps; nil if there was nothing to do

	toolsMu   sync.Mutex
	tools     Tools
	toolsTime time.Time
}

// EventLog receives events. monitor.Module implements it.
type EventLog interface {
	Notify(level, kind, subject, text string)
}

// logRun logs a finished backup or restore to the event log.
func (m *Module) logRun(name string, run Run) {
	if m.Events == nil {
		return
	}
	what := "Backup"
	if run.Kind == "restore" {
		what = "Restore"
	}
	level, text := "info", ""
	switch run.Status {
	case "ok":
		text = what + " " + name + " finished"
		if run.Kind == "backup" {
			text += fmt.Sprintf(": %d new and %d changed files, %s added", run.FilesNew, run.FilesChanged, humanBytes(run.DataAdded))
		}
	case "warning":
		level, text = "warn", what+" "+name+" finished with warnings: "+run.Error
	case "canceled":
		text = what + " " + name + " was canceled"
	default:
		level, text = "err", what+" "+name+" failed: "+run.Error
	}
	m.Events.Notify(level, "backup", name, text)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}

// New creates the module. Call go m.Scheduler(ctx) to run scheduled jobs.
func New(dir string, a AppControl) *Module {
	return &Module{Dir: dir, Apps: a, Restic: &Restic{CacheDir: filepath.Join(dir, "backups", "cache")}}
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) file() string { return filepath.Join(m.Dir, "backups.json") }
func (m *Module) logFile(id string) string {
	return filepath.Join(m.Dir, "backups", "logs", id+".log")
}

func (m *Module) load() (State, error) {
	var st State
	b, err := os.ReadFile(m.file())
	if errors.Is(err, os.ErrNotExist) {
		return State{Repositories: []Repository{}, Jobs: []Job{}}, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("reading %s: %w", m.file(), err)
	}
	if st.Repositories == nil {
		st.Repositories = []Repository{}
	}
	if st.Jobs == nil {
		st.Jobs = []Job{}
	}
	return st, nil
}

// save writes backups.json with mode 0600: it holds repository passwords.
func (m *Module) save(st State) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := m.file() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file())
}

func findRepo(st State, id string) int {
	return slices.IndexFunc(st.Repositories, func(r Repository) bool { return r.ID == id })
}

// findJob matches by ID, then by name (case-insensitive), so the assistant
// can use either.
func findJob(st State, ref string) int {
	if i := slices.IndexFunc(st.Jobs, func(j Job) bool { return j.ID == ref }); i >= 0 {
		return i
	}
	return slices.IndexFunc(st.Jobs, func(j Job) bool { return strings.EqualFold(j.Name, ref) })
}

func (m *Module) lockRepo(id string) func() {
	v, _ := m.repoMu.LoadOrStore(id, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// ---------- overview ----------

// Progress is a running backup or restore.
type Progress struct {
	Kind       string    `json:"kind"` // backup, restore
	Trigger    string    `json:"trigger,omitempty"`
	Start      time.Time `json:"start"`
	Phase      string    `json:"phase"`
	Percent    float64   `json:"percent"`
	BytesDone  int64     `json:"bytesDone,omitempty"`
	TotalBytes int64     `json:"totalBytes,omitempty"`
	FilesDone  int       `json:"filesDone,omitempty"`
	TotalFiles int       `json:"totalFiles,omitempty"`
	cancel     context.CancelFunc
	mu         sync.Mutex
}

func (p *Progress) set(f func(p *Progress)) {
	p.mu.Lock()
	f(p)
	p.mu.Unlock()
}

func (p *Progress) snapshot() *Progress {
	p.mu.Lock()
	defer p.mu.Unlock()
	return &Progress{Kind: p.Kind, Trigger: p.Trigger, Start: p.Start, Phase: p.Phase, Percent: p.Percent,
		BytesDone: p.BytesDone, TotalBytes: p.TotalBytes, FilesDone: p.FilesDone, TotalFiles: p.TotalFiles}
}

// JobView is a job as the UI shows it.
type JobView struct {
	Job
	RepositoryName string    `json:"repositoryName"`
	Location       string    `json:"location"`
	ScheduleText   string    `json:"scheduleText"`
	Next           time.Time `json:"next,omitempty"`
	Last           *Run      `json:"last,omitempty"`
	Running        *Progress `json:"running,omitempty"`
}

// RepoView is a repository without its secrets.
type RepoView struct {
	Repository
	Location string    `json:"location"`
	Jobs     int       `json:"jobs"`
	Running  *Progress `json:"running,omitempty"`
}

// Overview is GET /api/backups.
type Overview struct {
	Tools        Tools      `json:"tools"`
	Types        []RepoType `json:"types"`
	Repositories []RepoView `json:"repositories"`
	Jobs         []JobView  `json:"jobs"`
}

func (m *Module) running(key string) *Progress {
	m.opsMu.Lock()
	defer m.opsMu.Unlock()
	if p := m.ops[key]; p != nil {
		return p.snapshot()
	}
	return nil
}

// List returns repositories (redacted) and jobs with their next run and status.
func (m *Module) List(ctx context.Context) (Overview, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Tools: m.detect(ctx), Types: RepoTypes, Repositories: []RepoView{}, Jobs: []JobView{}}
	for _, r := range st.Repositories {
		n := 0
		for _, j := range st.Jobs {
			if j.Repository == r.ID {
				n++
			}
		}
		ov.Repositories = append(ov.Repositories, RepoView{Repository: r.Redacted(), Location: r.Display(), Jobs: n, Running: m.running("repo:" + r.ID)})
	}
	for _, j := range st.Jobs {
		ov.Jobs = append(ov.Jobs, m.view(st, j))
	}
	sort.Slice(ov.Jobs, func(a, b int) bool { return strings.ToLower(ov.Jobs[a].Name) < strings.ToLower(ov.Jobs[b].Name) })
	sort.Slice(ov.Repositories, func(a, b int) bool {
		return strings.ToLower(ov.Repositories[a].Name) < strings.ToLower(ov.Repositories[b].Name)
	})
	return ov, nil
}

// detect caches Detect for 30 seconds: the page polls while backups run.
func (m *Module) detect(ctx context.Context) Tools {
	m.toolsMu.Lock()
	defer m.toolsMu.Unlock()
	if time.Since(m.toolsTime) > 30*time.Second {
		m.tools, m.toolsTime = m.Restic.Detect(ctx), time.Now()
	}
	return m.tools
}

func (m *Module) view(st State, j Job) JobView {
	v := JobView{Job: j, ScheduleText: "Manual only", Running: m.running(j.ID)}
	if i := findRepo(st, j.Repository); i >= 0 {
		v.RepositoryName, v.Location = st.Repositories[i].Name, st.Repositories[i].Display()
	}
	if j.Schedule != "" {
		if s, err := ParseSchedule(j.Schedule); err == nil {
			v.ScheduleText = s.Describe()
			if !j.Paused {
				v.Next = s.Next(m.now())
			}
		}
	}
	// Last is the latest backup; restores show up in History only.
	for i := range v.History {
		if v.History[i].Kind == "backup" {
			v.Last = &v.History[i]
			break
		}
	}
	return v
}

// ---------- repositories ----------

// RepoPassword returns a repository's encryption password (for show/copy).
func (m *Module) RepoPassword(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return "", err
	}
	i := findRepo(st, id)
	if i < 0 {
		return "", fmt.Errorf("repository %q: %w", id, ErrNotFound)
	}
	return st.Repositories[i].Password, nil
}

// SaveRepository creates (id == "") or updates a repository. A blank
// password or a masked secret keeps the stored value. The repository is
// opened with restic, and initialized if nothing is there yet. It returns
// the saved repository (redacted) and whether it was newly initialized.
func (m *Module) SaveRepository(ctx context.Context, id string, r Repository) (RepoView, bool, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return RepoView{}, false, err
	}
	idx := -1
	if id != "" {
		if idx = findRepo(st, id); idx < 0 {
			return RepoView{}, false, fmt.Errorf("repository %q: %w", id, ErrNotFound)
		}
		prev := st.Repositories[idx]
		r.ID = prev.ID
		if r.Password == "" {
			r.Password = prev.Password
		}
		for k, v := range r.Env {
			if v == "********" {
				r.Env[k] = prev.Env[k]
			}
		}
	} else {
		r.ID = newID()
		if r.Password == "" {
			r.Password = GeneratePassword()
		}
	}
	if err := r.Validate(); err != nil {
		return RepoView{}, false, err
	}
	for i, o := range st.Repositories {
		if i != idx && strings.EqualFold(o.Name, r.Name) {
			return RepoView{}, false, fmt.Errorf("a repository named %q already exists", o.Name)
		}
	}
	created, err := m.openOrInit(ctx, r)
	if err != nil {
		return RepoView{}, false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if st, err = m.load(); err != nil {
		return RepoView{}, false, err
	}
	if i := findRepo(st, r.ID); i >= 0 {
		st.Repositories[i] = r
	} else {
		st.Repositories = append(st.Repositories, r)
	}
	if err := m.save(st); err != nil {
		return RepoView{}, false, err
	}
	return RepoView{Repository: r.Redacted(), Location: r.Display()}, created, nil
}

var notARepo = regexp.MustCompile(`(?i)(does not exist|no such file|not found|Is there a repository at the following location)`)

// openOrInit checks that restic can open the repository with its password.
// If there is no repository there yet, it creates one.
func (m *Module) openOrInit(ctx context.Context, r Repository) (bool, error) {
	defer m.lockRepo(r.ID)()
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	_, openErr := m.Restic.Output(ctx, r, "cat", "config")
	if openErr == nil {
		return false, nil
	}
	if strings.Contains(openErr.Error(), "wrong password") {
		return false, errors.New("a repository already exists there, and this password doesn't open it")
	}
	if !notARepo.MatchString(openErr.Error()) {
		return false, fmt.Errorf("couldn't open the repository: %v", openErr)
	}
	if r.Type == Local {
		if err := os.MkdirAll(filepath.Dir(r.Path), 0o755); err != nil {
			return false, err
		}
	}
	if _, err := m.Restic.Output(ctx, r, "init"); err != nil {
		return false, fmt.Errorf("couldn't create the repository: %v", err)
	}
	return true, nil
}

// DeleteRepository forgets a repository. The backups stored in it are kept.
func (m *Module) DeleteRepository(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := findRepo(st, id)
	if i < 0 {
		return fmt.Errorf("repository %q: %w", id, ErrNotFound)
	}
	for _, j := range st.Jobs {
		if j.Repository == id {
			return fmt.Errorf("backup %q uses this repository; delete or move it first", j.Name)
		}
	}
	if m.running("repo:"+id) != nil {
		return fmt.Errorf("a restore from this repository is running: %w", ErrBusy)
	}
	st.Repositories = slices.Delete(st.Repositories, i, i+1)
	return m.save(st)
}

// ---------- jobs ----------

func (m *Module) appExists(ctx context.Context) func(string) bool {
	if m.Apps == nil {
		return nil
	}
	list, err := m.Apps.List(ctx)
	if err != nil {
		return nil
	}
	return func(name string) bool {
		return slices.ContainsFunc(list, func(s apps.Status) bool { return s.Name == name })
	}
}

// SaveJob creates (id == "") or updates a backup job. History is kept.
func (m *Module) SaveJob(ctx context.Context, id string, j Job) (JobView, error) {
	exists := m.appExists(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return JobView{}, err
	}
	idx := -1
	if id != "" {
		if idx = findJob(st, id); idx < 0 {
			return JobView{}, fmt.Errorf("backup %q: %w", id, ErrNotFound)
		}
		j.ID, j.History = st.Jobs[idx].ID, st.Jobs[idx].History
	} else {
		j.ID, j.History = newID(), nil
	}
	if err := j.Validate(st, exists); err != nil {
		return JobView{}, err
	}
	for i, o := range st.Jobs {
		if i != idx && strings.EqualFold(o.Name, j.Name) {
			return JobView{}, fmt.Errorf("a backup named %q already exists", o.Name)
		}
	}
	if idx >= 0 {
		st.Jobs[idx] = j
	} else {
		st.Jobs = append(st.Jobs, j)
	}
	if err := m.save(st); err != nil {
		return JobView{}, err
	}
	return m.view(st, j), nil
}

// SetPaused pauses or resumes a job's schedule.
func (m *Module) SetPaused(ref string, paused bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := findJob(st, ref)
	if i < 0 {
		return fmt.Errorf("backup %q: %w", ref, ErrNotFound)
	}
	st.Jobs[i].Paused = paused
	return m.save(st)
}

// DeleteJob removes a job. Its snapshots stay in the repository and can
// still be restored from the Repositories tab.
func (m *Module) DeleteJob(ref string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := findJob(st, ref)
	if i < 0 {
		return fmt.Errorf("backup %q: %w", ref, ErrNotFound)
	}
	if m.running(st.Jobs[i].ID) != nil {
		return fmt.Errorf("backup %q is running; cancel it first: %w", st.Jobs[i].Name, ErrBusy)
	}
	_ = os.Remove(m.logFile(st.Jobs[i].ID))
	st.Jobs = slices.Delete(st.Jobs, i, i+1)
	return m.save(st)
}

// Log returns the end of a job's last run log.
func (m *Module) Log(ref string, maxBytes int64) (string, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	i := findJob(st, ref)
	if i < 0 {
		return "", fmt.Errorf("backup %q: %w", ref, ErrNotFound)
	}
	f, err := os.Open(m.logFile(st.Jobs[i].ID))
	if errors.Is(err, os.ErrNotExist) {
		return "This backup hasn't run yet.", nil
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	if fi, err := f.Stat(); err == nil && fi.Size() > maxBytes {
		_, _ = f.Seek(-maxBytes, io.SeekEnd)
	}
	b, err := io.ReadAll(f)
	return string(b), err
}

// ---------- running ----------

// begin registers an operation. It fails if one with the same key runs.
func (m *Module) begin(key string, p *Progress) (context.Context, error) {
	m.opsMu.Lock()
	defer m.opsMu.Unlock()
	if m.ops == nil {
		m.ops = map[string]*Progress{}
	}
	if m.ops[key] != nil {
		return nil, ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	p.cancel = cancel
	m.ops[key] = p
	return ctx, nil
}

func (m *Module) end(key string) {
	m.opsMu.Lock()
	if p := m.ops[key]; p != nil {
		p.cancel()
	}
	delete(m.ops, key)
	m.opsMu.Unlock()
}

// Cancel stops a running backup or restore of a job.
func (m *Module) Cancel(ref string) error {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	key := ref
	if i := findJob(st, ref); i >= 0 {
		key = st.Jobs[i].ID
	} else if findRepo(st, strings.TrimPrefix(ref, "repo:")) >= 0 {
		key = "repo:" + strings.TrimPrefix(ref, "repo:")
	}
	m.opsMu.Lock()
	defer m.opsMu.Unlock()
	p := m.ops[key]
	if p == nil {
		return errors.New("nothing is running")
	}
	p.set(func(p *Progress) { p.Phase = "canceling" })
	p.cancel()
	return nil
}

// RunNow starts a backup in the background. trigger is "manual",
// "schedule" or "assistant".
func (m *Module) RunNow(ref, trigger string) (string, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	i := findJob(st, ref)
	if i < 0 {
		return "", fmt.Errorf("backup %q: %w", ref, ErrNotFound)
	}
	j := st.Jobs[i]
	p := &Progress{Kind: "backup", Trigger: trigger, Start: m.now(), Phase: "starting"}
	ctx, err := m.begin(j.ID, p)
	if err != nil {
		return "", fmt.Errorf("backup %q is %w", j.Name, err)
	}
	go func() {
		defer m.end(j.ID)
		id := m.track(inflight{Kind: "backup", Name: j.Name, Job: j.ID, Trigger: trigger, Start: p.Start})
		run := m.backup(ctx, j.ID, id, p)
		run.Trigger = trigger
		m.record(j.ID, run)
		m.untrack(id)
		m.logRun(j.Name, run)
	}()
	return j.ID, nil
}

// record adds a finished run to the job's history.
func (m *Module) record(jobID string, run Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return
	}
	i := findJob(st, jobID)
	if i < 0 {
		return // deleted meanwhile
	}
	h := append([]Run{run}, st.Jobs[i].History...)
	if len(h) > historySize {
		h = h[:historySize]
	}
	st.Jobs[i].History = h
	_ = m.save(st)
}

func (m *Module) openLog(id string) (*os.File, error) {
	if err := os.MkdirAll(filepath.Dir(m.logFile(id)), 0o700); err != nil {
		return nil, err
	}
	return os.OpenFile(m.logFile(id), os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
}

func logf(w io.Writer, format string, a ...any) {
	fmt.Fprintf(w, "%s  %s\n", time.Now().Format("2006-01-02 15:04:05"), fmt.Sprintf(format, a...))
}

// stopApps stops the job's running apps and returns a func that starts them
// again. Each app is written to running.json before it is stopped, so Recover
// can start it if Procyon goes down meanwhile.
func (m *Module) stopApps(ctx context.Context, runID string, names []string, log io.Writer) func() {
	if len(names) == 0 || m.Apps == nil {
		return func() {}
	}
	// Apps an interrupted run left stopped must be up first, or this run
	// would take them for stopped on purpose.
	if m.recovered != nil {
		select {
		case <-m.recovered:
		case <-ctx.Done():
			return func() {}
		}
	}
	list, err := m.Apps.List(ctx)
	if err != nil {
		logf(log, "Couldn't list apps, not stopping any: %v", err)
		return func() {}
	}
	var stopped []string
	for _, s := range list {
		if !slices.Contains(names, s.Name) || (s.State != "running" && s.State != "partial" && s.State != "restarting") {
			continue
		}
		logf(log, "Stopping app %s", s.Name)
		m.trackStopped(runID, s.Name)
		if out, err := m.Apps.Action(ctx, s.Name, "stop"); err != nil {
			logf(log, "Stopping %s failed: %v %s", s.Name, err, out)
		}
		stopped = append(stopped, s.Name)
	}
	return func() {
		// Start apps even if the backup was canceled.
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		for _, n := range stopped {
			logf(log, "Starting app %s", n)
			if out, err := m.Apps.Action(sctx, n, "start"); err != nil {
				logf(log, "Starting %s failed: %v %s", n, err, out)
			}
		}
	}
}

// resticMsg is one line of restic backup --json output.
type resticMsg struct {
	MessageType  string  `json:"message_type"`
	PercentDone  float64 `json:"percent_done"`
	TotalFiles   int     `json:"total_files"`
	FilesDone    int     `json:"files_done"`
	TotalBytes   int64   `json:"total_bytes"`
	BytesDone    int64   `json:"bytes_done"`
	FilesNew     int     `json:"files_new"`
	FilesChanged int     `json:"files_changed"`
	FilesTotal   int     `json:"total_files_processed"`
	DataAdded    int64   `json:"data_added"`
	BytesTotal   int64   `json:"total_bytes_processed"`
	SnapshotID   string  `json:"snapshot_id"`
	Error        any     `json:"error"`
	During       string  `json:"during"`
	Item         string  `json:"item"`
}

func (m *Module) backup(ctx context.Context, jobID, runID string, p *Progress) (run Run) {
	run = Run{Kind: "backup", Start: m.now()}
	defer func() {
		run.End = m.now()
		if ctx.Err() != nil && run.Status != "ok" {
			run.Status, run.Error = "canceled", "Canceled"
		}
	}()
	fail := func(err error) Run {
		run.Status, run.Error = "failed", err.Error()
		return run
	}
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return fail(err)
	}
	i := findJob(st, jobID)
	if i < 0 {
		return fail(ErrNotFound)
	}
	j := st.Jobs[i]
	ri := findRepo(st, j.Repository)
	if ri < 0 {
		return fail(errors.New("its repository was removed"))
	}
	repo := st.Repositories[ri]
	log, err := m.openLog(j.ID)
	if err != nil {
		return fail(err)
	}
	defer log.Close()
	defer func() {
		logf(log, "Finished: %s %s", run.Status, run.Error)
	}()
	logf(log, "Backup %q to %s (%s)", j.Name, repo.Name, repo.Display())

	p.set(func(p *Progress) { p.Phase = "waiting for the repository" })
	unlock := m.lockRepo(repo.ID)
	defer unlock()
	if ctx.Err() != nil {
		return run
	}
	p.set(func(p *Progress) { p.Phase = "stopping apps" })
	restart := m.stopApps(ctx, runID, j.Apps, log)
	defer func() {
		p.set(func(p *Progress) { p.Phase = "starting apps" })
		restart()
	}()

	// Remove stale locks left by a crash or reboot (restic keeps fresh ones).
	_, _ = m.Restic.Output(ctx, repo, "unlock")

	p.set(func(p *Progress) { p.Phase = "backing up" })
	args := []string{"backup", "--json", "--tag", "procyon", "--tag", j.Tag(), "--exclude-caches"}
	for _, e := range j.Excludes {
		args = append(args, "--exclude="+e)
	}
	args = append(args, "--")
	args = append(args, j.Sources...)
	logf(log, "Folders: %s", strings.Join(j.Sources, ", "))
	code, err := m.Restic.Stream(ctx, repo, log, func(line string) {
		var msg resticMsg
		if json.Unmarshal([]byte(line), &msg) != nil {
			fmt.Fprintln(log, line)
			return
		}
		switch msg.MessageType {
		case "status":
			p.set(func(p *Progress) {
				p.Percent, p.BytesDone, p.TotalBytes = msg.PercentDone, msg.BytesDone, msg.TotalBytes
				p.FilesDone, p.TotalFiles = msg.FilesDone, msg.TotalFiles
			})
		case "summary":
			run.Snapshot = msg.SnapshotID
			if len(run.Snapshot) > 8 {
				run.Snapshot = run.Snapshot[:8]
			}
			run.FilesNew, run.FilesChanged, run.Files = msg.FilesNew, msg.FilesChanged, msg.FilesTotal
			run.DataAdded, run.TotalBytes = msg.DataAdded, msg.BytesTotal
			logf(log, "Snapshot %s: %d files (%d new, %d changed), %d bytes added", run.Snapshot, msg.FilesTotal, msg.FilesNew, msg.FilesChanged, msg.DataAdded)
		case "error":
			logf(log, "Error %s %s: %v", msg.During, msg.Item, msg.Error)
		}
	}, args...)
	switch {
	case err == nil:
		run.Status = "ok"
	case code == 3 && run.Snapshot != "":
		// Snapshot saved, but some files couldn't be read.
		run.Status, run.Error = "warning", "Some files couldn't be read (see the log)"
	default:
		return fail(err)
	}

	if j.Retention.Any() && ctx.Err() == nil {
		p.set(func(p *Progress) { p.Phase = "removing old snapshots"; p.Percent = 1 })
		args := append([]string{"forget", "--tag", j.Tag(), "--group-by", "tags", "--prune"}, j.Retention.args()...)
		logf(log, "Applying retention: %s", strings.Join(j.Retention.args(), " "))
		if _, err := m.Restic.Stream(ctx, repo, log, func(l string) { fmt.Fprintln(log, l) }, args...); err != nil && ctx.Err() == nil {
			run.Status, run.Error = "warning", "Backup saved, but removing old snapshots failed: "+err.Error()
		}
	}
	return run
}

// ---------- snapshots and restore ----------

// Snapshot is one restic snapshot.
type Snapshot struct {
	ID       string    `json:"id"`
	ShortID  string    `json:"short_id"`
	Time     time.Time `json:"time"`
	Paths    []string  `json:"paths"`
	Hostname string    `json:"hostname"`
	Tags     []string  `json:"tags,omitempty"`
	// Job is the name of the Procyon job that made it, if known.
	Job   string `json:"job,omitempty"`
	JobID string `json:"jobId,omitempty"`
}

var snapRe = regexp.MustCompile(`^([a-f0-9]{8,64}|latest)$`)

func (m *Module) repoFor(repoID, jobRef string) (Repository, *Job, State, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Repository{}, nil, st, err
	}
	var job *Job
	if jobRef != "" {
		i := findJob(st, jobRef)
		if i < 0 {
			return Repository{}, nil, st, fmt.Errorf("backup %q: %w", jobRef, ErrNotFound)
		}
		job = &st.Jobs[i]
		repoID = job.Repository
	}
	i := findRepo(st, repoID)
	if i < 0 {
		return Repository{}, nil, st, fmt.Errorf("repository %q: %w", repoID, ErrNotFound)
	}
	return st.Repositories[i], job, st, nil
}

// Snapshots lists a repository's snapshots (or one job's), newest first.
func (m *Module) Snapshots(ctx context.Context, repoID, jobRef string) ([]Snapshot, error) {
	repo, job, st, err := m.repoFor(repoID, jobRef)
	if err != nil {
		return nil, err
	}
	args := []string{"snapshots", "--json", "--no-lock"}
	if job != nil {
		args = append(args, "--tag", job.Tag())
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	out, err := m.Restic.Output(ctx, repo, args...)
	if err != nil {
		return nil, err
	}
	var snaps []Snapshot
	if err := json.Unmarshal(out, &snaps); err != nil {
		return nil, fmt.Errorf("reading restic snapshots: %w", err)
	}
	names := map[string]Job{}
	for _, j := range st.Jobs {
		names[j.Tag()] = j
	}
	for i := range snaps {
		for _, t := range snaps[i].Tags {
			if j, ok := names[t]; ok {
				snaps[i].Job, snaps[i].JobID = j.Name, j.ID
			}
		}
	}
	sort.Slice(snaps, func(a, b int) bool { return snaps[a].Time.After(snaps[b].Time) })
	if snaps == nil {
		snaps = []Snapshot{}
	}
	return snaps, nil
}

// Entry is a file or folder inside a snapshot.
type Entry struct {
	Name  string    `json:"name"`
	Type  string    `json:"type"` // file, dir, symlink, ...
	Path  string    `json:"path"`
	Size  int64     `json:"size,omitempty"`
	MTime time.Time `json:"mtime"`
}

const maxEntries = 5000

// Browse lists one folder of a snapshot (not recursive).
func (m *Module) Browse(ctx context.Context, repoID, snapshot, dir string) ([]Entry, error) {
	if !snapRe.MatchString(snapshot) {
		return nil, errors.New("bad snapshot id")
	}
	if dir == "" {
		dir = "/"
	}
	if !isAbsClean(dir) {
		return nil, errors.New("folder must be an absolute path")
	}
	repo, _, _, err := m.repoFor(repoID, "")
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	entries := []Entry{}
	_, err = m.Restic.Stream(ctx, repo, io.Discard, func(line string) {
		var e struct {
			Entry
			StructType string `json:"struct_type"`
		}
		if json.Unmarshal([]byte(line), &e) != nil || e.StructType != "node" || e.Path == dir {
			return
		}
		if len(entries) >= maxEntries {
			return
		}
		entries = append(entries, e.Entry)
	}, "ls", "--json", "--no-lock", snapshot, "--", dir)
	if err != nil {
		return nil, err
	}
	sort.Slice(entries, func(a, b int) bool {
		if (entries[a].Type == "dir") != (entries[b].Type == "dir") {
			return entries[a].Type == "dir"
		}
		return strings.ToLower(entries[a].Name) < strings.ToLower(entries[b].Name)
	})
	return entries, nil
}

// RestoreRequest restores files from a snapshot.
type RestoreRequest struct {
	Snapshot string `json:"snapshot"`
	// Paths limits the restore to these files or folders. Empty = everything.
	Paths []string `json:"paths,omitempty"`
	// Target is a folder to restore into (the snapshot's full paths are
	// recreated inside it), or "/" to put files back where they were.
	Target string `json:"target"`
	// Job, when set, is used to stop its apps during an in-place restore.
	Job string `json:"job,omitempty"`
}

var forbiddenTargets = []string{"/proc", "/sys", "/dev", "/run", "/boot", "/usr", "/bin", "/sbin", "/lib", "/var/lib/procyon"}

// Restore starts a restore in the background. Files at the target are
// overwritten when they differ, and nothing is ever deleted.
func (m *Module) Restore(repoID string, req RestoreRequest) error {
	if !snapRe.MatchString(req.Snapshot) {
		return errors.New("bad snapshot id")
	}
	req.Target = strings.TrimSpace(req.Target)
	if !isAbsClean(req.Target) {
		return errors.New("restore target must be an absolute folder, or / for the original location")
	}
	if req.Target != "/" && under(req.Target, forbiddenTargets) {
		return fmt.Errorf("%s is a system folder; restore somewhere else", req.Target)
	}
	if len(req.Paths) > 500 {
		return errors.New("too many paths; restore their parent folder instead")
	}
	for _, p := range req.Paths {
		if !isAbsClean(p) {
			return fmt.Errorf("path %q must be absolute", p)
		}
	}
	repo, job, _, err := m.repoFor(repoID, req.Job)
	if err != nil {
		return err
	}
	if job != nil && job.Repository != repoID && repoID != "" {
		return errors.New("that backup uses a different repository")
	}
	key := "repo:" + repo.ID
	if job != nil {
		key = job.ID
	}
	p := &Progress{Kind: "restore", Trigger: "manual", Start: m.now(), Phase: "starting"}
	ctx, err := m.begin(key, p)
	if err != nil {
		return fmt.Errorf("a backup or restore is %w here", err)
	}
	go func() {
		defer m.end(key)
		fl := inflight{Kind: "restore", Name: repo.Name, Trigger: "manual", Start: p.Start, Snapshot: req.Snapshot}
		if job != nil {
			fl.Name, fl.Job = job.Name, job.ID
		}
		id, name := m.track(fl), fl.Name
		run := m.restore(ctx, repo, job, req, id, p)
		if job != nil {
			m.record(job.ID, run)
		}
		m.untrack(id)
		m.logRun(name, run)
	}()
	return nil
}

func (m *Module) restore(ctx context.Context, repo Repository, job *Job, req RestoreRequest, runID string, p *Progress) (run Run) {
	run = Run{Kind: "restore", Start: m.now(), Snapshot: req.Snapshot, Trigger: "manual"}
	defer func() {
		run.End = m.now()
		if ctx.Err() != nil && run.Status != "ok" {
			run.Status, run.Error = "canceled", "Canceled"
		}
	}()
	id := "repo-" + repo.ID
	if job != nil {
		id = job.ID
	}
	log, err := m.openLog(id)
	if err != nil {
		run.Status, run.Error = "failed", err.Error()
		return run
	}
	defer log.Close()
	defer func() { logf(log, "Finished: %s %s", run.Status, run.Error) }()
	logf(log, "Restore snapshot %s from %s into %s", req.Snapshot, repo.Name, req.Target)
	p.set(func(p *Progress) { p.Phase = "waiting for the repository" })
	defer m.lockRepo(repo.ID)()
	if req.Target == "/" && job != nil {
		p.set(func(p *Progress) { p.Phase = "stopping apps" })
		restart := m.stopApps(ctx, runID, job.Apps, log)
		defer restart()
	} else if err := os.MkdirAll(req.Target, 0o755); err != nil {
		run.Status, run.Error = "failed", err.Error()
		return run
	}
	p.set(func(p *Progress) { p.Phase = "restoring" })
	args := []string{"restore", "--json", "--target", req.Target}
	for _, path := range req.Paths {
		args = append(args, "--include="+path)
	}
	args = append(args, "--", req.Snapshot)
	_, err = m.Restic.Stream(ctx, repo, log, func(line string) {
		var msg resticMsg
		if json.Unmarshal([]byte(line), &msg) != nil {
			fmt.Fprintln(log, line)
			return
		}
		if msg.MessageType == "status" {
			p.set(func(p *Progress) {
				p.Percent, p.BytesDone, p.TotalBytes = msg.PercentDone, msg.BytesDone, msg.TotalBytes
				p.FilesDone, p.TotalFiles = msg.FilesDone, msg.TotalFiles
			})
		}
		if msg.MessageType == "summary" {
			run.Files, run.TotalBytes = msg.FilesDone, msg.BytesDone
		}
	}, args...)
	if err != nil {
		run.Status, run.Error = "failed", err.Error()
		return run
	}
	run.Status = "ok"
	return run
}

// ---------- scheduler ----------

// Scheduler runs due jobs at the start of every minute until ctx ends. Runs
// missed while Procyon was stopped are not caught up.
func (m *Module) Scheduler(ctx context.Context) {
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		m.tick(next)
	}
}

// tick starts every unpaused job whose schedule matches t.
func (m *Module) tick(t time.Time) []string {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil
	}
	var started []string
	for _, j := range st.Jobs {
		if j.Paused || j.Schedule == "" {
			continue
		}
		s, err := ParseSchedule(j.Schedule)
		if err != nil || !s.Match(t) {
			continue
		}
		if _, err := m.RunNow(j.ID, "schedule"); err == nil {
			started = append(started, j.ID)
		}
	}
	return started
}
