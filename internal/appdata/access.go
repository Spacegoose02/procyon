package appdata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Access gives server users (such as the admin's own login) access to all
// app data. It sets ACL entries on every app data folder, recursively, plus
// default entries that new files and folders inherit, whoever creates them
// (an app, Docker or Procyon). Kept in settings.json.
type Access struct {
	Users []string `json:"users"`
	// Write gives read and write access; otherwise read only. Database
	// folders (PostgreSQL refuses to start if its folder is group-writable)
	// always get read only.
	Write bool `json:"write"`
	// Applied lists users whose entries are on disk, so removing a user
	// from Users also takes their entries off.
	Applied []string `json:"applied,omitempty"`
}

// AccessState is Access with how the last apply went.
type AccessState struct {
	Access
	Available   bool      `json:"available"` // setfacl is installed
	LastApplied time.Time `json:"lastApplied,omitzero"`
	LastError   string    `json:"lastError,omitempty"`
}

var userRe = regexp.MustCompile(`^[a-z_][a-z0-9_.-]{0,31}\$?$`)

func (m *Module) settingsPath() string { return filepath.Join(m.Dir, "settings.json") }

func (m *Module) loadAccess() Access {
	var a Access
	if b, err := os.ReadFile(m.settingsPath()); err == nil {
		_ = json.Unmarshal(b, &a)
	}
	if a.Users == nil {
		a.Users = []string{}
	}
	return a
}

func (m *Module) accessState() AccessState {
	m.smu.Lock()
	defer m.smu.Unlock()
	st := AccessState{Access: m.loadAccess(), Available: m.hasSetfacl()}
	var last struct {
		Time  time.Time `json:"time"`
		Error string    `json:"error"`
	}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "access-result.json")); err == nil {
		_ = json.Unmarshal(b, &last)
	}
	st.LastApplied, st.LastError = last.Time, last.Error
	return st
}

func (m *Module) hasSetfacl() bool {
	if m.Exec != nil {
		return true
	}
	_, err := exec.LookPath("setfacl")
	return err == nil
}

// SetAccess saves the users who get access to all app data and applies it.
func (m *Module) SetAccess(ctx context.Context, users []string, write bool) (AccessState, error) {
	var clean []string
	for _, u := range users {
		u = strings.TrimSpace(u)
		if u == "" || slices.Contains(clean, u) {
			continue
		}
		if !userRe.MatchString(u) {
			return AccessState{}, fmt.Errorf("%q is not a valid user name", u)
		}
		if u == "root" {
			return AccessState{}, errors.New("root can already read and change everything")
		}
		if _, err := user.Lookup(u); err != nil {
			return AccessState{}, fmt.Errorf("there is no user %q on this server", u)
		}
		clean = append(clean, u)
	}
	if len(clean) > 0 && !m.hasSetfacl() {
		return AccessState{}, errors.New("setfacl is missing: install the acl package (sudo apt install acl) or re-run the Procyon installer")
	}
	m.smu.Lock()
	a := m.loadAccess()
	removed := []string{}
	for _, u := range a.Applied {
		if !slices.Contains(clean, u) {
			removed = append(removed, u)
		}
	}
	a.Users, a.Write = append([]string{}, clean...), write
	err := writeJSON(m.settingsPath(), a)
	m.smu.Unlock()
	if err != nil {
		return AccessState{}, err
	}
	for _, u := range removed {
		for _, r := range m.existingRoots() {
			_, _ = m.exec(ctx, "setfacl", "-R", "-x", "u:"+u+",d:u:"+u, "--", r)
		}
	}
	err = m.ApplyAccess(ctx)
	return m.accessState(), err
}

func (m *Module) existingRoots() []string {
	var res []string
	for _, r := range m.Roots() {
		if fi, err := os.Stat(r); err == nil && fi.IsDir() {
			res = append(res, r)
		}
	}
	return res
}

