// Package firstrun is the welcome wizard a new server shows once, right after
// the admin password is set: server name, timezone, a network check, where app
// data lives, the AI assistant and a few starter apps. Every step is optional
// and the whole wizard can be skipped.
//
// Servers that already had a password when this feature arrived, and servers
// set up by restoring a configuration backup, never see the wizard.
package firstrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// StateFile is the wizard's state in the Procyon state folder. It is kept in
// configuration backups, so a restored server keeps "done".
const StateFile = "firstrun.json"

// State is saved to StateFile.
type State struct {
	Pending bool      `json:"pending"`
	Since   time.Time `json:"since,omitzero"`    // when the wizard became pending
	Done    time.Time `json:"done,omitzero"`     // when it was finished or skipped
	Skipped bool      `json:"skipped,omitempty"` // true when the user skipped it
}

// Settings is what the wizard reads and writes in Procyon's own settings.
type Settings interface {
	AppDataRoot() string
	Timezone() string
	Update(appData, tz string) error
}

// Module implements server.Module and ai.ToolProvider.
type Module struct {
	Dir      string // Procyon state folder
	Settings Settings
	// NeedsSetup reports whether no admin password is set yet.
	NeedsSetup func() bool
	// RestoredAt is when a configuration backup was last restored (zero if
	// never). A restore after the wizard became pending finishes it.
	RestoredAt func() time.Time

	HostsFile   string // /etc/hosts
	ZoneinfoDir string // /usr/share/zoneinfo
	// Run runs a command (hostnamectl, timedatectl). Tests replace it.
	Run func(ctx context.Context, name string, args ...string) error
	// Hostname reads the current host name. Tests replace it.
	Hostname func() (string, error)

	mu sync.Mutex
}

// New returns a module with production defaults and settles the wizard's
// state: pending on a fresh install, done on a server that was already set up.
func New(dir string, set Settings, needsSetup func() bool, restoredAt func() time.Time) *Module {
	m := &Module{
		Dir: dir, Settings: set, NeedsSetup: needsSetup, RestoredAt: restoredAt,
		HostsFile: "/etc/hosts", ZoneinfoDir: "/usr/share/zoneinfo",
		Run: func(ctx context.Context, name string, args ...string) error {
			out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
			if err != nil {
				return fmt.Errorf("%s: %v: %s", name, err, strings.TrimSpace(string(out)))
			}
			return nil
		},
		Hostname: os.Hostname,
	}
	_ = m.Init()
	return m
}

// Init creates the state file when it is missing. A fresh install (no
// password yet) gets a pending wizard; an existing server does not.
func (m *Module) Init() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, err := os.Stat(m.path()); err == nil {
		return nil
	}
	st := State{}
	if m.NeedsSetup != nil && m.NeedsSetup() {
		st = State{Pending: true, Since: time.Now().UTC()}
	}
	return m.saveLocked(st)
}

// Pending reports whether the wizard should be shown.
func (m *Module) Pending() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.loadLocked()
	if !st.Pending {
		return false
	}
	if m.RestoredAt != nil {
		if at := m.RestoredAt(); !at.IsZero() && at.After(st.Since) {
			// The server was set up from a backup; there's nothing to welcome.
			st.Pending, st.Done = false, at
			_ = m.saveLocked(st)
			return false
		}
	}
	return true
}

// Finish marks the wizard done.
func (m *Module) Finish(skipped bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.loadLocked()
	st.Pending, st.Skipped, st.Done = false, skipped, time.Now().UTC()
	return m.saveLocked(st)
}

// Reopen makes the wizard pending again (Settings → "Run the welcome wizard").
func (m *Module) Reopen() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.saveLocked(State{Pending: true, Since: time.Now().UTC()})
}

func (m *Module) path() string { return filepath.Join(m.Dir, StateFile) }

func (m *Module) loadLocked() State {
	var st State
	if b, err := os.ReadFile(m.path()); err == nil {
		_ = json.Unmarshal(b, &st)
	}
	return st
}

func (m *Module) saveLocked(st State) error {
	b, _ := json.MarshalIndent(st, "", "  ")
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	tmp := m.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.path())
}

// ---------- server name ----------

var hostnameRE = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// ValidHostname checks a single-label host name (RFC 1123): letters, digits
// and hyphens, up to 63 characters, not starting or ending with a hyphen.
// Upper case is folded to lower case.
func ValidHostname(name string) (string, error) {
	n := strings.ToLower(strings.TrimSpace(name))
	if !hostnameRE.MatchString(n) {
		return "", errors.New("server name must be 1 to 63 letters, digits or hyphens, and can't start or end with a hyphen")
	}
	if strings.Trim(n, "0123456789") == "" {
		return "", errors.New("server name can't be only digits")
	}
	return n, nil
}

// SetHostname renames the server with hostnamectl and points the 127.0.1.1
// line of /etc/hosts at the new name, as the Debian installer sets it up, so
// sudo and local lookups keep working.
func (m *Module) SetHostname(ctx context.Context, name string) (string, error) {
	n, err := ValidHostname(name)
	if err != nil {
		return "", err
	}
	if cur, _ := m.Hostname(); cur == n {
		return n, nil
	}
	if err := m.Run(ctx, "hostnamectl", "set-hostname", n); err != nil {
		return "", err
	}
	if err := rewriteHosts(m.HostsFile, n); err != nil {
		return n, fmt.Errorf("renamed, but couldn't update %s: %w", m.HostsFile, err)
	}
	return n, nil
}

// rewriteHosts sets the names on the 127.0.1.1 line, or adds the line.
func rewriteHosts(path, name string) error {
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	fi, statErr := os.Stat(path)
	mode := os.FileMode(0o644)
	if statErr == nil {
		mode = fi.Mode().Perm()
	}
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(b) == 0 {
		lines = nil
	}
	found := false
	for i, l := range lines {
		f := strings.Fields(l)
		if len(f) > 0 && f[0] == "127.0.1.1" {
			lines[i] = "127.0.1.1\t" + name
			found = true
		}
	}
	if !found {
		lines = append(lines, "127.0.1.1\t"+name)
	}
	tmp := path + ".procyon.tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(lines, "\n")+"\n"), mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ---------- timezone ----------

var tzRE = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_+\-]*(/[A-Za-z0-9_+\-]+){0,2}$`)

// ValidTimezone checks an IANA name such as Europe/London against the
// server's zoneinfo folder.
func (m *Module) ValidTimezone(tz string) error {
	if !tzRE.MatchString(tz) || strings.Contains(tz, "..") {
		return fmt.Errorf("%q is not a timezone name like Europe/London", tz)
	}
	fi, err := os.Stat(filepath.Join(m.ZoneinfoDir, tz))
	if err != nil || fi.IsDir() {
		return fmt.Errorf("unknown timezone %q", tz)
	}
	return nil
}

// SetTimezone sets the server's clock timezone and Procyon's default for
// new apps ({{TZ}} in templates).
func (m *Module) SetTimezone(ctx context.Context, tz string) error {
	if err := m.ValidTimezone(tz); err != nil {
		return err
	}
	if err := m.Run(ctx, "timedatectl", "set-timezone", tz); err != nil {
		return err
	}
	return m.Settings.Update("", tz)
}
