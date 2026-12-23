package doctor

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

var now = time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC)

type execCall struct {
	name string
	args []string
}

// fake returns a module where every source reports a healthy server, and
// records the commands it runs.
func fake() (*Module, *[]execCall) {
	var mu sync.Mutex
	calls := &[]execCall{}
	m := &Module{
		Now:        func() time.Time { return now },
		Docker:     func() error { return nil },
		DockerRoot: func(context.Context) string { return "/var/lib/docker" },
		Apps: func(context.Context) ([]apps.Status, error) {
			return []apps.Status{{App: apps.App{Name: "plex", Ports: []apps.Port{{Host: 32400, Container: 32400}}}, State: "running"}}, nil
		},
		AppAction: func(context.Context, string, string) (string, error) { return "started", nil },
		Filesystems: func() []Filesystem {
			return []Filesystem{{Path: "/", Total: 100 << 30, Used: 40 << 30, Avail: 60 << 30}}
		},
		Memory: func() (uint64, uint64, bool) { return 2 << 30, 8 << 30, true },
		Disks: func(context.Context) ([]DiskHealth, error) {
			return []DiskHealth{{Name: "sda", Kind: "hdd", Status: "ok", Temp: 35}}, nil
		},
		Pool: func(context.Context) (*PoolHealth, error) { return nil, nil },
		Backups: func(context.Context) (BackupHealth, error) {
			return BackupHealth{Restic: true, Jobs: []BackupJob{{ID: "j1", Name: "Apps", Scheduled: true, Last: &Run{Time: now.Add(-time.Hour), OK: true, Status: "ok"}}}}, nil
		},
		RunBackup:   func(string) error { return nil },
		Resolve:     func(context.Context, string) error { return nil },
		Reach:       func(context.Context, string) error { return nil },
		TimeSynced:  func(context.Context) (bool, bool) { return true, true },
		FailedUnits: func(context.Context) ([]Unit, error) { return nil, nil },
		ListenPorts: func() (map[int]bool, error) { return map[int]bool{32400: true}, nil },
		Exec: func(_ context.Context, name string, args ...string) ([]byte, error) {
			mu.Lock()
			*calls = append(*calls, execCall{name, args})
			mu.Unlock()
			return []byte("ok"), nil
		},
	}
	return m, calls
}

