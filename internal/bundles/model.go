// Package bundles installs app bundles: a set of apps that work together,
// such as a media server with Sonarr, Radarr, Prowlarr and a download client,
// in one step. A bundle wires the apps up the way a careful person would by
// hand: one data folder with the same container paths in every app (so
// downloads are hardlinked, not copied), a shared Docker network so the apps
// reach each other by name, the folders created with the right owner, and an
// SMB share for the library.
//
// Bundles are JSON files built into Procyon (builtin/*.json). Each member is an
// ordinary apps.App with placeholders; installing a bundle fills them in and
// saves each app through apps.Manager, so app.json stays the source of truth
// and every app can be edited or removed on its own afterwards.
package bundles

import (
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
)

//go:embed builtin/*.json
var builtin embed.FS

// Bundle is a set of apps installed together.
type Bundle struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Icon        string `json:"icon,omitempty"`
	Category    string `json:"category,omitempty"`
	// Paths are the folders the user chooses, such as DATA. Each one is a
	// placeholder ({{DATA}}) in the members' host paths.
	Paths []PathVar `json:"paths,omitempty"`
	// Folders are created (owned by PUID:PGID) before the apps start, e.g.
	// {{DATA}}/media/movies. Folders that already exist are left alone.
	Folders []string `json:"folders,omitempty"`
	// Shares are SMB shares offered with the bundle.
	Shares []ShareSpec `json:"shares,omitempty"`
	// Network is a Docker bridge network every member joins, so apps reach
	// each other by app name (http://sonarr:8989). Created when missing.
	Network string   `json:"network,omitempty"`
	Apps    []Member `json:"apps"`
}

// PathVar is a folder the user picks in the install form.
type PathVar struct {
	Key   string `json:"key"` // DATA → {{DATA}}
	Label string `json:"label"`
	Desc  string `json:"desc,omitempty"`
	// Default may use {{POOL}}: the storage pool (/mnt/user) when it is
	// mounted, /srv otherwise.
	Default string `json:"default"`
}

// ShareSpec is an SMB share created with the bundle.
type ShareSpec struct {
	Name    string `json:"name"`
	Path    string `json:"path"` // with placeholders
	Comment string `json:"comment,omitempty"`
}

// Member is one app of a bundle.
type Member struct {
	apps.App
	// Role says what the app does in the bundle ("TV shows").
	Role string `json:"role,omitempty"`
	// Default members are ticked in the install form.
	Default bool `json:"default,omitempty"`
	// HWAccel members get the GPU chosen in the form (hardware transcoding).
	HWAccel bool `json:"hwaccel,omitempty"`
	// Notes are the finishing steps shown after the install.
	Notes []Note `json:"notes,omitempty"`
}

// Note is a finishing step. It is shown only when every app in Needs is part
// of the install too.
type Note struct {
	Text  string   `json:"text"`
	Needs []string `json:"needs,omitempty"`
}

var (
	idRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,40}$`)
	keyRe = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,31}$`)
	// placeholderRe finds placeholders left after filling.
	placeholderRe = regexp.MustCompile(`\{\{[A-Za-z0-9_]+\}\}`)
)

// reservedKeys are filled by Procyon, not chosen as paths.
var reservedKeys = map[string]bool{"APPDATA": true, "TZ": true, "PUID": true, "PGID": true, "POOL": true}

// check validates a bundle definition. Built-in bundles are checked by a test.
func (b *Bundle) check() error {
	if !idRe.MatchString(b.ID) {
		return fmt.Errorf("bundle id %q is not valid", b.ID)
	}
	if b.Title == "" || len(b.Apps) == 0 {
		return fmt.Errorf("bundle %s needs a title and apps", b.ID)
	}
	keys := map[string]bool{}
	for _, p := range b.Paths {
		if !keyRe.MatchString(p.Key) || reservedKeys[p.Key] || keys[p.Key] {
			return fmt.Errorf("bundle %s: path key %q is not valid", b.ID, p.Key)
		}
		keys[p.Key] = true
	}
	names := map[string]bool{}
	for _, m := range b.Apps {
		if names[m.Name] {
			return fmt.Errorf("bundle %s: app %s is listed twice", b.ID, m.Name)
		}
		names[m.Name] = true
	}
	for _, m := range b.Apps {
		for _, n := range m.Notes {
			for _, need := range n.Needs {
				if !names[need] {
					return fmt.Errorf("bundle %s: a note of %s needs unknown app %s", b.ID, m.Name, need)
				}
			}
		}
	}
	return nil
}

