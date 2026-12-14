// Package fun keeps Procyon's lighter side: settings for Baxter the raccoon
// mascot, celebrations when a backup or parity check finishes, and the
// crash-free streak and badges on the dashboard.
//
// It watches Monitoring's event log (Observe is chained onto Events.OnAdd in
// main.go): an app crash resets the streak, and a finished backup or parity
// check becomes a celebration the web UI shows once. Baxter's mood comes from
// the latest Doctor report. Everything here can be turned off in Settings,
// and nothing here changes the server.
package fun

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"
)

// Settings are the switches in Settings → Fun touches. All on by default.
type Settings struct {
	Mascot       bool `json:"mascot"`       // Baxter on the dashboard, sidebar, empty pages and errors
	Celebrations bool `json:"celebrations"` // confetti when a backup or parity check finishes
	Badges       bool `json:"badges"`       // crash-free streak and badges on the dashboard
	// Name is what the mascot is called in the UI and by the assistant.
	Name string `json:"name"`
}

// DefaultName is the mascot's name until the owner picks another.
const DefaultName = "Baxter"

// maxName is the longest mascot name, in characters.
const maxName = 24

// DefaultSettings has everything on.
func DefaultSettings() Settings {
	return Settings{Mascot: true, Celebrations: true, Badges: true, Name: DefaultName}
}

// CleanName trims a mascot name, drops control characters, folds runs of
// spaces into one and cuts it to maxName characters. An empty name (or a
// settings file from before names) gives DefaultName.
func CleanName(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }), " ")
	if r := []rune(s); len(r) > maxName {
		s = strings.TrimSpace(string(r[:maxName]))
	}
	if s == "" {
		return DefaultName
	}
	return s
}

// Incident is the event that last reset the streak.
type Incident struct {
	T    time.Time `json:"t"`
	App  string    `json:"app,omitempty"`
	Text string    `json:"text"`
}

// Celebration is a finished backup or parity check to cheer for once.
type Celebration struct {
	ID   int64     `json:"id"`
	T    time.Time `json:"t"`
	Kind string    `json:"kind"` // backup, parity
	Text string    `json:"text"`
}

// state is saved in <Dir>/fun/state.json.
type state struct {
	Since        time.Time     `json:"since"` // start of the current crash-free streak
	Best         int           `json:"best"`  // longest streak in days
	LastIncident *Incident     `json:"lastIncident,omitempty"`
	Backups      int           `json:"backups"` // finished backups counted since this feature arrived
	Parity       int           `json:"parity"`  // finished parity checks and syncs
	Seq          int64         `json:"seq"`
	Celebrations []Celebration `json:"celebrations"`
}

// maxCelebrations is how many recent celebrations are kept.
const maxCelebrations = 20

// celebrateFor is how long a celebration stays new for the web UI: a
// browser opened the next morning still gets the confetti once.
const celebrateFor = 24 * time.Hour

// Event is the part of a Monitoring event this module reads.
type Event struct {
	T       time.Time
	Level   string
	Kind    string
	Subject string
	Text    string
}

// Module serves /api/fun.
type Module struct {
	Dir string // state folder; files go in <Dir>/fun/
	// Health returns the latest Doctor counts (ok=false before the first
	// report). Baxter's mood follows it.
	Health func() (fail, warn int, ok bool)
	// UptimeFile is /proc/uptime (tests point it elsewhere).
	UptimeFile string
	Now        func() time.Time

	mu       sync.Mutex
	settings Settings
	st       state
	loaded   bool // state.json existed
}

// New loads saved settings and state from <data>/fun.
func New(data string) *Module {
	m := &Module{Dir: filepath.Join(data, "fun"), UptimeFile: "/proc/uptime", settings: DefaultSettings()}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "settings.json")); err == nil {
		var s Settings
		if json.Unmarshal(b, &s) == nil {
			s.Name = CleanName(s.Name)
			m.settings = s
		}
	}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "state.json")); err == nil {
		if json.Unmarshal(b, &m.st) == nil {
			m.loaded = true
		}
	}
	return m
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now().UTC()
}

