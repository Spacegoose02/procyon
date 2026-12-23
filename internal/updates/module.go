// Package updates finds newer images for apps, updates them on request or on
// a schedule, and rolls an update back when the new containers fail their
// health check. It serves /api/updates/ and implements server.Module and
// ai.ToolProvider.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/backups"
	"github.com/Spacegoose02/procyon/internal/docker"
	"github.com/Spacegoose02/procyon/internal/upgrade"
)

// AppStore is the part of apps.Manager this module uses.
type AppStore interface {
	Get(name string) (*apps.App, error)
	List(ctx context.Context) ([]apps.Status, error)
	Compose(ctx context.Context, name string, args ...string) (string, error)
}

// ComposeLiner is implemented by app stores that can hand over compose's
// output line by line (apps.Manager does); updates then show live progress.
type ComposeLiner interface {
	ComposeLines(ctx context.Context, name string, line func(string), args ...string) (string, error)
}

// Notifier receives events (monitor.Module implements it).
type Notifier interface {
	Notify(level, kind, subject, text string)
}

// Settings are the user's choices, kept in updates/settings.json.
type Settings struct {
	// CheckHours is how often every app is checked. 0 checks only by hand.
	CheckHours int `json:"checkHours"`
	// AutoSchedule is a cron expression for automatic updates ("" is off).
	AutoSchedule string `json:"autoSchedule"`
	// AutoAll updates every app on the schedule; otherwise only AutoApps.
	AutoAll  bool     `json:"autoAll"`
	AutoApps []string `json:"autoApps"`
	// HealthSeconds is how long an updated app has to come up healthy.
	HealthSeconds int `json:"healthSeconds"`
	// CleanupSchedule is a cron expression for removing images no container
	// uses ("" is off).
	CleanupSchedule string `json:"cleanupSchedule"`
	// CleanupAfterUpdate removes unused images after an update that put an
	// app on a new version.
	CleanupAfterUpdate bool `json:"cleanupAfterUpdate"`
}

// DefaultSettings checks twice a day, never updates by itself, and removes
// unused images weekly and after updates. Older settings files lack the
// cleanup fields, so they get these defaults too.
func DefaultSettings() Settings {
	return Settings{CheckHours: 12, HealthSeconds: 90, CleanupSchedule: DefaultCleanupSchedule, CleanupAfterUpdate: true}
}

// Validate checks settings from the API or the assistant.
func (s *Settings) Validate(known func(string) bool) error {
	if s.CheckHours < 0 || s.CheckHours > 24*7 {
		return errors.New("check interval must be 0 (by hand) to 168 hours")
	}
	if s.HealthSeconds < 10 || s.HealthSeconds > 900 {
		return errors.New("health check time must be 10 to 900 seconds")
	}
	s.AutoSchedule = strings.TrimSpace(s.AutoSchedule)
	if s.AutoSchedule != "" {
		if _, err := backups.ParseSchedule(s.AutoSchedule); err != nil {
			return err
		}
	}
	s.CleanupSchedule = strings.TrimSpace(s.CleanupSchedule)
	if s.CleanupSchedule != "" {
		if _, err := backups.ParseSchedule(s.CleanupSchedule); err != nil {
			return fmt.Errorf("cleanup schedule: %w", err)
		}
	}
	seen := map[string]bool{}
	out := []string{}
	for _, a := range s.AutoApps {
		if !known(a) {
			return fmt.Errorf("unknown app %q", a)
		}
		if !seen[a] {
			seen[a] = true
			out = append(out, a)
		}
	}
	sort.Strings(out)
	s.AutoApps = out
	return nil
}

// Image is the check result for one image of an app.
type Image struct {
	Image  string `json:"image"`
	Local  string `json:"local,omitempty"`  // digest of the image on this server
	Remote string `json:"remote,omitempty"` // digest the registry has for the tag
	// Status: current, available, skipped (this version failed before),
	// pinned (by digest), missing (not pulled yet), error.
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
	// Version is what this server runs (its version label, or a short
	// digest); Latest is what the registry has, set when they differ.
	Version string `json:"version,omitempty"`
	Latest  string `json:"latest,omitempty"`
	// RemoteLabel is the registry image's raw version label once it has
	// been looked up for Remote ("" when it has none).
	RemoteLabel *string `json:"remoteLabel,omitempty"`
}

