// Package layout keeps each user's dashboard layout: the order, size and
// visibility of dashboard widgets, the density (compact, comfy or TV) and
// whether the menu is a sidebar or a top bar. The web UI (web/layout.js)
// applies it; see docs/LAYOUT.md.
package layout

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Densities and navigation styles.
const (
	DensityCompact = "compact"
	DensityComfy   = "comfy"
	DensityTV      = "tv"
	NavSide        = "side"
	NavTop         = "top"
)

// Grid limits. The dashboard is 12 columns wide; heights are in rows of
// RowPx pixels, and 0 means "fit the content".
const (
	Columns    = 12
	MaxRows    = 24
	MaxWidgets = 200
)

// File is the layout file in the Procyon state folder. It is part of
// configuration backups.
const File = "layout.json"

// Widget is one dashboard block's place in the layout.
type Widget struct {
	ID     string `json:"id"`
	W      int    `json:"w,omitempty"` // columns, 1 to 12; 0 = the widget's default
	H      int    `json:"h,omitempty"` // rows, 1 to 24; 0 = fit the content
	Hidden bool   `json:"hidden,omitempty"`
}

// Layout is one user's dashboard layout. Widgets are in display order;
// widgets the UI knows but the list doesn't name keep their default place.
type Layout struct {
	Density string   `json:"density"`
	Nav     string   `json:"nav"`
	Widgets []Widget `json:"widgets"`
}

// Default is the layout before a user changes anything.
func Default() Layout { return Layout{Density: DensityComfy, Nav: NavSide, Widgets: []Widget{}} }

var idRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_.:-]{0,63}$`)

// Validate normalizes and checks a layout.
func (l *Layout) Validate() error {
	l.Density = strings.ToLower(strings.TrimSpace(l.Density))
	l.Nav = strings.ToLower(strings.TrimSpace(l.Nav))
	if l.Density == "" {
		l.Density = DensityComfy
	}
	if l.Nav == "" {
		l.Nav = NavSide
	}
	if l.Widgets == nil {
		l.Widgets = []Widget{}
	}
	var errs []string
	switch l.Density {
	case DensityCompact, DensityComfy, DensityTV:
	default:
		errs = append(errs, "density must be compact, comfy or tv")
	}
	if l.Nav != NavSide && l.Nav != NavTop {
		errs = append(errs, "nav must be side or top")
	}
	if len(l.Widgets) > MaxWidgets {
		errs = append(errs, fmt.Sprintf("at most %d widgets", MaxWidgets))
	}
	seen := map[string]bool{}
	for _, w := range l.Widgets {
		switch {
		case !idRe.MatchString(w.ID):
			errs = append(errs, fmt.Sprintf("widget id %q is not valid", w.ID))
		case seen[w.ID]:
			errs = append(errs, fmt.Sprintf("widget %q is listed twice", w.ID))
		case w.W < 0 || w.W > Columns:
			errs = append(errs, fmt.Sprintf("widget %q: width must be 1 to %d columns", w.ID, Columns))
		case w.H < 0 || w.H > MaxRows:
			errs = append(errs, fmt.Sprintf("widget %q: height must be 1 to %d rows, or 0 to fit", w.ID, MaxRows))
		}
		seen[w.ID] = true
		if len(errs) > 5 {
			break
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// Store reads and writes layouts, one per user, in File.
type Store struct {
	Dir string
	mu  sync.Mutex
}

type fileData struct {
	Users map[string]Layout `json:"users"`
}

func (s *Store) path() string { return filepath.Join(s.Dir, File) }

func (s *Store) load() (fileData, error) {
	d := fileData{Users: map[string]Layout{}}
	b, err := os.ReadFile(s.path())
	if errors.Is(err, os.ErrNotExist) {
		return d, nil
	}
	if err != nil {
		return d, err
	}
	if err := json.Unmarshal(b, &d); err != nil {
		return d, fmt.Errorf("reading %s: %w", s.path(), err)
	}
	if d.Users == nil {
		d.Users = map[string]Layout{}
	}
	return d, nil
}

func (s *Store) save(d fileData) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(d, "", "  ")
	tmp := s.path() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path())
}

// Get returns a user's layout, or the default if they have none. A saved
// layout that no longer validates is replaced by the default.
func (s *Store) Get(user string) (Layout, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load()
	if err != nil {
		return Default(), err
	}
	l, ok := d.Users[user]
	if !ok || l.Validate() != nil {
		return Default(), nil
	}
	return l, nil
}

// Set validates and saves a user's layout.
func (s *Store) Set(user string, l Layout) (Layout, error) {
	if err := l.Validate(); err != nil {
		return l, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load()
	if err != nil {
		return l, err
	}
	d.Users[user] = l
	return l, s.save(d)
}

// Reset removes a user's layout, so they get the default again.
func (s *Store) Reset(user string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	d, err := s.load()
	if err != nil {
		return err
	}
	if _, ok := d.Users[user]; !ok {
		return nil
	}
	delete(d.Users, user)
	return s.save(d)
}
