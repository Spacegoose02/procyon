package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// The pool works like Unraid's array: data disks keep their own filesystem
// and are mounted at /mnt/disk1, /mnt/disk2, ...; mergerfs joins them at
// /mnt/user; SnapRAID keeps parity on /mnt/parity1 (and /mnt/parity2). A
// disk added to the pool keeps its files. See docs/STORAGE.md.

// Member is one disk in the pool, identified by its filesystem UUID so it
// survives device renames (sdb becoming sdc after a reboot).
type Member struct {
	UUID  string `json:"uuid"`
	Role  string `json:"role"`  // data or parity
	Index int    `json:"index"` // disk<Index> or parity<Index>
	Label string `json:"label,omitempty"`
	Size  int64  `json:"size"` // partition size when it was added
}

// Name is disk1, parity1, ...
func (mb Member) Name() string {
	if mb.Role == "parity" {
		return fmt.Sprintf("parity%d", mb.Index)
	}
	return fmt.Sprintf("disk%d", mb.Index)
}

// PoolSettings are the user's pool and parity choices.
type PoolSettings struct {
	// CreatePolicy is mergerfs' category.create: where new files go.
	CreatePolicy string `json:"createPolicy"`
	MinFreeGB    int    `json:"minFreeGB"` // skip disks with less free space for new files
	SyncHour     int    `json:"syncHour"`  // daily parity sync hour (0-23), -1 = off
	ScrubDay     int    `json:"scrubDay"`  // weekday (0 = Sunday) for a scrub after the sync, -1 = off
	ScrubPercent int    `json:"scrubPercent"`
	// DeleteThreshold stops a scheduled sync when more files than this were
	// deleted since the last one, so a dead or unmounted disk doesn't wipe
	// the parity that could rebuild it.
	DeleteThreshold int `json:"deleteThreshold"`

	// Cache and mover (see cache.go).
	CacheReserveGB   int      `json:"cacheReserveGB"`   // new files skip the cache below this much free space
	MoverHour        int      `json:"moverHour"`        // daily mover hour (0-23), -1 = off
	MoverMinAgeHours int      `json:"moverMinAgeHours"` // only move files not changed for this long
	MoverThreshold   int      `json:"moverThreshold"`   // only run when the cache is at least this % full (0 = always)
	KeepOnCache      []string `json:"keepOnCache"`      // top-level folders the mover leaves alone
}

// CreatePolicies are the mergerfs create policies offered in the UI.
var CreatePolicies = map[string]string{
	"pfrd":  "Spread out, favoring emptier disks",
	"mfs":   "Disk with the most free space",
	"lfs":   "Fill one disk at a time",
	"epmfs": "Keep each folder on one disk",
}

func defaultSettings() PoolSettings {
	return PoolSettings{CreatePolicy: "pfrd", MinFreeGB: 20, SyncHour: 3, ScrubDay: 0, ScrubPercent: 8, DeleteThreshold: 500,
		CacheReserveGB: 20, MoverHour: 2, MoverMinAgeHours: 0, MoverThreshold: 0, KeepOnCache: []string{"appdata", "system", "domains"}}
}

// Validate checks settings from the UI or the assistant.
func (s PoolSettings) Validate() error {
	if _, ok := CreatePolicies[s.CreatePolicy]; !ok {
		return errors.New("createPolicy must be pfrd, mfs, lfs or epmfs")
	}
	switch {
	case s.MinFreeGB < 0 || s.MinFreeGB > 10000:
		return errors.New("minFreeGB must be 0-10000")
	case s.SyncHour < -1 || s.SyncHour > 23:
		return errors.New("syncHour must be 0-23, or -1 for off")
	case s.ScrubDay < -1 || s.ScrubDay > 6:
		return errors.New("scrubDay must be 0-6 (Sunday-Saturday), or -1 for off")
	case s.ScrubPercent < 1 || s.ScrubPercent > 100:
		return errors.New("scrubPercent must be 1-100")
	case s.DeleteThreshold < 0:
		return errors.New("deleteThreshold can't be negative")
	case s.CacheReserveGB < 1 || s.CacheReserveGB > 100000:
		return errors.New("cacheReserveGB must be 1-100000")
	case s.MoverHour < -1 || s.MoverHour > 23:
		return errors.New("moverHour must be 0-23, or -1 for off")
	case s.MoverMinAgeHours < 0 || s.MoverMinAgeHours > 24*365:
		return errors.New("moverMinAgeHours must be 0-8760")
	case s.MoverThreshold < 0 || s.MoverThreshold > 99:
		return errors.New("moverThreshold must be 0-99")
	case len(s.KeepOnCache) > 50:
		return errors.New("keepOnCache can list at most 50 folders")
	}
	for _, k := range s.KeepOnCache {
		if err := ValidMountName(k); err != nil {
			return fmt.Errorf("keep-on-cache folder %q: names are top-level folders in the pool, letters, digits, _ . -", k)
		}
	}
	return nil
}

