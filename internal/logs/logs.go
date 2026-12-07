// Package logs reads server logs (systemd journal, kernel, Procyon itself)
// and container logs (docker logs) for the Logs page and the AI assistant.
//
// Everything is read-only. Sources are named with short strings:
//
//	system              the whole journal
//	kernel              journalctl -k (falls back to dmesg)
//	procyon             Procyon's own log (journal unit, or the in-memory buffer)
//	unit:<name>         one systemd unit, e.g. unit:ssh.service
//	container:<name>    one container
//	containers          every container, merged by time
package logs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Line is one log line from any source.
type Line struct {
	Time   time.Time `json:"time"`
	Source string    `json:"source,omitempty"` // container name or syslog identifier
	Level  string    `json:"level,omitempty"`  // "err", "warn" or ""
	Text   string    `json:"text"`
}

// Query selects lines from a source.
type Query struct {
	Source string
	Lines  int           // how many lines to return (the newest ones)
	Since  time.Duration // 0 = no limit
	Grep   string        // case-insensitive substring
	Level  string        // "", "warn" (warnings and errors) or "err"
}

const (
	maxLines    = 5000  // per read
	maxDownload = 50000 // per download
	maxScan     = 20000 // lines scanned when filtering
	maxStreams  = 50    // containers followed at once
)

var (
	unitRe      = regexp.MustCompile(`^[A-Za-z0-9@._:\\-]{1,200}$`)
	containerRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	errRe       = regexp.MustCompile(`(?i)\b(panic|fatal|crit|critical|emerg|emergency|alert|error|errors|err|exception|traceback|failed|failure|segfault|oom|out of memory)\b`)
	warnRe      = regexp.MustCompile(`(?i)\b(warn|warning|warnings|deprecated|timeout|timed out|retrying)\b`)
)

// ValidSource reports whether s names a source this package can read.
func ValidSource(s string) error {
	switch s {
	case "system", "kernel", "procyon", "containers":
		return nil
	}
	if u, ok := strings.CutPrefix(s, "unit:"); ok && unitRe.MatchString(u) && !strings.HasPrefix(u, "-") {
		return nil
	}
	if c, ok := strings.CutPrefix(s, "container:"); ok && containerRe.MatchString(c) {
		return nil
	}
	return fmt.Errorf("unknown log source %q (use system, kernel, procyon, containers, unit:<name> or container:<name>)", s)
}

// ParseSince accepts Go durations ("15m", "1h30m") plus days ("7d").
// Empty or "all" means no limit.
func ParseSince(s string) (time.Duration, error) {
	s = strings.TrimSpace(s)
	if s == "" || s == "all" || s == "0" {
		return 0, nil
	}
	var d time.Duration
	var err error
	if n, ok := strings.CutSuffix(s, "d"); ok {
		var days int
		days, err = strconv.Atoi(n)
		d = time.Duration(days) * 24 * time.Hour
	} else {
		d, err = time.ParseDuration(s)
	}
	if err != nil || d < 0 || d > 366*24*time.Hour {
		return 0, fmt.Errorf("bad since %q (try 15m, 1h, 24h or 7d)", s)
	}
	return d, nil
}

// Normalize validates q and clamps its numbers. limit is the most lines allowed.
func (q *Query) Normalize(limit int) error {
	if err := ValidSource(q.Source); err != nil {
		return err
	}
	if q.Lines <= 0 {
		q.Lines = 500
	}
	q.Lines = min(q.Lines, limit)
	switch q.Level {
	case "", "all":
		q.Level = ""
	case "warn", "warning":
		q.Level = "warn"
	case "err", "error":
		q.Level = "err"
	default:
		return fmt.Errorf("bad level %q (use all, warn or err)", q.Level)
	}
	if len(q.Grep) > 200 {
		return errors.New("search text is too long")
	}
	return nil
}

// Match reports whether l passes the query's text and level filters.
func (q *Query) Match(l Line) bool {
	if q.Level == "err" && l.Level != "err" {
		return false
	}
	if q.Level == "warn" && l.Level == "" {
		return false
	}
	if q.Grep != "" && !containsFold(l.Text, q.Grep) && !containsFold(l.Source, q.Grep) {
		return false
	}
	return true
}

