package shares

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
)

// Runner runs a system command. stdin may be empty. Tests replace it.
type Runner func(ctx context.Context, stdin string, name string, args ...string) (string, error)

// ExecRunner runs commands with exec.Command and argument lists (never a shell).
func ExecRunner(ctx context.Context, stdin string, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("%s: %s", name, msg)
	}
	return out.String(), nil
}

// Status describes the Samba service on this host.
type Status struct {
	Installed bool   `json:"installed"`
	Running   bool   `json:"running"`
	Included  bool   `json:"included"` // smb.conf includes procyon.conf
	Hostname  string `json:"hostname"`
	Error     string `json:"error,omitempty"`
}

// Samba wraps the host's Samba tools.
type Samba struct {
	SmbConf string // /etc/samba/smb.conf
	Conf    string // /etc/samba/procyon.conf
	Run     Runner
	// LookPath finds a binary; defaults to exec.LookPath.
	LookPath func(string) (string, error)
}

func (s *Samba) run(ctx context.Context, stdin, name string, args ...string) (string, error) {
	if s.Run == nil {
		return ExecRunner(ctx, stdin, name, args...)
	}
	return s.Run(ctx, stdin, name, args...)
}

func (s *Samba) look(name string) bool {
	lp := s.LookPath
	if lp == nil {
		lp = exec.LookPath
	}
	_, err := lp(name)
	return err == nil
}

// Installed reports whether smbd and smbpasswd are available.
func (s *Samba) Installed() bool { return s.look("smbd") && s.look("smbpasswd") }

// Status reports what the UI needs to show a helpful banner.
func (s *Samba) Status(ctx context.Context) Status {
	host, _ := os.Hostname()
	st := Status{Installed: s.Installed(), Hostname: host}
	if !st.Installed {
		st.Error = "Samba isn't installed. Re-run the Procyon installer, or run: sudo apt install samba"
		return st
	}
	_, err := s.run(ctx, "", "systemctl", "is-active", "--quiet", "smbd")
	st.Running = err == nil
	b, err := os.ReadFile(s.SmbConf)
	st.Included = err == nil && hasInclude(string(b), s.Conf)
	return st
}

// IncludeLine is the line added to the end of smb.conf.
func IncludeLine(conf string) string { return "include = " + conf }

func hasInclude(smbConf, conf string) bool {
	for _, l := range strings.Split(smbConf, "\n") {
		f := strings.SplitN(strings.TrimSpace(l), "=", 2)
		if len(f) == 2 && strings.EqualFold(strings.TrimSpace(f[0]), "include") && strings.TrimSpace(f[1]) == conf {
			return true
		}
	}
	return false
}

// EnsureInclude appends the include line to smb.conf if it's missing. The
// rest of smb.conf is left exactly as it was.
func (s *Samba) EnsureInclude() error {
	b, err := os.ReadFile(s.SmbConf)
	if err != nil {
		return fmt.Errorf("reading %s: %w", s.SmbConf, err)
	}
	if hasInclude(string(b), s.Conf) {
		return nil
	}
	if len(b) > 0 && b[len(b)-1] != '\n' {
		b = append(b, '\n')
	}
	b = append(b, "\n# Added by SGIU Procyon. Shares are managed in the web UI.\n"+IncludeLine(s.Conf)+"\n"...)
	return os.WriteFile(s.SmbConf, b, 0o644)
}

// Apply writes procyon.conf, checks the full config with testparm and reloads
// Samba. If testparm rejects the result, the previous file is restored.
func (s *Samba) Apply(ctx context.Context, conf []byte) error {
	if !s.Installed() {
		return errors.New("Samba isn't installed. Re-run the Procyon installer, or run: sudo apt install samba")
	}
	if err := s.EnsureInclude(); err != nil {
		return err
	}
	old, oldErr := os.ReadFile(s.Conf)
	if err := writeAtomic(s.Conf, conf, 0o644); err != nil {
		return err
	}
	if s.look("testparm") {
		if out, err := s.run(ctx, "", "testparm", "-s", "--suppress-prompt", s.SmbConf); err != nil {
			if oldErr == nil {
				_ = writeAtomic(s.Conf, old, 0o644)
			}
			return fmt.Errorf("samba rejected the config: %s", lastLines(out, 5))
		}
	}
	if _, err := s.run(ctx, "", "systemctl", "is-active", "--quiet", "smbd"); err != nil {
		_, err = s.run(ctx, "", "systemctl", "enable", "--now", "smbd")
		return err
	}
	_, err := s.run(ctx, "", "smbcontrol", "smbd", "reload-config")
	return err
}

