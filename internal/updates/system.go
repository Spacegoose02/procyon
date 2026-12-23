package updates

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/upgrade"
)

const (
	aptLists   = "/var/lib/apt/lists"
	rebootFile = "/run/reboot-required"
	// aptEvery is how old the package lists may get before Procyon refreshes them.
	aptEvery = 24 * time.Hour
	// maxPackages keeps the answer small enough for the assistant.
	maxPackages = 100
)

// Package is a Debian package that has an update.
type Package struct {
	Name     string `json:"name"`
	From     string `json:"from,omitempty"` // empty for a package that would be added
	To       string `json:"to"`
	Security bool   `json:"security,omitempty"`
}

// System is what this server itself could update: its packages and Procyon.
type System struct {
	Procyon       *upgrade.Check `json:"procyon,omitempty"`
	ProcyonError  string         `json:"procyonError,omitempty"`
	Count         int            `json:"count"`
	Security      int            `json:"security"`
	Packages      []Package      `json:"packages"` // security updates first, at most maxPackages
	PackagesError string         `json:"packagesError,omitempty"`
	ListsUpdated  *time.Time     `json:"listsUpdated,omitempty"` // when apt last fetched its package lists
	RebootNeeded  bool           `json:"rebootNeeded"`
}

// host runs a command on this server.
func (m *Module) host(ctx context.Context, name string, args ...string) (string, error) {
	if m.Host != nil {
		return m.Host(ctx, name, args...)
	}
	c := exec.CommandContext(ctx, name, args...)
	c.Env = append(os.Environ(), "LC_ALL=C", "DEBIAN_FRONTEND=noninteractive")
	out, err := c.CombinedOutput()
	return string(out), err
}

// Inst libc6 [2.36-9] (2.36-10 Debian-Security:12/stable-security [amd64])
var instLine = regexp.MustCompile(`^Inst (\S+) (?:\[([^\]]+)\] )?\((\S+) ?([^)]*)`)

func parseInst(out string) []Package {
	res := []Package{}
	for line := range strings.Lines(out) {
		if f := instLine.FindStringSubmatch(line); f != nil {
			res = append(res, Package{Name: f[1], From: f[2], To: f[3], Security: strings.Contains(strings.ToLower(f[4]), "security")})
		}
	}
	slices.SortStableFunc(res, func(a, b Package) int {
		if a.Security != b.Security {
			if a.Security {
				return -1
			}
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return res
}

func (m *Module) listsTime() (t time.Time) {
	dir := m.AptLists
	if dir == "" {
		dir = aptLists
	}
	for _, p := range []string{dir, filepath.Join(dir, "partial")} {
		if st, err := os.Stat(p); err == nil && st.ModTime().After(t) {
			t = st.ModTime()
		}
	}
	return t
}

// CheckSystem lists what an "apt full-upgrade" would change, from the package
// lists apt already has, and whether a newer Procyon is out. It changes nothing.
func (m *Module) CheckSystem(ctx context.Context) System {
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	s := System{Packages: []Package{}}
	if m.Self != nil {
		c, err := m.Self(ctx)
		if err != nil {
			s.ProcyonError = err.Error()
		} else {
			s.Procyon = &upgrade.Check{Current: c.Current, Latest: c.Latest, Available: c.Available, URL: c.URL}
		}
	}
	// -s only simulates, so it needs no lock and works while apt is busy.
	out, err := m.host(ctx, "apt-get", "-s", "-q", "-o", "Debug::NoLocking=1", "dist-upgrade")
	if err != nil {
		s.PackagesError = "apt couldn't say which packages have updates: " + tail(strings.TrimSpace(out+" "+err.Error()), 300)
		if errors.Is(err, exec.ErrNotFound) {
			s.PackagesError = "this server doesn't use apt"
		}
		return s
	}
	all := parseInst(out)
	s.Count = len(all)
	for _, p := range all {
		if p.Security {
			s.Security++
		}
	}
	s.Packages = all[:min(len(all), maxPackages)]
	if t := m.listsTime(); !t.IsZero() {
		s.ListsUpdated = &t
	}
	_, err = os.Stat(rebootFile)
	s.RebootNeeded = err == nil
	return s
}

// refreshLists fetches apt's package lists when they are a day old, because
// Debian doesn't do that by itself. It installs nothing.
func (m *Module) refreshLists(ctx context.Context) {
	t := m.listsTime()
	if t.IsZero() || m.now().Sub(t) < aptEvery || m.now().Sub(m.aptTried) < aptEvery {
		return
	}
	m.aptTried = m.now()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	if out, err := m.host(ctx, "apt-get", "update", "-q"); err != nil {
		m.notify("warn", "", "Couldn't refresh the server's package lists: "+tail(strings.TrimSpace(out), 300))
	}
}
