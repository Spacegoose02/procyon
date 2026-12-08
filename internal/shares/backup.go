package shares

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
)

// Config backup support (see internal/configbackup). Share user passwords
// live in Samba's own database, not in shares.json, so a backup carries
// them as a pdbedit "smbpasswd" export: one line per user with the password
// hashes. The hashes are password-equivalent, so the backup file is secret.

// ExportPassdb returns the share users' Samba entries in smbpasswd format,
// or nil when there are no share users or Samba isn't installed.
func (m *Module) ExportPassdb(ctx context.Context) ([]byte, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	if len(st.Users) == 0 || m.Samba == nil || !m.Samba.Installed() || !m.Samba.look("pdbedit") {
		return nil, nil
	}
	dir, err := os.MkdirTemp("", "procyon-pdb-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "smbpasswd")
	if _, err := m.Samba.run(ctx, "", "pdbedit", "-e", "smbpasswd:"+f); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil, err
	}
	return FilterSmbpasswd(b, userNames(st), nil), nil
}

// FilterSmbpasswd keeps the lines for names and, when uid is set, rewrites
// each line's uid field to the local account's uid.
func FilterSmbpasswd(b []byte, names []string, uid func(name string) (string, bool)) []byte {
	keep := map[string]bool{}
	for _, n := range names {
		keep[n] = true
	}
	var out strings.Builder
	for _, l := range strings.Split(string(b), "\n") {
		f := strings.Split(strings.TrimSpace(l), ":")
		if len(f) < 4 || !keep[f[0]] || ValidUserName(f[0]) != nil {
			continue
		}
		if uid != nil {
			id, ok := uid(f[0])
			if !ok {
				continue
			}
			f[1] = id
		}
		out.WriteString(strings.Join(f, ":"))
		out.WriteByte('\n')
	}
	return []byte(out.String())
}

// ImportPassdb restores share users' Samba passwords from an smbpasswd
// export. Linux accounts that don't exist yet are created as no-login
// accounts, like AddUser does.
func (m *Module) ImportPassdb(ctx context.Context, smbpasswd []byte) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	if len(st.Users) == 0 || len(smbpasswd) == 0 {
		return nil
	}
	if m.Samba == nil || !m.Samba.Installed() || !m.Samba.look("pdbedit") {
		return errors.New("Samba isn't installed, so share users couldn't be restored. Re-run the Procyon installer, then set their passwords on the Shares page")
	}
	var problems []string
	for _, u := range st.Users {
		if _, err := user.Lookup(u.Name); err == nil {
			continue
		}
		if _, err := m.Samba.run(ctx, "", "useradd", "--no-create-home", "--shell", "/usr/sbin/nologin",
			"--comment", "Procyon share user", u.Name); err != nil {
			problems = append(problems, fmt.Sprintf("%s: %v", u.Name, err))
		}
	}
	lines := FilterSmbpasswd(smbpasswd, userNames(st), func(name string) (string, bool) {
		u, err := user.Lookup(name)
		if err != nil {
			return "", false
		}
		if id, _ := strconv.Atoi(u.Uid); id < 1000 {
			return "", false // never touch system accounts
		}
		return u.Uid, true
	})
	dir, err := os.MkdirTemp("", "procyon-pdb-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	f := filepath.Join(dir, "smbpasswd")
	if err := os.WriteFile(f, lines, 0o600); err != nil {
		return err
	}
	for _, l := range strings.Split(strings.TrimSpace(string(lines)), "\n") {
		if name, _, ok := strings.Cut(l, ":"); ok {
			_, _ = m.Samba.run(ctx, "", "pdbedit", "-x", "-u", name) // replace, don't merge
		}
	}
	if len(lines) > 0 {
		if _, err := m.Samba.run(ctx, "", "pdbedit", "-i", "smbpasswd:"+f); err != nil {
			problems = append(problems, err.Error())
		}
	}
	if len(problems) > 0 {
		return errors.New(strings.Join(problems, "; "))
	}
	return nil
}

// Reapply rewrites Samba's procyon.conf from shares.json and reloads Samba.
// It does nothing when there are no shares and Samba isn't installed.
func (m *Module) Reapply(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	if m.Samba == nil || (len(st.Shares) == 0 && !m.Samba.Installed()) {
		return nil
	}
	return m.Samba.Apply(ctx, Render(st))
}
