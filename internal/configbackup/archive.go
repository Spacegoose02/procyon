// Package configbackup is Procyon's one-click configuration backup and
// restore, the equivalent of Unraid's flash backup. A backup is a small
// .tar.gz with everything needed to rebuild the server on new hardware:
// Procyon's state folder (app definitions, settings, password, widgets,
// shares, SSH hosts, AI settings), custom Docker networks, and Samba share
// user passwords. App data folders are not included: those are what the
// Backups feature is for.
//
// Archive layout:
//
//	manifest.json      Manifest
//	data/...           files from the Procyon state folder
//	etc/procyon.env    the service settings, for reference (not restored)
//	samba/smbpasswd    share users' Samba password hashes (pdbedit export)
package configbackup

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/network"
)

// Format is the archive format version. Restore refuses other versions.
const Format = 1

// Limits that keep a hostile or corrupt upload from filling the disk.
const (
	MaxFileSize  = 32 << 20  // one file
	MaxTotalSize = 256 << 20 // all files, uncompressed
	MaxFiles     = 20000
)

// Manifest describes a backup.
type Manifest struct {
	Format   int       `json:"format"`
	Version  string    `json:"version"` // Procyon version that made it
	Hostname string    `json:"hostname"`
	Created  time.Time `json:"created"`
	Apps     []string  `json:"apps"`
	// Networks are the custom Docker networks Procyon created.
	Networks []network.Spec `json:"networks,omitempty"`
	// ShareUsers is true when samba/smbpasswd is included.
	ShareUsers bool `json:"shareUsers,omitempty"`
}

// Excluded names in the state folder: caches, other backups, and transient
// files that must not follow the config to another machine (an unconfirmed
// server IP change would revert the new server's network).
var excluded = map[string]bool{
	"store-cache":          true,
	"config-backups":       true,
	stagingDir:             true,
	pendingFile:            true,
	resultFile:             true,
	"network-pending.json": true,
	"sessions.json":        true, // sign-ins belong to this server, not to a backup
	"mcp.json":             true, // so a restore can't bring a revoked access token back
	"storage-health.json":  true,
	"setup-code":           true, // the one-time code of a server without a password
	"ai-log.jsonl":         true, // what AI did on this server
}

const (
	stagingDir  = ".restore-staging"
	pendingFile = "restore-pending.json"
	resultFile  = "restore-result.json"
)

// excludedPaths are deeper paths that stay out: restic's cache, the backups
// running right now, run logs (Backups and User Scripts), and this server's own metrics history, events and active
// alerts (Monitoring), and UPS history. Alert rules (monitor/alerts.json)
// and UPS settings (ups/settings.json) are kept. App update check results
// (updates/state.json) stay out; update settings are kept. App data
// tidy-up leftovers and the last access apply are this server's own.
var excludedPaths = []string{
	"backups/cache", "backups/logs", "backups/running.json", "scripts/logs",
	"monitor/history.json.gz", "monitor/events.json.gz", "monitor/active.json.gz",
	"ups/history.json.gz", "ups/stopped.json", "notify/update.json", "updates/state.json",
	"snapraid/owners", // recorded again by every parity sync
	"appdata/state.json", "appdata/running.json", "appdata/access-result.json",
}

// skip reports whether rel (slash-separated, relative to the state folder)
// stays out of backups.
func skip(rel string) bool {
	first, _, _ := strings.Cut(rel, "/")
	if excluded[first] || strings.HasSuffix(rel, ".tmp") {
		return true
	}
	for _, p := range excludedPaths {
		if rel == p || strings.HasPrefix(rel, p+"/") {
			return true
		}
	}
	return false
}

// Contents is what goes into an archive besides the state folder.
type Contents struct {
	Manifest Manifest
	EnvFile  []byte // may be nil
	Smbpass  []byte // may be nil
}

// Write streams a backup of dataDir to w.
func Write(w io.Writer, dataDir string, c Contents) error {
	gz := gzip.NewWriter(w)
	tw := tar.NewWriter(gz)
	c.Manifest.Format = Format
	c.Manifest.ShareUsers = len(c.Smbpass) > 0
	mf, _ := json.MarshalIndent(c.Manifest, "", "  ")
	now := c.Manifest.Created
	if err := addBytes(tw, "manifest.json", mf, 0o600, now); err != nil {
		return err
	}
	if len(c.EnvFile) > 0 {
		if err := addBytes(tw, "etc/procyon.env", c.EnvFile, 0o600, now); err != nil {
			return err
		}
	}
	if len(c.Smbpass) > 0 {
		if err := addBytes(tw, "samba/smbpasswd", c.Smbpass, 0o600, now); err != nil {
			return err
		}
	}
	err := filepath.WalkDir(dataDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dataDir, p)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		if skip(rel) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil // folders are implied; sockets and links are skipped
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if info.Size() > MaxFileSize {
			return nil
		}
		f, err := os.Open(p)
		if err != nil {
			return err
		}
		defer f.Close()
		hdr := &tar.Header{Name: "data/" + rel, Mode: int64(info.Mode().Perm()), Size: info.Size(),
			ModTime: info.ModTime(), Typeflag: tar.TypeReg}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		_, err = io.Copy(tw, f)
		return err
	})
	if err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	return gz.Close()
}