// PassdbUsers lists the users in Samba's password database.
func (s *Samba) PassdbUsers(ctx context.Context) ([]string, error) {
	if !s.look("pdbedit") {
		return nil, nil
	}
	out, err := s.run(ctx, "", "pdbedit", "-L")
	if err != nil {
		return nil, err
	}
	var users []string
	for _, l := range strings.Split(out, "\n") {
		if name, _, ok := strings.Cut(strings.TrimSpace(l), ":"); ok && name != "" {
			users = append(users, name)
		}
	}
	sort.Strings(users)
	return users, nil
}

// AddUser makes sure a Linux account exists (creating a no-login one if
// needed) and sets its Samba password. created reports whether the Linux
// account was made here.
func (s *Samba) AddUser(ctx context.Context, name, password string) (created bool, err error) {
	if !s.Installed() {
		return false, errors.New("Samba isn't installed. Re-run the Procyon installer, or run: sudo apt install samba")
	}
	if u, err := user.Lookup(name); err == nil {
		if uid, _ := strconv.Atoi(u.Uid); uid < 1000 {
			return false, fmt.Errorf("%q is a system account and can't be a share user", name)
		}
	} else {
		if _, err := s.run(ctx, "", "useradd", "--no-create-home", "--shell", "/usr/sbin/nologin",
			"--comment", "Procyon share user", name); err != nil {
			return false, err
		}
		created = true
	}
	if err := s.SetPassword(ctx, name, password); err != nil {
		if created {
			_, _ = s.run(ctx, "", "userdel", name)
		}
		return false, err
	}
	return created, nil
}

// SetPassword sets (or adds) the user's Samba password and enables it.
func (s *Samba) SetPassword(ctx context.Context, name, password string) error {
	if _, err := s.run(ctx, password+"\n"+password+"\n", "smbpasswd", "-a", "-s", name); err != nil {
		return err
	}
	_, err := s.run(ctx, "", "smbpasswd", "-e", name)
	return err
}

// RemoveUser deletes the Samba entry and, if Procyon created it, the Linux
// account. Home folders and files are never touched.
func (s *Samba) RemoveUser(ctx context.Context, name string, created bool) error {
	if s.Installed() {
		if _, err := s.run(ctx, "", "smbpasswd", "-x", name); err != nil && !strings.Contains(err.Error(), "Failed to find") {
			return err
		}
	}
	if created {
		if _, err := user.Lookup(name); err == nil {
			if _, err := s.run(ctx, "", "userdel", name); err != nil {
				return err
			}
		}
	}
	return nil
}

// PrepareFolder creates path if it's missing (owned by nobody:nogroup, 0775,
// like an Unraid share) and returns the account that owns it, or "" for root.
func PrepareFolder(path string) (owner string, err error) {
	fi, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(path, 0o775); err != nil {
			return "", err
		}
		if u, err := user.Lookup("nobody"); err == nil {
			uid, _ := strconv.Atoi(u.Uid)
			gid, _ := strconv.Atoi(u.Gid)
			if g, err := user.LookupGroup("nogroup"); err == nil {
				gid, _ = strconv.Atoi(g.Gid)
			}
			_ = os.Chown(path, uid, gid)
			_ = os.Chmod(path, 0o775)
		}
		fi, err = os.Stat(path)
	}
	if err != nil {
		return "", err
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("%s is not a folder", path)
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok || st.Uid == 0 {
		return "", nil
	}
	u, err := user.LookupId(strconv.Itoa(int(st.Uid)))
	if err != nil {
		return "", nil
	}
	return u.Username, nil
}

func writeAtomic(path string, b []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