// Saved is an image kept for a rollback: the tag and the image it pointed
// to before the last update.
type Saved struct {
	Image string `json:"image"`
	ID    string `json:"id"`
}

// Result is the outcome of one update or rollback.
type Result struct {
	App     string    `json:"app"`
	Time    time.Time `json:"time"`
	Trigger string    `json:"trigger"` // manual, schedule, assistant
	// Outcome: updated, current (nothing new), rolled-back (the update failed
	// its health check and the old version is back), rollback (by hand),
	// failed.
	Outcome string `json:"outcome"`
	Text    string `json:"text"`
	Output  string `json:"output,omitempty"`
}

// AppState is what the module remembers about one app.
type AppState struct {
	Images   []Image   `json:"images,omitempty"`
	Checked  time.Time `json:"checked,omitempty"`
	Rollback []Saved   `json:"rollback,omitempty"`
	// Bad are digests that failed a health check; automatic updates skip
	// them until the registry has something newer.
	Bad  []string `json:"bad,omitempty"`
	Last *Result  `json:"last,omitempty"`
}

type state struct {
	LastCheck time.Time            `json:"lastCheck,omitempty"`
	Apps      map[string]*AppState `json:"apps"`
	History   []Result             `json:"history"`
	Cleanup   *Cleanup             `json:"cleanup,omitempty"` // the last image cleanup
}

const maxHistory = 100

// Module is the updates feature.
type Module struct {
	Dir    string // <state>/updates
	Apps   AppStore
	Notify Notifier
	Reg    *Registry
	// Docker runs the docker CLI (swapped in tests).
	Docker func(ctx context.Context, args ...string) (string, error)
	Now    func() time.Time
	Sleep  func(ctx context.Context, d time.Duration) error
	// FreeSpace reports the free bytes on Docker's disk (swapped in tests).
	FreeSpace func(ctx context.Context) (int64, error)

	// Self checks for a newer Procyon. Nil in builds that never check.
	Self func(ctx context.Context) (*upgrade.Check, error)
	// Host runs a command on the server and AptLists is apt's list folder
	// (both swapped in tests).
	Host     func(ctx context.Context, name string, args ...string) (string, error)
	AptLists string
	aptTried time.Time // used only by Run

	mu       sync.Mutex // guards st and settings files
	st       *state
	updateMu sync.Mutex // one update or rollback at a time
	busy     map[string]string
	checking bool
	batch    bool // an "update all" run is going
	cleaning bool // an image cleanup is running

	pmu      sync.Mutex // guards progress
	progress map[string]*Progress
}

// New loads the module's state from <data>/updates.
func New(data string, store AppStore) *Module {
	return &Module{Dir: filepath.Join(data, "updates"), Apps: store, Reg: &Registry{}, busy: map[string]string{}}
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) docker(ctx context.Context, args ...string) (string, error) {
	if m.Docker != nil {
		return m.Docker(ctx, args...)
	}
	return docker.Run(ctx, args...)
}

