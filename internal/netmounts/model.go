// Package netmounts mounts SMB and NFS shares from other machines (a NAS, a
// Windows PC, another server) under /mnt/remotes, like Unraid's remote shares.
//
// netmounts.json in the state folder is the source of truth. Passwords never
// go there: each SMB login is a mode 0600 credentials file under
// /etc/procyon/netmounts, passed to mount.cifs with credentials=. Mounts that
// should come back at boot get one fstab line each, tagged "# procyon-remote",
// with nofail so boot never hangs on a server that is off.
package netmounts

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Types of remote share.
const (
	SMB = "smb"
	NFS = "nfs"
)

// Remote is one share from another machine, mounted at MountRoot/Name.
type Remote struct {
	Name     string `json:"name"`  // folder under /mnt/remotes
	Type     string `json:"type"`  // smb or nfs
	Host     string `json:"host"`  // server name or IPv4 address
	Share    string `json:"share"` // SMB share name, or NFS export path
	Username string `json:"username,omitempty"`
	Domain   string `json:"domain,omitempty"`
	ReadOnly bool   `json:"readOnly"`
	AtBoot   bool   `json:"atBoot"`

	// Filled in when listing; not saved.
	Path        string `json:"path,omitempty"`
	Source      string `json:"source,omitempty"`
	Mounted     bool   `json:"mounted"`
	HasPassword bool   `json:"hasPassword"`
	Usage       *Usage `json:"usage,omitempty"`
}

// Usage is the space on a mounted share.
type Usage struct {
	Size  uint64 `json:"size"`
	Used  uint64 `json:"used"`
	Avail uint64 `json:"avail"`
}

var (
	nameRe  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	hostRe  = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	userRe  = regexp.MustCompile(`^[A-Za-z0-9._@$][A-Za-z0-9._@$ -]{0,63}$`)
	domRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
	badChar = regexp.MustCompile(`[\x00-\x1f\x7f]`)
)

// ErrBad marks invalid input (HTTP 400).
var ErrBad = errors.New("invalid")

func bad(format string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrBad, fmt.Sprintf(format, a...))
}

// Validate checks everything that reaches mount, fstab or a credentials file.
func (r *Remote) Validate() error {
	r.Name, r.Host, r.Share = strings.TrimSpace(r.Name), strings.TrimSpace(r.Host), strings.TrimSpace(r.Share)
	r.Username, r.Domain = strings.TrimSpace(r.Username), strings.TrimSpace(r.Domain)
	if !nameRe.MatchString(r.Name) {
		return bad("folder name must be letters, digits, _ . - (max 64), starting with a letter or digit")
	}
	if r.Name == "." || r.Name == ".." {
		return bad("folder name can't be %q", r.Name)
	}
	if err := ValidHost(r.Host); err != nil {
		return err
	}
	switch r.Type {
	case SMB:
		if err := validSMBShare(r.Share); err != nil {
			return err
		}
		if r.Username != "" && !userRe.MatchString(r.Username) {
			return bad("user name can only have letters, digits, spaces and . _ @ $ -")
		}
		if r.Domain != "" && !domRe.MatchString(r.Domain) {
			return bad("domain can only have letters, digits and . _ -")
		}
	case NFS:
		if err := validExport(r.Share); err != nil {
			return err
		}
		r.Username, r.Domain = "", ""
	default:
		return bad("type must be smb or nfs")
	}
	return nil
}

// ValidHost accepts a host name or an IPv4 address.
func ValidHost(h string) error {
	if !hostRe.MatchString(h) {
		return bad("server must be a host name or an IPv4 address, like nas.local or 192.168.1.20")
	}
	return nil
}

func validSMBShare(s string) error {
	s = strings.Trim(s, `/\`)
	if s == "" || len(s) > 80 || strings.ContainsAny(s, `/\,"*:<>?|[]+=;`) || badChar.MatchString(s) || strings.HasPrefix(s, "-") {
		return bad("share name must be the name of one share on the server, like Media (no slashes)")
	}
	return nil
}

func validExport(s string) error {
	if !strings.HasPrefix(s, "/") || len(s) > 255 || strings.ContainsAny(s, " ,\\") || badChar.MatchString(s) || strings.Contains(s, "/../") || strings.HasSuffix(s, "/..") {
		return bad("NFS export must be a path on the server like /volume1/media (no spaces or commas)")
	}
	return nil
}

// ValidPassword rejects what can't go in a credentials file.
func ValidPassword(p string) error {
	if strings.ContainsAny(p, "\r\n\x00") || len(p) > 256 {
		return bad("password can't contain line breaks (max 256 characters)")
	}
	return nil
}

// SourceOf is what mount gets: //host/share or host:/export.
func (r Remote) SourceOf() string {
	if r.Type == NFS {
		return r.Host + ":" + r.Share
	}
	return "//" + r.Host + "/" + strings.Trim(r.Share, `/\`)
}

// state is netmounts.json.
type state struct {
	Remotes []Remote `json:"remotes"`
}

func (m *Module) stateFile() string { return filepath.Join(m.Dir, "netmounts.json") }

func (m *Module) load() ([]Remote, error) {
	b, err := os.ReadFile(m.stateFile())
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var s state
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("netmounts.json: %w", err)
	}
	return s.Remotes, nil
}

func (m *Module) save(list []Remote) error {
	clean := make([]Remote, 0, len(list))
	for _, r := range list {
		clean = append(clean, Remote{Name: r.Name, Type: r.Type, Host: r.Host, Share: r.Share,
			Username: r.Username, Domain: r.Domain, ReadOnly: r.ReadOnly, AtBoot: r.AtBoot})
	}
	sort.Slice(clean, func(i, j int) bool { return strings.ToLower(clean[i].Name) < strings.ToLower(clean[j].Name) })
	b, err := json.MarshalIndent(state{Remotes: clean}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	tmp := m.stateFile() + ".tmp"
	if err := os.WriteFile(tmp, append(b, '\n'), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.stateFile())
}