// PoolState is saved in Dir/storage.json.
type PoolState struct {
	Members  []Member     `json:"members"`
	Settings PoolSettings `json:"settings"`
	// Retired lists data disk numbers removed while parity existed. SnapRAID
	// keeps them pointed at an empty folder, the documented way to drop a
	// disk, and the next sync runs with -E (force empty).
	Retired    []int `json:"retired,omitempty"`
	ForceEmpty bool  `json:"forceEmpty,omitempty"`
	// ForceFull makes the next sync write all parity again (-F). SnapRAID
	// refuses to sync a parity disk added to an already synced array without it.
	ForceFull bool `json:"forceFull,omitempty"`
	// UseSystem adds a folder on the system disk (DiskRoot/disk0) to the
	// pool, for servers with one disk or spare room on the OS disk. New
	// files only go there while it has more than SystemReserveGB free.
	UseSystem       bool       `json:"useSystem,omitempty"`
	SystemReserveGB int        `json:"systemReserveGB,omitempty"`
	LastSync        *ParityRun `json:"lastSync,omitempty"`
	LastScrub       *ParityRun `json:"lastScrub,omitempty"`
	// Cache sits in front of the data disks: new files land there first
	// and the mover takes them to the array later. See cache.go.
	Cache    *CacheDisk `json:"cache,omitempty"`
	LastMove *ParityRun `json:"lastMove,omitempty"`
	// SyncedAt is when parity was last brought up to date: a rebuild brings
	// a disk back to how it was then.
	SyncedAt *time.Time `json:"syncedAt,omitempty"`
	// Rebuild is an unfinished disk rebuild. See rebuild.go.
	Rebuild     *RebuildState `json:"rebuild,omitempty"`
	LastRebuild *ParityRun    `json:"lastRebuild,omitempty"`
}

func (st PoolState) members(role string) []Member {
	var out []Member
	for _, mb := range st.Members {
		if mb.Role == role {
			out = append(out, mb)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Index < out[j].Index })
	return out
}

// dataCount counts data branches, the system disk folder included.
func (st PoolState) dataCount() int {
	n := len(st.members("data"))
	if st.UseSystem {
		n++
	}
	return n
}

// systemMember is the system disk folder as a pseudo-member (disk0).
func (m *Module) systemPath() string { return filepath.Join(m.DiskRoot, "disk0") }

// MinSystemReserveGB is the least free space kept for Debian and Docker
// when the system disk is in the pool.
const MinSystemReserveGB = 20

// systemReserve is the reserve in use: 50 GB until the user picks one.
func (st PoolState) systemReserve() int {
	if st.SystemReserveGB == 0 {
		return 50
	}
	return max(st.SystemReserveGB, MinSystemReserveGB)
}

func (m *Module) systemSize() int64 {
	root := m.SystemRoot
	if root == "" {
		root = "/"
	}
	if u := usage(root); u != nil {
		return int64(u.Size)
	}
	return 0
}

func (m *Module) stateFile() string { return filepath.Join(m.Dir, "storage.json") }

func (m *Module) loadPool() (PoolState, error) {
	st := PoolState{Settings: defaultSettings(), Members: []Member{}}
	b, err := os.ReadFile(m.stateFile())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("reading %s: %w", m.stateFile(), err)
	}
	if st.Members == nil {
		st.Members = []Member{}
	}
	if st.SyncedAt == nil && st.LastSync != nil && st.LastSync.OK { // saved by v0.5.3 or older
		st.SyncedAt = st.LastSync.Finished
	}
	return st, nil
}

