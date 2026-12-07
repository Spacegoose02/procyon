// Package shares manages SMB (Samba) shares and share users, Unraid style.
//
// Procyon keeps its own state in <data>/shares.json, which is the source of
// truth. /etc/samba/procyon.conf is always regenerated from it and pulled into
// smb.conf with a single include line. Passwords are never stored by Procyon:
// they go straight into Samba's password database with smbpasswd.
package shares

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// Access levels for a user on a share.
const (
	None  = "none"
	Read  = "read"
	Write = "write"
)

// Guest (no password) access modes. They match Unraid's security setting:
// Private = guests can't connect, Secure = guests read only, Public = anyone
// can read and write.
const (
	Private = "private"
	Secure  = "secure"
	Public  = "public"
)

// Share is one SMB share.
type Share struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Comment string `json:"comment,omitempty"`
	// Security is private, secure or public (see the constants).
	Security string `json:"security"`
	// Hidden shares are reachable by name but not listed when browsing.
	Hidden bool `json:"hidden,omitempty"`
	// Access maps a share user to read or write. Missing means no access.
	Access map[string]string `json:"access,omitempty"`
	// ForceUser is the Linux account files are written as, so every share user
	// can write regardless of who they are. Defaults to the folder's owner.
	ForceUser string `json:"forceUser,omitempty"`
}

// User is a Samba user managed (or seen) by Procyon.
type User struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Created is true when Procyon made the Linux account, so it may remove it.
	Created bool `json:"created,omitempty"`
}

// State is what shares.json holds.
type State struct {
	Shares []Share `json:"shares"`
	Users  []User  `json:"users"`
}

var (
	shareNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	userNameRe  = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)
)

// Section names Samba reserves, and accounts that must never become share users.
var (
	reservedShares = []string{"global", "homes", "printers", "print$", "ipc$"}
	reservedUsers  = []string{"root", "nobody", "daemon", "bin", "sys", "sync", "games", "man", "lp", "mail",
		"news", "uucp", "proxy", "www-data", "backup", "list", "irc", "gnats", "systemd-network", "systemd-resolve",
		"messagebus", "sshd", "procyon", "docker", "admin", "guest"}
	// Folders that must never be shared: the OS, Procyon's own state, and
	// kernel pseudo filesystems. Children of these are refused too.
	forbiddenRoots = []string{"/etc", "/proc", "/sys", "/dev", "/boot", "/bin", "/sbin", "/lib", "/lib32",
		"/lib64", "/usr", "/run", "/var/lib/procyon", "/var/lib/samba", "/root"}
)

// ValidUserName reports whether n can be a share user.
func ValidUserName(n string) error {
	if !userNameRe.MatchString(n) {
		return errors.New("user name must be lowercase letters, digits, _ or -, starting with a letter (max 32)")
	}
	if slices.Contains(reservedUsers, n) {
		return fmt.Errorf("%q is a reserved account name", n)
	}
	return nil
}

// ValidPassword checks a Samba password before it reaches smbpasswd.
func ValidPassword(p string) error {
	if len(p) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	if len(p) > 127 || strings.ContainsAny(p, "\r\n\x00") {
		return errors.New("password must be under 128 characters and on one line")
	}
	return nil
}

// safeValue rejects text that could break out of an smb.conf line or trigger
// Samba's %-substitutions.
func safeValue(field, v string) error {
	for _, r := range v {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("%s contains a control character", field)
		}
	}
	if strings.ContainsAny(v, `%\`) {
		return fmt.Errorf(`%s can't contain %% or \`, field)
	}
	return nil
}