// Builtin returns the bundles built into Procyon, sorted by title.
func Builtin() ([]Bundle, error) {
	entries, err := builtin.ReadDir("builtin")
	if err != nil {
		return nil, err
	}
	var res []Bundle
	for _, e := range entries {
		raw, err := builtin.ReadFile("builtin/" + e.Name())
		if err != nil {
			return nil, err
		}
		var b Bundle
		if err := json.Unmarshal(raw, &b); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if err := b.check(); err != nil {
			return nil, err
		}
		res = append(res, b)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Title < res[j].Title })
	return res, nil
}

// Find returns the built-in bundle with this id.
func Find(id string) (*Bundle, error) {
	list, err := Builtin()
	if err != nil {
		return nil, err
	}
	for i := range list {
		if list[i].ID == id {
			return &list[i], nil
		}
	}
	return nil, ErrNotFound
}

// ErrNotFound is returned for unknown bundles.
var ErrNotFound = errors.New("bundle not found")

// Request is what the install form sends.
type Request struct {
	// Apps are the members to install. Empty means the default ones.
	Apps []string `json:"apps,omitempty"`
	// Paths maps a path key (DATA) to the folder chosen. Missing keys use
	// the default.
	Paths map[string]string `json:"paths,omitempty"`
	PUID  int               `json:"puid,omitempty"`
	PGID  int               `json:"pgid,omitempty"`
	// GPU is given to the hardware-transcoding members: "", nvidia, intel or amd.
	GPU string `json:"gpu,omitempty"`
	// Ports moves an app's web UI to another host port (app name → port).
	Ports map[string]int `json:"ports,omitempty"`
	// NoShares skips the bundle's SMB shares.
	NoShares bool `json:"noShares,omitempty"`
}

// Defaults for PUID and PGID: the first user account on Debian and Ubuntu.
const (
	DefaultPUID = 1000
	DefaultPGID = 1000
)

// validPath checks a folder chosen for a bundle. The folders are created and
// handed to PUID:PGID, and mounted into containers, so system folders are
// refused like they are for shares.
func validPath(p string) error {
	if p == "" || !strings.HasPrefix(p, "/") {
		return fmt.Errorf("%q must be an absolute folder, like /mnt/user/data", p)
	}
	if path.Clean(p) != p {
		return fmt.Errorf("%q must be a clean path (no .., // or trailing /)", p)
	}
	if strings.ContainsAny(p, ":%\\{}") {
		return fmt.Errorf(`%q can't contain : %% \ { or }`, p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%q contains a control character", p)
		}
	}
	if p == "/" {
		return errors.New("/ can't be a bundle folder")
	}
	for _, f := range forbiddenRoots {
		if p == f || strings.HasPrefix(p, f+"/") {
			return fmt.Errorf("%s is a system folder and can't be used", f)
		}
	}
	// A top-level folder such as /mnt or /srv itself would hand that whole
	// folder to PUID if it were created; require something below it.
	if strings.Count(p, "/") < 2 {
		return fmt.Errorf("%q is a top-level folder; choose a folder inside it, like %s/data", p, p)
	}
	return nil
}

// forbiddenRoots are never used as bundle folders (the same list as shares,
// plus /var/lib/docker and /home's parent folders).
var forbiddenRoots = []string{"/etc", "/proc", "/sys", "/dev", "/boot", "/bin", "/sbin", "/lib", "/lib32",
	"/lib64", "/usr", "/run", "/var/lib/procyon", "/var/lib/samba", "/var/lib/docker", "/root", "/tmp", "/var/run"}