func (q *Query) filtered() bool { return q.Grep != "" || q.Level != "" }

func containsFold(s, sub string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// Classify guesses a level from the text of a line that has no structured level.
func Classify(text string) string {
	if errRe.MatchString(text) {
		return "err"
	}
	if warnRe.MatchString(text) {
		return "warn"
	}
	return ""
}

// priorityLevel maps a syslog priority (0-7) to a level.
func priorityLevel(p string) string {
	switch p {
	case "0", "1", "2", "3":
		return "err"
	case "4":
		return "warn"
	}
	return ""
}

// Reader runs the journalctl and docker commands. The zero value is ready to
// use. Command is swapped in tests.
type Reader struct {
	Command func(ctx context.Context, name string, args ...string) *exec.Cmd
	// Unit is Procyon's own systemd unit (default "procyon").
	Unit string
	// Self holds Procyon's own log when it isn't running under systemd.
	Self *Ring
}

func (r *Reader) cmd(ctx context.Context, name string, args ...string) *exec.Cmd {
	if r.Command != nil {
		return r.Command(ctx, name, args...)
	}
	return exec.CommandContext(ctx, name, args...)
}

func (r *Reader) unit() string {
	if r.Unit != "" {
		return r.Unit
	}
	return "procyon"
}

// selfFromJournal reports whether Procyon's own log should come from the
// journal: only when systemd started us (INVOCATION_ID) or there's no buffer.
func (r *Reader) selfFromJournal() bool {
	return r.Self == nil || os.Getenv("INVOCATION_ID") != ""
}

// journalArgs builds journalctl arguments for a source. n is the line count.
func (r *Reader) journalArgs(q Query, n int, follow bool) []string {
	args := []string{"--no-pager", "-o", "json", "-n", strconv.Itoa(n)}
	if follow {
		args = append(args, "-f")
	}
	if q.Since > 0 {
		args = append(args, "--since", "@"+strconv.FormatInt(time.Now().Add(-q.Since).Unix(), 10))
	}
	switch q.Level {
	case "err":
		args = append(args, "-p", "err")
	case "warn":
		args = append(args, "-p", "warning")
	}
	switch {
	case q.Source == "kernel":
		args = append(args, "-k")
	case q.Source == "procyon":
		args = append(args, "-u", r.unit())
	case strings.HasPrefix(q.Source, "unit:"):
		args = append(args, "-u", strings.TrimPrefix(q.Source, "unit:"))
	}
	return args
}

// dockerArgs builds `docker logs` arguments for one container.
func dockerArgs(name string, q Query, n int, follow bool) []string {
	args := []string{"logs", "--timestamps", "--tail", strconv.Itoa(n)}
	if follow {
		args = append(args, "--follow")
	}
	if q.Since > 0 {
		args = append(args, "--since", strconv.FormatInt(time.Now().Add(-q.Since).Unix(), 10))
	}
	return append(args, "--", name)
}

// ParseJournal parses one line of `journalctl -o json`.
func ParseJournal(b []byte) (Line, bool) {
	var e map[string]json.RawMessage
	if err := json.Unmarshal(b, &e); err != nil {
		return Line{}, false
	}
	str := func(k string) string {
		raw, ok := e[k]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s
		}
		// Non-UTF-8 fields come as byte arrays.
		var bs []byte
		var ints []int
		if json.Unmarshal(raw, &ints) == nil {
			for _, c := range ints {
				bs = append(bs, byte(c))
			}
			return strings.ToValidUTF8(string(bs), "?")
		}
		return ""
	}
	l := Line{Text: strings.TrimRight(str("MESSAGE"), "\r\n")}
	if us, err := strconv.ParseInt(str("__REALTIME_TIMESTAMP"), 10, 64); err == nil {
		l.Time = time.UnixMicro(us).UTC()
	}
	l.Source = str("SYSLOG_IDENTIFIER")
	if l.Source == "" {
		l.Source = str("_COMM")
	}
	if p := str("PRIORITY"); p != "" {
		l.Level = priorityLevel(p)
		// Many services log everything at "info"; still flag obvious errors.
		if l.Level == "" && p == "6" {
			if c := Classify(l.Text); c == "err" {
				l.Level = "warn"
			}
		}
	} else {
		l.Level = Classify(l.Text)
	}
	return l, true
}