func run(t *testing.T, m *Module) *Report {
	t.Helper()
	rep, err := m.Run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func status(t *testing.T, rep *Report, id string) Result {
	t.Helper()
	r, ok := rep.find(id)
	if !ok {
		var ids []string
		for _, x := range rep.Results {
			ids = append(ids, x.ID+"="+x.Status)
		}
		t.Fatalf("no result %q in %v", id, ids)
	}
	return r
}

func TestHealthyServer(t *testing.T) {
	m, _ := fake()
	rep := run(t, m)
	if p := rep.Problems(); len(p) != 0 {
		t.Fatalf("problems on a healthy server: %+v", p)
	}
	for _, id := range []string{"docker", "apps", "ports", "disk-space", "smart", "backups", "dns", "internet", "time", "memory", "units"} {
		if r := status(t, rep, id); r.Status != OK {
			t.Errorf("%s = %s (%s)", id, r.Status, r.Summary)
		}
	}
	if rep.Counts[OK] != len(rep.Results) {
		t.Errorf("counts %v for %d results", rep.Counts, len(rep.Results))
	}
	// Groups come in page order.
	if rep.Results[0].Group != "System" {
		t.Errorf("first group %q", rep.Results[0].Group)
	}
}

func TestProblems(t *testing.T) {
	m, _ := fake()
	m.Apps = func(context.Context) ([]apps.Status, error) {
		return []apps.Status{
			{App: apps.App{Name: "crashy"}, State: "exited", Status: "Exited (1) 2 hours ago"},
			{App: apps.App{Name: "stopped"}, State: "exited", Status: "Exited (0) 2 hours ago"},
			{App: apps.App{Name: "loop"}, State: "restarting"},
			{App: apps.App{Name: "a", Ports: []apps.Port{{Host: 8080}}}, State: "running"},
			{App: apps.App{Name: "b", Ports: []apps.Port{{Host: 8080, Protocol: "tcp"}}}, State: "running"},
			{App: apps.App{Name: "c", Ports: []apps.Port{{Host: 9000}}}, State: "exited", Status: "Exited (0)"},
		}, nil
	}
	m.ListenPorts = func() (map[int]bool, error) { return map[int]bool{8080: true, 9000: true}, nil }
	m.Filesystems = func() []Filesystem {
		return []Filesystem{{Path: "/", Total: 100, Used: 96, Avail: 4}, {Path: "/mnt/disk1", Total: 100, Used: 88, Avail: 12}}
	}
	m.Disks = func(context.Context) ([]DiskHealth, error) {
		return []DiskHealth{{Name: "sda", Status: "failing"}, {Name: "nvme0n1", Kind: "nvme", Status: "ok", Temp: 75}, {Name: "sdb", Kind: "hdd", Status: "ok", Temp: 40}}, nil
	}
	m.Pool = func(context.Context) (*PoolHealth, error) {
		return &PoolHealth{Configured: true, Mounted: false, Path: "/mnt/user", Parity: true, LastSync: &Run{Time: now.Add(-20 * 24 * time.Hour), OK: true}}, nil
	}
	m.ParitySync = func() error { return nil }
	m.Backups = func(context.Context) (BackupHealth, error) {
		return BackupHealth{Restic: true, Jobs: []BackupJob{{ID: "j1", Name: "Apps", Scheduled: true, Last: &Run{Time: now.Add(-time.Hour), Status: "failed", Summary: "repository locked"}}}}, nil
	}
	m.Resolve = func(context.Context, string) error { return errors.New("no such host") }
	m.Nameservers = func() []string { return []string{"10.0.0.1"} }
	m.Reach = func(context.Context, string) error { return errors.New("dial tcp: timeout") }
	m.TimeSynced = func(context.Context) (bool, bool) { return false, true }
	m.Memory = func() (uint64, uint64, bool) { return 98, 100, true }
	m.FailedUnits = func(context.Context) ([]Unit, error) {
		return []Unit{{Name: "smbd.service", Description: "Samba"}, {Name: "-bad; rm", Description: "weird"}}, nil
	}
	m.Certs = func(context.Context) []Cert {
		return []Cert{
			{Host: "a.example.com", Managed: true, State: "error", Error: "rate limited", NotAfter: now.Add(30 * 24 * time.Hour)},
			{Host: "b.example.com", Managed: true, State: "ok", NotAfter: now.Add(5 * 24 * time.Hour)},
			{Host: "c.example.com", Managed: true, NotAfter: now.Add(-time.Hour)},
			{Host: "plain.lan", Managed: false},
		}
	}
	m.RenewCert = func(context.Context, string) error { return nil }
	m.Listeners = func() []Listener {
		return []Listener{{Addr: ":443", Error: "address already in use"}, {Addr: ":80", OK: true}}
	}
	m.UPS = func() UPSHealth { return UPSHealth{Configured: true, Error: "can't reach 10.0.0.5:3493"} }
	m.Update = func(context.Context) (string, bool, error) { return "v0.3.0", true, nil }

	rep := run(t, m)
	want := map[string]string{
		"app:crashy": Fail, "app:stopped": Info, "app:loop": Fail, "app:c": Info,
		"port:8080/tcp": Fail, "port-taken:c:9000": Fail, "listener::443": Fail,
		"disk-space:/": Fail, "disk-space:/mnt/disk1": Warn,
		"smart:sda": Fail, "smart:nvme0n1": Warn,
		"pool": Fail, "parity": Warn, "backup:j1": Fail,
		"dns": Fail, "internet": Fail, "time": Warn, "memory": Fail,
		"unit:smbd.service": Fail, "unit:-bad; rm": Fail,
		"cert:a.example.com": Warn, "cert:b.example.com": Warn, "cert:c.example.com": Fail,
		"ups": Fail, "update": Info,
	}
	for id, st := range want {
		if r := status(t, rep, id); r.Status != st {
			t.Errorf("%s = %s, want %s (%s)", id, r.Status, st, r.Summary)
		}
	}
	if _, ok := rep.find("smart:sdb"); ok {
		t.Error("healthy disk sdb reported")
	}
	if _, ok := rep.find("cert:plain.lan"); ok {
		t.Error("plain HTTP route reported")
	}
	// Fixes offered.
	fixes := map[string]string{"app:crashy": "app_start", "disk-space:/": "docker_prune", "parity": "parity_sync", "backup:j1": "backup_run",
		"time": "ntp_on", "unit:smbd.service": "unit_restart", "cert:a.example.com": "cert_renew"}
	for id, action := range fixes {
		if r := status(t, rep, id); r.Fix == nil || r.Fix.Action != action {
			t.Errorf("%s fix = %+v, want %s", id, r.Fix, action)
		}
	}
	if r := status(t, rep, "disk-space:/mnt/disk1"); r.Fix != nil {
		t.Error("prune offered on a disk without Docker")
	}
	if r := status(t, rep, "unit:-bad; rm"); r.Fix != nil {
		t.Error("restart offered for a bad unit name")
	}
	if r := status(t, rep, "app:loop"); r.Fix != nil {
		t.Error("start offered for a restarting app")
	}
	// Worst first.
	if p := rep.Problems(); p[0].Status != Fail || p[len(p)-1].Status != Warn {
		t.Errorf("problems not sorted: first %s last %s", p[0].Status, p[len(p)-1].Status)
	}
}

func TestNoBackupsAndDockerDown(t *testing.T) {
	m, _ := fake()
	m.Docker = func() error { return errors.New("Cannot connect to the Docker daemon") }
	m.Backups = func(context.Context) (BackupHealth, error) { return BackupHealth{Restic: false}, nil }
	rep := run(t, m)
	if r := status(t, rep, "docker"); r.Status != Fail || r.Fix == nil || r.Fix.Action != "docker_restart" {
		t.Errorf("docker = %+v", r)
	}
	if r := status(t, rep, "apps"); r.Status != Skip {
		t.Errorf("apps = %s", r.Status)
	}
	if r := status(t, rep, "backups"); r.Status != Warn {
		t.Errorf("backups = %s", r.Status)
	}
}

func TestUnwiredFixIsDropped(t *testing.T) {
	m, _ := fake()
	m.AppAction = nil
	m.Apps = func(context.Context) ([]apps.Status, error) {
		return []apps.Status{{App: apps.App{Name: "x"}, State: "exited", Status: "Exited (2)"}}, nil
	}
	if r := status(t, run(t, m), "app:x"); r.Fix != nil {
		t.Errorf("fix offered without AppAction: %+v", r.Fix)
	}
}

func TestApplyFix(t *testing.T) {
	m, calls := fake()
	ctx := context.Background()
	if _, _, err := m.ApplyFix(ctx, "time", "ntp_on", ""); !errors.Is(err, ErrNotOffered) {
		t.Fatalf("fix before any run: %v", err)
	}
	synced := false
	m.TimeSynced = func(context.Context) (bool, bool) { return synced, true }
	m.FailedUnits = func(context.Context) ([]Unit, error) { return []Unit{{Name: "smbd.service"}}, nil }
	run(t, m)

	// Only what the report offers, exactly.
	for _, c := range [][3]string{
		{"time", "docker_prune", ""},                          // another action
		{"unit:smbd.service", "unit_restart", "sshd.service"}, // another target
		{"docker", "docker_restart", ""},                      // check is OK
		{"nope", "ntp_on", ""},                                // unknown check
	} {
		if _, _, err := m.ApplyFix(ctx, c[0], c[1], c[2]); !errors.Is(err, ErrNotOffered) {
			t.Errorf("%v: %v", c, err)
		}
	}
	if len(*calls) != 0 {
		t.Fatalf("commands ran for refused fixes: %v", *calls)
	}

	synced = true
	out, rep, err := m.ApplyFix(ctx, "time", "ntp_on", "")
	if err != nil || out != "ok" {
		t.Fatalf("ntp_on: %q %v", out, err)
	}
	if r := status(t, rep, "time"); r.Status != OK {
		t.Errorf("time after fix = %s", r.Status)
	}
	if _, _, err := m.ApplyFix(ctx, "unit:smbd.service", "unit_restart", "smbd.service"); err != nil {
		t.Fatal(err)
	}
	want := []execCall{{"timedatectl", []string{"set-ntp", "true"}}, {"systemctl", []string{"restart", "--", "smbd.service"}}}
	if len(*calls) != 2 || (*calls)[0].name != want[0].name || strings.Join((*calls)[1].args, " ") != strings.Join(want[1].args, " ") {
		t.Errorf("calls = %v", *calls)
	}
}

func TestNotify(t *testing.T) {
	m, _ := fake()
	var events []string
	m.Notify = func(level, subject, text string) { events = append(events, level+" "+subject) }
	run(t, m)
	if len(events) != 0 {
		t.Fatalf("events on a healthy server: %v", events)
	}
	m.Reach = func(context.Context, string) error { return errors.New("down") }
	run(t, m)
	run(t, m) // still failing: no second event
	m.Reach = func(context.Context, string) error { return nil }
	run(t, m)
	if strings.Join(events, ",") != "err Internet,info Internet" {
		t.Errorf("events = %v", events)
	}
}

func TestTimeout(t *testing.T) {
	m, _ := fake()
	m.CheckTimeout = 50 * time.Millisecond
	m.Resolve = func(ctx context.Context, _ string) error {
		<-ctx.Done()
		time.Sleep(200 * time.Millisecond)
		return ctx.Err()
	}
	start := time.Now()
	rep := run(t, m)
	if time.Since(start) > 150*time.Millisecond {
		t.Errorf("run took %s", time.Since(start))
	}
	if rep.Counts[Skip] != 1 {
		t.Errorf("counts %v", rep.Counts)
	}
}

func TestConcurrentRunsShareOne(t *testing.T) {
	m, _ := fake()
	var mu sync.Mutex
	n := 0
	gate := make(chan struct{})
	m.Resolve = func(context.Context, string) error {
		mu.Lock()
		n++
		mu.Unlock()
		<-gate
		return nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); run(t, m) }()
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	if n != len(dnsHosts) {
		t.Errorf("resolved %d times, want one run (%d)", n, len(dnsHosts))
	}
}

