package netmounts

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// Runner runs a system command with an argument list (never a shell).
// Tests replace it.
type Runner func(ctx context.Context, name string, args ...string) (string, error)

// ExecRunner runs commands with exec.CommandContext.
func ExecRunner(ctx context.Context, name string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(out.String())
		if msg == "" {
			msg = err.Error()
		}
		return out.String(), fmt.Errorf("%s: %s", name, lastLines(msg, 3))
	}
	return out.String(), nil
}

// EventLog receives events users should hear about (Monitoring).
type EventLog interface {
	Notify(level, kind, subject, text string)
}

// Module implements server.Module.
type Module struct {
	Dir        string // Procyon state folder (netmounts.json)
	CredDir    string // credentials files, /etc/procyon/netmounts
	MountRoot  string // /mnt/remotes
	Fstab      string // /etc/fstab
	MountsFile string // /proc/self/mounts
	Run        Runner
	LookPath   func(string) (string, error)
	Events     EventLog

	mu     sync.Mutex
	failed map[string]bool // at-boot remotes whose last mount attempt failed (notified once)
}

// New returns the module with the real system paths.
func New(dataDir string) *Module {
	return &Module{Dir: dataDir, CredDir: "/etc/procyon/netmounts", MountRoot: "/mnt/remotes",
		Fstab: "/etc/fstab", MountsFile: "/proc/self/mounts"}
}

func (m *Module) run(ctx context.Context, name string, args ...string) (string, error) {
	if m.Run != nil {
		return m.Run(ctx, name, args...)
	}
	return ExecRunner(ctx, name, args...)
}

func (m *Module) has(bin string) bool {
	lp := m.LookPath
	if lp == nil {
		lp = exec.LookPath
	}
	if _, err := lp(bin); err == nil {
		return true
	}
	// Services sometimes run without /sbin on PATH.
	for _, d := range []string{"/usr/sbin", "/sbin"} {
		if _, err := os.Stat(filepath.Join(d, bin)); err == nil && m.LookPath == nil {
			return true
		}
	}
	return false
}

// Tools reports which helper programs are installed.
type Tools struct {
	CIFS      bool `json:"cifs"`      // mount.cifs (cifs-utils)
	NFS       bool `json:"nfs"`       // mount.nfs (nfs-common)
	SMBClient bool `json:"smbclient"` // lists shares on an SMB server
	Showmount bool `json:"showmount"` // lists NFS exports
}

func (m *Module) tools() Tools {
	return Tools{CIFS: m.has("mount.cifs"), NFS: m.has("mount.nfs"), SMBClient: m.has("smbclient"), Showmount: m.has("showmount")}
}

// InstallTools installs the SMB and NFS client packages with apt.
func (m *Module) InstallTools(ctx context.Context) (string, error) {
	out, err := m.run(ctx, "env", "DEBIAN_FRONTEND=noninteractive", "apt-get", "install", "-y", "-q",
		"--no-install-recommends", "cifs-utils", "nfs-common", "smbclient")
	return lastLines(out, 20), err
}

// Overview is GET /api/netmounts.
type Overview struct {
	Remotes   []Remote `json:"remotes"`
	Tools     Tools    `json:"tools"`
	MountRoot string   `json:"mountRoot"`
}

// List returns every remote with its mount status.
func (m *Module) List() (Overview, error) {
	list, err := m.load()
	if err != nil {
		return Overview{}, err
	}
	mounted := m.mounted()
	for i := range list {
		m.fill(&list[i], mounted)
	}
	if list == nil {
		list = []Remote{}
	}
	return Overview{Remotes: list, Tools: m.tools(), MountRoot: m.MountRoot}, nil
}

func (m *Module) fill(r *Remote, mounted map[string]bool) {
	r.Path = m.target(r.Name)
	r.Source = r.SourceOf()
	r.Mounted = mounted[r.Path]
	if r.Type == SMB {
		if b, err := os.ReadFile(m.credFile(r.Name)); err == nil {
			r.HasPassword = strings.Contains(string(b), "\npassword=") && !strings.Contains(string(b), "\npassword=\n")
		}
	}
	if r.Mounted {
		r.Usage = usage(r.Path)
	}
}

func (m *Module) target(name string) string { return filepath.Join(m.MountRoot, name) }
func (m *Module) credFile(name string) string {
	return filepath.Join(m.CredDir, name+".cred")
}

