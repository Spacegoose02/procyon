package logs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// fakeReader runs this test binary instead of journalctl/docker/systemctl.
// TestHelperProcess prints canned output for each command.
func fakeReader(t *testing.T) (*Reader, *[]string) {
	t.Helper()
	var calls []string
	r := &Reader{Command: func(ctx context.Context, name string, args ...string) *exec.Cmd {
		calls = append(calls, name+" "+strings.Join(args, " "))
		c := exec.CommandContext(ctx, os.Args[0], append([]string{"-test.run=TestHelperProcess", "--", name}, args...)...)
		c.Env = append(os.Environ(), "LOGS_HELPER=1")
		return c
	}}
	return r, &calls
}

func TestHelperProcess(t *testing.T) {
	if os.Getenv("LOGS_HELPER") != "1" {
		return
	}
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	name, rest := args[0], strings.Join(args[1:], " ")
	switch {
	case name == "journalctl":
		fmt.Println(`{"__REALTIME_TIMESTAMP":"1765100000000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"error: kex failed"}`)
		fmt.Println(`{"__REALTIME_TIMESTAMP":"1765100001000000","PRIORITY":"6","SYSLOG_IDENTIFIER":"cron","MESSAGE":"session opened"}`)
		fmt.Println(`{"__REALTIME_TIMESTAMP":"1765100002000000","PRIORITY":"4","_COMM":"kernel","MESSAGE":[104,105]}`)
	case name == "docker" && strings.HasPrefix(rest, "ps"):
		fmt.Println("web\trunning\tUp 2 hours\tnginx\tweb")
		fmt.Println("db\texited\tExited (1) 3 minutes ago\tpostgres\t")
		fmt.Println("ok\texited\tExited (0) 3 minutes ago\talpine\t")
	case name == "docker" && strings.HasPrefix(rest, "logs"):
		c := args[len(args)-1]
		switch c {
		case "web":
			fmt.Println("2025-12-07T10:00:02.000000000Z GET / 200")
			fmt.Fprintln(os.Stderr, "2025-12-07T10:00:01.000000000Z \x1b[31mERROR\x1b[0m upstream timed out")
		case "db":
			fmt.Println("2025-12-07T10:00:00.500000000Z FATAL: password authentication failed")
		}
	case name == "systemctl":
		fmt.Println("ssh.service loaded active running OpenBSD Secure Shell server")
		fmt.Println("● smartd.service loaded failed failed Self Monitoring and Reporting Technology")
	default:
		os.Exit(3)
	}
	os.Exit(0)
}

func TestValidSource(t *testing.T) {
	for _, s := range []string{"system", "kernel", "procyon", "containers", "unit:ssh.service", "unit:getty@tty1.service", "container:jellyfin", "container:my_app.1"} {
		if err := ValidSource(s); err != nil {
			t.Errorf("%s: %v", s, err)
		}
	}
	for _, s := range []string{"", "foo", "unit:", "unit:-x", "unit:a b", "container:", "container:-rm", "container:a;b", "container:../x", "container:" + strings.Repeat("a", 200)} {
		if ValidSource(s) == nil {
			t.Errorf("%q should be rejected", s)
		}
	}
}

func TestParseSince(t *testing.T) {
	cases := map[string]time.Duration{"": 0, "all": 0, "15m": 15 * time.Minute, "1h": time.Hour, "7d": 7 * 24 * time.Hour}
	for in, want := range cases {
		if got, err := ParseSince(in); err != nil || got != want {
			t.Errorf("%q: got %v %v", in, got, err)
		}
	}
	for _, in := range []string{"x", "-1h", "999d", "1y"} {
		if _, err := ParseSince(in); err == nil {
			t.Errorf("%q should fail", in)
		}
	}
}

func TestNormalize(t *testing.T) {
	q := Query{Source: "system", Lines: 1e9, Level: "error"}
	if err := q.Normalize(500); err != nil || q.Lines != 500 || q.Level != "err" {
		t.Fatalf("%+v %v", q, err)
	}
	q = Query{Source: "system", Level: "warning"}
	if err := q.Normalize(500); err != nil || q.Lines != 500 || q.Level != "warn" {
		t.Fatalf("%+v %v", q, err)
	}
	if err := (&Query{Source: "system", Level: "debug"}).Normalize(10); err == nil {
		t.Fatal("bad level accepted")
	}
}