func TestParseProcNet(t *testing.T) {
	s := `  sl  local_address rem_address   st tx_queue rx_queue tr tm->when retrnsmt   uid  timeout inode
   0: 00000000:0050 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 1 1 0000000000000000 100 0 0 10 0
   1: 0100007F:0CEA 00000000:0000 0A 00000000:00000000 00:00000000 00000000     0        0 2 1 0000000000000000 100 0 0 10 0
   2: 0F02000A:0016 0102000A:D2F0 01 00000000:00000000 02:0000A1C5 00000000     0        0 3 4 0000000000000000 20 4 1 10 -1
`
	got := parseProcNet(s)
	if len(got) != 2 || got[0] != 80 || got[1] != 3306 {
		t.Errorf("ports = %v", got)
	}
	dir := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "net"), 0o755)
	os.WriteFile(filepath.Join(dir, "net", "tcp6"), []byte(s), 0o644)
	ports, err := ListenPorts(dir)
	if err != nil || !ports[80] || ports[22] {
		t.Errorf("ListenPorts = %v %v", ports, err)
	}
	if _, err := ListenPorts(filepath.Join(dir, "missing")); err == nil {
		t.Error("no error without /proc/net")
	}
}

func TestNameservers(t *testing.T) {
	p := filepath.Join(t.TempDir(), "resolv.conf")
	os.WriteFile(p, []byte("# comment\nsearch lan\nnameserver 10.0.0.1\nnameserver  1.1.1.1\n"), 0o644)
	if ns := Nameservers(p); strings.Join(ns, ",") != "10.0.0.1,1.1.1.1" {
		t.Errorf("ns = %v", ns)
	}
}