func (m *Module) savePool(st PoolState) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	return writeAtomic(m.stateFile(), b, 0o600)
}

func (m *Module) memberPath(mb Member) string { return filepath.Join(m.DiskRoot, mb.Name()) }

// poolRoleOfTarget says which pool role a mountpoint belongs to, if any.
func (m *Module) poolRoleOfTarget(target string) string {
	if m.PoolPath != "" && target == m.PoolPath {
		return "the merged pool"
	}
	if m.ArrayPath != "" && target == m.ArrayPath {
		return "the array without the cache"
	}
	if target == m.cachePath() {
		return "cache"
	}
	if target == m.systemPath() {
		return "disk0"
	}
	st, err := m.loadPool()
	if err != nil {
		return ""
	}
	for _, mb := range st.Members {
		if m.memberPath(mb) == target {
			return mb.Name()
		}
	}
	return ""
}

// poolRoles maps filesystem UUID to pool member name, for the Disks tab.
func (m *Module) poolRoles() map[string]string {
	out := map[string]string{}
	if st, err := m.loadPool(); err == nil {
		for _, mb := range st.Members {
			out[mb.UUID] = mb.Name()
		}
		if st.Cache != nil && st.Cache.UUID != "" {
			out[st.Cache.UUID] = "cache"
		}
	}
	return out
}

// MemberStatus is a member as shown on the Pool tab.
type MemberStatus struct {
	Member
	Name    string  `json:"name"`   // disk1
	Path    string  `json:"path"`   // /mnt/disk1
	Device  string  `json:"device"` // sdb1, empty when missing
	Disk    string  `json:"disk"`   // sdb
	Model   string  `json:"model,omitempty"`
	Serial  string  `json:"serial,omitempty"`
	Missing bool    `json:"missing"` // no partition with this UUID
	Mounted bool    `json:"mounted"`
	Usage   *Usage  `json:"usage,omitempty"`
	Health  *Health `json:"health,omitempty"`
}

// Pool is GET /api/storage/pool.
type Pool struct {
	Path       string            `json:"path"`
	Mounted    bool              `json:"mounted"`
	Usage      *Usage            `json:"usage,omitempty"`
	Data       []MemberStatus    `json:"data"`
	Parity     []MemberStatus    `json:"parity"`
	Settings   PoolSettings      `json:"settings"`
	Policies   map[string]string `json:"policies"`
	Mergerfs   bool              `json:"mergerfs"`
	Snapraid   bool              `json:"snapraid"`
	Job        *ParityRun        `json:"job,omitempty"`
	LastSync   *ParityRun        `json:"lastSync,omitempty"`
	LastScrub  *ParityRun        `json:"lastScrub,omitempty"`
	ForceEmpty bool              `json:"forceEmpty,omitempty"`
	// Candidates are partitions that can be added: formatted, not on the
	// system disk, not in use, and mounted nowhere or under MountRoot.
	Candidates []Partition  `json:"candidates"`
	Cache      *CacheStatus `json:"cache,omitempty"`
	ArrayPath  string       `json:"arrayPath"`
	Rsync      bool         `json:"rsync"`
	LastMove   *ParityRun   `json:"lastMove,omitempty"`
	// SyncedAt is the point in time a rebuild would go back to.
	SyncedAt    *time.Time    `json:"syncedAt,omitempty"`
	Rebuild     *RebuildState `json:"rebuild,omitempty"`
	LastRebuild *ParityRun    `json:"lastRebuild,omitempty"`
	// System is the disk Debian runs from. It never joins the pool, but the
	// Pool tab shows it so it's clear where the OS, Docker and app data live.
	System *SystemDisk `json:"system,omitempty"`
	// Unformatted lists other disks with nothing usable on them yet, so the
	// UI can point at Format instead of saying "nothing to add".
	Unformatted []string `json:"unformatted"`
	// Busy lists other disks that are in use outside the pool (mounted
	// elsewhere, LVM, RAID), with the reason.
	Busy []string `json:"busy"`
}

// CacheStatus is the cache as shown on the Pool tab.
type CacheStatus struct {
	CacheDisk
	Path    string  `json:"path"`
	Device  string  `json:"device,omitempty"`
	Model   string  `json:"model,omitempty"`
	Missing bool    `json:"missing"`
	Mounted bool    `json:"mounted"`
	Usage   *Usage  `json:"usage,omitempty"`
	Health  *Health `json:"health,omitempty"`
}

