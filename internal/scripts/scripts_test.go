package scripts

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func newTest(t *testing.T) *Module {
	t.Helper()
	if _, err := os.Stat("/bin/bash"); err != nil {
		t.Skip("needs /bin/bash")
	}
	dir := t.TempDir()
	m := New(dir)
	m.BootIDFile = filepath.Join(dir, "boot_id")
	m.MountsFile = filepath.Join(dir, "mounts")
	_ = os.WriteFile(m.BootIDFile, []byte("boot-1\n"), 0o600)
	_ = os.WriteFile(m.MountsFile, nil, 0o600)
	return m
}

func body(s string) *string { return &s }

func TestValidate(t *testing.T) {
	good := []Script{{Name: "Nightly cleanup"}, {Name: "a", Schedule: "@boot"}, {Name: "b", Schedule: "@pool"},
		{Name: "c", Schedule: "*/5 * * * *"}, {Name: "d", Schedule: "@daily"}, {Name: "e (test)", Timeout: 30}}
	for _, s := range good {
		if err := s.Validate(); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
	bad := []Script{{Name: ""}, {Name: "../x"}, {Name: "x;rm"}, {Name: "a", Schedule: "nope"},
		{Name: "a", Schedule: "61 * * * *"}, {Name: "a", Timeout: -1}, {Name: strings.Repeat("x", 65)}}
	for _, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("%+v: want error", s)
		}
	}
	if ValidateBody("a\x00b") == nil || ValidateBody(strings.Repeat("x", MaxScriptBytes+1)) == nil {
		t.Error("bad bodies accepted")
	}
}