func TestStoppedByUser(t *testing.T) {
	for s, want := range map[string]bool{"Exited (0) 3 hours ago": true, "Exited (137) 1 minute ago": true, "Exited (1) now": false, "Up 2 hours": false} {
		if stoppedByUser(s) != want {
			t.Errorf("%q", s)
		}
	}
}

func TestHTTP(t *testing.T) {
	m, _ := fake()
	m.TimeSynced = func(context.Context) (bool, bool) { return false, true }
	mux := http.NewServeMux()
	m.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })
	do := func(method, path, body string) (int, map[string]json.RawMessage) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		var res map[string]json.RawMessage
		json.Unmarshal(rec.Body.Bytes(), &res)
		return rec.Code, res
	}
	if code, res := do("GET", "/api/doctor?cached=1", ""); code != 200 || string(res["report"]) != "null" {
		t.Fatalf("cached before run: %d %s", code, res["report"])
	}
	if code, res := do("GET", "/api/doctor", ""); code != 200 || !strings.Contains(string(res["report"]), `"id":"time"`) {
		t.Fatalf("get: %d", code)
	}
	if code, _ := do("POST", "/api/doctor/fix", `{"id":"time","action":"docker_restart"}`); code != 409 {
		t.Errorf("bad fix: %d", code)
	}
	if code, res := do("POST", "/api/doctor/fix", `{"id":"time","action":"ntp_on"}`); code != 200 || string(res["output"]) != `"ok"` {
		t.Errorf("fix: %d %s", code, res["error"])
	}
	if code, _ := do("POST", "/api/doctor/fix", strings.Repeat("x", 5000)); code != 400 {
		t.Errorf("big body: %d", code)
	}
	if code, _ := do("POST", "/api/doctor/run", ""); code != 200 {
		t.Errorf("run: %d", code)
	}
}