// SystemDisk is the OS disk as shown on the Pool tab.
type SystemDisk struct {
	Name    string  `json:"name"`
	Model   string  `json:"model,omitempty"`
	Size    int64   `json:"size"`
	Usage   *Usage  `json:"usage,omitempty"` // of /
	AppData string  `json:"appData,omitempty"`
	Health  *Health `json:"health,omitempty"`
	// InPool is set when its free space is part of the pool (disk0).
	InPool    bool   `json:"inPool"`
	Path      string `json:"path"` // DiskRoot/disk0
	ReserveGB int    `json:"reserveGB"`
	// Space used by the big consumers, in bytes (-1 = unknown).
	Docker    int64 `json:"docker"`
	AppBytes  int64 `json:"appBytes"`
	PoolBytes int64 `json:"poolBytes"`
}

func (m *Module) mountedAt(target string) (fstype string, ok bool) {
	b, err := os.ReadFile(m.MountsFile)
	if err != nil {
		return "", false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 2 && unescapeMount(f[1]) == target {
			fstype, ok = f[2], true // the last mount on a path wins
		}
	}
	return fstype, ok
}

// GetPool returns the pool with live status.
func (m *Module) GetPool(ctx context.Context) (Pool, error) {
	// Read the job first: one that ends meanwhile then still shows as running,
	// instead of as gone without its result.
	job := m.currentJob()
	st, err := m.loadPool()
	if err != nil {
		return Pool{}, err
	}
	disks, err := m.lsblk(ctx)
	if err != nil {
		return Pool{}, err
	}
	p := Pool{Path: m.PoolPath, Settings: st.Settings, Policies: CreatePolicies, Mergerfs: m.has("mergerfs"), Snapraid: m.has("snapraid"),
		LastSync: st.LastSync, LastScrub: st.LastScrub, ForceEmpty: st.ForceEmpty, Data: []MemberStatus{}, Parity: []MemberStatus{}, Candidates: []Partition{}}
	if fs, ok := m.mountedAt(m.PoolPath); ok && fs == "fuse.mergerfs" {
		p.Mounted, p.Usage = true, usage(m.PoolPath)
	}
	p.Job = job
	p.SyncedAt, p.Rebuild, p.LastRebuild = st.SyncedAt, st.Rebuild, st.LastRebuild
	p.ArrayPath, p.Rsync, p.LastMove = m.ArrayPath, m.has("rsync"), st.LastMove
	if c := st.Cache; c != nil {
		cs := &CacheStatus{CacheDisk: *c, Path: m.cachePath(), Mounted: c.System}
		if !c.System {
			cs.Missing = true
			for _, d := range disks {
				for _, part := range d.Partitions {
					if part.UUID == c.UUID {
						cs.Missing, cs.Device, cs.Model = false, part.Name, d.Model
						cs.Mounted = slices.Contains(part.Mounts, cs.Path)
						if m.has("smartctl") {
							h := m.cachedHealth(ctx, d.Path)
							cs.Health = &h
						}
					}
				}
			}
		}
		if cs.Mounted {
			cs.Usage = usage(cs.Path)
		}
		p.Cache = cs
	}
	for _, mb := range st.Members {
		ms := MemberStatus{Member: mb, Name: mb.Name(), Path: m.memberPath(mb), Missing: true}
		for _, d := range disks {
			for _, part := range d.Partitions {
				if part.UUID == mb.UUID {
					ms.Missing, ms.Device, ms.Disk, ms.Model, ms.Serial = false, part.Name, d.Name, d.Model, d.Serial
					ms.Mounted = slices.Contains(part.Mounts, ms.Path)
					if ms.Mounted {
						ms.Usage = usage(ms.Path)
					}
					if m.has("smartctl") {
						h := m.cachedHealth(ctx, d.Path)
						ms.Health = &h
					}
				}
			}
		}
		if mb.Role == "parity" {
			p.Parity = append(p.Parity, ms)
		} else {
			p.Data = append(p.Data, ms)
		}
	}
	sort.Slice(p.Data, func(i, j int) bool { return p.Data[i].Index < p.Data[j].Index })
	sort.Slice(p.Parity, func(i, j int) bool { return p.Parity[i].Index < p.Parity[j].Index })
	members := m.poolRoles()
	p.Unformatted, p.Busy = []string{}, []string{}
	for _, d := range disks {
		if d.System {
			if p.System == nil {
				root := m.SystemRoot
				if root == "" {
					root = "/"
				}
				p.System = &SystemDisk{Name: d.Name, Model: d.Model, Size: d.Size, Usage: usage(root),
					InPool: st.UseSystem, Path: m.systemPath(), ReserveGB: st.systemReserve()}
				if m.AppData != nil {
					p.System.AppData = m.AppData()
				}
				p.System.Docker, p.System.AppBytes, p.System.PoolBytes = m.systemBreakdown(ctx, p.System.AppData, st.UseSystem)
				if m.has("smartctl") {
					h := m.cachedHealth(ctx, d.Path)
					p.System.Health = &h
				}
			}
			continue
		}
		inPool, usable := false, false
		for _, part := range d.Partitions {
			if _, in := members[part.UUID]; in {
				inPool = true
				continue
			}
			if m.candidateErr(part) == nil {
				usable = true
				p.Candidates = append(p.Candidates, part)
			}
		}
		switch {
		case inPool || usable:
		case d.Busy != "":
			p.Busy = append(p.Busy, d.Name+": "+d.Busy)
		default:
			p.Unformatted = append(p.Unformatted, d.Name)
		}
	}
	return p, nil
}

