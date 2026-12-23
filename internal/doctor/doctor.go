// Package doctor is Procyon Doctor: one page of health checks across the
// server (Docker, apps, ports, disks, the pool, backups, DNS, the internet,
// time, services, certificates, the UPS and updates). Each problem says what
// is wrong, links to the page that deals with it, and may offer a Fix. The
// web UI's Diagnose button hands a problem to the AI assistant.
//
// The module doesn't import the feature modules it checks. main.go wires
// each source as a function, so a missing source just skips its checks and
// tests can use fakes.
package doctor

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"sort"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Statuses, from best to worst. Skip means the check couldn't run.
const (
	OK   = "ok"
	Info = "info"
	Skip = "skip"
	Warn = "warn"
	Fail = "fail"
)

var severity = map[string]int{OK: 0, Info: 1, Skip: 2, Warn: 3, Fail: 4}

// Groups, in the order the page shows them.
var Groups = []string{"System", "Docker", "Apps", "Storage", "Network", "Backups", "Power"}

// Result is the outcome of one check.
type Result struct {
	// ID is stable across runs: "disk-space:/", "app:plex".
	ID      string   `json:"id"`
	Group   string   `json:"group"`
	Title   string   `json:"title"`
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details,omitempty"`
	// Link is the page that deals with this, such as "#/storage".
	Link string `json:"link,omitempty"`
	Fix  *Fix   `json:"fix,omitempty"`
	// Dismissed is set when the user snoozed or ignored this finding.
	Dismissed *Dismissal `json:"dismissed,omitempty"`
}

// Fix is an action Procyon can take to fix a problem. The server only runs a
// fix that the latest report offers, with exactly this action and target.
type Fix struct {
	Action string `json:"action"`
	Target string `json:"target,omitempty"`
	Label  string `json:"label"`
	// Confirm is the question the UI asks before running it.
	Confirm string `json:"confirm"`
}

// Report is one run of every check.
type Report struct {
	Time     time.Time `json:"time"`
	Duration float64   `json:"duration"` // seconds
	Results  []Result  `json:"results"`
	// Counts counts results by status. Snoozed and ignored findings count
	// under "dismissed" instead of warn or fail.
	Counts map[string]int `json:"counts"`
	// Dismissals are every snoozed and ignored finding, including ones whose
	// check passes now.
	Dismissals []Dismissal `json:"dismissals"`
}

// Problems returns the results that need attention (warn and fail, not
// snoozed or ignored), worst first.
func (r *Report) Problems() []Result {
	var res []Result
	for _, x := range r.Results {
		if (x.Status == Warn || x.Status == Fail) && x.Dismissed == nil {
			res = append(res, x)
		}
	}
	sort.SliceStable(res, func(i, j int) bool { return severity[res[i].Status] > severity[res[j].Status] })
	return res
}

// find returns the result with this ID.
func (r *Report) find(id string) (Result, bool) {
	for _, x := range r.Results {
		if x.ID == id {
			return x, true
		}
	}
	return Result{}, false
}

// Filesystem is one mounted filesystem's usage.
type Filesystem struct {
	Path               string
	Total, Used, Avail uint64
}

// DiskHealth is one physical disk's S.M.A.R.T. summary.
type DiskHealth struct {
	Name, Model string
	Kind        string // hdd, ssd, nvme, usb
	Status      string // ok, warning, failing, standby, unknown
	Temp        int
	Warnings    []string
	Error       string
}

// PoolHealth is the storage pool's state.
type PoolHealth struct {
	Configured bool // has data disks
	Mounted    bool
	Path       string
	Parity     bool // has parity disks
	// LastSync is the last parity sync, nil if there never was one.
	LastSync *Run
	Running  bool // a sync, scrub, move or rebuild is running now
	// Missing are pool disks that aren't connected or mounted (disk2).
	Missing []string
	// Rebuild is the disk whose rebuild hasn't finished, if any, and
	// RebuildNote why the last attempt stopped.
	Rebuild     string
	RebuildNote string
}

// Run is one finished job (parity sync, backup).
type Run struct {
	Time    time.Time
	OK      bool
	Status  string // backups: ok, warning, failed, canceled
	Summary string
}

// BackupHealth is the state of scheduled backups.
type BackupHealth struct {
	Restic bool
	Jobs   []BackupJob
}

// BackupJob is one backup job.
type BackupJob struct {
	ID, Name  string
	Paused    bool
	Scheduled bool
	Running   bool
	Last      *Run
}

// Cert is one reverse proxy hostname's certificate.
type Cert struct {
	Host     string
	State    string // ok, pending, error, or "" for none yet
	Error    string
	NotAfter time.Time
	Managed  bool // Procyon gets and renews it (not a plain HTTP route)
}