// ParseDocker parses one line of `docker logs --timestamps`.
func ParseDocker(container, s string) Line {
	s = strings.TrimRight(s, "\r\n")
	l := Line{Source: container, Text: s}
	if ts, rest, ok := strings.Cut(s, " "); ok {
		if t, err := time.Parse(time.RFC3339Nano, ts); err == nil {
			l.Time, l.Text = t.UTC(), rest
		}
	}
	// Containers with a TTY use \r\n and sometimes ANSI colors.
	l.Text = stripANSI(strings.TrimRight(l.Text, "\r"))
	l.Level = Classify(l.Text)
	return l
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)

func stripANSI(s string) string {
	if !strings.Contains(s, "\x1b") {
		return s
	}
	return ansiRe.ReplaceAllString(s, "")
}

// ParseDmesg parses one line of `dmesg --time-format iso`.
func ParseDmesg(s string) Line {
	l := Line{Source: "kernel", Text: s}
	if ts, rest, ok := strings.Cut(s, " "); ok {
		for _, layout := range []string{"2006-01-02T15:04:05,999999-07:00", time.RFC3339Nano} {
			if t, err := time.Parse(layout, ts); err == nil {
				l.Time, l.Text = t.UTC(), rest
				break
			}
		}
	}
	l.Level = Classify(l.Text)
	return l
}

// scanLines splits command output, allowing long lines.
func scanLines(b []byte, fn func(string)) {
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	for sc.Scan() {
		fn(sc.Text())
	}
}

// Read returns the newest q.Lines lines of a source, oldest first.
func (r *Reader) Read(ctx context.Context, q Query) ([]Line, error) {
	n := q.Lines
	if q.filtered() {
		n = maxScan // read more, then filter down
	}
	var lines []Line
	var err error
	switch {
	case q.Source == "procyon" && !r.selfFromJournal():
		lines = r.Self.Lines(q.Since)
	case q.Source == "containers":
		lines, err = r.readAllContainers(ctx, q, n)
	case strings.HasPrefix(q.Source, "container:"):
		lines, err = r.readContainer(ctx, strings.TrimPrefix(q.Source, "container:"), q, n)
	default:
		lines, err = r.readJournal(ctx, q, n)
		if q.Source == "kernel" && (err != nil || len(lines) == 0) {
			// No journal (containers, WSL, volatile storage off): ask the kernel.
			if dl, derr := r.readDmesg(ctx); derr == nil {
				lines, err = dl, nil
				if q.Since > 0 {
					lines = newerThan(lines, time.Now().Add(-q.Since))
				}
			}
		}
	}
	if err != nil {
		return nil, err
	}
	return tail(filter(lines, q), q.Lines), nil
}

func newerThan(lines []Line, t time.Time) []Line {
	out := lines[:0:0]
	for _, l := range lines {
		if l.Time.IsZero() || !l.Time.Before(t) {
			out = append(out, l)
		}
	}
	return out
}

func filter(lines []Line, q Query) []Line {
	if !q.filtered() {
		return lines
	}
	out := lines[:0:0]
	for _, l := range lines {
		if q.Match(l) {
			out = append(out, l)
		}
	}
	return out
}

func tail(lines []Line, n int) []Line {
	if len(lines) > n {
		return lines[len(lines)-n:]
	}
	return lines
}

func (r *Reader) output(ctx context.Context, name string, args ...string) ([]byte, error) {
	c := r.cmd(ctx, name, args...)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, fmt.Errorf("%s is not installed on this server", name)
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("%s: %s", name, lastLine(msg))
	}
	return append(stdout.Bytes(), stderr.Bytes()...), nil
}