// Seed starts the streak from the event log the first time this module runs,
// so a server that has been calm for weeks doesn't start at day 0. evs is
// Monitoring's log, in any order. It does nothing once state.json exists.
func (m *Module) Seed(evs []Event) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.loaded {
		return
	}
	m.loaded = true
	start := m.now()
	var last *Incident
	for _, e := range evs {
		if e.T.Before(start) {
			start = e.T // the oldest event: Procyon has watched since then
		}
		if inc, ok := incident(e); ok && (last == nil || e.T.After(last.T)) {
			last = &inc
		}
	}
	m.st.Since = start
	if last != nil {
		m.st.Since, m.st.LastIncident = last.T, last
	}
	_ = m.saveLocked()
}

// stopCodes are exit codes from stopping a container on purpose (Ctrl-C,
// docker stop's SIGTERM, and its SIGKILL after the timeout). They aren't
// crashes. An out-of-memory kill is logged as its own event.
var stopCodes = map[string]bool{"0": true, "130": true, "137": true, "143": true}

// incident reports whether e is an app crash: a container that exited with
// an error code or ran out of memory.
func incident(e Event) (Incident, bool) {
	if e.Kind != "container" {
		return Incident{}, false
	}
	if i := strings.LastIndex(e.Text, " exited with code "); i >= 0 {
		code := strings.TrimSpace(e.Text[i+len(" exited with code "):])
		if _, err := strconv.Atoi(code); err != nil || stopCodes[code] {
			return Incident{}, false
		}
		return Incident{T: e.T, App: e.Subject, Text: e.Text}, true
	}
	if e.Level == "err" && strings.Contains(e.Text, "ran out of memory") {
		return Incident{T: e.T, App: e.Subject, Text: e.Text}, true
	}
	return Incident{}, false
}

// celebration reports whether e is a finished backup or parity check.
func celebration(e Event) (kind string, ok bool) {
	if e.Level != "info" {
		return "", false
	}
	switch {
	case e.Kind == "backup" && strings.HasPrefix(e.Text, "Backup ") && strings.Contains(e.Text, " finished"):
		return "backup", true
	case e.Kind == "storage" && e.Subject == "parity" && strings.Contains(e.Text, " finished"):
		return "parity", true
	}
	return "", false
}

