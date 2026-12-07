package files

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrProtected is returned for operations Procyon refuses to do on system paths.
var ErrProtected = errors.New("protected system path")

// ErrBadPath is returned for relative, empty or malformed paths and names.
var ErrBadPath = errors.New("invalid path")

// pseudoFS are kernel filesystems. They can be browsed but never written.
var pseudoFS = []string{"/proc", "/sys", "/dev", "/run"}

// protectedTrees are folders where nothing may be deleted, moved, overwritten or
// have its permissions changed. They're owned by the package manager or the
// boot loader, and breaking them makes the server unbootable.
var protectedTrees = []string{"/usr", "/boot", "/bin", "/sbin", "/lib", "/lib32", "/lib64", "/libx32",
	"/var/lib/dpkg", "/var/lib/apt", "/var/lib/docker", "/var/lib/containerd"}

// protectedNodes may be written inside, but can't themselves be deleted,
// moved, or have their permissions changed recursively.
var protectedNodes = []string{"/var", "/var/lib", "/var/log", "/var/cache", "/etc/ssh", "/etc/systemd",
	"/etc/apt", "/etc/default", "/etc/network", "/etc/sudoers.d", "/etc/passwd", "/etc/shadow", "/etc/group",
	"/etc/gshadow", "/etc/fstab", "/etc/sudoers", "/etc/hosts", "/etc/hostname", "/etc/procyon"}

// Clean checks that p is an absolute path and returns it cleaned.
func Clean(p string) (string, error) {
	if p == "" || !filepath.IsAbs(p) || strings.ContainsRune(p, 0) {
		return "", fmt.Errorf("%w: %q (must be an absolute path)", ErrBadPath, p)
	}
	return filepath.Clean(p), nil
}

// ValidName checks a single file or folder name (no slashes, not . or ..).
func ValidName(n string) error {
	if n == "" || n == "." || n == ".." || strings.ContainsAny(n, "/\x00") || len(n) > 255 {
		return fmt.Errorf("%w: name %q", ErrBadPath, n)
	}
	return nil
}

func under(p, root string) bool {
	return p == root || strings.HasPrefix(p, root+"/")
}

// real resolves symlinks in p. If p doesn't exist, the deepest existing parent
// is resolved and the rest is appended, so new paths are checked by where they
// will really land.
func real(p string) string {
	rest := ""
	for cur := p; ; {
		if r, err := filepath.EvalSymlinks(cur); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return p
		}
		rest = filepath.Join(filepath.Base(cur), rest)
		cur = parent
	}
}

// realParent resolves symlinks in the parent of p but not p itself. That is
// what delete, rename and lchown act on: a symlink, not its target.
func realParent(p string) string {
	if p == "/" {
		return p
	}
	return filepath.Join(real(filepath.Dir(p)), filepath.Base(p))
}

// Guard decides which paths are off limits. DataDir is Procyon's own state
// folder; editing it by hand bypasses validation, so it's read-only here.
type Guard struct {
	DataDir string
}

// candidates returns the lexical path and its symlink-resolved forms. A path
// is refused if any of them is protected, so a symlink can't be used to reach
// /etc and a lexical "/usr" can't sneak past through a symlinked parent.
func candidates(p string, follow bool) []string {
	c := []string{p, realParent(p)}
	if follow {
		c = append(c, real(p))
	}
	return c
}

func (g Guard) readOnlyTree(p string) bool {
	for _, t := range pseudoFS {
		if under(p, t) {
			return true
		}
	}
	for _, t := range protectedTrees {
		if under(p, t) {
			return true
		}
	}
	return g.DataDir != "" && under(p, g.DataDir)
}

// CheckWrite allows creating or overwriting the file at p (follow: the write
// lands on the symlink target).
func (g Guard) CheckWrite(p string) error {
	for _, c := range candidates(p, true) {
		if g.readOnlyTree(c) {
			return fmt.Errorf("%w: %s", ErrProtected, c)
		}
	}
	return nil
}

// CheckDestructive allows deleting, moving or renaming p, or changing its
// permissions recursively. Top-level folders like /etc and /home are refused,
// and so is anything listed in protectedNodes. For a delete, mount points
// inside p are refused too, so a bind mount can't take a disk with it.
func (g Guard) CheckDestructive(p string) error {
	for _, c := range candidates(p, false) {
		if c == "/" || filepath.Dir(c) == "/" || g.readOnlyTree(c) {
			return fmt.Errorf("%w: %s", ErrProtected, c)
		}
		for _, n := range protectedNodes {
			if c == n {
				return fmt.Errorf("%w: %s", ErrProtected, c)
			}
		}
		if g.DataDir != "" && under(g.DataDir, c) {
			return fmt.Errorf("%w: %s holds Procyon's data", ErrProtected, c)
		}
	}
	return nil
}

// CheckNoMounts refuses p if a filesystem is mounted at or below it.
func CheckNoMounts(p string) error {
	r := realParent(p)
	for _, m := range mountPoints() {
		if under(m, r) {
			return fmt.Errorf("%w: %s is a mount point", ErrProtected, m)
		}
	}
	return nil
}

// mountPoints lists mount points from /proc/self/mounts (empty off Linux).
func mountPoints() []string {
	f, err := os.Open("/proc/self/mounts")
	if err != nil {
		return nil
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fl := strings.Fields(sc.Text())
		if len(fl) >= 3 {
			out = append(out, unescapeMount(fl[1]))
		}
	}
	return out
}

// mounts with their filesystem type, for the Places list.
func mountsWithType() [][2]string {
	b, err := os.ReadFile("/proc/self/mounts")
	if err != nil {
		return nil
	}
	var out [][2]string
	for _, line := range strings.Split(string(b), "\n") {
		fl := strings.Fields(line)
		if len(fl) >= 3 {
			out = append(out, [2]string{unescapeMount(fl[1]), fl[2]})
		}
	}
	return out
}

// unescapeMount decodes the octal escapes (\040 for space) used in /proc/mounts.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			var v byte
			ok := true
			for _, c := range s[i+1 : i+4] {
				if c < '0' || c > '7' {
					ok = false
					break
				}
				v = v*8 + byte(c-'0')
			}
			if ok {
				b.WriteByte(v)
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