func TestClassify(t *testing.T) {
	cases := map[string]string{
		"ERROR: db down":              "err",
		"level=error msg=x":           "err",
		"Traceback (most recent call": "err",
		"[WARN] disk 90%":             "warn",
		"request completed in 3ms":    "",
		"stderr redirected":           "",
		"terror alert":                "err", // "alert" is a syslog level word
	}
	for in, want := range cases {
		if got := Classify(in); got != want {
			t.Errorf("%q: got %q want %q", in, got, want)
		}
	}
}

func TestParseJournal(t *testing.T) {
	l, ok := ParseJournal([]byte(`{"__REALTIME_TIMESTAMP":"1765100000000000","PRIORITY":"3","SYSLOG_IDENTIFIER":"sshd","MESSAGE":"boom"}`))
	if !ok || l.Level != "err" || l.Source != "sshd" || l.Text != "boom" || l.Time.Unix() != 1765100000 {
		t.Fatalf("%+v", l)
	}
	l, _ = ParseJournal([]byte(`{"PRIORITY":"6","_COMM":"foo","MESSAGE":[104,105,255]}`))
	if l.Text != "hi?" || l.Source != "foo" || l.Level != "" {
		t.Fatalf("%+v", l)
	}
	l, _ = ParseJournal([]byte(`{"PRIORITY":"6","MESSAGE":"Failed to start thing"}`))
	if l.Level != "warn" {
		t.Fatalf("info-level failure should be flagged warn: %+v", l)
	}
	if _, ok := ParseJournal([]byte("not json")); ok {
		t.Fatal("parsed garbage")
	}
}

func TestParseDocker(t *testing.T) {
	l := ParseDocker("web", "2025-12-07T10:00:01.123456789Z \x1b[32mINFO\x1b[0m ready\r")
	if l.Text != "INFO ready" || l.Source != "web" || l.Time.Year() != 2025 {
		t.Fatalf("%+v", l)
	}
	if l := ParseDocker("web", "no timestamp here"); l.Text != "no timestamp here" || !l.Time.IsZero() {
		t.Fatalf("%+v", l)
	}
}

func TestParseDmesg(t *testing.T) {
	l := ParseDmesg("2026-12-07T21:45:58,854800+00:00 usb 1-1: device descriptor read error")
	if l.Time.IsZero() || l.Level != "err" || !strings.HasPrefix(l.Text, "usb") {
		t.Fatalf("%+v", l)
	}
}

func TestParseUnitsAndContainers(t *testing.T) {
	us := parseUnits("ssh.service loaded active running OpenBSD Secure Shell\n● smartd.service loaded failed failed SMART\n\n")
	if len(us) != 2 || us[1].Name != "smartd.service" || us[1].Active != "failed" || us[0].Description != "OpenBSD Secure Shell" {
		t.Fatalf("%+v", us)
	}
	cs := parseContainers("b\trunning\tUp\timg\tb\na\texited\tExited (1)\timg\t\nbad line\n")
	if len(cs) != 2 || cs[0].Name != "a" || cs[1].App != "b" {
		t.Fatalf("%+v", cs)
	}
}

