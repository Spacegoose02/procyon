package files

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"sort"
	"strconv"
	"syscall"
	"time"
	"unicode/utf8"
)

// MaxEdit is the largest file the text editor will open.
const MaxEdit = 5 << 20

var (
	ErrBinary   = errors.New("this looks like a binary file; download it instead")
	ErrTooLarge = fmt.Errorf("file is larger than %d MB; download it instead", MaxEdit>>20)
	ErrChanged  = errors.New("the file changed on disk since you opened it")
)

// Entry is one row in a folder listing.
type Entry struct {
	Name    string    `json:"name"`
	Type    string    `json:"type"` // dir, file, link, other
	Size    int64     `json:"size"`
	Mode    string    `json:"mode"` // drwxr-xr-x
	Perm    string    `json:"perm"` // 0755
	ModTime time.Time `json:"modTime"`
	UID     int       `json:"uid"`
	GID     int       `json:"gid"`
	Owner   string    `json:"owner"`
	Group   string    `json:"group"`
	Target  string    `json:"target,omitempty"`  // symlink target
	LinkDir bool      `json:"linkDir,omitempty"` // symlink points at a folder
}

type idCache struct{ users, groups map[int]string }

func newIDCache() *idCache { return &idCache{map[int]string{}, map[int]string{}} }

func (c *idCache) user(id int) string {
	if n, ok := c.users[id]; ok {
		return n
	}
	n := strconv.Itoa(id)
	if u, err := user.LookupId(n); err == nil {
		n = u.Username
	}
	c.users[id] = n
	return n
}

func (c *idCache) group(id int) string {
	if n, ok := c.groups[id]; ok {
		return n
	}
	n := strconv.Itoa(id)
	if g, err := user.LookupGroupId(n); err == nil {
		n = g.Name
	}
	c.groups[id] = n
	return n
}

func entryOf(dir string, fi fs.FileInfo, ids *idCache) Entry {
	e := Entry{Name: fi.Name(), Size: fi.Size(), Mode: fi.Mode().String(), ModTime: fi.ModTime(), Perm: permString(fi.Mode())}
	switch {
	case fi.IsDir():
		e.Type = "dir"
	case fi.Mode()&fs.ModeSymlink != 0:
		e.Type = "link"
		e.Target, _ = os.Readlink(filepath.Join(dir, fi.Name()))
		if st, err := os.Stat(filepath.Join(dir, fi.Name())); err == nil && st.IsDir() {
			e.LinkDir = true
		}
	case fi.Mode().IsRegular():
		e.Type = "file"
	default:
		e.Type = "other"
	}
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		e.UID, e.GID = int(st.Uid), int(st.Gid)
		e.Owner, e.Group = ids.user(e.UID), ids.group(e.GID)
	}
	return e
}

// permString renders the permission bits in octal, including setuid,
// setgid and sticky as the leading digit.
func permString(m fs.FileMode) string {
	v := uint32(m.Perm())
	if m&fs.ModeSetuid != 0 {
		v |= 04000
	}
	if m&fs.ModeSetgid != 0 {
		v |= 02000
	}
	if m&fs.ModeSticky != 0 {
		v |= 01000
	}
	return fmt.Sprintf("%04o", v)
}

// Stat describes a single path.
func Stat(p string) (Entry, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return Entry{}, err
	}
	e := entryOf(filepath.Dir(p), fi, newIDCache())
	if p == "/" {
		e.Name = "/"
	}
	return e, nil
}

