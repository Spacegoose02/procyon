package storage

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// The cache works like Unraid's cache pool: a fast disk (usually an SSD,
// or spare room on the system disk) sits in front of the data disks in
// /mnt/user. New files land on the cache; the mover later copies them to
// the array through /mnt/user0 (the data disks only) and removes them from
// the cache. Folders listed in KeepOnCache (appdata by default) stay on the
// cache, like Unraid's "prefer" shares. The cache isn't covered by parity.

// CacheDisk is the pool's cache.
type CacheDisk struct {
	UUID   string `json:"uuid,omitempty"` // empty for the system disk
	Label  string `json:"label,omitempty"`
	Size   int64  `json:"size"`
	System bool   `json:"system"` // a folder on the system disk
}

func (m *Module) cachePath() string { return filepath.Join(m.DiskRoot, "cache") }

func (m *Module) cacheReserve(st PoolState) int {
	r := st.Settings.CacheReserveGB
	if st.Cache != nil && st.Cache.System {
		r = max(r, st.systemReserve())
	}
	return max(r, 1)
}

// SetCache makes a partition (or, with partition "system", the system
// disk) the pool's cache. A disk keeps its files: they show up in the pool.
func (m *Module) SetCache(ctx context.Context, partition string) (CacheDisk, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return CacheDisk{}, err
	}
	if err := st.pendingErr(); err != nil {
		return CacheDisk{}, err
	}
	if st.Cache != nil {
		return CacheDisk{}, errors.New("the pool already has a cache; remove it first")
	}
	if len(m.arrayBranches(st)) == 0 {
		return CacheDisk{}, errors.New("add a data disk first: the cache sits in front of the data disks")
	}
	if !m.has("rsync") {
		return CacheDisk{}, errors.New("rsync isn't installed (the mover uses it). Install it from the Pool tab, or: sudo apt install rsync")
	}
	if err := m.checkTarget(m.cachePath()); err != nil {
		return CacheDisk{}, err
	}
	var c CacheDisk
	if partition == "system" {
		if st.UseSystem {
			return c, errors.New("the system disk is already a data disk (disk0) in the pool; take it out first to use it as the cache")
		}
		if err := os.MkdirAll(m.cachePath(), 0o755); err != nil {
			return c, err
		}
		c = CacheDisk{System: true, Size: m.systemSize()}
	} else {
		if !reDevName.MatchString(partition) {
			return c, fmt.Errorf("partition %q: %w", partition, ErrNotFound)
		}
		disks, err := m.lsblk(ctx)
		if err != nil {
			return c, err
		}
		p, d, ok := findPartition(disks, partition)
		if !ok {
			return c, fmt.Errorf("partition %q: %w", partition, ErrNotFound)
		}
		if d.System {
			return c, errors.New(`that partition is on the system disk; choose "system disk" to use its free space`)
		}
		if err := m.candidateErr(p); err != nil {
			return c, err
		}
		if m.poolRoles()[p.UUID] != "" {
			return c, fmt.Errorf("%s is already in the pool", p.Name)
		}
		if len(p.Mounts) == 1 {
			old := p.Mounts[0]
			if _, err := m.run(ctx, "", "umount", old); err != nil {
				return c, fmt.Errorf("unmounting %s: %w", old, err)
			}
			_ = m.setFstab(old, "")
			_ = os.Remove(old)
		}
		if _, err := m.mount(ctx, p.Name, "", false, m.cachePath()); err != nil {
			return c, err
		}
		if err := m.setFstab(m.cachePath(), p.UUID); err != nil {
			return c, err
		}
		c = CacheDisk{UUID: p.UUID, Label: p.Label, Size: p.Size}
	}
	next := st
	next.Cache = &c
	if err := m.applyPool(ctx, next); err != nil {
		return c, err
	}
	return c, m.savePool(next)
}

// RemoveCache takes the cache out of the pool. It must be empty, so no
// file disappears from /mnt/user: run the mover with nothing kept first.
func (m *Module) RemoveCache(ctx context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return err
	}
	if st.Cache == nil {
		return fmt.Errorf("the pool has no cache: %w", ErrNotFound)
	}
	if err := st.pendingErr(); err != nil {
		return err
	}
	if m.currentJob() != nil {
		return errors.New("a mover or parity job is running; wait for it to finish")
	}
	if f := firstFile(m.cachePath()); f != "" {
		return fmt.Errorf("the cache still holds files (for example %s). Empty \"Folders that stay on the cache\" in the pool settings, run Move now, then remove it", f)
	}
	next := st
	next.Cache = nil
	if err := m.applyPool(ctx, next); err != nil {
		return err
	}
	if err := m.savePool(next); err != nil {
		return err
	}
	if !st.Cache.System {
		if _, err := m.run(ctx, "", "umount", m.cachePath()); err != nil {
			return fmt.Errorf("the cache left the pool, but unmounting it failed: %w", err)
		}
		_ = m.setFstab(m.cachePath(), "")
	}
	_ = os.Remove(m.cachePath()) // only when empty
	return nil
}