func (m *Module) sleep(ctx context.Context, d time.Duration) error {
	if m.Sleep != nil {
		return m.Sleep(ctx, d)
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}

func (m *Module) notify(level, app, text string) {
	if m.Notify != nil {
		m.Notify.Notify(level, "updates", app, text)
	}
}

// Settings returns the saved settings or the defaults.
func (m *Module) Settings() Settings {
	s := DefaultSettings()
	if b, err := os.ReadFile(filepath.Join(m.Dir, "settings.json")); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

// SaveSettings validates and stores settings.
func (m *Module) SaveSettings(s Settings) (Settings, error) {
	known := func(name string) bool { _, err := m.Apps.Get(name); return err == nil }
	if err := s.Validate(known); err != nil {
		return s, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	b, _ := json.MarshalIndent(s, "", "  ")
	return s, writeFile(filepath.Join(m.Dir, "settings.json"), b)
}

// load returns the state; callers hold m.mu.
func (m *Module) load() *state {
	if m.st != nil {
		return m.st
	}
	st := &state{Apps: map[string]*AppState{}}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "state.json")); err == nil {
		_ = json.Unmarshal(b, st)
		if st.Apps == nil {
			st.Apps = map[string]*AppState{}
		}
	}
	m.st = st
	return st
}

// save writes the state; callers hold m.mu.
func (m *Module) save() error {
	b, _ := json.MarshalIndent(m.st, "", "  ")
	return writeFile(filepath.Join(m.Dir, "state.json"), b)
}

func (m *Module) appState(st *state, name string) *AppState {
	a := st.Apps[name]
	if a == nil {
		a = &AppState{}
		st.Apps[name] = a
	}
	return a
}

// record stores a result in the app's state and the history.
func (m *Module) record(r Result) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.load()
	r.Output = tail(r.Output, 4000)
	m.appState(st, r.App).Last = &r
	st.History = append([]Result{r}, st.History...)
	if len(st.History) > maxHistory {
		st.History = st.History[:maxHistory]
	}
	_ = m.save()
}

func writeFile(path string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// tail keeps the last n bytes of s, starting at a line.
func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[len(s)-n:]
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[i+1:]
	}
	return "…\n" + s
}

func short(d string) string {
	d = strings.TrimPrefix(d, "sha256:")
	if len(d) > 12 {
		return d[:12]
	}
	return d
}

// Run checks for updates every CheckHours and runs automatic updates on
// their schedule. It returns when ctx ends.
func (m *Module) Run(ctx context.Context) {
	for {
		next := m.now().Truncate(time.Minute).Add(time.Minute)
		if m.sleep(ctx, next.Sub(m.now())) != nil {
			return
		}
		m.Tick(ctx, next)
	}
}

// Tick does what is due at t: a check when the last one is CheckHours old, a
// refresh of apt's package lists when they are a day old (unless checks are off),
// automatic updates when their schedule matches, and the image cleanup when
// its schedule matches.
func (m *Module) Tick(ctx context.Context, t time.Time) {
	s := m.Settings()
	m.mu.Lock()
	last := m.load().LastCheck
	m.mu.Unlock()
	if c, err := parseSchedule(s.AutoSchedule); err == nil && c != nil && c.Match(t) {
		m.AutoUpdate(ctx, s)
	} else if s.CheckHours > 0 && t.Sub(last) >= time.Duration(s.CheckHours)*time.Hour {
		_, _ = m.CheckAll(ctx)
	}
	if s.CheckHours > 0 {
		m.refreshLists(ctx)
	}
	if c, err := parseSchedule(s.CleanupSchedule); err == nil && c != nil && c.Match(t) {
		_, _ = m.Cleanup(ctx, "schedule")
	}
}

// AutoUpdate checks every app, then updates the ones chosen for automatic
// updates that have a new version that has not failed before. The image
// cleanup after updates runs once, after the last one.
func (m *Module) AutoUpdate(ctx context.Context, s Settings) []Result {
	list, err := m.CheckAll(ctx)
	if err != nil {
		return nil
	}
	var names []string
	for _, a := range list {
		if a.Available && (s.AutoAll || slices.Contains(s.AutoApps, a.Name)) {
			names = append(names, a.Name)
		}
	}
	return m.UpdateMany(ctx, names, "schedule")
}

// UpdateMany updates apps one at a time, then runs the image cleanup once
// if any of them moved to a new version and the settings ask for it.
func (m *Module) UpdateMany(ctx context.Context, names []string, trigger string) []Result {
	var res []Result
	updated := false
	for _, n := range names {
		r, _ := m.updateNamed(ctx, n, trigger)
		res = append(res, r)
		updated = updated || r.Outcome == "updated"
	}
	if updated {
		m.cleanupAfterUpdate(ctx)
	}
	return res
}