// List returns the folder's entries, folders first, then by name.
func List(dir string) ([]Entry, error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	des, err := f.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	ids := newIDCache()
	out := make([]Entry, 0, len(des))
	for _, de := range des {
		fi, err := de.Info()
		if err != nil {
			continue // vanished while listing
		}
		out = append(out, entryOf(dir, fi, ids))
	}
	sort.Slice(out, func(i, j int) bool {
		di, dj := out[i].Type == "dir" || out[i].LinkDir, out[j].Type == "dir" || out[j].LinkDir
		if di != dj {
			return di
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// ReadText returns a file's contents for the editor, refusing large and
// binary files.
func ReadText(p string) ([]byte, time.Time, error) {
	fi, err := os.Stat(p)
	if err != nil {
		return nil, time.Time{}, err
	}
	if fi.IsDir() || !fi.Mode().IsRegular() {
		return nil, time.Time{}, fmt.Errorf("%w: not a regular file", ErrBadPath)
	}
	if fi.Size() > MaxEdit {
		return nil, time.Time{}, ErrTooLarge
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return nil, time.Time{}, err
	}
	if bytes.IndexByte(b[:min(len(b), 8000)], 0) >= 0 || !utf8.Valid(b) {
		return nil, time.Time{}, ErrBinary
	}
	return b, fi.ModTime(), nil
}

// parentOwner returns the uid and gid of p's parent folder, so new files
// match their neighbours instead of being owned by root (Procyon runs as
// root, but containers usually run as a normal user).
func parentOwner(p string) (int, int, bool) {
	fi, err := os.Stat(filepath.Dir(p))
	if err != nil {
		return 0, 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return int(st.Uid), int(st.Gid), true
}

func inheritOwner(p string) {
	if uid, gid, ok := parentOwner(p); ok {
		_ = os.Lchown(p, uid, gid)
	}
}

// mkdirAll creates missing parents of p, each owned like its own parent.
func mkdirAll(dir string) error {
	if fi, err := os.Stat(dir); err == nil {
		if !fi.IsDir() {
			return fmt.Errorf("%s is not a folder", dir)
		}
		return nil
	}
	if err := mkdirAll(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	inheritOwner(dir)
	return nil
}

// WriteFile atomically replaces (or creates) p with the contents of r. An
// existing file keeps its mode and owner; a new one gets 0644 and its parent's
// owner. If notAfter is set and the file was modified after it, ErrChanged is
// returned. If !overwrite and p exists, fs.ErrExist is returned.
func WriteFile(p string, r io.Reader, overwrite bool, notAfter time.Time) error {
	target := p
	if t, err := filepath.EvalSymlinks(p); err == nil {
		target = t // edit through symlinks, don't replace them
	}
	mode, uid, gid, exists := fs.FileMode(0o644), -1, -1, false
	if fi, err := os.Stat(target); err == nil {
		if !overwrite {
			return fmt.Errorf("%w: %s", fs.ErrExist, p)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%w: %s is not a regular file", ErrBadPath, p)
		}
		if !notAfter.IsZero() && fi.ModTime().After(notAfter) {
			return ErrChanged
		}
		exists, mode = true, fi.Mode()
		if st, ok := fi.Sys().(*syscall.Stat_t); ok {
			uid, gid = int(st.Uid), int(st.Gid)
		}
	}
	if err := mkdirAll(filepath.Dir(target)); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".procyon-*")
	if err != nil {
		return err
	}
	ok := false
	defer func() {
		if !ok {
			tmp.Close()
			os.Remove(tmp.Name())
		}
	}()
	if _, err := io.Copy(tmp, r); err != nil {
		return err
	}
	if err := tmp.Sync(); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), mode); err != nil {
		return err
	}
	if exists {
		_ = os.Lchown(tmp.Name(), uid, gid)
	} else {
		inheritOwner(tmp.Name())
	}
	if err := os.Rename(tmp.Name(), target); err != nil {
		return err
	}
	ok = true
	return nil
}

// Mkdir creates a single new folder owned like its parent.
func Mkdir(p string) error {
	if err := os.Mkdir(p, 0o755); err != nil {
		return err
	}
	inheritOwner(p)
	return nil
}

func checkInto(from, to string) error {
	if under(real(to), real(from)) {
		return fmt.Errorf("%w: can't put %s inside itself", ErrBadPath, from)
	}
	if _, err := os.Lstat(to); err == nil {
		return fmt.Errorf("%w: %s", fs.ErrExist, to)
	}
	if _, err := os.Stat(filepath.Dir(to)); err != nil {
		return err
	}
	return nil
}

// Move renames from to to, falling back to `mv` across filesystems. The
// destination must not exist.
func Move(ctx context.Context, from, to string) error {
	if _, err := os.Lstat(from); err != nil {
		return err
	}
	if err := checkInto(from, to); err != nil {
		return err
	}
	err := os.Rename(from, to)
	if errors.Is(err, syscall.EXDEV) {
		return run(ctx, "mv", "-n", "--", from, to)
	}
	return err
}

// Copy copies from to to with `cp -a` (recursive, keeps owners, modes,
// times and symlinks). The destination must not exist.
func Copy(ctx context.Context, from, to string) error {
	if _, err := os.Lstat(from); err != nil {
		return err
	}
	if err := checkInto(from, to); err != nil {
		return err
	}
	return run(ctx, "cp", "-a", "--", from, to)
}

func run(ctx context.Context, name string, args ...string) error {
	out, err := exec.CommandContext(ctx, name, args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("%s: %v: %s", name, err, bytes.TrimSpace(out))
	}
	return nil
}

// Remove deletes p and everything below it. Symlinks are removed, not followed.
func Remove(p string) error {
	if _, err := os.Lstat(p); err != nil {
		return err
	}
	return os.RemoveAll(p)
}

// Perms changes mode and/or owner. mode < 0, uid < 0 or gid < 0 leave that
// part unchanged. Symlinks get their owner changed, never their target's mode.
func Perms(p string, mode fs.FileMode, setMode bool, uid, gid int, recursive bool) error {
	apply := func(path string, d fs.DirEntry) error {
		if uid >= 0 || gid >= 0 {
			if err := os.Lchown(path, uid, gid); err != nil {
				return err
			}
		}
		if setMode && d.Type()&fs.ModeSymlink == 0 {
			return os.Chmod(path, toOSMode(mode))
		}
		return nil
	}
	return walk(p, recursive, apply)
}

// FixPerms is Procyon's "New Permissions": owner uid:gid for everything,
// folders 0775 and files 0664 (0775 if the owner could execute them).
func FixPerms(p string, uid, gid int) error {
	return walk(p, true, func(path string, d fs.DirEntry) error {
		if err := os.Lchown(path, uid, gid); err != nil {
			return err
		}
		switch {
		case d.Type()&fs.ModeSymlink != 0:
			return nil
		case d.IsDir():
			return os.Chmod(path, 0o775)
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if fi.Mode()&0o100 != 0 {
			return os.Chmod(path, 0o775)
		}
		return os.Chmod(path, 0o664)
	})
}

func walk(p string, recursive bool, fn func(string, fs.DirEntry) error) error {
	fi, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if !recursive || !fi.IsDir() {
		return fn(p, fs.FileInfoToDirEntry(fi))
	}
	// Stay on one filesystem (like find -xdev): a recursive chown of a share
	// must not wander into a disk or bind mount that happens to sit inside it.
	dev := devOf(fi)
	return filepath.WalkDir(p, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && path != p {
			if sub, err := d.Info(); err == nil && devOf(sub) != dev {
				return fs.SkipDir
			}
		}
		return fn(path, d)
	})
}

func devOf(fi fs.FileInfo) uint64 {
	if st, ok := fi.Sys().(*syscall.Stat_t); ok {
		return uint64(st.Dev)
	}
	return 0
}

// toOSMode converts unix-style bits (04000 setuid etc.) to an os.FileMode.
func toOSMode(m fs.FileMode) fs.FileMode {
	out := m & 0o777
	if m&0o4000 != 0 {
		out |= fs.ModeSetuid
	}
	if m&0o2000 != 0 {
		out |= fs.ModeSetgid
	}
	if m&0o1000 != 0 {
		out |= fs.ModeSticky
	}
	return out
}

// ParseMode parses an octal mode like "755" or "0644".
func ParseMode(s string) (fs.FileMode, error) {
	v, err := strconv.ParseUint(s, 8, 32)
	if err != nil || v > 0o7777 || s == "" {
		return 0, fmt.Errorf("%w: mode %q (use octal, e.g. 755)", ErrBadPath, s)
	}
	return fs.FileMode(v), nil
}

// LookupUser resolves a user name or numeric id. "" means unchanged (-1).
func LookupUser(s string) (int, error) {
	if s == "" {
		return -1, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return n, nil
	}
	u, err := user.Lookup(s)
	if err != nil {
		return 0, fmt.Errorf("%w: unknown user %q", ErrBadPath, s)
	}
	return strconv.Atoi(u.Uid)
}

// LookupGroup resolves a group name or numeric id. "" means unchanged (-1).
func LookupGroup(s string) (int, error) {
	if s == "" {
		return -1, nil
	}
	if n, err := strconv.Atoi(s); err == nil && n >= 0 {
		return n, nil
	}
	g, err := user.LookupGroup(s)
	if err != nil {
		return 0, fmt.Errorf("%w: unknown group %q", ErrBadPath, s)
	}
	return strconv.Atoi(g.Gid)
}

// Zip streams the folder dir as a zip archive whose entries start with the
// folder's name. Symlinks and special files are skipped.
func Zip(w io.Writer, dir string) error {
	zw := zip.NewWriter(w)
	base := filepath.Dir(dir)
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entries are skipped, not fatal
		}
		if !d.IsDir() && !d.Type().IsRegular() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(base, path)
		hdr, err := zip.FileInfoHeader(fi)
		if err != nil {
			return err
		}
		hdr.Name = filepath.ToSlash(rel)
		if d.IsDir() {
			hdr.Name += "/"
			_, err = zw.CreateHeader(hdr)
			return err
		}
		hdr.Method = zip.Deflate
		f, err := os.Open(path)
		if err != nil {
			return nil
		}
		defer f.Close()
		zf, err := zw.CreateHeader(hdr)
		if err != nil {
			return err
		}
		_, err = io.Copy(zf, f)
		return err
	})
	if err != nil {
		return err
	}
	return zw.Close()
}
