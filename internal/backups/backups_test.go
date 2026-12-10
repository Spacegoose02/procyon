package backups

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func TestScheduleDescribeAndNext(t *testing.T) {
	loc := time.UTC
	base := time.Date(2026, 12, 7, 23, 42, 10, 0, loc) // a Monday
	cases := []struct {
		expr, desc string
		next       time.Time
	}{
		{"0 4 * * *", "Every day at 04:00", time.Date(2026, 12, 8, 4, 0, 0, 0, loc)},
		{"@daily", "Every day at 00:00", time.Date(2026, 12, 8, 0, 0, 0, 0, loc)},
		{"15 * * * *", "Every hour at :15", time.Date(2026, 12, 8, 0, 15, 0, 0, loc)},
		{"30 */6 * * *", "Every 6 hours at :30", time.Date(2026, 12, 8, 0, 30, 0, 0, loc)},
		{"0 3 * * 0", "Every Sunday at 03:00", time.Date(2026, 12, 13, 3, 0, 0, 0, loc)},
		{"0 3 * * 7", "Every Sunday at 03:00", time.Date(2026, 12, 13, 3, 0, 0, 0, loc)},
		{"0 2 * * 1-5", "Weekdays at 02:00", time.Date(2026, 12, 8, 2, 0, 0, 0, loc)},
		{"0 1 1 * *", "Day 1 of every month at 01:00", time.Date(2027, 1, 1, 1, 0, 0, 0, loc)},
		{"*/5 * * * *", "Cron: */5 * * * *", time.Date(2026, 12, 7, 23, 45, 0, 0, loc)},
		{"0 0 29 2 *", "Cron: 0 0 29 2 *", time.Date(2028, 2, 29, 0, 0, 0, 0, loc)},
	}
	for _, c := range cases {
		s, err := ParseSchedule(c.expr)
		if err != nil {
			t.Fatalf("%s: %v", c.expr, err)
		}
		if got := s.Describe(); got != c.desc {
			t.Errorf("%s: Describe = %q, want %q", c.expr, got, c.desc)
		}
		if got := s.Next(base); !got.Equal(c.next) {
			t.Errorf("%s: Next = %v, want %v", c.expr, got, c.next)
		}
		if !s.Match(c.next) {
			t.Errorf("%s: doesn't match its own next time", c.expr)
		}
	}
	for _, bad := range []string{"", "* * * *", "60 * * * *", "* 24 * * *", "0 0 0 * *", "a b c d e", "*/0 * * * *", "5-1 * * * *"} {
		if _, err := ParseSchedule(bad); err == nil {
			t.Errorf("%q: expected an error", bad)
		}
	}
	// Both day fields restricted: either matches (classic cron).
	s, _ := ParseSchedule("0 0 13 * 5")
	if !s.Match(time.Date(2026, 12, 11, 0, 0, 0, 0, loc)) || !s.Match(time.Date(2026, 12, 13, 0, 0, 0, 0, loc)) {
		t.Error("day-of-month OR weekday rule broken")
	}
	if s.Next(time.Date(2031, 1, 1, 0, 0, 0, 0, loc)).IsZero() {
		t.Error("Next found nothing")
	}
	if never, _ := ParseSchedule("0 0 31 2 *"); !never.Next(base).IsZero() {
		t.Error("31 February should never fire")
	}
}