// firstFile returns the first regular file under dir (relative), or "".
func firstFile(dir string) string {
	found := ""
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || found != "" {
			return filepath.SkipDir
		}
		if d.Type().IsRegular() || d.Type()&fs.ModeSymlink != 0 {
			found, _ = filepath.Rel(dir, p)
			return filepath.SkipAll
		}
		if d.IsDir() && d.Name() == "lost+found" && p != dir {
			return filepath.SkipDir
		}
		return nil
	})
	return found
}

// moverFiles lists the files the mover should move, relative to the cache:
// not in a kept folder and not changed for minAge.
func moverFiles(cache string, keep []string, minAge time.Duration, now time.Time) []string {
	var out []string
	_ = filepath.WalkDir(cache, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(cache, p)
		if rel == "." {
			return nil
		}
		top := strings.SplitN(rel, string(filepath.Separator), 2)[0]
		if d.IsDir() {
			if slices.Contains(keep, top) || top == "lost+found" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() && d.Type()&fs.ModeSymlink == 0 {
			return nil // sockets, fifos
		}
		if strings.ContainsAny(rel, "\n\r") || rel == ".snapraid.content" || strings.HasPrefix(d.Name(), ".fuse_hidden") {
			return nil
		}
		if minAge > 0 {
			if info, err := d.Info(); err != nil || now.Sub(info.ModTime()) < minAge {
				return nil
			}
		}
		out = append(out, rel)
		return nil
	})
	return out
}

// StartMover runs the mover in the background.
func (m *Module) StartMover() error {
	st, err := m.loadPool()
	if err != nil {
		return err
	}
	if st.Cache == nil {
		return errors.New("the pool has no cache")
	}
	if err := st.pendingErr(); err != nil {
		return err
	}
	if !m.claimJob("move", false) {
		return errors.New("a mover or parity job is already running")
	}
	go m.runMover(context.Background(), false)
	return nil
}

// runMover moves files from the cache to the array with rsync, which keeps
// owners, permissions, times, ACLs and xattrs, and removes each source file
// only after it is copied. The job must already be claimed.
func (m *Module) runMover(ctx context.Context, auto bool) {
	ctx, cancel := context.WithTimeout(ctx, 24*time.Hour)
	defer cancel()
	st, _ := m.loadPool()
	run := ParityRun{Kind: "move", Auto: auto, Started: m.now()}
	defer func() {
		t := m.now()
		run.Finished = &t
		m.recordRun(run)
	}()
	if st.Cache == nil {
		run.Summary = "The pool has no cache."
		return
	}
	if auto && st.Settings.MoverThreshold > 0 {
		if u := usage(m.cachePath()); u != nil && u.Size > 0 && int(u.Used*100/u.Size) < st.Settings.MoverThreshold {
			run.Skipped, run.OK = true, true
			run.Summary = fmt.Sprintf("Skipped: the cache is %d%% full, under the %d%% threshold.", u.Used*100/u.Size, st.Settings.MoverThreshold)
			return
		}
	}
	files := moverFiles(m.cachePath(), st.Settings.KeepOnCache, time.Duration(st.Settings.MoverMinAgeHours)*time.Hour, m.now())
	if len(files) == 0 {
		run.OK, run.Summary = true, "Nothing to move."
		return
	}
	// The array mount must be up, or rsync would write into an empty folder
	// on the system disk.
	if fs, ok := m.mountedAt(m.ArrayPath); !ok || fs != "fuse.mergerfs" {
		run.Summary = m.ArrayPath + " isn't mounted, so nothing was moved."
		return
	}
	out, err := m.run(ctx, strings.Join(files, "\n")+"\n", "rsync",
		"-aHAX", "--preallocate", "--remove-source-files", "--files-from=-",
		m.cachePath()+"/", m.ArrayPath+"/")
	run.Output = tail(string(out), 60)
	if err != nil {
		run.Summary = strings.TrimSpace(err.Error())
		return
	}
	run.OK = true
	run.Summary = fmt.Sprintf("Moved %d file%s to the array.", len(files), map[bool]string{true: "", false: "s"}[len(files) == 1])
}

// moverTick starts the daily mover in the background when it's due.
func (m *Module) moverTick(ctx context.Context) bool {
	if j := m.currentJob(); j != nil && j.Kind == "move" { // see scheduleTick
		return false
	}
	st, err := m.loadPool()
	if err != nil || st.Rebuild != nil { // the mover's turn comes after the rebuild
		return false
	}
	if st.Cache == nil || st.Settings.MoverHour < 0 {
		m.forgetDue("move")
		return false
	}
	if !m.claimScheduled("move", dueToday(st.Settings.MoverHour, st.LastMove, m.now())) {
		return false
	}
	go m.runMover(ctx, true)
	return true
}