// Validate normalizes and checks a share. users is the set of known share users.
func (s *Share) Validate(users []string) error {
	s.Name = strings.TrimSpace(s.Name)
	s.Comment = strings.TrimSpace(s.Comment)
	s.Path = strings.TrimSpace(s.Path)
	if s.Security == "" {
		s.Security = Private
	}
	var errs []string
	add := func(err error) {
		if err != nil {
			errs = append(errs, err.Error())
		}
	}
	if !shareNameRe.MatchString(s.Name) {
		add(errors.New("share name must be letters, digits, _ . or -, starting with a letter or digit (max 64)"))
	} else if slices.Contains(reservedShares, strings.ToLower(s.Name)) {
		add(fmt.Errorf("%q is reserved by Samba", s.Name))
	}
	add(ValidSharePath(s.Path))
	if s.Path != "" {
		s.Path = filepath.Clean(s.Path)
	}
	if len(s.Comment) > 200 {
		add(errors.New("comment must be 200 characters or fewer"))
	}
	add(safeValue("comment", s.Comment))
	if s.Security != Private && s.Security != Secure && s.Security != Public {
		add(errors.New("security must be private, secure or public"))
	}
	if s.ForceUser != "" && !userNameRe.MatchString(s.ForceUser) {
		add(errors.New("write-as user is not a valid account name"))
	}
	for u, lvl := range s.Access {
		switch {
		case !slices.Contains(users, u):
			add(fmt.Errorf("unknown share user %q", u))
		case lvl == None || lvl == "":
			delete(s.Access, u)
		case lvl != Read && lvl != Write:
			add(fmt.Errorf("access for %q must be none, read or write", u))
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// ValidSharePath checks that p is an absolute folder that is safe to share.
func ValidSharePath(p string) error {
	if p == "" || !filepath.IsAbs(p) {
		return errors.New("path must be an absolute folder, e.g. /srv/media")
	}
	if err := safeValue("path", p); err != nil {
		return err
	}
	c := filepath.Clean(p)
	if c == "/" {
		return errors.New("sharing / is not allowed")
	}
	for _, f := range forbiddenRoots {
		if c == f || strings.HasPrefix(c, f+"/") {
			return fmt.Errorf("sharing %s is not allowed (system folder)", f)
		}
	}
	return nil
}

// UsersWith returns the share's users at exactly the given level, sorted.
func (s *Share) UsersWith(level string) []string {
	var out []string
	for u, l := range s.Access {
		if l == level {
			out = append(out, u)
		}
	}
	sort.Strings(out)
	return out
}

// Header is written at the top of procyon.conf.
const Header = "# Generated by SGIU Procyon from shares.json. Do not edit: changes are overwritten.\n" +
	"# Manage shares in the Procyon web UI (Shares page).\n"

// Render builds procyon.conf. Every known share user is needed so users
// without access can be denied on secure shares, which also allow guests.
func Render(st State) []byte {
	var b strings.Builder
	b.WriteString(Header)
	// smb.conf includes this file at its end, so re-open [global] first.
	b.WriteString("\n[global]\n")
	b.WriteString("   map to guest = Bad User\n")
	b.WriteString("   guest account = nobody\n")
	b.WriteString("   server min protocol = SMB2_10\n")
	shares := slices.Clone(st.Shares)
	sort.Slice(shares, func(i, j int) bool { return strings.ToLower(shares[i].Name) < strings.ToLower(shares[j].Name) })
	var names []string
	for _, u := range st.Users {
		names = append(names, u.Name)
	}
	sort.Strings(names)
	for _, s := range shares {
		kv := func(k, v string) { fmt.Fprintf(&b, "   %s = %s\n", k, v) }
		fmt.Fprintf(&b, "\n[%s]\n", s.Name)
		kv("path", s.Path)
		if s.Comment != "" {
			kv("comment", s.Comment)
		}
		kv("browseable", yesNo(!s.Hidden))
		readers, writers := s.UsersWith(Read), s.UsersWith(Write)
		switch s.Security {
		case Public:
			kv("guest ok", "yes")
			kv("read only", "no")
		case Secure:
			kv("guest ok", "yes")
			kv("read only", "yes")
			if len(writers) > 0 {
				kv("write list", strings.Join(writers, " "))
			}
			var denied []string
			for _, u := range names {
				if s.Access[u] == "" {
					denied = append(denied, u)
				}
			}
			if len(denied) > 0 {
				kv("invalid users", strings.Join(denied, " "))
			}
		default: // private
			kv("guest ok", "no")
			kv("read only", "yes")
			valid := append(slices.Clone(readers), writers...)
			sort.Strings(valid)
			if len(valid) == 0 {
				// Nobody listed means nobody gets in, not everybody.
				kv("valid users", "root")
				kv("invalid users", "root")
			} else {
				kv("valid users", strings.Join(valid, " "))
			}
			if len(writers) > 0 {
				kv("write list", strings.Join(writers, " "))
			}
		}
		if s.ForceUser != "" {
			kv("force user", s.ForceUser)
		}
		kv("create mask", "0664")
		kv("directory mask", "0775")
	}
	return []byte(b.String())
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return "no"
}