// ApplyAccess puts the access entries on every app data folder. It runs
// after a change, after a tidy-up, at startup and once a day, which also
// repairs entries that new files narrowed (a file created 0644 gets a
// read-only mask).
func (m *Module) ApplyAccess(ctx context.Context) error {
	m.smu.Lock()
	a := m.loadAccess()
	m.smu.Unlock()
	if len(a.Users) == 0 && len(a.Applied) == 0 {
		return nil
	}
	var errs []string
	for _, r := range m.existingRoots() {
		errs = append(errs, m.apply(ctx, r, a, true)...)
	}
	res := struct {
		Time  time.Time `json:"time"`
		Error string    `json:"error,omitempty"`
	}{Time: time.Now()}
	if len(errs) > 0 {
		res.Error = strings.Join(errs, "; ")
	}
	m.smu.Lock()
	defer m.smu.Unlock()
	_ = writeJSON(filepath.Join(m.Dir, "access-result.json"), res)
	a2 := m.loadAccess()
	a2.Applied = append([]string{}, a.Users...)
	_ = writeJSON(m.settingsPath(), a2)
	if res.Error != "" {
		return errors.New(res.Error)
	}
	return nil
}

// apply sets the entries on one folder, and with recursive on everything
// in it. Files and folders that only their owner may open (mode 0600 or
// 0700: private keys, database folders) are left alone, because programs
// such as sshd and PostgreSQL refuse to use them once anyone else can.
// PostgreSQL folders (they hold PG_VERSION) only ever get read access.
func (m *Module) apply(ctx context.Context, dir string, a Access, recursive bool) []string {
	if len(a.Users) == 0 {
		return nil
	}
	type batch struct {
		dir, write bool
		paths      []string
	}
	var errs []string
	var batches [4]batch // [dir?][write?]
	flush := func(b *batch) {
		if len(b.paths) == 0 {
			return
		}
		for _, u := range a.Users {
			spec := "u:" + u + ":rX"
			if b.write {
				spec = "u:" + u + ":rwX"
			}
			if b.dir {
				spec += ",d:" + spec
			}
			if out, err := m.exec(ctx, "setfacl", append([]string{"-m", spec, "--"}, b.paths...)...); err != nil && len(errs) < 5 {
				errs = append(errs, fmt.Sprintf("%s for %s: %s", dir, u, firstNonEmpty(lastLine(out), err.Error())))
			}
		}
		b.paths = b.paths[:0]
	}
	add := func(p string, isDir, write bool) {
		i := 0
		if isDir {
			i += 2
		}
		if write {
			i++
		}
		b := &batches[i]
		b.dir, b.write = isDir, write
		b.paths = append(b.paths, p)
		if len(b.paths) >= 200 {
			flush(b)
		}
	}
	readOnlyUnder := ""
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || ctx.Err() != nil {
			if d != nil && d.IsDir() && p != dir {
				return filepath.SkipDir
			}
			return ctx.Err()
		}
		if !recursive && p != dir {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type()&fs.ModeSymlink != 0 || (!d.IsDir() && !d.Type().IsRegular()) {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		private := fi.Mode().Perm()&0o077 == 0
		if p != dir && private {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if readOnlyUnder != "" && !strings.HasPrefix(p, readOnlyUnder+string(filepath.Separator)) {
			readOnlyUnder = ""
		}
		if d.IsDir() && readOnlyUnder == "" {
			if _, err := os.Lstat(filepath.Join(p, "PG_VERSION")); err == nil {
				readOnlyUnder = p
			}
		}
		add(p, d.IsDir(), a.Write && readOnlyUnder == "")
		return nil
	})
	for i := range batches {
		flush(&batches[i])
	}
	return errs
}

// applyAccessTo applies the access list to folders an install created.
func (m *Module) applyAccessTo(ctx context.Context, dirs []string, recursive bool) {
	m.smu.Lock()
	a := m.loadAccess()
	m.smu.Unlock()
	for _, d := range dirs {
		_ = m.apply(ctx, d, a, recursive)
	}
}

// Run applies the access list shortly after startup and then once a day.
func (m *Module) Run(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		_ = m.ApplyAccess(ctx)
		t.Reset(24 * time.Hour)
	}
}