func TestReadJournalArgs(t *testing.T) {
	r, calls := fakeReader(t)
	lines, err := r.Read(context.Background(), Query{Source: "unit:ssh.service", Lines: 2, Level: "warn", Since: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	c := (*calls)[0]
	for _, want := range []string{"-o json", "-u ssh.service", "-p warning", "--since @"} {
		if !strings.Contains(c, want) {
			t.Errorf("args %q missing %q", c, want)
		}
	}
	// Filtered reads scan more lines, then keep the newest matches.
	if !strings.Contains(c, fmt.Sprintf("-n %d", maxScan)) {
		t.Errorf("filtered read should scan %d lines: %q", maxScan, c)
	}
	if len(lines) != 2 || lines[0].Text != "error: kex failed" || lines[1].Text != "hi" {
		t.Fatalf("%+v", lines)
	}
}

func TestReadGrep(t *testing.T) {
	r, _ := fakeReader(t)
	lines, err := r.Read(context.Background(), Query{Source: "system", Lines: 10, Grep: "SESSION"})
	if err != nil || len(lines) != 1 || lines[0].Source != "cron" {
		t.Fatalf("%+v %v", lines, err)
	}
}

func TestReadAllContainersMergesByTime(t *testing.T) {
	r, calls := fakeReader(t)
	lines, err := r.Read(context.Background(), Query{Source: "containers", Lines: 10})
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, l := range lines {
		got = append(got, l.Source+":"+l.Text)
	}
	want := "db:FATAL: password authentication failed|web:ERROR upstream timed out|web:GET / 200"
	if strings.Join(got, "|") != want {
		t.Fatalf("got %q", strings.Join(got, "|"))
	}
	for _, c := range *calls {
		if strings.HasPrefix(c, "docker logs") && !strings.Contains(c, "-- ") {
			t.Errorf("container name must follow --: %q", c)
		}
	}
}

func TestProblems(t *testing.T) {
	r, _ := fakeReader(t)
	p := r.Problems(context.Background(), time.Hour, 10)
	if len(p.FailedUnits) != 1 || p.FailedUnits[0].Name != "smartd.service" {
		t.Errorf("failed units: %+v", p.FailedUnits)
	}
	names := map[string]bool{}
	for _, c := range p.Containers {
		names[c.Name] = true
	}
	// web logged an error, db exited 1; ok exited 0 with nothing logged.
	if !names["web"] || !names["db"] || names["ok"] {
		t.Errorf("containers: %+v", p.Containers)
	}
	txt := problemsText(p)
	if !strings.Contains(txt, "smartd.service") || !strings.Contains(txt, "Container db") {
		t.Errorf("text: %s", txt)
	}
}

func TestRing(t *testing.T) {
	r := NewRing(3)
	ch, stop := r.Subscribe()
	defer stop()
	fmt.Fprint(r, "2026/12/07 21:52:52 one\ntwo\nthr")
	fmt.Fprint(r, "ee\nfour\nfive error\n")
	ls := r.Lines(0)
	if len(ls) != 3 || ls[0].Text != "three" || ls[2].Text != "five error" || ls[2].Level != "err" {
		t.Fatalf("%+v", ls)
	}
	if l := <-ch; l.Text != "one" {
		t.Fatalf("first subscribed line %+v", l)
	}
}

func TestTextTailCaps(t *testing.T) {
	var lines []Line
	for i := range 2000 {
		lines = append(lines, Line{Text: fmt.Sprintf("line %d %s", i, strings.Repeat("x", 40))})
	}
	s := textTail(lines)
	if len(s) > maxToolOutput+40 || !strings.HasPrefix(s, "(older lines cut)") || !strings.Contains(s, "line 1999") {
		t.Fatalf("len %d", len(s))
	}
}

func TestToolsValidateInput(t *testing.T) {
	r, calls := fakeReader(t)
	m := &Module{R: r}
	tools := map[string]Tool{}
	for _, tl := range m.AITools() {
		if tl.Confirm {
			t.Errorf("%s is read-only and must not need confirmation", tl.Name)
		}
		tools[tl.Name] = tl
	}
	read := tools["logs_read"]
	if _, err := read.Run(context.Background(), json.RawMessage(`{"source":"container:x; rm -rf /"}`)); err == nil {
		t.Fatal("bad source accepted")
	}
	if len(*calls) != 0 {
		t.Fatalf("command ran for bad input: %v", *calls)
	}
	out, err := read.Run(context.Background(), json.RawMessage(`{"source":"container:web","lines":100000}`))
	if err != nil || !strings.Contains(out.(string), "upstream timed out") {
		t.Fatalf("%v %v", out, err)
	}
	if !strings.Contains((*calls)[0], fmt.Sprintf("--tail %d", 500)) {
		t.Errorf("lines not capped: %v", (*calls)[0])
	}
	if out, err := tools["logs_problems"].Run(context.Background(), nil); err != nil || !strings.Contains(out.(string), "smartd") {
		t.Fatalf("%v %v", out, err)
	}
}

func TestHTTP(t *testing.T) {
	r, _ := fakeReader(t)
	m := &Module{R: r}
	mux := http.NewServeMux()
	m.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/logs/read?source=container:web&level=err", nil))
	var body struct{ Lines []Line }
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &body) != nil || len(body.Lines) != 1 {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/logs/read?source=nope", nil))
	if rec.Code != 400 {
		t.Fatalf("bad source: %d", rec.Code)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/logs/download?source=container:db", nil))
	if rec.Code != 200 || !strings.Contains(rec.Header().Get("Content-Disposition"), "procyon-container-db-") || !strings.Contains(rec.Body.String(), "[db] ERR: FATAL") {
		t.Fatalf("download: %d %v %s", rec.Code, rec.Header(), rec.Body)
	}

	// The fake docker exits right away, so the stream ends with an "end" event.
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/logs/stream?source=container:web", nil))
	if !strings.Contains(rec.Body.String(), "upstream timed out") || !strings.Contains(rec.Body.String(), "event: end") {
		t.Fatalf("stream: %s", rec.Body)
	}
}