// Observe sees every new Monitoring event.
func (m *Module) Observe(e Event) {
	if e.T.IsZero() {
		e.T = m.now()
	}
	inc, isInc := incident(e)
	kind, isCel := celebration(e)
	if !isInc && !isCel {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if isInc {
		if d := days(m.st.Since, e.T); d > m.st.Best {
			m.st.Best = d
		}
		m.st.Since, m.st.LastIncident = e.T, &inc
	}
	if isCel {
		if kind == "backup" {
			m.st.Backups++
		} else {
			m.st.Parity++
		}
		m.st.Seq++
		m.st.Celebrations = append(m.st.Celebrations, Celebration{ID: m.st.Seq, T: e.T, Kind: kind, Text: e.Text})
		if over := len(m.st.Celebrations) - maxCelebrations; over > 0 {
			m.st.Celebrations = append([]Celebration(nil), m.st.Celebrations[over:]...)
		}
	}
	_ = m.saveLocked()
}

func days(from, to time.Time) int {
	if from.IsZero() || to.Before(from) {
		return 0
	}
	return int(to.Sub(from) / (24 * time.Hour))
}

func (m *Module) saveLocked() error {
	return writeJSON(filepath.Join(m.Dir, "state.json"), m.st)
}

func writeJSON(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Settings returns the current switches.
func (m *Module) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

// SetSettings saves the switches and the mascot's name (cleaned with
// CleanName).
func (m *Module) SetSettings(s Settings) error {
	s.Name = CleanName(s.Name)
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := writeJSON(filepath.Join(m.Dir, "settings.json"), s); err != nil {
		return err
	}
	m.settings = s
	return nil
}

// uptimeDays reads how long the host has been up.
func (m *Module) uptimeDays() int {
	b, err := os.ReadFile(m.UptimeFile)
	if err != nil {
		return 0
	}
	f := strings.Fields(string(b))
	if len(f) == 0 {
		return 0
	}
	s, err := strconv.ParseFloat(f[0], 64)
	if err != nil || s < 0 {
		return 0
	}
	return int(s / 86400)
}

// Badge is one milestone. Earned badges show on the dashboard; the next
// unearned one in each track shows its progress.
type Badge struct {
	ID     string `json:"id"`
	Track  string `json:"track"` // streak, uptime, backups, parity
	Label  string `json:"label"`
	Desc   string `json:"desc"`
	Goal   int    `json:"goal"`
	Have   int    `json:"have"`
	Earned bool   `json:"earned"`
}

type milestone struct {
	goal        int
	label, desc string
}

var tracks = []struct {
	name  string
	steps []milestone
}{
	{"streak", []milestone{
		{1, "Steady paws", "A full day without an app crash"},
		{7, "One calm week", "7 days without an app crash"},
		{30, "Month of calm", "30 days without an app crash"},
		{100, "100 days, no crashes", "100 days without an app crash"},
		{365, "Year of the raccoon", "A whole year without an app crash"},
	}},
	{"uptime", []milestone{
		{7, "Up all week", "The server has been up for 7 days"},
		{30, "Night owl", "The server has been up for 30 days"},
		{100, "Never sleeps", "The server has been up for 100 days"},
	}},
	{"backups", []milestone{
		{1, "First stash", "Your first backup finished"},
		{10, "Squirrel mode", "10 backups finished"},
		{100, "Hoarder", "100 backups finished"},
	}},
	{"parity", []milestone{
		{1, "Double-checked", "Your first parity check or sync finished"},
		{10, "Bit perfect", "10 parity checks or syncs finished"},
	}},
}

// badges lists earned badges and, per track, the next one to earn.
func badges(have map[string]int) []Badge {
	var res []Badge
	for _, t := range tracks {
		for _, s := range t.steps {
			b := Badge{ID: t.name + "-" + strconv.Itoa(s.goal), Track: t.name, Label: s.label, Desc: s.desc, Goal: s.goal, Have: have[t.name]}
			b.Earned = b.Have >= s.goal
			res = append(res, b)
			if !b.Earned {
				break // only the next goal of each track
			}
		}
	}
	return res
}

// Status is what GET /api/fun returns.
type Status struct {
	Settings Settings `json:"settings"`
	// Mood is Baxter's mood: happy (Doctor found nothing), worried (warnings),
	// alarmed (problems) or sleepy (no Doctor report yet).
	Mood   string `json:"mood"`
	Health struct {
		Fail int `json:"fail"`
		Warn int `json:"warn"`
	} `json:"health"`
	Streak struct {
		Days         int       `json:"days"`
		Since        time.Time `json:"since"`
		Best         int       `json:"best"`
		LastIncident *Incident `json:"lastIncident,omitempty"`
	} `json:"streak"`
	UptimeDays   int           `json:"uptimeDays"`
	Backups      int           `json:"backups"`
	Parity       int           `json:"parity"`
	Badges       []Badge       `json:"badges"`
	Celebrations []Celebration `json:"celebrations"` // from the last 24 hours, oldest first
}

// Mood maps Doctor counts to Baxter's mood.
func Mood(fail, warn int, ok bool) string {
	switch {
	case !ok:
		return "sleepy"
	case fail > 0:
		return "alarmed"
	case warn > 0:
		return "worried"
	}
	return "happy"
}

// Status returns the mood, streak, badges and recent celebrations.
func (m *Module) Status() Status {
	var s Status
	fail, warn, ok := 0, 0, false
	if m.Health != nil {
		fail, warn, ok = m.Health()
	}
	s.Mood = Mood(fail, warn, ok)
	s.Health.Fail, s.Health.Warn = fail, warn
	s.UptimeDays = m.uptimeDays()
	now := m.now()

	m.mu.Lock()
	s.Settings = m.settings
	st := m.st
	cels := append([]Celebration(nil), m.st.Celebrations...)
	m.mu.Unlock()

	if st.Since.IsZero() {
		st.Since = now
	}
	s.Streak.Days, s.Streak.Since, s.Streak.LastIncident = days(st.Since, now), st.Since, st.LastIncident
	s.Streak.Best = max(st.Best, s.Streak.Days)
	s.Backups, s.Parity = st.Backups, st.Parity
	s.Badges = badges(map[string]int{"streak": s.Streak.Days, "uptime": s.UptimeDays, "backups": st.Backups, "parity": st.Parity})
	s.Celebrations = []Celebration{}
	for _, c := range cels {
		if now.Sub(c.T) <= celebrateFor {
			s.Celebrations = append(s.Celebrations, c)
		}
	}
	return s
}

var errBadInput = errors.New("bad input")