// candidateErr says why a partition can't join the pool.
func (m *Module) candidateErr(p Partition) error {
	switch {
	case p.Holder != "":
		return fmt.Errorf("%s is in use by %s", p.Name, p.Holder)
	case slices.Contains(noMount, p.FSType):
		return fmt.Errorf("%s has no mountable filesystem; format the disk first", p.Name)
	case !reUUID.MatchString(p.UUID):
		return fmt.Errorf("%s has no filesystem UUID", p.Name)
	case len(p.Mounts) > 1 || (len(p.Mounts) == 1 && !m.underRoot(p.Mounts[0])):
		return fmt.Errorf("%s is mounted at %s; unmount it first", p.Name, strings.Join(p.Mounts, ", "))
	}
	return nil
}

func nextIndex(st PoolState, role string) int {
	used := map[int]bool{}
	for _, mb := range st.members(role) {
		used[mb.Index] = true
	}
	if role == "data" {
		for _, i := range st.Retired {
			used[i] = true
		}
	}
	i := 1
	for used[i] {
		i++
	}
	return i
}

// AddDisk adds a formatted partition to the pool as a data or parity disk.
// A data disk keeps its files: they show up in the pool right away. A
// parity disk must be empty, because SnapRAID's parity file fills it.
func (m *Module) AddDisk(ctx context.Context, partition, role string) (Member, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if role != "data" && role != "parity" {
		return Member{}, errors.New("role must be data or parity")
	}
	if !reDevName.MatchString(partition) {
		return Member{}, fmt.Errorf("partition %q: %w", partition, ErrNotFound)
	}
	st, err := m.loadPool()
	if err != nil {
		return Member{}, err
	}
	if err := st.pendingErr(); err != nil {
		return Member{}, err
	}
	disks, err := m.lsblk(ctx)
	if err != nil {
		return Member{}, err
	}
	p, d, ok := findPartition(disks, partition)
	if !ok {
		return Member{}, fmt.Errorf("partition %q: %w", partition, ErrNotFound)
	}
	if d.System {
		return Member{}, errors.New("that partition is on the system disk; the pool only uses separate disks")
	}
	if err := m.candidateErr(p); err != nil {
		return Member{}, err
	}
	if slices.ContainsFunc(st.Members, func(mb Member) bool { return mb.UUID == p.UUID }) || st.Cache != nil && st.Cache.UUID == p.UUID {
		return Member{}, fmt.Errorf("%s is already in the pool", p.Name)
	}
	if role == "data" && !m.has("mergerfs") {
		return Member{}, errors.New("mergerfs isn't installed. Install it from the Pool tab, or: sudo apt install mergerfs")
	}
	parity, data := st.members("parity"), st.members("data")
	if role == "parity" {
		if len(parity) >= 2 {
			return Member{}, errors.New("the pool already has two parity disks, the most Procyon supports")
		}
		for _, dm := range data {
			if dm.Size > p.Size {
				return Member{}, fmt.Errorf("a parity disk must be at least as big as the biggest data disk (%s is bigger)", dm.Name())
			}
		}
		if st.UseSystem && m.systemSize() > p.Size {
			return Member{}, errors.New("a parity disk must be at least as big as the system disk while the system disk is in the pool")
		}
	} else {
		for _, pm := range parity {
			if p.Size > pm.Size {
				return Member{}, fmt.Errorf("%s is bigger than parity disk %s; use it as parity instead, or add a bigger parity disk first", p.Name, pm.Name())
			}
		}
	}

	mb := Member{UUID: p.UUID, Role: role, Index: nextIndex(st, role), Label: p.Label, Size: p.Size}
	target := m.memberPath(mb)
	if err := m.checkTarget(target); err != nil {
		return mb, err
	}
	// Move it from /mnt/disks/<name> to its pool folder.
	if len(p.Mounts) == 1 {
		old := p.Mounts[0]
		if _, err := m.run(ctx, "", "umount", old); err != nil {
			return mb, fmt.Errorf("unmounting %s: %w", old, err)
		}
		_ = m.setFstab(old, "")
		_ = os.Remove(old)
	}
	if _, err := m.mount(ctx, p.Name, "", false, target); err != nil {
		return mb, err
	}
	if role == "parity" {
		if entries, _ := os.ReadDir(target); slices.ContainsFunc(entries, func(e os.DirEntry) bool { return e.Name() != "lost+found" }) {
			_, _ = m.run(ctx, "", "umount", target)
			_ = os.Remove(target)
			return mb, fmt.Errorf("%s isn't empty. A parity disk must be empty: format it first", p.Name)
		}
	}
	if err := m.setFstab(target, p.UUID); err != nil {
		return mb, err
	}
	next := st
	next.Members = append(slices.Clone(st.Members), mb)
	if _, err := os.Stat(m.contentFile()); role == "parity" && err == nil {
		next.ForceFull = true
	}
	if err := m.savePool(next); err != nil {
		return mb, err
	}
	return mb, m.applyPool(ctx, next)
}