func TestRepositoryValidate(t *testing.T) {
	good := []Repository{
		{Name: "USB disk", Type: Local, Path: "/mnt/usb/backup", Password: "longenough"},
		{Name: "NAS", Type: SMB, Path: "backups/procyon", Password: "longenough", Env: map[string]string{"RCLONE_SMB_HOST": "nas.lan", "RCLONE_SMB_USER": "me"}},
		{Name: "Dropbox", Type: Rclone, Path: "dropbox:myBackup", Password: "longenough"},
		{Name: "B2", Type: B2, Path: "bucket:procyon", Password: "longenough", Env: map[string]string{"B2_ACCOUNT_ID": "a", "B2_ACCOUNT_KEY": "b"}},
		{Name: "Rest", Type: REST, Path: "https://h:8000/x", Password: "longenough"},
	}
	for _, r := range good {
		if err := r.Validate(); err != nil {
			t.Errorf("%s: %v", r.Name, err)
		}
	}
	bad := []Repository{
		{Name: "rel", Type: Local, Path: "backup", Password: "longenough"},
		{Name: "root", Type: Local, Path: "/", Password: "longenough"},
		{Name: "etc", Type: Local, Path: "/etc/x", Password: "longenough"},
		{Name: "state", Type: Local, Path: "/var/lib/procyon/b", Password: "longenough"},
		{Name: "short", Type: Local, Path: "/mnt/b", Password: "short"},
		{Name: "flag", Type: Rclone, Path: "-x:y", Password: "longenough"},
		{Name: "noremote", Type: Rclone, Path: "nocolon", Password: "longenough"},
		{Name: "nl", Type: SFTP, Path: "u@h:/x\n-o", Password: "longenough"},
		{Name: "smbhost", Type: SMB, Path: "share/x", Password: "longenough"},
		{Name: "s3", Type: S3, Path: "s3.amazonaws.com/b", Password: "longenough", Env: map[string]string{"AWS_ACCESS_KEY_ID": "a"}},
		{Name: "extra", Type: Local, Path: "/mnt/b", Password: "longenough", Env: map[string]string{"LD_PRELOAD": "/x.so"}},
		{Name: "bad/name", Type: Local, Path: "/mnt/b", Password: "longenough"},
		{Name: "x", Type: "ftp", Path: "/mnt/b", Password: "longenough"},
	}
	for _, r := range bad {
		if err := r.Validate(); err == nil {
			t.Errorf("%s: expected an error", r.Name)
		}
	}
}

func TestLocationAndRedact(t *testing.T) {
	r := Repository{Type: SMB, Path: "backups/p", Password: "secret123", Env: map[string]string{"RCLONE_SMB_HOST": "nas", "RCLONE_SMB_PASS": "pw"}}
	if r.Location() != "rclone::smb:backups/p" || r.Display() != `\\nas\backups\p` {
		t.Errorf("smb location %q display %q", r.Location(), r.Display())
	}
	red := r.Redacted()
	if red.Password != "" || red.Env["RCLONE_SMB_PASS"] != "********" || red.Env["RCLONE_SMB_HOST"] != "nas" || r.Env["RCLONE_SMB_PASS"] != "pw" {
		t.Errorf("redaction wrong: %+v (orig %+v)", red, r)
	}
	if (Repository{Type: Rclone, Path: "dropbox:x"}).Location() != "rclone:dropbox:x" {
		t.Error("rclone location")
	}
	if (Repository{Type: Local, Path: "/mnt/x"}).Location() != "/mnt/x" {
		t.Error("local location")
	}
	if p := GeneratePassword(); len(p) != 24 {
		t.Errorf("password %q", p)
	}
}

func TestJobValidate(t *testing.T) {
	st := State{Repositories: []Repository{{ID: "abc12345"}}}
	j := Job{Name: "My First Backup", Repository: "abc12345", Sources: []string{"/home/", " ", "/home", "/srv/appdata"},
		Excludes: []string{"", "*.tmp"}, Schedule: " 0  4 * * * ", Apps: []string{"jellyfin"}}
	if err := j.Validate(st, func(n string) bool { return n == "jellyfin" }); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(j.Sources, []string{"/home", "/srv/appdata"}) || !slices.Equal(j.Excludes, []string{"*.tmp"}) || j.Schedule != "0 4 * * *" {
		t.Errorf("not normalized: %+v", j)
	}
	for name, mod := range map[string]func(*Job){
		"no repo":      func(j *Job) { j.Repository = "zzz" },
		"no sources":   func(j *Job) { j.Sources = nil },
		"relative":     func(j *Job) { j.Sources = []string{"home"} },
		"proc":         func(j *Job) { j.Sources = []string{"/proc/1"} },
		"dotdot":       func(j *Job) { j.Sources = []string{"/srv/../etc"} },
		"bad schedule": func(j *Job) { j.Schedule = "every day" },
		"unknown app":  func(j *Job) { j.Apps = []string{"nope"} },
		"bad app":      func(j *Job) { j.Apps = []string{"-rf"} },
		"negative":     func(j *Job) { j.Retention.Daily = -1 },
		"newline":      func(j *Job) { j.Excludes = []string{"a\nb"} },
	} {
		c := Job{Name: "x", Repository: "abc12345", Sources: []string{"/srv"}}
		mod(&c)
		if err := c.Validate(st, func(n string) bool { return n == "jellyfin" }); err == nil {
			t.Errorf("%s: expected an error", name)
		}
	}
}