func (r *Reader) readJournal(ctx context.Context, q Query, n int) ([]Line, error) {
	c := r.cmd(ctx, "journalctl", r.journalArgs(q, n, false)...)
	var stdout, stderr bytes.Buffer
	c.Stdout, c.Stderr = &stdout, &stderr
	if err := c.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("journalctl is not installed, so system logs are unavailable (Procyon needs systemd-journald)")
		}
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return nil, fmt.Errorf("journalctl: %s", lastLine(msg))
	}
	var lines []Line
	scanLines(stdout.Bytes(), func(s string) {
		if l, ok := ParseJournal([]byte(s)); ok {
			lines = append(lines, l)
		}
	})
	return lines, nil
}

func (r *Reader) readDmesg(ctx context.Context) ([]Line, error) {
	out, err := r.output(ctx, "dmesg", "--time-format", "iso")
	if err != nil {
		return nil, err
	}
	var lines []Line
	scanLines(out, func(s string) { lines = append(lines, ParseDmesg(s)) })
	return lines, nil
}

func (r *Reader) readContainer(ctx context.Context, name string, q Query, n int) ([]Line, error) {
	// docker writes the container's stdout and stderr to ours; keep both.
	c := r.cmd(ctx, "docker", dockerArgs(name, q, n, false)...)
	var buf bytes.Buffer
	c.Stdout, c.Stderr = &buf, &buf
	if err := c.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) {
			return nil, errors.New("docker is not installed on this server")
		}
		return nil, fmt.Errorf("docker logs %s: %s", name, lastLine(buf.String()))
	}
	var lines []Line
	scanLines(buf.Bytes(), func(s string) { lines = append(lines, ParseDocker(name, s)) })
	// stdout and stderr were captured separately by docker; put them back in order.
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].Time.Before(lines[j].Time) })
	return lines, nil
}

func (r *Reader) readAllContainers(ctx context.Context, q Query, n int) ([]Line, error) {
	cs, err := r.Containers(ctx)
	if err != nil {
		return nil, err
	}
	var all []Line
	for _, c := range cs {
		lines, err := r.readContainer(ctx, c.Name, q, n)
		if err != nil {
			continue // a container removed mid-read shouldn't fail the whole view
		}
		all = append(all, lines...)
	}
	sort.SliceStable(all, func(i, j int) bool { return all[i].Time.Before(all[j].Time) })
	return all, nil
}

// Container is a container as listed on the Logs page.
type Container struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Status string `json:"status"`
	Image  string `json:"image"`
	App    string `json:"app,omitempty"` // Procyon app name, if managed by Procyon
}

// Containers lists every container, running or not.
func (r *Reader) Containers(ctx context.Context) ([]Container, error) {
	out, err := r.output(ctx, "docker", "ps", "-a", "--format",
		`{{.Names}}\t{{.State}}\t{{.Status}}\t{{.Image}}\t{{.Label "io.procyon.app"}}`)
	if err != nil {
		return nil, err
	}
	return parseContainers(string(out)), nil
}

func parseContainers(out string) []Container {
	var res []Container
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimRight(line, "\r"), "\t")
		if len(f) != 5 || !containerRe.MatchString(f[0]) {
			continue
		}
		res = append(res, Container{Name: f[0], State: f[1], Status: f[2], Image: f[3], App: f[4]})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res
}

// Unit is a systemd service.
type Unit struct {
	Name        string `json:"name"`
	Active      string `json:"active"` // active, inactive, failed...
	Sub         string `json:"sub"`    // running, exited, dead...
	Description string `json:"description"`
}

// Units lists systemd services.
func (r *Reader) Units(ctx context.Context) ([]Unit, error) {
	out, err := r.output(ctx, "systemctl", "list-units", "--type=service", "--all", "--no-legend", "--plain", "--no-pager")
	if err != nil {
		return nil, err
	}
	return parseUnits(string(out)), nil
}

func parseUnits(out string) []Unit {
	var res []Unit
	for _, line := range strings.Split(out, "\n") {
		f := strings.Fields(strings.TrimLeft(line, "●* "))
		if len(f) < 4 || !unitRe.MatchString(f[0]) {
			continue
		}
		res = append(res, Unit{Name: f[0], Active: f[2], Sub: f[3], Description: strings.Join(f[4:], " ")})
	}
	return res
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return "command failed"
}