// RemoveDisk takes a disk out of the pool. Its files stay on it; it is
// unmounted from /mnt/diskN and can be mounted on its own from the Disks tab.
func (m *Module) RemoveDisk(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return err
	}
	i := slices.IndexFunc(st.Members, func(mb Member) bool { return mb.Name() == name })
	if i < 0 {
		return fmt.Errorf("pool disk %q: %w", name, ErrNotFound)
	}
	if m.currentJob() != nil {
		return errors.New("a parity job is running; wait for it to finish")
	}
	if st.Rebuild != nil && st.Rebuild.Disk != name {
		return st.pendingErr()
	}
	mb := st.Members[i]
	parity := st.members("parity")
	if mb.Role == "data" && st.Cache != nil && st.dataCount() == 1 {
		return errors.New("this is the last data disk behind the cache; remove the cache first")
	}
	if mb.Role == "parity" && parity[len(parity)-1].Index != mb.Index {
		return fmt.Errorf("remove %s first; SnapRAID parity levels go in order", parity[len(parity)-1].Name())
	}
	next := st
	next.Rebuild = nil // removing the disk being rebuilt gives up on it
	next.Members = slices.Delete(slices.Clone(st.Members), i, i+1)
	if mb.Role == "data" && len(parity) > 0 {
		next.Retired = append(slices.Clone(st.Retired), mb.Index)
		next.ForceEmpty = true
	}
	if mb.Role == "parity" && len(next.members("parity")) == 0 {
		next.LastSync, next.LastScrub, next.SyncedAt = nil, nil, nil
	}
	// Drop it from mergerfs first, so nothing writes to it any more.
	if err := m.applyPool(ctx, next); err != nil {
		return err
	}
	if err := m.savePool(next); err != nil {
		return err
	}
	target := m.memberPath(mb)
	if _, ok := m.mountedAt(target); ok {
		if _, err := m.run(ctx, "", "umount", target); err != nil {
			if strings.Contains(err.Error(), "busy") {
				return fmt.Errorf("%s left the pool, but %s is still in use, so it stays mounted. Stop what's using it and unmount it from the Mounts tab", name, target)
			}
			return err
		}
	}
	_ = m.setFstab(target, "")
	_ = os.Remove(target)
	return nil
}