func TestAITools(t *testing.T) {
	m, calls := fake()
	m.TimeSynced = func(context.Context) (bool, bool) { return false, true }
	tools := map[string]func(context.Context, json.RawMessage) (any, error){}
	for _, tl := range m.AITools() {
		tools[tl.Name] = tl.Run
		if tl.Name == "doctor_fix" && !tl.Confirm {
			t.Error("doctor_fix must ask the user")
		}
		if tl.Name == "doctor_dismiss" && !tl.Confirm {
			t.Error("doctor_dismiss must ask the user")
		}
		if tl.Name == "doctor_check" && tl.Confirm {
			t.Error("doctor_check is read-only")
		}
	}
	res, err := tools["doctor_check"](context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(res)
	if !strings.Contains(string(b), `"ntp_on"`) || strings.Contains(string(b), `"id":"docker"`) {
		t.Errorf("doctor_check = %s", b)
	}
	if _, err := tools["doctor_fix"](context.Background(), json.RawMessage(`{"id":"time","action":"unit_restart","target":"ssh.service"}`)); !errors.Is(err, ErrNotOffered) {
		t.Errorf("unoffered fix: %v", err)
	}
	if _, err := tools["doctor_fix"](context.Background(), json.RawMessage(`{"id":"time","action":"ntp_on"}`)); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Errorf("calls = %v", *calls)
	}
	m.Dir = t.TempDir()
	m.TimeSynced = func(context.Context) (bool, bool) { return false, true }
	run(t, m)
	if _, err := tools["doctor_dismiss"](context.Background(), json.RawMessage(`{"id":"time","mode":"snooze","hours":0.1}`)); !errors.Is(err, ErrBadSnooze) {
		t.Errorf("short snooze: %v", err)
	}
	if _, err := tools["doctor_dismiss"](context.Background(), json.RawMessage(`{"id":"time","mode":"ignore"}`)); err != nil {
		t.Fatal(err)
	}
	res, _ = tools["doctor_check"](context.Background(), nil)
	b, _ = json.Marshal(res)
	if !strings.Contains(string(b), `"dismissed":"ignored"`) {
		t.Errorf("doctor_check after ignore = %s", b)
	}
	if _, err := tools["doctor_dismiss"](context.Background(), json.RawMessage(`{"id":"time","mode":"restore"}`)); err != nil {
		t.Fatal(err)
	}
}