var netFS = []string{"cifs", "smb3", "nfs", "nfs4"}

// mounted returns the targets that have a network filesystem mounted.
func (m *Module) mounted() map[string]bool {
	out := map[string]bool{}
	b, err := os.ReadFile(m.MountsFile)
	if err != nil {
		return out
	}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) >= 3 && slices.Contains(netFS, f[2]) {
			out[unescape(f[1])] = true
		}
	}
	return out
}

// Get returns one remote.
func (m *Module) Get(name string) (Remote, error) {
	list, err := m.load()
	if err != nil {
		return Remote{}, err
	}
	for _, r := range list {
		if r.Name == name {
			m.fill(&r, m.mounted())
			return r, nil
		}
	}
	return Remote{}, fmt.Errorf("no network share named %q: %w", name, fs.ErrNotExist)
}

// Save adds a remote, or replaces the one called old, and mounts it.
// password nil keeps the stored password; a pointer to "" clears it.
func (m *Module) Save(ctx context.Context, old string, r Remote, password *string) (Remote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := r.Validate(); err != nil {
		return r, err
	}
	if password != nil {
		if err := ValidPassword(*password); err != nil {
			return r, err
		}
	}
	list, err := m.load()
	if err != nil {
		return r, err
	}
	idx := -1
	for i, x := range list {
		if x.Name == old && old != "" {
			idx = i
		} else if strings.EqualFold(x.Name, r.Name) {
			return r, bad("a network share is already mounted as %s", x.Name)
		}
	}
	if old != "" && idx < 0 {
		return r, fmt.Errorf("no network share named %q: %w", old, fs.ErrNotExist)
	}
	if old != r.Name {
		if err := m.checkFree(r.Name); err != nil {
			return r, err
		}
	}

	// Credentials: keep, replace or clear. A rename moves the file.
	var oldCred []byte
	if old != "" {
		oldCred, _ = os.ReadFile(m.credFile(old))
	}
	if r.Type == SMB && r.Username != "" {
		pw := ""
		if password != nil {
			pw = *password
		} else if oldCred != nil {
			pw = credValue(string(oldCred), "password")
		}
		if err := m.writeCred(r.Name, r.Username, pw, r.Domain); err != nil {
			return r, err
		}
	}

	// Take the old mount down first (it may be renamed, or its server changed).
	if idx >= 0 {
		prev := list[idx]
		if m.mounted()[m.target(prev.Name)] {
			if err := m.umount(ctx, m.target(prev.Name)); err != nil {
				return r, err
			}
		}
		if err := m.setFstab(prev.Name, ""); err != nil {
			return r, err
		}
		if prev.Name != r.Name {
			_ = os.Remove(m.target(prev.Name)) // only if empty
			_ = os.Remove(m.credFile(prev.Name))
		}
		list[idx] = r
	} else {
		list = append(list, r)
	}
	if r.Type != SMB || r.Username == "" {
		_ = os.Remove(m.credFile(r.Name))
	}
	if err := m.save(list); err != nil {
		return r, err
	}
	line := ""
	if r.AtBoot {
		line = m.fstabLine(r)
	}
	if err := m.setFstab(r.Name, line); err != nil {
		return r, err
	}
	mountErr := m.mount(ctx, r)
	m.fill(&r, m.mounted())
	if mountErr != nil {
		return r, fmt.Errorf("saved, but mounting failed: %w", mountErr)
	}
	return r, nil
}

// checkFree refuses a mount folder that already holds files or a mount.
func (m *Module) checkFree(name string) error {
	t := m.target(name)
	if m.mounted()[t] {
		return bad("%s already has something mounted on it", t)
	}
	ents, err := os.ReadDir(t)
	if err == nil && len(ents) > 0 {
		return bad("%s already exists and has files in it; pick another folder name", t)
	}
	return nil
}