func TestDescribe(t *testing.T) {
	for in, want := range map[string]string{"": "Run by hand", "@boot": "At server start", "@pool": "When the storage pool starts", "0 4 * * *": "Every day at 04:00", "*/15 * * * *": "Every 15 minutes"} {
		if got := DescribeSchedule(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestSaveGetDelete(t *testing.T) {
	m := newTest(t)
	d, err := m.Save("", Input{Name: "Hello", Schedule: "@daily"})
	if err != nil {
		t.Fatal(err)
	}
	if d.Body != DefaultBody || d.ScheduleText != "Every day at 00:00" || d.Next.IsZero() {
		t.Fatalf("new script: %+v", d)
	}
	if _, err := m.Save("", Input{Name: "hello"}); err == nil {
		t.Fatal("duplicate name accepted")
	}
	// Editing without a body keeps it; CRLF is converted.
	if d, err = m.Save("hello", Input{Name: "Hello", Description: "hi"}); err != nil || d.Body != DefaultBody || d.Description != "hi" {
		t.Fatalf("edit: %v %+v", err, d)
	}
	if d, err = m.Save(d.ID, Input{Name: "Hello2", Body: body("echo a\r\necho b\r\n")}); err != nil || d.Body != "echo a\necho b\n" {
		t.Fatalf("edit body: %v %q", err, d.Body)
	}
	if err := m.SetPaused("Hello2", true); err != nil {
		t.Fatal(err)
	}
	if l, _ := m.List(); len(l) != 1 || !l[0].Paused || !l[0].Next.IsZero() {
		t.Fatalf("list: %+v", l)
	}
	if err := m.Delete("Hello2"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(m.dir(d.ID)); !os.IsNotExist(err) {
		t.Fatal("script folder kept")
	}
	if _, err := m.Get("Hello2"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func runAndWait(t *testing.T, m *Module, ref string) Output {
	t.Helper()
	run, err := m.RunNow(ref, "manual")
	if err != nil {
		t.Fatal(err)
	}
	m.Wait()
	o, err := m.ReadOutput(ref, run, 0, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func TestRun(t *testing.T) {
	m := newTest(t)
	if _, err := m.Save("", Input{Name: "ok", Body: body(`echo "hi $PROCYON_SCRIPT_NAME $PROCYON_TRIGGER"; echo err >&2`)}); err != nil {
		t.Fatal(err)
	}
	o := runAndWait(t, m, "ok")
	if o.Running || o.Result == nil || o.Result.Status != "ok" || o.Text != "hi ok manual\nerr\n" {
		t.Fatalf("output: %+v %+v", o, o.Result)
	}
	// Live output reads continue from an offset.
	if o2, _ := m.ReadOutput("ok", o.Run, 3, 100); o2.Text != "ok manual\nerr\n" {
		t.Fatalf("offset read: %q", o2.Text)
	}

	if _, err := m.Save("", Input{Name: "fail", Body: body("echo nope; exit 3")}); err != nil {
		t.Fatal(err)
	}
	if o := runAndWait(t, m, "fail"); o.Result.Status != "failed" || o.Result.ExitCode != 3 {
		t.Fatalf("fail: %+v", o.Result)
	}

	// A #! line picks the interpreter.
	if _, err := m.Save("", Input{Name: "sh", Body: body("#!/bin/sh\necho from sh\n")}); err != nil {
		t.Fatal(err)
	}
	if o := runAndWait(t, m, "sh"); o.Result.Status != "ok" || o.Text != "from sh\n" {
		t.Fatalf("shebang: %+v %q", o.Result, o.Text)
	}
}

func TestCancelAndBusy(t *testing.T) {
	m := newTest(t)
	if _, err := m.Save("", Input{Name: "slow", Body: body("echo start; sleep 30; echo never")}); err != nil {
		t.Fatal(err)
	}
	run, err := m.RunNow("slow", "manual")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.RunNow("slow", "manual"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second run: %v", err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		o, _ := m.ReadOutput("slow", run, 0, 100)
		if o.Text == "start\n" || time.Now().After(deadline) {
			if !o.Running {
				t.Fatal("not running")
			}
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	start := time.Now()
	if err := m.Cancel("slow"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if time.Since(start) > 4*time.Second {
		t.Fatal("cancel did not stop the child sleep")
	}
	o, _ := m.ReadOutput("slow", run, 0, 1000)
	if o.Result.Status != "canceled" || !strings.Contains(o.Text, "Stopped by the user") || strings.Contains(o.Text, "never") {
		t.Fatalf("canceled: %+v %q", o.Result, o.Text)
	}
}

func TestKeepRuns(t *testing.T) {
	m := newTest(t)
	if _, err := m.Save("", Input{Name: "quick", Body: body("echo hi")}); err != nil {
		t.Fatal(err)
	}
	var first string
	for i := 0; i < keepRuns+2; i++ {
		o := runAndWait(t, m, "quick")
		if i == 0 {
			first = o.Run
		}
	}
	d, _ := m.Get("quick")
	if len(d.Runs) != keepRuns {
		t.Fatalf("%d runs kept", len(d.Runs))
	}
	if _, err := os.Stat(m.logFile(d.ID, first)); !os.IsNotExist(err) {
		t.Fatal("old log kept")
	}
}

func TestOutputLimitAndBackground(t *testing.T) {
	m := newTest(t)
	sizeCheck = 50 * time.Millisecond
	m.MaxLogBytes = 1000
	if _, err := m.Save("", Input{Name: "loud", Body: body("yes | head -c 5000; sleep 20")}); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if o := runAndWait(t, m, "loud"); o.Result.Status != "failed" || !strings.Contains(o.Text, "output passed") {
		t.Fatalf("limit: %+v", o.Result)
	}
	if time.Since(start) > 4*time.Second {
		t.Fatal("limit did not stop the run")
	}
	// A background process that keeps the output open doesn't hold the run.
	if _, err := m.Save("", Input{Name: "daemon", Body: body("sleep 20 &\necho started")}); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	if o := runAndWait(t, m, "daemon"); o.Result.Status != "ok" || time.Since(start) > 4*time.Second {
		t.Fatalf("background: %+v after %v", o.Result, time.Since(start))
	}
}

func TestTriggers(t *testing.T) {
	m := newTest(t)
	m.PoolPath = "/mnt/user"
	mk := func(name, sched string) {
		if _, err := m.Save("", Input{Name: name, Schedule: sched, Body: body("true")}); err != nil {
			t.Fatal(err)
		}
	}
	mk("boot", "@boot")
	mk("pool", "@pool")
	mk("cron", "30 4 * * *")
	mk("manual", "")
	if err := m.SetPaused("manual", true); err != nil {
		t.Fatal(err)
	}

	if got := m.boot(); len(got) != 1 {
		t.Fatalf("boot ran %v", got)
	}
	m.Wait()
	if got := m.boot(); len(got) != 0 {
		t.Fatal("boot scripts ran twice in one boot")
	}
	_ = os.WriteFile(m.BootIDFile, []byte("boot-2\n"), 0o600)
	if got := m.boot(); len(got) != 1 {
		t.Fatal("boot scripts did not run after a reboot")
	}
	m.Wait()

	if got := m.Tick(time.Date(2026, 1, 1, 4, 30, 0, 0, time.Local)); len(got) != 1 {
		t.Fatalf("tick at 04:30 ran %v", got)
	}
	m.Wait()
	if got := m.Tick(time.Date(2026, 1, 1, 4, 31, 0, 0, time.Local)); len(got) != 0 {
		t.Fatalf("tick at 04:31 ran %v", got)
	}

	_ = os.WriteFile(m.MountsFile, []byte("procyon-pool /mnt/user fuse.mergerfs rw 0 0\n"), 0o600)
	if !m.poolMounted() || !m.markPoolStart() || m.markPoolStart() {
		t.Fatal("pool mount detection or boot marker")
	}
	if got := m.fire(AtPoolStart, "pool"); len(got) != 1 {
		t.Fatalf("pool ran %v", got)
	}
	m.Wait()
	if unescapeMount(`/mnt/my\040pool`) != "/mnt/my pool" {
		t.Fatal("unescape")
	}
}