func addBytes(tw *tar.Writer, name string, b []byte, mode int64, mt time.Time) error {
	if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(b)), ModTime: mt, Typeflag: tar.TypeReg}); err != nil {
		return err
	}
	_, err := tw.Write(b)
	return err
}

// Unpacked is a validated archive extracted into a staging folder.
type Unpacked struct {
	Manifest Manifest
	Dir      string   // staging folder; data/ holds the state files
	Files    []string // state files, slash-separated, relative to data/
	Smbpass  []byte
}

// Unpack validates the archive in r and extracts it into dir, which must be
// empty or missing. Only regular files under data/, plus the manifest and
// samba/smbpasswd, are accepted; anything else (links, devices, absolute
// or .. paths) fails the whole restore before a single file is written to
// the real state folder.
func Unpack(r io.Reader, dir string) (*Unpacked, error) {
	gz, err := gzip.NewReader(r)
	if err != nil {
		return nil, errors.New("not a Procyon config backup (expected a .tar.gz file)")
	}
	tr := tar.NewReader(gz)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	u := &Unpacked{Dir: dir}
	var total int64
	var sawManifest bool
	seen := map[string]bool{}
	for n := 0; ; n++ {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("reading backup: %w", err)
		}
		if n >= MaxFiles {
			return nil, errors.New("backup has too many files")
		}
		if hdr.Typeflag == tar.TypeDir {
			continue
		}
		if hdr.Typeflag != tar.TypeReg {
			return nil, fmt.Errorf("backup contains %q, which is not a regular file", hdr.Name)
		}
		name, err := cleanName(hdr.Name)
		if err != nil {
			return nil, err
		}
		if seen[name] {
			return nil, fmt.Errorf("backup lists %q twice", name)
		}
		seen[name] = true
		if hdr.Size < 0 || hdr.Size > MaxFileSize {
			return nil, fmt.Errorf("%s is too large", name)
		}
		if total += hdr.Size; total > MaxTotalSize {
			return nil, errors.New("backup is too large")
		}
		b, err := io.ReadAll(io.LimitReader(tr, hdr.Size))
		if err != nil {
			return nil, fmt.Errorf("reading %s: %w", name, err)
		}
		switch {
		case name == "manifest.json":
			if err := json.Unmarshal(b, &u.Manifest); err != nil {
				return nil, fmt.Errorf("bad manifest: %w", err)
			}
			sawManifest = true
		case name == "samba/smbpasswd":
			u.Smbpass = b
		case name == "etc/procyon.env":
			// Reference only; the new server keeps its own service settings.
		case strings.HasPrefix(name, "data/"):
			rel := strings.TrimPrefix(name, "data/")
			if skip(rel) {
				continue
			}
			dst := filepath.Join(dir, "data", filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
				return nil, err
			}
			mode := os.FileMode(hdr.Mode).Perm() &^ 0o022 // no group/world write
			if mode == 0 {
				mode = 0o600
			}
			if err := os.WriteFile(dst, b, mode); err != nil {
				return nil, err
			}
			u.Files = append(u.Files, rel)
		default:
			return nil, fmt.Errorf("unexpected file %q in backup", name)
		}
	}
	if !sawManifest {
		return nil, errors.New("not a Procyon config backup (no manifest.json)")
	}
	if u.Manifest.Format != Format {
		return nil, fmt.Errorf("backup format %d isn't supported by this version of Procyon (expected %d); upgrade Procyon first", u.Manifest.Format, Format)
	}
	if !seen["data/config.json"] {
		return nil, errors.New("backup has no config.json; it may be incomplete")
	}
	sort.Strings(u.Files)
	return u, nil
}

// cleanName rejects absolute paths, .. and other escapes.
func cleanName(name string) (string, error) {
	if name == "" || strings.HasPrefix(name, "/") || strings.Contains(name, "\\") || strings.ContainsRune(name, 0) {
		return "", fmt.Errorf("unsafe path %q in backup", name)
	}
	c := path.Clean(name)
	if c != strings.TrimSuffix(name, "/") || c == "." || c == ".." || strings.HasPrefix(c, "../") {
		return "", fmt.Errorf("unsafe path %q in backup", name)
	}
	return c, nil
}

// Install moves the staged state files into dataDir, replacing files with
// the same name. Files in dataDir that the backup doesn't have are left
// alone (an app installed only on this server keeps running).
func (u *Unpacked) Install(dataDir string) error {
	for _, rel := range u.Files {
		src := filepath.Join(u.Dir, "data", filepath.FromSlash(rel))
		dst := filepath.Join(dataDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.Rename(src, dst); err != nil {
			return fmt.Errorf("restoring %s: %w", rel, err)
		}
	}
	return nil
}

// RestoreFiles are the state-folder files a restore leaves behind (one while
// it is being finished after the restart, one with the result). Their age
// tells other modules when the server was last set up from a backup.
var RestoreFiles = []string{pendingFile, resultFile}