// Listener is a port Procyon itself listens on.
type Listener struct {
	Addr  string
	OK    bool
	Error string
}

// Unit is a failed systemd service.
type Unit struct{ Name, Description string }

// UPSHealth is the UPS state.
type UPSHealth struct {
	Configured bool
	Error      string
	OnBattery  bool
	Summary    string
}

// Module serves /api/doctor/ and runs the checks.
type Module struct {
	// Sources. Each is optional: nil skips its checks.
	Docker       func() error
	DockerRoot   func(ctx context.Context) string
	Apps         func(ctx context.Context) ([]apps.Status, error)
	AppAction    func(ctx context.Context, name, action string) (string, error)
	Filesystems  func() []Filesystem
	Memory       func() (used, total uint64, ok bool)
	Disks        func(ctx context.Context) ([]DiskHealth, error)
	Pool         func(ctx context.Context) (*PoolHealth, error)
	ParitySync   func() error
	Backups      func(ctx context.Context) (BackupHealth, error)
	RunBackup    func(id string) error
	Certs        func(ctx context.Context) []Cert
	RenewCert    func(ctx context.Context, host string) error
	Listeners    func() []Listener
	FailedUnits  func(ctx context.Context) ([]Unit, error)
	UPS          func() UPSHealth
	Update       func(ctx context.Context) (latest string, available bool, err error)
	ListenPorts  func() (map[int]bool, error) // TCP ports something listens on
	Resolve      func(ctx context.Context, host string) error
	Reach        func(ctx context.Context, url string) error
	Nameservers  func() []string
	TimeSynced   func(ctx context.Context) (synced, known bool)
	Notify       func(level, subject, text string) // events for Monitoring
	Exec         func(ctx context.Context, name string, args ...string) ([]byte, error)
	Now          func() time.Time
	CheckTimeout time.Duration
	// Dir is the state folder, for doctor-dismissed.json. Empty turns off
	// snoozing and ignoring.
	Dir string

	// AppDataOwners lists app data folders root owns while their container
	// runs as another user, FixAppDataOwner fixes one, and AppDataSplit
	// lists app data folders other than the current one that apps use
	// (internal/appdata).
	AppDataOwners   func(ctx context.Context) ([]OwnerProblem, error)
	FixAppDataOwner func(ctx context.Context, path string) (string, error)
	AppDataSplit    func(ctx context.Context) (others []string, current string)

	mu        sync.Mutex
	dismissMu sync.Mutex
	last      *Report
	running   chan struct{} // closed when the running check ends
	fixMu     sync.Mutex
}

// ExecRunner runs a command and returns its combined output.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).CombinedOutput()
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

// checker is one family of checks.
type checker func(ctx context.Context) []Result

func (m *Module) checkers() []checker {
	return []checker{
		m.checkDocker, m.checkApps, m.checkPorts, m.checkDiskSpace, m.checkSmart, m.checkPool,
		m.checkBackups, m.checkDNS, m.checkInternet, m.checkTime, m.checkMemory, m.checkUnits,
		m.checkCerts, m.checkUPS, m.checkUpdate, m.checkAppData,
	}
}

// Run runs every check now, or waits for a run already going, and returns
// the report.
func (m *Module) Run(ctx context.Context) (*Report, error) {
	m.mu.Lock()
	if ch := m.running; ch != nil {
		m.mu.Unlock()
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		m.mu.Lock()
		last := m.last
		m.mu.Unlock()
		if last == nil {
			return nil, errors.New("the checks did not finish")
		}
		return m.view(last), nil
	}
	ch := make(chan struct{})
	m.running = ch
	prev := m.last
	m.mu.Unlock()

	// The run outlives the request that started it, so others can wait on it.
	rep := m.runAll(context.WithoutCancel(ctx))

	m.mu.Lock()
	m.last, m.running = rep, nil
	m.mu.Unlock()
	close(ch)
	m.notifyChanges(prev, rep)
	m.pruneDismissals(rep)
	return m.view(rep), nil
}

// Last returns the latest report with the current snoozes and ignores
// applied, or nil before the first run.
func (m *Module) Last() *Report {
	m.mu.Lock()
	last := m.last
	m.mu.Unlock()
	return m.view(last)
}