// Delete unmounts a remote and forgets it. Nothing on the server is touched,
// and the local mount folder is removed only when empty.
func (m *Module) Delete(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.load()
	if err != nil {
		return err
	}
	idx := slices.IndexFunc(list, func(r Remote) bool { return r.Name == name })
	if idx < 0 {
		return fmt.Errorf("no network share named %q: %w", name, fs.ErrNotExist)
	}
	t := m.target(name)
	if m.mounted()[t] {
		if err := m.umount(ctx, t); err != nil {
			return err
		}
	}
	if err := m.setFstab(name, ""); err != nil {
		return err
	}
	_ = os.Remove(t)
	_ = os.Remove(m.credFile(name))
	return m.save(slices.Delete(list, idx, idx+1))
}

// SetMounted mounts or unmounts a saved remote now (fstab is unchanged).
func (m *Module) SetMounted(ctx context.Context, name string, on bool) (Remote, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, err := m.Get(name)
	if err != nil {
		return r, err
	}
	switch {
	case on && !r.Mounted:
		err = m.mount(ctx, r)
	case !on && r.Mounted:
		err = m.umount(ctx, r.Path)
	}
	m.fill(&r, m.mounted())
	if on && err == nil {
		delete(m.failedMap(), name)
	}
	return r, err
}

func (m *Module) failedMap() map[string]bool {
	if m.failed == nil {
		m.failed = map[string]bool{}
	}
	return m.failed
}

// mountArgs builds the mount command for a remote.
func (m *Module) mountArgs(r Remote) []string {
	t := m.target(r.Name)
	if r.Type == NFS {
		return []string{"-t", "nfs", "-o", strings.Join(m.options(r, false), ","), r.SourceOf(), t}
	}
	return []string{"-t", "cifs", "-o", strings.Join(m.options(r, false), ","), r.SourceOf(), t}
}

// options are the mount options; fstab adds the boot ones.
func (m *Module) options(r Remote, fstab bool) []string {
	var o []string
	if r.ReadOnly {
		o = append(o, "ro")
	} else {
		o = append(o, "rw")
	}
	if r.Type == SMB {
		if r.Username != "" {
			o = append(o, "credentials="+m.credFile(r.Name))
		} else {
			o = append(o, "guest")
		}
		// Every app container can read and write, whatever user it runs
		// as; the server still checks the login's own permissions.
		o = append(o, "iocharset=utf8", "file_mode=0777", "dir_mode=0777", "noperm")
	}
	if fstab {
		o = append(o, "_netdev", "nofail", "x-systemd.mount-timeout=30")
	}
	return o
}

func (m *Module) mount(ctx context.Context, r Remote) error {
	if r.Type == SMB && !m.has("mount.cifs") {
		return errors.New("the SMB client isn't installed; press Install tools, or run: sudo apt install cifs-utils")
	}
	if r.Type == NFS && !m.has("mount.nfs") {
		return errors.New("the NFS client isn't installed; press Install tools, or run: sudo apt install nfs-common")
	}
	t := m.target(r.Name)
	if err := os.MkdirAll(t, 0o755); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	_, err := m.run(ctx, "mount", m.mountArgs(r)...)
	if err != nil {
		return friendly(err)
	}
	return nil
}

func (m *Module) umount(ctx context.Context, target string) error {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, err := m.run(ctx, "umount", target); err != nil {
		if strings.Contains(err.Error(), "busy") {
			return fmt.Errorf("%s is in use. Stop the apps or close the terminals using it, then try again", target)
		}
		return err
	}
	return nil
}

// friendly turns mount's error codes into words.
func friendly(err error) error {
	s := err.Error()
	switch {
	case strings.Contains(s, "Permission denied") || strings.Contains(s, "error(13)"):
		return fmt.Errorf("the server refused the login (wrong user name or password, or no access to this share): %w", err)
	case strings.Contains(s, "No such file or directory") || strings.Contains(s, "error(2)"):
		return fmt.Errorf("the server has no share by that name: %w", err)
	case strings.Contains(s, "Host is down") || strings.Contains(s, "error(112)") || strings.Contains(s, "No route to host") || strings.Contains(s, "timed out"):
		return fmt.Errorf("couldn't reach the server (is it on, and is the name or address right?): %w", err)
	case strings.Contains(s, "error(19)") || strings.Contains(s, "not supported by the system"):
		return fmt.Errorf("this server's kernel can't mount network shares (in an LXC container, mount the share on the Proxmox host and pass the folder in): %w", err)
	case strings.Contains(s, "access denied by server"):
		return fmt.Errorf("the NFS server doesn't allow this computer; add its address to the export's allowed clients: %w", err)
	}
	return err
}