// fakeApps records stop/start calls.
type fakeApps struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeApps) List(context.Context) ([]apps.Status, error) {
	return []apps.Status{
		{App: apps.App{Name: "db"}, State: "running"},
		{App: apps.App{Name: "idle"}, State: "exited"},
	}, nil
}

func (f *fakeApps) Action(_ context.Context, name, action string) (string, error) {
	f.mu.Lock()
	f.calls = append(f.calls, action+" "+name)
	f.mu.Unlock()
	return "", nil
}

func waitIdle(t *testing.T, m *Module, key string) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for m.running(key) != nil {
		if time.Now().After(deadline) {
			t.Fatal("operation didn't finish")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// TestEndToEnd runs real restic against a local repository.
func TestEndToEnd(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic not installed")
	}
	dir := t.TempDir()
	src := filepath.Join(dir, "data")
	must(t, os.MkdirAll(filepath.Join(src, "sub"), 0o755))
	must(t, os.WriteFile(filepath.Join(src, "a.txt"), []byte("hello"), 0o644))
	must(t, os.WriteFile(filepath.Join(src, "sub", "b.txt"), []byte("world"), 0o644))
	must(t, os.WriteFile(filepath.Join(src, "skip.tmp"), []byte("x"), 0o644))
	fa := &fakeApps{}
	m := New(filepath.Join(dir, "state"), fa)
	ctx := context.Background()

	repo, created, err := m.SaveRepository(ctx, "", Repository{Name: "Local", Type: Local, Path: filepath.Join(dir, "repo")})
	if err != nil || !created {
		t.Fatalf("create repo: %v %v", created, err)
	}
	if repo.Password != "" {
		t.Error("password leaked in view")
	}
	pw, _ := m.RepoPassword(repo.ID)
	// Re-adding the same location with the right password opens it.
	if _, created, err := m.SaveRepository(ctx, "", Repository{Name: "Again", Type: Local, Path: filepath.Join(dir, "repo"), Password: pw}); err != nil || created {
		t.Fatalf("reopen: %v %v", created, err)
	}
	// The wrong password is refused.
	if _, _, err := m.SaveRepository(ctx, "", Repository{Name: "Wrong", Type: Local, Path: filepath.Join(dir, "repo"), Password: "wrongpassword"}); err == nil || !strings.Contains(err.Error(), "password") {
		t.Fatalf("wrong password: %v", err)
	}
	// Editing with a blank password keeps it.
	if _, _, err := m.SaveRepository(ctx, repo.ID, Repository{Name: "Local disk", Type: Local, Path: filepath.Join(dir, "repo")}); err != nil {
		t.Fatal(err)
	}
	if pw2, _ := m.RepoPassword(repo.ID); pw2 != pw {
		t.Error("password changed on edit")
	}

	job, err := m.SaveJob(ctx, "", Job{Name: "Data", Repository: repo.ID, Sources: []string{src}, Excludes: []string{"*.tmp"},
		Apps: []string{"db", "idle"}, Schedule: "0 4 * * *", Retention: Retention{Last: 2}})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := m.RunNow("data", "manual"); err != nil { // by name, case-insensitive
			t.Fatal(err)
		}
		waitIdle(t, m, job.ID)
	}
	ov, err := m.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	jv := ov.Jobs[0]
	if jv.Last == nil || jv.Last.Status != "ok" || jv.Last.Snapshot == "" || len(jv.History) != 3 {
		log, _ := m.Log(job.ID, 1<<20)
		t.Fatalf("last run: %+v\n%s", jv.Last, log)
	}
	if jv.ScheduleText != "Every day at 04:00" || jv.Next.IsZero() || jv.Location != filepath.Join(dir, "repo") {
		t.Errorf("view: %+v", jv)
	}
	if want := []string{"stop db", "start db"}; !slices.Equal(fa.calls[:2], want) || len(fa.calls) != 6 {
		t.Errorf("app calls %v", fa.calls)
	}
	snaps, err := m.Snapshots(ctx, "", job.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 || snaps[0].Job != "Data" { // retention keeps the last 2
		t.Fatalf("snapshots: %+v", snaps)
	}
	entries, err := m.Browse(ctx, repo.ID, snaps[0].ShortID, src)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name)
	}
	if !slices.Equal(names, []string{"sub", "a.txt"}) {
		t.Errorf("browse: %v", names)
	}

	// Restore one folder into a new folder.
	target := filepath.Join(dir, "restore")
	must(t, m.Restore(repo.ID, RestoreRequest{Snapshot: snaps[0].ID, Target: target, Paths: []string{filepath.Join(src, "sub")}, Job: job.ID}))
	waitIdle(t, m, job.ID)
	if b, err := os.ReadFile(filepath.Join(target, src, "sub", "b.txt")); err != nil || string(b) != "world" {
		t.Fatalf("restored file: %q %v", b, err)
	}
	if _, err := os.Stat(filepath.Join(target, src, "a.txt")); err == nil {
		t.Error("restored more than asked")
	}

	// Scheduled runs: tick at 04:00 starts the job, paused jobs don't run.
	at4 := time.Date(2026, 1, 1, 4, 0, 0, 0, time.Local)
	if got := m.tick(at4); len(got) != 1 {
		t.Errorf("tick started %v", got)
	}
	waitIdle(t, m, job.ID)
	must(t, m.SetPaused(job.ID, true))
	if got := m.tick(at4); len(got) != 0 {
		t.Errorf("paused job started: %v", got)
	}

	// The repository can't be removed while a job uses it; the job can.
	if err := m.DeleteRepository(repo.ID); err == nil {
		t.Error("deleted a repository in use")
	}
	must(t, m.DeleteJob(job.ID))
	must(t, m.DeleteRepository(repo.ID))
	if _, err := os.Stat(filepath.Join(dir, "repo", "config")); err != nil {
		t.Error("repository data was deleted")
	}
	if fi, err := os.Stat(m.file()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("state file mode: %v %v", fi.Mode(), err)
	}
}