func (m *Module) runAll(ctx context.Context) *Report {
	start := m.now()
	timeout := m.CheckTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	cs := m.checkers()
	out := make([][]Result, len(cs))
	var wg sync.WaitGroup
	for i, c := range cs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			cctx, cancel := context.WithTimeout(ctx, timeout)
			defer cancel()
			done := make(chan []Result, 1)
			go func() {
				defer func() {
					if p := recover(); p != nil {
						done <- []Result{{ID: fmt.Sprintf("check-%d", i), Group: "System", Title: "Check crashed", Status: Skip, Summary: fmt.Sprint(p)}}
					}
				}()
				done <- c(cctx)
			}()
			select {
			case out[i] = <-done:
			case <-cctx.Done():
				out[i] = []Result{{ID: fmt.Sprintf("check-%d", i), Group: "System", Title: "Check timed out", Status: Skip,
					Summary: fmt.Sprintf("A check took longer than %s and was skipped.", timeout)}}
			}
		}()
	}
	wg.Wait()
	rep := &Report{Time: start.UTC(), Counts: map[string]int{OK: 0, Info: 0, Skip: 0, Warn: 0, Fail: 0}, Results: []Result{}}
	for _, rs := range out {
		rep.Results = append(rep.Results, rs...)
	}
	order := map[string]int{}
	for i, g := range Groups {
		order[g] = i
	}
	sort.SliceStable(rep.Results, func(i, j int) bool { return order[rep.Results[i].Group] < order[rep.Results[j].Group] })
	fx := m.fixes()
	for i, r := range rep.Results {
		if r.Fix != nil && fx[r.Fix.Action] == nil {
			rep.Results[i].Fix = nil // not wired on this server
		}
		rep.Counts[r.Status]++
	}
	rep.Duration = m.now().Sub(start).Seconds()
	return rep
}

// notifyChanges logs an event for each problem that is new or got worse,
// and for each failure that cleared. Snoozed and ignored findings are left
// out (a dismissed one that gets worse is no longer covered, so it's logged).
func (m *Module) notifyChanges(prev, cur *Report) {
	if m.Notify == nil {
		return
	}
	m.dismissMu.Lock()
	ds := m.loadDismissals()
	m.dismissMu.Unlock()
	now := m.now()
	hidden := func(r Result) bool {
		d, ok := ds[r.ID]
		return ok && d.covers(r.Status, now)
	}
	for _, r := range cur.Results {
		if (r.Status != Warn && r.Status != Fail) || hidden(r) {
			continue
		}
		if prev != nil {
			if p, ok := prev.find(r.ID); ok && severity[p.Status] >= severity[r.Status] {
				continue
			}
		}
		level := "warn"
		if r.Status == Fail {
			level = "err"
		}
		m.Notify(level, r.Title, "Doctor: "+r.Summary)
	}
	if prev == nil {
		return
	}
	for _, p := range prev.Results {
		if p.Status != Fail || hidden(p) {
			continue
		}
		if r, ok := cur.find(p.ID); !ok || r.Status == OK {
			m.Notify("info", p.Title, "Doctor: fixed. "+p.Summary)
		}
	}
}

// Loop runs the checks a few minutes after start and then every interval.
func (m *Module) Loop(ctx context.Context, first, interval time.Duration) {
	t := time.NewTimer(first)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_, _ = m.Run(ctx)
			t.Reset(interval)
		}
	}
}

// ErrNotOffered is returned for a fix the latest report doesn't offer.
var ErrNotOffered = errors.New("that fix isn't offered right now; run the checks again")

// ApplyFix runs a fix that the latest report offers for check id, then runs
// the checks again. It returns the fix's output and the new report.
func (m *Module) ApplyFix(ctx context.Context, id, action, target string) (string, *Report, error) {
	m.fixMu.Lock()
	defer m.fixMu.Unlock()
	last := m.Last()
	if last == nil {
		return "", nil, ErrNotOffered
	}
	r, ok := last.find(id)
	if !ok || r.Fix == nil || r.Fix.Action != action || r.Fix.Target != target || r.Status == OK {
		return "", nil, ErrNotOffered
	}
	fn, ok := m.fixes()[action]
	if !ok {
		return "", nil, ErrNotOffered
	}
	fctx, cancel := context.WithTimeout(ctx, 3*time.Minute)
	out, err := fn(fctx, target)
	cancel()
	if m.Notify != nil {
		if err != nil {
			m.Notify("warn", r.Title, fmt.Sprintf("Doctor: %s failed: %v", r.Fix.Label, err))
		} else {
			m.Notify("info", r.Title, "Doctor: ran "+r.Fix.Label)
		}
	}
	if err != nil {
		return trim(out), nil, err
	}
	rep, rerr := m.Run(ctx)
	return trim(out), rep, rerr
}

// trim keeps the last 4 KB of command output.
func trim(s string) string {
	const max = 4096
	if len(s) > max {
		return "…" + s[len(s)-max:]
	}
	return s
}