// SetPoolSettings saves settings and applies the mergerfs ones live.
func (m *Module) SetPoolSettings(ctx context.Context, s PoolSettings) (PoolSettings, error) {
	if err := s.Validate(); err != nil {
		return s, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.loadPool()
	if err != nil {
		return s, err
	}
	st.Settings = s
	if err := m.savePool(st); err != nil {
		return s, err
	}
	return s, m.applyPool(ctx, st)
}

func (m *Module) branches(st PoolState) []string {
	out := m.arrayBranches(st)
	if st.Cache != nil && len(out) > 0 {
		// The cache goes first and the create policy becomes ff (first
		// found), so new files land on the cache until it reaches its floor.
		out = append([]string{fmt.Sprintf("%s=RW,%dG", m.cachePath(), m.cacheReserve(st))}, out...)
	}
	return out
}

// arrayBranches are the data branches without the cache (/mnt/user0). A disk
// being rebuilt stays out until it is complete.
func (m *Module) arrayBranches(st PoolState) []string {
	var out []string
	readOnly := st.Rebuild != nil && st.Rebuild.ReadOnly
	rebuilding := ""
	for _, mb := range st.members("data") {
		p := m.memberPath(mb)
		if st.Rebuild != nil && st.Rebuild.Disk == mb.Name() {
			rebuilding = p
			continue
		}
		if readOnly {
			p += "=RO"
		}
		out = append(out, p)
	}
	if st.UseSystem && readOnly {
		out = append(out, m.systemPath()+"=RO")
	} else if st.UseSystem {
		// Per-branch minfreespace keeps new files off the system disk
		// before Debian and Docker run short of room.
		out = append(out, fmt.Sprintf("%s=RW,%dG", m.systemPath(), st.systemReserve()))
	}
	if len(out) == 0 && rebuilding != "" {
		out = append(out, rebuilding+"=RO") // the only data disk: keep the pool mounted
	}
	return out
}

// mergerfsOptions are the mount options for the pool. They follow the
// mergerfs docs' advice for media servers and Docker: no page cache
// duplication, move a file to another disk when one fills up, and stable
// inode numbers.
func mergerfsOptions(policy string, minFreeGB int, fsname string) string {
	return strings.Join([]string{
		"defaults", "allow_other", "cache.files=off", "dropcacheonclose=true", "moveonenospc=true",
		"category.create=" + policy, fmt.Sprintf("minfreespace=%dG", minFreeGB),
		// Like nofail, this keeps the server booting without the pool. nofail
		// itself reaches mergerfs 2.33 (Debian 12, Ubuntu 24.04) as an
		// unknown option, and the mount fails.
		"fsname=" + fsname, "x-systemd.wanted-by=local-fs.target",
	}, ",")
}

func mergerfsLine(branches []string, target, policy string, minFreeGB int, fsname string) string {
	esc := make([]string, len(branches))
	for i, b := range branches {
		esc[i] = escapeFstab(b)
	}
	return fmt.Sprintf("%s %s fuse.mergerfs %s 0 0 %s", strings.Join(esc, ":"), escapeFstab(target), mergerfsOptions(policy, minFreeGB, fsname), fstabTag)
}

// applyPool brings fstab, the mergerfs mount and snapraid.conf in line
// with st.
func (m *Module) applyPool(ctx context.Context, st PoolState) error {
	policy := st.Settings.CreatePolicy
	array := m.arrayBranches(st)
	if st.Cache != nil && len(array) > 0 {
		policy = "ff"
	}
	if err := m.applyMergerfs(ctx, m.PoolPath, m.branches(st), policy, st.Settings.MinFreeGB, "procyon-pool"); err != nil {
		return err
	}
	// /mnt/user0 is the array without the cache: the mover writes there,
	// and it places files with the user's create policy.
	var user0 []string
	if st.Cache != nil {
		user0 = array
	}
	if m.ArrayPath != "" {
		if err := m.applyMergerfs(ctx, m.ArrayPath, user0, st.Settings.CreatePolicy, st.Settings.MinFreeGB, "procyon-array"); err != nil {
			return err
		}
	}
	return m.writeSnapraidConf(st)
}

// applyMergerfs makes the fstab line and the live mount at target match
// branches (none = unmounted).
func (m *Module) applyMergerfs(ctx context.Context, target string, branches []string, policy string, minFreeGB int, fsname string) error {
	fs, mounted := m.mountedAt(target)
	mounted = mounted && fs == "fuse.mergerfs"
	if len(branches) == 0 {
		if mounted {
			if _, err := m.run(ctx, "", "umount", target); err != nil {
				return fmt.Errorf("unmounting %s: %w", target, err)
			}
		}
		return m.setFstabLine(target, "")
	}
	if err := m.setFstabLine(target, mergerfsLine(branches, target, policy, minFreeGB, fsname)); err != nil {
		return err
	}
	if mounted {
		// mergerfs takes new branches and policies at runtime, so apps
		// using the pool keep running.
		ctl := filepath.Join(target, ".mergerfs")
		set := m.SetXattr
		if set == nil {
			set = setXattr
		}
		for _, kv := range [][2]string{
			{"user.mergerfs.branches", strings.Join(branches, ":")},
			{"user.mergerfs.category.create", policy},
			{"user.mergerfs.minfreespace", fmt.Sprintf("%dG", minFreeGB)},
		} {
			if err := set(ctl, kv[0], kv[1]); err != nil {
				return fmt.Errorf("updating the running pool at %s (%s): %w. Restarting the server applies it", target, kv[0], err)
			}
		}
		return nil
	}
	if err := m.checkTarget(target); err != nil {
		return err
	}
	if err := os.MkdirAll(target, 0o755); err != nil {
		return err
	}
	if _, err := m.run(ctx, "", "mount", target); err != nil {
		return fmt.Errorf("mounting %s: %w", target, err)
	}
	return nil
}

// SetSystemInPool adds the system disk's free space to the pool (or takes
// it out). Files written there stay in DiskRoot/disk0 on the system disk
// when it leaves.
func (m *Module) SetSystemInPool(ctx context.Context, on bool, reserveGB int) (PoolState, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if reserveGB < MinSystemReserveGB || reserveGB > 100000 {
		return PoolState{}, fmt.Errorf("keep at least %d GB free for the system", MinSystemReserveGB)
	}
	st, err := m.loadPool()
	if err != nil {
		return st, err
	}
	if err := st.pendingErr(); err != nil {
		return st, err
	}
	if on && st.Cache != nil && st.Cache.System {
		return st, errors.New("the system disk is the pool's cache; remove the cache first")
	}
	if !on && st.UseSystem && st.Cache != nil && len(st.members("data")) == 0 {
		return st, errors.New("the system disk is the last data disk behind the cache; remove the cache first")
	}
	if on && !m.has("mergerfs") {
		return st, errors.New("mergerfs isn't installed. Install it from the Pool tab, or: sudo apt install mergerfs")
	}
	if m.currentJob() != nil {
		return st, errors.New("a parity job is running; wait for it to finish")
	}
	next := st
	next.SystemReserveGB = reserveGB
	parity := st.members("parity")
	if on && !st.UseSystem {
		for _, pm := range parity {
			if m.systemSize() > pm.Size {
				return st, fmt.Errorf("the system disk is bigger than parity disk %s, so SnapRAID couldn't protect it", pm.Name())
			}
		}
		if _, mounted := m.mountedAt(m.systemPath()); mounted {
			return st, fmt.Errorf("something is mounted at %s", m.systemPath())
		}
		if err := os.MkdirAll(m.systemPath(), 0o755); err != nil {
			return st, err
		}
		next.Retired = slices.DeleteFunc(slices.Clone(st.Retired), func(i int) bool { return i == 0 })
	}
	if !on && st.UseSystem && len(parity) > 0 {
		next.Retired = append(slices.Clone(st.Retired), 0)
		next.ForceEmpty = true
	}
	next.UseSystem = on
	if err := m.applyPool(ctx, next); err != nil {
		return st, err
	}
	return next, m.savePool(next)
}