func TestFailedRunAndCancel(t *testing.T) {
	if _, err := exec.LookPath("restic"); err != nil {
		t.Skip("restic not installed")
	}
	dir := t.TempDir()
	m := New(dir, nil)
	ctx := context.Background()
	repo, _, err := m.SaveRepository(ctx, "", Repository{Name: "R", Type: Local, Path: filepath.Join(dir, "repo")})
	if err != nil {
		t.Fatal(err)
	}
	job, err := m.SaveJob(ctx, "", Job{Name: "Missing", Repository: repo.ID, Sources: []string{filepath.Join(dir, "nope")}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunNow(job.ID, "manual"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunNow(job.ID, "manual"); err == nil {
		// It may have finished already; only a second concurrent start must fail.
		t.Log("first run finished before the second start")
	}
	waitIdle(t, m, job.ID)
	ov, _ := m.List(ctx)
	if l := ov.Jobs[0].Last; l == nil || l.Status != "failed" || l.Error == "" {
		t.Fatalf("expected a failed run: %+v", l)
	}
	if err := m.Cancel(job.ID); err == nil {
		t.Error("cancel with nothing running should fail")
	}
}

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

type eventRec struct{ got []string }

func (e *eventRec) Notify(level, kind, subject, text string) {
	e.got = append(e.got, level+" "+kind+" "+subject+": "+text)
}

func TestLogRun(t *testing.T) {
	ev := &eventRec{}
	m := &Module{Events: ev}
	m.logRun("Photos", Run{Kind: "backup", Status: "ok", FilesNew: 3, FilesChanged: 1, DataAdded: 5 << 20})
	m.logRun("Photos", Run{Kind: "backup", Status: "failed", Error: "repository is locked"})
	m.logRun("Photos", Run{Kind: "backup", Status: "warning", Error: "Some files couldn't be read"})
	m.logRun("Photos", Run{Kind: "restore", Status: "canceled"})
	want := []string{
		"info backup Photos: Backup Photos finished: 3 new and 1 changed files, 5.0 MB added",
		"err backup Photos: Backup Photos failed: repository is locked",
		"warn backup Photos: Backup Photos finished with warnings: Some files couldn't be read",
		"info backup Photos: Restore Photos was canceled",
	}
	if !slices.Equal(ev.got, want) {
		t.Fatalf("got %q", ev.got)
	}
}
