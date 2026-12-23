package storage

import (
	"bufio"
	"compress/gzip"
	"errors"
	"fmt"
	"hash/maphash"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// SnapRAID keeps file contents, names and times, but not who owns a file or
// its permissions: `snapraid fix` leaves everything as root, mode 0600, which
// apps and shares can't read. So after each successful sync Procyon records
// the owner and mode of every file on every data disk, and puts them back
// after a rebuild.

const modeBits = fs.ModePerm | fs.ModeSetuid | fs.ModeSetgid | fs.ModeSticky

func (m *Module) ownersFile(index int) string {
	return filepath.Join(m.snapraidDir(), "owners", fmt.Sprintf("d%d.gz", index))
}

// skipOwner leaves out what SnapRAID doesn't restore.
func skipOwner(rel string) bool {
	return rel == "lost+found" || strings.HasPrefix(rel, ".snapraid.content")
}

// saveOwners records the owners of every mounted data disk. A disk that
// can't be read keeps its previous record.
func (m *Module) saveOwners(st PoolState) error {
	var errs []error
	for _, mb := range st.members("data") {
		if _, ok := m.mountedAt(m.memberPath(mb)); !ok {
			continue
		}
		if err := recordOwners(m.memberPath(mb), m.ownersFile(mb.Index)); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", mb.Name(), err))
		}
	}
	return errors.Join(errs...)
}

// recordOwners writes one "uid gid mode path\0" entry per file and folder
// under dir to file (gzip).
func recordOwners(dir, file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(file), ".procyon-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	defer tmp.Close()
	zw := gzip.NewWriter(tmp)
	w := bufio.NewWriter(zw)
	err = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == dir {
				return err
			}
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if skipOwner(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return nil // deleted meanwhile
		}
		uid, gid, ok := ownerOf(fi)
		if !ok {
			return nil
		}
		_, err = fmt.Fprintf(w, "%d %d %o %s\x00", uid, gid, uint32(fi.Mode()&modeBits), rel)
		return err
	})
	if err = errors.Join(err, w.Flush(), zw.Close(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), file)
}

// OwnerReport says how restoring owners went.
type OwnerReport struct {
	Restored int // owner and mode put back from the record
	Guessed  int // no record: owner taken from the folder it's in
	Unknown  int // no record and nothing to go by: left as root's
}

// restoreOwners puts owners and modes back on the disk mounted at dir.
// Files without a record (parity synced by a version that kept none) get
// the owner of their folder, looked up on the pool's other disks (siblings);
// their mode stays private, because guessing it could expose a secret.
func restoreOwners(dir, file string, siblings []string) (OwnerReport, error) {
	var rep OwnerReport
	root, err := os.OpenRoot(dir) // never follows a link off the disk
	if err != nil {
		return rep, err
	}
	defer root.Close()

	seed := maphash.MakeSeed()
	known := map[uint64]bool{} // hashes, to stay small with millions of files
	var errs []error
	fail := func(err error) {
		if len(errs) < 5 {
			errs = append(errs, err)
		}
	}
	readErr := readOwners(file, func(uid, gid int, mode fs.FileMode, rel string) {
		fi, err := root.Lstat(rel)
		if err != nil {
			return // couldn't be recovered
		}
		known[maphash.String(seed, rel)] = true
		if err := root.Lchown(rel, uid, gid); err != nil {
			fail(err)
			return
		}
		if fi.Mode()&fs.ModeSymlink == 0 {
			if err := root.Chmod(rel, mode); err != nil {
				fail(err)
				return
			}
		}
		rep.Restored++
	})
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		fail(readErr)
	}

	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(dir, p)
		if skipOwner(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if rel == "." || known[maphash.String(seed, rel)] {
			return nil
		}
		// A folder usually exists on more than one disk of the pool.
		if d.IsDir() {
			for _, s := range siblings {
				fi, err := os.Lstat(filepath.Join(s, rel))
				if err != nil || !fi.IsDir() {
					continue
				}
				if uid, gid, ok := ownerOf(fi); ok {
					if err := errors.Join(root.Lchown(rel, uid, gid), root.Chmod(rel, fi.Mode()&modeBits)); err != nil {
						fail(err)
						return nil
					}
					known[maphash.String(seed, rel)] = true
					rep.Guessed++
					return nil
				}
			}
		}
		parent := filepath.Dir(rel)
		if parent == "." || !known[maphash.String(seed, parent)] {
			rep.Unknown++
			return nil
		}
		fi, err := root.Lstat(parent)
		if err != nil {
			return nil
		}
		uid, gid, ok := ownerOf(fi)
		if !ok {
			return nil
		}
		if err := root.Lchown(rel, uid, gid); err != nil {
			fail(err)
			return nil
		}
		if d.IsDir() {
			if err := root.Chmod(rel, fi.Mode()&modeBits); err != nil {
				fail(err)
			}
			known[maphash.String(seed, rel)] = true
		}
		rep.Guessed++
		return nil
	})
	return rep, errors.Join(errs...)
}

func readOwners(file string, each func(uid, gid int, mode fs.FileMode, rel string)) error {
	f, err := os.Open(file)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	r := bufio.NewReader(zr)
	for {
		s, err := r.ReadString(0)
		if err == io.EOF && s == "" {
			return nil
		}
		if err != nil {
			return fmt.Errorf("reading the owner record: %w", err)
		}
		parts := strings.SplitN(strings.TrimSuffix(s, "\x00"), " ", 4)
		var uid, gid int
		var mode uint32
		if len(parts) != 4 {
			return errors.New("the owner record is damaged")
		}
		if _, err := fmt.Sscanf(strings.Join(parts[:3], " "), "%d %d %o", &uid, &gid, &mode); err != nil {
			return errors.New("the owner record is damaged")
		}
		each(uid, gid, fs.FileMode(mode)&modeBits, parts[3])
	}
}
