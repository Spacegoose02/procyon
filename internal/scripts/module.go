package scripts

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Module serves /api/scripts/* and runs scripts on their schedules. It
// implements server.Module and ai.ToolProvider.
type Module struct {
	Dir string // Procyon state folder: scripts.json and scripts/
	// PoolPath is where the storage pool mounts. @pool scripts run when a
	// filesystem appears there. Empty disables @pool.
	PoolPath   string
	MountsFile string // default /proc/self/mounts
	BootIDFile string // default /proc/sys/kernel/random/boot_id
	// Shell runs scripts without a #! line. Default /bin/bash.
	Shell string
	// MaxLogBytes caps one run's output: a run that writes more is stopped.
	// Default 20 MB.
	MaxLogBytes int64
	// Now is swapped in tests.
	Now func() time.Time

	mu      sync.Mutex // guards scripts.json and script files
	runMu   sync.Mutex
	running map[string]*active // by script ID
	wg      sync.WaitGroup
}

type active struct {
	Run    Run
	cancel context.CancelFunc
	reason string // canceled, timeout
}

// New creates the module. Call go m.Start(ctx) for schedules and triggers.
func New(dir string) *Module {
	return &Module{Dir: dir, running: map[string]*active{}}
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) file() string              { return filepath.Join(m.Dir, "scripts.json") }
func (m *Module) dir(id string) string      { return filepath.Join(m.Dir, "scripts", id) }
func (m *Module) bodyFile(id string) string { return filepath.Join(m.dir(id), "script") }
func (m *Module) logFile(id, run string) string {
	return filepath.Join(m.Dir, "scripts", "logs", id, run+".log")
}

func (m *Module) load() (State, error) {
	var st State
	b, err := os.ReadFile(m.file())
	if errors.Is(err, os.ErrNotExist) {
		return State{Scripts: []Script{}}, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("reading %s: %w", m.file(), err)
	}
	if st.Scripts == nil {
		st.Scripts = []Script{}
	}
	return st, nil
}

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

// find matches by ID, then by name (case-insensitive), so the assistant can
// use either.
func find(st State, ref string) int {
	if i := slices.IndexFunc(st.Scripts, func(s Script) bool { return s.ID == ref }); i >= 0 {
		return i
	}
	return slices.IndexFunc(st.Scripts, func(s Script) bool { return strings.EqualFold(s.Name, ref) })
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// ---------- views ----------

// View is a script as the list shows it.
type View struct {
	Script
	ScheduleText string    `json:"scheduleText"`
	Next         time.Time `json:"next,omitzero"`
	Running      *Run      `json:"running,omitempty"`
}

// Detail is one script with its body.
type Detail struct {
	View
	Body string `json:"body"`
}

func (m *Module) view(s Script) View {
	v := View{Script: s, ScheduleText: DescribeSchedule(s.Schedule)}
	if v.Runs == nil {
		v.Runs = []Run{}
	}
	if !s.Paused {
		v.Next = NextRun(s.Schedule, m.now())
	}
	m.runMu.Lock()
	if a := m.running[s.ID]; a != nil {
		r := a.Run
		v.Running = &r
	}
	m.runMu.Unlock()
	return v
}

// List returns every script, sorted by name.
func (m *Module) List() ([]View, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res := []View{}
	for _, s := range st.Scripts {
		res = append(res, m.view(s))
	}
	slices.SortFunc(res, func(a, b View) int { return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)) })
	return res, nil
}

// Get returns one script with its body.
func (m *Module) Get(ref string) (Detail, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return Detail{}, err
	}
	i := find(st, ref)
	if i < 0 {
		return Detail{}, ErrNotFound
	}
	b, err := os.ReadFile(m.bodyFile(st.Scripts[i].ID))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return Detail{}, err
	}
	return Detail{View: m.view(st.Scripts[i]), Body: string(b)}, nil
}

// Input is what a user sends to create or edit a script. A nil Body keeps
// the current body (or uses DefaultBody for a new script).
type Input struct {
	Name        string  `json:"name"`
	Description string  `json:"description"`
	Schedule    string  `json:"schedule"`
	Paused      bool    `json:"paused"`
	Timeout     int     `json:"timeout"`
	Body        *string `json:"body"`
}

// Save creates a script (ref "") or replaces one's settings and body.
func (m *Module) Save(ref string, in Input) (Detail, error) {
	s := Script{Name: in.Name, Description: in.Description, Schedule: in.Schedule, Paused: in.Paused, Timeout: in.Timeout}
	if err := s.Validate(); err != nil {
		return Detail{}, err
	}
	if in.Body != nil {
		if err := ValidateBody(*in.Body); err != nil {
			return Detail{}, err
		}
	}
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return Detail{}, err
	}
	i := -1
	if ref != "" {
		if i = find(st, ref); i < 0 {
			m.mu.Unlock()
			return Detail{}, ErrNotFound
		}
	}
	for j, o := range st.Scripts {
		if j != i && strings.EqualFold(o.Name, s.Name) {
			m.mu.Unlock()
			return Detail{}, fmt.Errorf("a script named %q already exists", o.Name)
		}
	}
	if i < 0 {
		s.ID, s.Created = newID(), m.now().UTC()
		if in.Body == nil {
			b := DefaultBody
			in.Body = &b
		}
		st.Scripts = append(st.Scripts, s)
		i = len(st.Scripts) - 1
	} else {
		o := st.Scripts[i]
		s.ID, s.Created, s.Runs = o.ID, o.Created, o.Runs
		st.Scripts[i] = s
	}
	if in.Body != nil {
		if err := writeBody(m.bodyFile(s.ID), *in.Body); err != nil {
			m.mu.Unlock()
			return Detail{}, err
		}
	}
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return Detail{}, err
	}
	return m.Get(s.ID)
}

func writeBody(path, body string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body = strings.ReplaceAll(body, "\r\n", "\n") // pasted from Windows
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(body), 0o700); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// SetPaused pauses or resumes a script's schedule.
func (m *Module) SetPaused(ref string, paused bool) error {
	return m.update(ref, func(s *Script) { s.Paused = paused })
}

func (m *Module) update(ref string, f func(s *Script)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := find(st, ref)
	if i < 0 {
		return ErrNotFound
	}
	f(&st.Scripts[i])
	return m.save(st)
}

// Delete removes a script, its body and its logs. A running script is
// stopped first.
func (m *Module) Delete(ref string) error {
	m.mu.Lock()
	st, err := m.load()
	if err != nil {
		m.mu.Unlock()
		return err
	}
	i := find(st, ref)
	if i < 0 {
		m.mu.Unlock()
		return ErrNotFound
	}
	id := st.Scripts[i].ID
	st.Scripts = slices.Delete(st.Scripts, i, i+1)
	err = m.save(st)
	m.mu.Unlock()
	if err != nil {
		return err
	}
	m.runMu.Lock()
	if a := m.running[id]; a != nil {
		a.reason = "canceled"
		a.cancel()
	}
	m.runMu.Unlock()
	_ = os.RemoveAll(filepath.Join(m.Dir, "scripts", "logs", id))
	return os.RemoveAll(m.dir(id))
}

// ---------- running ----------

// RunNow starts a script in the background and returns the run's ID.
func (m *Module) RunNow(ref, trigger string) (string, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return "", err
	}
	i := find(st, ref)
	if i < 0 {
		return "", ErrNotFound
	}
	s := st.Scripts[i]
	m.runMu.Lock()
	if m.running[s.ID] != nil {
		m.runMu.Unlock()
		return "", ErrBusy
	}
	ctx, cancel := context.WithCancel(context.Background())
	if s.Timeout > 0 {
		ctx, cancel = context.WithTimeout(context.Background(), time.Duration(s.Timeout)*time.Minute)
	}
	a := &active{Run: Run{ID: m.now().UTC().Format("20060102-150405") + "-" + newID()[:4], Trigger: trigger, Start: m.now().UTC()}, cancel: cancel}
	m.running[s.ID] = a
	m.runMu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		defer cancel()
		run := m.exec(ctx, s, a)
		m.runMu.Lock()
		delete(m.running, s.ID)
		m.runMu.Unlock()
		m.record(s.ID, run)
	}()
	return a.Run.ID, nil
}

// Wait blocks until every run started so far has finished (for tests).
func (m *Module) Wait() { m.wg.Wait() }

// Cancel stops a running script.
func (m *Module) Cancel(ref string) error {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return err
	}
	i := find(st, ref)
	if i < 0 {
		return ErrNotFound
	}
	m.runMu.Lock()
	defer m.runMu.Unlock()
	a := m.running[st.Scripts[i].ID]
	if a == nil {
		return errors.New("script is not running")
	}
	a.reason = "canceled"
	a.cancel()
	return nil
}

func (m *Module) exec(ctx context.Context, s Script, a *active) Run {
	run := a.Run
	finish := func(status string, code int, err error) Run {
		run.End, run.Status, run.ExitCode = m.now().UTC(), status, code
		if err != nil {
			run.Error = err.Error()
		}
		return run
	}
	if err := os.MkdirAll(filepath.Dir(m.logFile(s.ID, run.ID)), 0o700); err != nil {
		return finish("failed", -1, err)
	}
	// The script writes straight to the log file (no pipe), so a run ends when
	// the script exits even if it leaves a background process behind.
	f, err := os.OpenFile(m.logFile(s.ID, run.ID), os.O_CREATE|os.O_WRONLY|os.O_TRUNC|os.O_APPEND, 0o600)
	if err != nil {
		return finish("failed", -1, err)
	}
	defer f.Close()
	limit := m.MaxLogBytes
	if limit <= 0 {
		limit = 20 << 20
	}
	out := f

	body := m.bodyFile(s.ID)
	head := make([]byte, 2)
	if bf, err := os.Open(body); err == nil {
		_, _ = io.ReadFull(bf, head)
		bf.Close()
	} else {
		return finish("failed", -1, fmt.Errorf("reading the script: %w", err))
	}
	var cmd *exec.Cmd
	if string(head) == "#!" {
		_ = os.Chmod(body, 0o700)
		cmd = exec.CommandContext(ctx, body)
	} else {
		shell := m.Shell
		if shell == "" {
			shell = "/bin/bash"
		}
		cmd = exec.CommandContext(ctx, shell, body)
	}
	cmd.Dir = m.dir(s.ID)
	cmd.Env = append(os.Environ(), "PROCYON_SCRIPT_NAME="+s.Name, "PROCYON_SCRIPT_ID="+s.ID, "PROCYON_TRIGGER="+run.Trigger)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.WaitDelay = 5 * time.Second
	setProcessGroup(cmd)
	if err = cmd.Start(); err == nil {
		stopWatch := m.watchSize(f, limit, a)
		err = cmd.Wait()
		stopWatch()
	}

	m.runMu.Lock()
	reason := a.reason
	m.runMu.Unlock()
	if reason == "" && errors.Is(ctx.Err(), context.DeadlineExceeded) {
		reason = "timeout"
	}
	code := 0
	var ee *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &ee):
		code = ee.ExitCode()
		err = nil
	default:
		code = -1
	}
	switch {
	case reason == "canceled":
		fmt.Fprintf(out, "\n[Procyon] Stopped by the user.\n")
		return finish("canceled", code, nil)
	case reason == "limit":
		fmt.Fprintf(out, "\n[Procyon] Stopped: the output passed %d MB.\n", limit>>20)
		return finish("failed", code, fmt.Errorf("output limit reached"))
	case reason == "timeout":
		fmt.Fprintf(out, "\n[Procyon] Stopped after the %d minute timeout.\n", s.Timeout)
		return finish("timeout", code, nil)
	case err != nil:
		return finish("failed", code, err)
	case code != 0:
		return finish("failed", code, nil)
	}
	return finish("ok", 0, nil)
}

// record saves a finished run and deletes the logs of runs past keepRuns.
func (m *Module) record(id string, run Run) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return
	}
	i := find(st, id)
	if i < 0 || st.Scripts[i].ID != id {
		return // deleted while running
	}
	s := &st.Scripts[i]
	s.Runs = append([]Run{run}, s.Runs...)
	for len(s.Runs) > keepRuns {
		old := s.Runs[len(s.Runs)-1]
		_ = os.Remove(m.logFile(id, old.ID))
		s.Runs = s.Runs[:len(s.Runs)-1]
	}
	_ = m.save(st)
}

// watchSize stops the run when its log grows past limit bytes.
func (m *Module) watchSize(f *os.File, limit int64, a *active) (stop func()) {
	done := make(chan struct{})
	go func() {
		t := time.NewTicker(sizeCheck)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				if fi, err := f.Stat(); err == nil && fi.Size() > limit {
					m.runMu.Lock()
					if a.reason == "" {
						a.reason = "limit"
					}
					m.runMu.Unlock()
					a.cancel()
					return
				}
			}
		}
	}()
	return func() { close(done) }
}

// sizeCheck is how often a run's output size is checked.
var sizeCheck = time.Second

// Output is a piece of a run's log, for live output.
type Output struct {
	Run     string `json:"run"`
	Running bool   `json:"running"`
	Text    string `json:"text"`
	Offset  int64  `json:"offset"` // pass this back to get what comes next
	Result  *Run   `json:"result,omitempty"`
}

// ReadOutput returns a run's log from offset (at most max bytes). An empty
// runID means the current run, or else the latest one.
func (m *Module) ReadOutput(ref, runID string, offset, max int64) (Output, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Output{}, err
	}
	i := find(st, ref)
	if i < 0 {
		return Output{}, ErrNotFound
	}
	s := st.Scripts[i]
	out := Output{Run: runID}
	m.runMu.Lock()
	if a := m.running[s.ID]; a != nil && (runID == "" || runID == a.Run.ID) {
		out.Run, out.Running = a.Run.ID, true
	}
	m.runMu.Unlock()
	if !out.Running {
		for _, r := range s.Runs {
			if runID == "" || r.ID == runID {
				r := r
				out.Run, out.Result = r.ID, &r
				break
			}
		}
	}
	if out.Run == "" {
		return out, nil // never ran
	}
	if !out.Running && out.Result == nil {
		return Output{}, fmt.Errorf("run %s: %w", runID, ErrNotFound)
	}
	f, err := os.Open(m.logFile(s.ID, out.Run))
	if errors.Is(err, os.ErrNotExist) {
		out.Offset = offset
		return out, nil
	}
	if err != nil {
		return Output{}, err
	}
	defer f.Close()
	if offset < 0 {
		offset = 0
	}
	if fi, err := f.Stat(); err == nil && offset > fi.Size() {
		offset = fi.Size()
	}
	buf := make([]byte, max)
	n, _ := f.ReadAt(buf, offset)
	out.Text, out.Offset = strings.ToValidUTF8(string(buf[:n]), "�"), offset+int64(n)
	return out, nil
}

// Tail returns the last max bytes of a run's log (current or latest run when
// runID is empty).
func (m *Module) Tail(ref, runID string, max int64) (Output, error) {
	o, err := m.ReadOutput(ref, runID, 0, 0)
	if err != nil || o.Run == "" {
		return o, err
	}
	id := ref
	m.mu.Lock()
	if st, err := m.load(); err == nil {
		if i := find(st, ref); i >= 0 {
			id = st.Scripts[i].ID
		}
	}
	m.mu.Unlock()
	var start int64
	if fi, err := os.Stat(m.logFile(id, o.Run)); err == nil && fi.Size() > max {
		start = fi.Size() - max
	}
	return m.ReadOutput(ref, o.Run, start, max)
}