func (m *Module) writeCred(name, user, pass, domain string) error {
	if err := os.MkdirAll(m.CredDir, 0o700); err != nil {
		return err
	}
	var b strings.Builder
	b.WriteString("username=" + user + "\n")
	b.WriteString("password=" + pass + "\n")
	if domain != "" {
		b.WriteString("domain=" + domain + "\n")
	}
	tmp := m.credFile(name) + ".tmp"
	if err := os.WriteFile(tmp, []byte(b.String()), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.credFile(name))
}

func credValue(content, key string) string {
	for _, l := range strings.Split(content, "\n") {
		if v, ok := strings.CutPrefix(l, key+"="); ok {
			return v
		}
	}
	return ""
}

// ---------- fstab ----------

const fstabTag = "# procyon-remote "

func (m *Module) fstabLine(r Remote) string {
	fstype := "cifs"
	if r.Type == NFS {
		fstype = "nfs"
	}
	return fmt.Sprintf("%s %s %s %s 0 0 %s%s", escape(r.SourceOf()), escape(m.target(r.Name)), fstype,
		strings.Join(m.options(r, true), ","), fstabTag, r.Name)
}

// setFstab replaces this remote's tagged line (line "" removes it).
func (m *Module) setFstab(name, line string) error {
	b, err := os.ReadFile(m.Fstab)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	var out []string
	changed := false
	for _, l := range strings.Split(strings.TrimRight(string(b), "\n"), "\n") {
		if strings.HasSuffix(l, fstabTag+name) {
			changed = true
			continue
		}
		out = append(out, l)
	}
	if line != "" {
		out = append(out, line)
		changed = true
	}
	if !changed {
		return nil
	}
	if len(out) > 0 && out[0] == "" && len(b) == 0 {
		out = out[1:]
	}
	mode := fs.FileMode(0o644)
	if fi, err := os.Stat(m.Fstab); err == nil {
		mode = fi.Mode().Perm()
	}
	tmp := m.Fstab + ".procyon.tmp"
	if err := os.WriteFile(tmp, []byte(strings.Join(out, "\n")+"\n"), mode); err != nil {
		return err
	}
	if err := os.Rename(tmp, m.Fstab); err != nil {
		return fmt.Errorf("updating fstab: %w", err)
	}
	return nil
}

// escape encodes characters fstab and /proc/mounts can't hold literally.
func escape(s string) string {
	return strings.NewReplacer(`\`, `\134`, " ", `\040`, "\t", `\011`, "\n", `\012`).Replace(s)
}

func unescape(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var v int
			if _, err := fmt.Sscanf(s[i+1:i+4], "%3o", &v); err == nil {
				b.WriteByte(byte(v))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// ---------- keeping mounts up ----------

// Watch mounts the at-boot remotes that aren't mounted, now and every few
// minutes, so a NAS that boots after this server still shows up. A failure is
// logged once per outage.
func (m *Module) Watch(ctx context.Context) {
	t := time.NewTimer(30 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		m.ensure(ctx)
		t.Reset(5 * time.Minute)
	}
}

func (m *Module) ensure(ctx context.Context) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.load()
	if err != nil {
		return
	}
	mounted := m.mounted()
	failed := m.failedMap()
	fstab, _ := os.ReadFile(m.Fstab)
	for _, r := range list {
		if !r.AtBoot {
			continue
		}
		// A restored configuration brings netmounts.json but not fstab.
		if !strings.Contains(string(fstab), fstabTag+r.Name+"\n") {
			_ = m.setFstab(r.Name, m.fstabLine(r))
		}
		if mounted[m.target(r.Name)] {
			continue
		}
		if err := m.mount(ctx, r); err != nil {
			if !failed[r.Name] && m.Events != nil {
				m.Events.Notify("warn", "storage", r.Name, fmt.Sprintf("Couldn't mount the network share %s (%s) at %s: %v. Procyon keeps retrying every 5 minutes.",
					r.Name, r.SourceOf(), m.target(r.Name), err))
			}
			failed[r.Name] = true
			continue
		}
		if failed[r.Name] && m.Events != nil {
			m.Events.Notify("info", "storage", r.Name, "The network share "+r.Name+" is mounted again.")
		}
		delete(failed, r.Name)
	}
}

func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}