func TestDismiss(t *testing.T) {
	m, _ := fake()
	m.Dir = t.TempDir()
	clock := now
	m.Now = func() time.Time { return clock }
	var events []string
	m.Notify = func(level, subject, text string) { events = append(events, level+" "+subject) }
	mem := uint64(92) // percent: a warning
	m.Memory = func() (uint64, uint64, bool) { return mem, 100, true }
	m.TimeSynced = func(context.Context) (bool, bool) { return false, true }
	run(t, m)
	events = nil

	if _, err := m.Dismiss("docker", 0); !errors.Is(err, ErrNotDismissable) {
		t.Errorf("dismissing a passing check: %v", err)
	}
	if _, err := m.Dismiss("time", time.Minute); !errors.Is(err, ErrBadSnooze) {
		t.Errorf("short snooze: %v", err)
	}
	rep, err := m.Dismiss("time", 0) // ignore
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Dismiss("memory", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	rep = m.Last()
	if rep.Counts[Warn] != 0 || rep.Counts["dismissed"] != 2 || len(rep.Problems()) != 0 || len(rep.Dismissals) != 2 {
		t.Fatalf("counts %v, problems %v, dismissals %v", rep.Counts, rep.Problems(), rep.Dismissals)
	}
	if r := status(t, rep, "time"); r.Dismissed == nil || !r.Dismissed.Ignored() {
		t.Errorf("time not ignored: %+v", r.Dismissed)
	}
	// Survives a restart (a new module on the same folder).
	m2, _ := fake()
	m2.Dir, m2.Now = m.Dir, m.Now
	if len(m2.Dismissals()) != 2 {
		t.Errorf("not saved: %v", m2.Dismissals())
	}

	// Still a warning: no events, still hidden.
	run(t, m)
	if len(events) != 0 || m.Last().Counts[Warn] != 0 {
		t.Errorf("events %v counts %v", events, m.Last().Counts)
	}
	// Memory gets worse: it's back and logged, and the snooze is dropped.
	mem = 98
	rep = run(t, m)
	if r := status(t, rep, "memory"); r.Dismissed != nil || r.Status != Fail {
		t.Errorf("memory after getting worse: %s %+v", r.Status, r.Dismissed)
	}
	if strings.Join(events, ",") != "err Memory" || len(m.Dismissals()) != 1 {
		t.Errorf("events %v dismissals %v", events, m.Dismissals())
	}
	// A snooze ends.
	mem = 92
	run(t, m)
	if _, err := m.Dismiss("memory", 2*time.Hour); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(3 * time.Hour)
	if r := status(t, m.Last(), "memory"); r.Dismissed != nil {
		t.Errorf("snooze didn't end: %+v", r.Dismissed)
	}
	// A snooze is dropped when the check passes; an ignore stays.
	if _, err := m.Dismiss("memory", 24*time.Hour); err != nil {
		t.Fatal(err)
	}
	mem = 10
	m.TimeSynced = func(context.Context) (bool, bool) { return true, true }
	run(t, m)
	if ds := m.Dismissals(); len(ds) != 1 || ds[0].ID != "time" {
		t.Errorf("after passing: %v", ds)
	}
	// Restore.
	if _, err := m.Restore("time"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Restore("time"); !errors.Is(err, ErrNotDismissed) {
		t.Errorf("restore twice: %v", err)
	}
	if len(m.Dismissals()) != 0 {
		t.Errorf("left: %v", m.Dismissals())
	}
}

func TestDismissHTTP(t *testing.T) {
	m, _ := fake()
	m.Dir = t.TempDir()
	m.TimeSynced = func(context.Context) (bool, bool) { return false, true }
	mux := http.NewServeMux()
	m.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })
	do := func(path, body string) (int, string) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", path, strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}
	if code, _ := do("/api/doctor/dismiss", `{"id":"time"}`); code != 409 {
		t.Errorf("before a run: %d", code)
	}
	run(t, m)
	if code, _ := do("/api/doctor/dismiss", `{"id":"time","hours":-1}`); code != 400 {
		t.Errorf("negative: %d", code)
	}
	if code, _ := do("/api/doctor/dismiss", `{"id":"time","hours":5000}`); code != 400 {
		t.Errorf("too long: %d", code)
	}
	code, body := do("/api/doctor/dismiss", `{"id":"time","hours":24}`)
	if code != 200 || !strings.Contains(body, `"dismissed":1`) || !strings.Contains(body, `"until":`) {
		t.Errorf("snooze: %d %s", code, body)
	}
	if code, body := do("/api/doctor/restore", `{"id":"time"}`); code != 200 || !strings.Contains(body, `"dismissals":[]`) {
		t.Errorf("restore: %d %s", code, body)
	}
	if code, _ := do("/api/doctor/restore", `{"id":"time"}`); code != 404 {
		t.Errorf("restore again: %d", code)
	}
	if _, err := os.Stat(filepath.Join(m.Dir, dismissFile)); err != nil {
		t.Error(err)
	}
}

func TestPoolRebuildChecks(t *testing.T) {
	m := &Module{}
	p := &PoolHealth{Configured: true, Mounted: true, Path: "/mnt/user", Parity: true, Missing: []string{"disk2"}}
	m.Pool = func(context.Context) (*PoolHealth, error) { return p, nil }
	find := func(id string) *Result {
		for _, r := range m.checkPool(context.Background()) {
			if r.ID == id {
				return &r
			}
		}
		return nil
	}
	if r := find("pool-disks"); r == nil || r.Status != Fail || !strings.Contains(r.Summary, "disk2") {
		t.Errorf("missing disk: %+v", r)
	}
	if r := find("parity"); r == nil || r.Fix != nil {
		t.Errorf("a sync is offered with a disk missing: %+v", r)
	}
	p.Missing, p.Rebuild = nil, "disk2"
	if r := find("pool-rebuild"); r == nil || r.Status != Fail {
		t.Errorf("stopped rebuild: %+v", r)
	}
	p.Running = true
	if r := find("pool-rebuild"); r != nil {
		t.Errorf("a running rebuild is reported: %+v", r)
	}
}
