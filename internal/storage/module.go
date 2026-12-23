// Package storage is the Storage page: disks with S.M.A.R.T. health,
// formatting, and mounting data disks. See docs/STORAGE.md.
package storage

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned for an unknown disk, partition or mount.
var ErrNotFound = errors.New("not found")

// Runner runs a command and returns its stdout. A non-zero exit returns an
// error carrying stderr, along with whatever stdout was written. Tests
// replace it.
type Runner func(ctx context.Context, stdin string, name string, args ...string) ([]byte, error)

// ExecRunner runs commands with exec.Command and argument lists (never a shell).
func ExecRunner(ctx context.Context, stdin string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		if msg == "" {
			msg = err.Error()
		}
		return out.Bytes(), fmt.Errorf("%s: %s", name, msg)
	}
	return out.Bytes(), nil
}

// Module serves /api/storage/*. It implements server.Module.
//
// The exported methods (Disks, Smart, SelfTest, Format, Mounts, Mount,
// Unmount) are what the HTTP handlers and the assistant's tools call.
type Module struct {
	MountRoot  string // where data disks are mounted, /mnt/disks
	Fstab      string // /etc/fstab
	MountsFile string // /proc/self/mounts
	Run        Runner
	LookPath   func(string) (string, error)
	Sleep      func(time.Duration)

	// Pool (mergerfs + SnapRAID). See pool.go.
	Dir          string // Procyon state folder; the pool goes in Dir/storage.json
	DiskRoot     string // pool members mount at DiskRoot/disk1, DiskRoot/parity1 (/mnt)
	PoolPath     string // the merged pool, /mnt/user
	ArrayPath    string // the data disks without the cache, /mnt/user0
	SnapraidConf string // /etc/snapraid.conf
	Now          func() time.Time
	SetXattr     func(path, name, value string) error // tests replace it
	AppData      func() string                        // the app data folder, shown with the system disk
	SystemRoot   string                               // the system disk's root, "/"; tests point it elsewhere
	DockerRoot   string                               // /var/lib/docker
	Events       EventLog                             // disk health changes, parity and mover results
	smu          sync.Mutex
	breakdown    *cachedBreakdown

	mu  sync.Mutex // serializes format, mount, unmount and pool changes
	jmu sync.Mutex
	job *ParityRun // the running parity job, if any
	// due holds scheduled jobs whose hour came while another job was
	// running. They start as soon as it ends.
	due    map[string]bool
	cmu    sync.Mutex
	health map[string]cachedHealth
}

type cachedHealth struct {
	h  Health
	at time.Time
}

// New returns a Module with the real system paths.
func New(dir string) *Module {
	return &Module{MountRoot: "/mnt/disks", Fstab: "/etc/fstab", MountsFile: "/proc/self/mounts",
		Dir: dir, DiskRoot: "/mnt", PoolPath: "/mnt/user", ArrayPath: "/mnt/user0", SnapraidConf: "/etc/snapraid.conf",
		SystemRoot: "/", DockerRoot: "/var/lib/docker"}
}

func (m *Module) run(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
	if m.Run == nil {
		return ExecRunner(ctx, stdin, name, args...)
	}
	return m.Run(ctx, stdin, name, args...)
}

func (m *Module) has(bin string) bool {
	look := m.LookPath
	if look == nil {
		look = exec.LookPath
	}
	_, err := look(bin)
	return err == nil
}

func (m *Module) sleep(d time.Duration) {
	if m.Sleep != nil {
		m.Sleep(d)
		return
	}
	time.Sleep(d)
}

var reDevName = regexp.MustCompile(`^[a-z][a-z0-9]{1,31}$`)

func (m *Module) lsblk(ctx context.Context) ([]Disk, error) {
	out, err := m.run(ctx, "", "lsblk", lsblkArgs()...)
	if err != nil && strings.Contains(err.Error(), "MOUNTPOINTS") {
		out, err = m.run(ctx, "", "lsblk", lsblkArgsOld()...)
	}
	if err != nil {
		return nil, err
	}
	return ParseLsblk(out)
}

// Overview is GET /api/storage/disks.
type Overview struct {
	Disks     []Disk          `json:"disks"`
	MountRoot string          `json:"mountRoot"`
	Smartctl  bool            `json:"smartctl"`
	Tools     map[string]bool `json:"tools"` // mkfs.ext4, mkfs.xfs, ...
}

// Filesystems Procyon can format with, and the tool each needs.
var Filesystems = map[string]string{"ext4": "mkfs.ext4", "xfs": "mkfs.xfs", "btrfs": "mkfs.btrfs"}

// labelMax is the longest label each filesystem accepts.
var labelMax = map[string]int{"ext4": 16, "xfs": 12, "btrfs": 64}

// Disks lists disks with partitions, usage and S.M.A.R.T. summaries.
// Spun-down disks are not woken up.
func (m *Module) Disks(ctx context.Context) (Overview, error) {
	disks, err := m.lsblk(ctx)
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Disks: disks, MountRoot: m.MountRoot, Smartctl: m.has("smartctl"), Tools: map[string]bool{}}
	for _, bin := range Filesystems {
		ov.Tools[bin] = m.has(bin)
	}
	roles := m.poolRoles()
	for i := range disks {
		for j, p := range disks[i].Partitions {
			disks[i].Partitions[j].Pool = roles[p.UUID]
			if len(p.Mounts) > 0 && strings.HasPrefix(p.Mounts[0], "/") {
				disks[i].Partitions[j].Usage = usage(p.Mounts[0])
			}
		}
	}
	if ov.Smartctl {
		var wg sync.WaitGroup
		sem := make(chan struct{}, 4)
		for i := range disks {
			wg.Add(1)
			go func(d *Disk) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				h := m.cachedHealth(ctx, d.Path)
				d.Smart = &h
			}(&disks[i])
		}
		wg.Wait()
	}
	return ov, nil
}

func (m *Module) cachedHealth(ctx context.Context, path string) Health {
	m.cmu.Lock()
	c, ok := m.health[path]
	m.cmu.Unlock()
	if ok && time.Since(c.at) < time.Minute {
		return c.h
	}
	out, err := m.run(ctx, "", "smartctl", "-j", "-n", "standby", "-i", "-H", "-A", path)
	var h Health
	if len(out) == 0 {
		h = Health{Status: "unknown", Error: errString(err)}
	} else if r, perr := ParseSmart(out); perr != nil {
		h = Health{Status: "unknown", Error: perr.Error()}
	} else {
		h = r.Health
	}
	m.cmu.Lock()
	if m.health == nil {
		m.health = map[string]cachedHealth{}
	}
	m.health[path] = cachedHealth{h, time.Now()}
	m.cmu.Unlock()
	return h
}

func errString(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func (m *Module) disk(ctx context.Context, name string) (Disk, error) {
	if !reDevName.MatchString(name) {
		return Disk{}, fmt.Errorf("disk %q: %w", name, ErrNotFound)
	}
	disks, err := m.lsblk(ctx)
	if err != nil {
		return Disk{}, err
	}
	d, ok := findDisk(disks, name)
	if !ok {
		return Disk{}, fmt.Errorf("disk %q: %w", name, ErrNotFound)
	}
	return d, nil
}

// Smart returns the full S.M.A.R.T. report of a disk. This wakes the disk
// if it is spun down.
func (m *Module) Smart(ctx context.Context, name string) (SmartReport, error) {
	if !m.has("smartctl") {
		return SmartReport{}, errors.New("smartctl isn't installed. Install it with: sudo apt install smartmontools")
	}
	d, err := m.disk(ctx, name)
	if err != nil {
		return SmartReport{}, err
	}
	out, err := m.run(ctx, "", "smartctl", "-j", "-a", d.Path)
	if len(out) == 0 {
		return SmartReport{}, err
	}
	r, perr := ParseSmart(out)
	if perr != nil {
		return r, perr
	}
	m.cmu.Lock()
	if m.health == nil {
		m.health = map[string]cachedHealth{}
	}
	m.health[d.Path] = cachedHealth{r.Health, time.Now()}
	m.cmu.Unlock()
	return r, nil
}

// SelfTest starts a short or long S.M.A.R.T. self-test. The disk runs it in
// the background; reads and writes keep working.
func (m *Module) SelfTest(ctx context.Context, name, kind string) error {
	if kind != "short" && kind != "long" {
		return errors.New("test type must be short or long")
	}
	if !m.has("smartctl") {
		return errors.New("smartctl isn't installed. Install it with: sudo apt install smartmontools")
	}
	d, err := m.disk(ctx, name)
	if err != nil {
		return err
	}
	_, err = m.run(ctx, "", "smartctl", "-t", kind, d.Path)
	return err
}

// FormatRequest is the body of a format call.
type FormatRequest struct {
	Filesystem string `json:"filesystem"` // ext4, xfs, btrfs
	Label      string `json:"label"`
	// Confirm must be the disk's name (sdb), typed by the user.
	Confirm string `json:"confirm"`
	// Serial must match the disk's serial when it has one, so a disk that
	// was swapped or renamed since the page loaded isn't wiped by mistake.
	Serial string `json:"serial"`
	// Mount mounts the new filesystem at MountRoot/<label> and at boot.
	Mount bool `json:"mount"`
}

var reLabel = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// Format erases a disk and creates one partition with a new filesystem.
// The OS disk, mounted disks and LVM/RAID members are refused.
func (m *Module) Format(ctx context.Context, name string, req FormatRequest) (Partition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	bin, ok := Filesystems[req.Filesystem]
	if !ok {
		return Partition{}, errors.New("filesystem must be ext4, xfs or btrfs")
	}
	if !reLabel.MatchString(req.Label) || len(req.Label) > labelMax[req.Filesystem] {
		return Partition{}, fmt.Errorf("label must be 1-%d letters, digits, _ or -, starting with a letter or digit", labelMax[req.Filesystem])
	}
	d, err := m.disk(ctx, name)
	if err != nil {
		return Partition{}, err
	}
	if d.System {
		return Partition{}, errors.New("this is the system disk; Procyon never formats it")
	}
	if d.Busy != "" {
		return Partition{}, errors.New(d.Busy)
	}
	if req.Confirm != d.Name {
		return Partition{}, fmt.Errorf("type the disk name %q to confirm", d.Name)
	}
	if d.Serial != "" && req.Serial != d.Serial {
		return Partition{}, errors.New("the disk's serial number doesn't match; reload the page and check you picked the right disk")
	}
	for _, tool := range []string{"wipefs", "sfdisk", bin} {
		if !m.has(tool) {
			pkg := map[string]string{"mkfs.xfs": "xfsprogs", "mkfs.btrfs": "btrfs-progs", "mkfs.ext4": "e2fsprogs", "sfdisk": "fdisk", "wipefs": "util-linux"}[tool]
			return Partition{}, fmt.Errorf("%s isn't installed. Install it with: sudo apt install %s", tool, pkg)
		}
	}
	if req.Mount {
		if err := ValidMountName(req.Label); err != nil {
			return Partition{}, err
		}
		if err := m.checkTarget(filepath.Join(m.MountRoot, req.Label)); err != nil {
			return Partition{}, err
		}
	}

	// Old signatures go first, so nothing auto-assembles from leftovers.
	for _, p := range d.Partitions {
		if p.Name != d.Name {
			_, _ = m.run(ctx, "", "wipefs", "-a", p.Path)
		}
	}
	if _, err := m.run(ctx, "", "wipefs", "-a", d.Path); err != nil {
		return Partition{}, err
	}
	if _, err := m.run(ctx, "label: gpt\n,,L\n", "sfdisk", "--wipe", "always", "--wipe-partitions", "always", d.Path); err != nil {
		return Partition{}, err
	}
	var part Partition
	for try := 0; try < 10; try++ {
		_, _ = m.run(ctx, "", "udevadm", "settle")
		if nd, err := m.disk(ctx, name); err == nil {
			if i := slices.IndexFunc(nd.Partitions, func(p Partition) bool { return p.Name != nd.Name }); i >= 0 {
				part = nd.Partitions[i]
				break
			}
		}
		m.sleep(time.Second)
	}
	if part.Name == "" {
		return Partition{}, errors.New("the new partition didn't appear; check the disk and try again")
	}
	args := []string{"-L", req.Label, part.Path}
	switch req.Filesystem {
	case "ext4":
		// No reserved root blocks: this is a data disk.
		args = append([]string{"-F", "-m", "0"}, args...)
	default:
		args = append([]string{"-f"}, args...)
	}
	if _, err := m.run(ctx, "", bin, args...); err != nil {
		return part, err
	}
	m.forget(d.Path)
	part.FSType, part.Label = req.Filesystem, req.Label
	if req.Mount {
		_, _ = m.run(ctx, "", "udevadm", "settle")
		mounted, err := m.mount(ctx, part.Name, req.Label, true, "")
		if err != nil {
			return part, fmt.Errorf("formatted, but mounting failed: %w", err)
		}
		part = mounted
	}
	return part, nil
}

func (m *Module) forget(path string) {
	m.cmu.Lock()
	delete(m.health, path)
	m.cmu.Unlock()
}

// Mounts lists mounted filesystems (disks, pools and network shares).
func (m *Module) Mounts(ctx context.Context) ([]Mount, error) {
	b, err := os.ReadFile(m.MountsFile)
	if err != nil {
		return nil, err
	}
	mounts := ParseMounts(string(b))
	fstab, _ := os.ReadFile(m.Fstab)
	atBoot := FstabTargets(string(fstab))
	disks, _ := m.lsblk(ctx)
	for i := range mounts {
		mt := &mounts[i]
		mt.Usage = usage(mt.Target)
		mt.Managed = m.underRoot(mt.Target)
		mt.Pool = m.poolRoleOfTarget(mt.Target)
		mt.Unmountable = m.unmountable(mt.Target) && mt.Pool == ""
		mt.AtBoot = slices.Contains(atBoot, mt.Target)
		if strings.HasPrefix(mt.Source, "/dev/") {
			for _, d := range disks {
				for _, p := range d.Partitions {
					if p.Path == mt.Source || slices.Contains(p.Mounts, mt.Target) {
						mt.Device = p.Name
					}
				}
			}
		}
	}
	return mounts, nil
}

func (m *Module) underRoot(target string) bool {
	return strings.HasPrefix(target, strings.TrimRight(m.MountRoot, "/")+"/")
}

// unmountable says whether a mountpoint may be unmounted from Procyon.
func (m *Module) unmountable(target string) bool {
	if isSystemMount(target) {
		return false
	}
	return m.underRoot(target) || strings.HasPrefix(target, "/mnt/") || strings.HasPrefix(target, "/media/")
}

// checkTarget makes sure target is free: not mounted, and empty if it exists.
func (m *Module) checkTarget(target string) error {
	b, err := os.ReadFile(m.MountsFile)
	if err != nil {
		return err
	}
	for _, l := range strings.Split(string(b), "\n") {
		if f := strings.Fields(l); len(f) > 1 && unescapeMount(f[1]) == target {
			return fmt.Errorf("something is already mounted at %s", target)
		}
	}
	entries, err := os.ReadDir(target)
	if err == nil && len(entries) > 0 {
		return fmt.Errorf("%s already exists and isn't empty", target)
	}
	return nil
}

// noMount are partition types that hold no mountable filesystem.
var noMount = []string{"", "swap", "LVM2_member", "linux_raid_member", "crypto_LUKS", "zfs_member", "bcache", "ddf_raid_member", "isw_raid_member"}

// Mount mounts a partition at MountRoot/name. With atBoot, a line tagged
// "# procyon" is added to fstab (with nofail, so boot never hangs on it).
func (m *Module) Mount(ctx context.Context, device, name string, atBoot bool) (Partition, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.mount(ctx, device, name, atBoot, "")
}

// mount mounts device at MountRoot/name, or at target when it is set.
func (m *Module) mount(ctx context.Context, device, name string, atBoot bool, target string) (Partition, error) {
	if target == "" {
		if err := ValidMountName(name); err != nil {
			return Partition{}, err
		}
		target = filepath.Join(m.MountRoot, name)
	}
	if !reDevName.MatchString(device) {
		return Partition{}, fmt.Errorf("partition %q: %w", device, ErrNotFound)
	}
	disks, err := m.lsblk(ctx)
	if err != nil {
		return Partition{}, err
	}
	p, _, ok := findPartition(disks, device)
	if !ok {
		return Partition{}, fmt.Errorf("partition %q: %w", device, ErrNotFound)
	}
	if p.Holder != "" {
		return p, fmt.Errorf("%s is in use by %s", p.Name, p.Holder)
	}
	if len(p.Mounts) > 0 {
		return p, fmt.Errorf("%s is already mounted at %s", p.Name, strings.Join(p.Mounts, ", "))
	}
	if uuids := m.poolRoles(); uuids[p.UUID] != "" {
		return p, fmt.Errorf("%s is pool disk %s; manage it on the Pool tab", p.Name, uuids[p.UUID])
	}
	if slices.Contains(noMount, p.FSType) {
		if p.FSType == "" {
			return p, fmt.Errorf("%s has no filesystem; format the disk first", p.Name)
		}
		return p, fmt.Errorf("%s holds %s, which can't be mounted directly", p.Name, p.FSType)
	}
	if atBoot && !reUUID.MatchString(p.UUID) {
		return p, fmt.Errorf("%s has no filesystem UUID, so it can't be mounted at boot", p.Name)
	}
	if err := m.checkTarget(target); err != nil {
		return p, err
	}
	_, statErr := os.Stat(target)
	created := errors.Is(statErr, os.ErrNotExist)
	if err := os.MkdirAll(target, 0o755); err != nil {
		return p, err
	}
	if _, err := m.run(ctx, "", "mount", p.Path, target); err != nil {
		if created {
			_ = os.Remove(target)
		}
		return p, err
	}
	if atBoot {
		if err := m.setFstab(target, p.UUID); err != nil {
			return p, fmt.Errorf("mounted, but saving it for boot failed: %w", err)
		}
	}
	p.Mounts = []string{target}
	p.Usage = usage(target)
	return p, nil
}

func (m *Module) setFstab(target, uuid string) error {
	line := ""
	if uuid != "" {
		line = fstabLine(uuid, target)
	}
	return m.setFstabLine(target, line)
}

func (m *Module) setFstabLine(target, line string) error {
	b, err := os.ReadFile(m.Fstab)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	next := FstabSetLine(string(b), target, line)
	if next == string(b) {
		return nil
	}
	if len(b) > 0 {
		// One backup of the last version Procyon changed.
		_ = os.WriteFile(m.Fstab+".procyon-bak", b, 0o644)
	}
	if err := writeAtomic(m.Fstab, []byte(next), 0o644); err != nil {
		return err
	}
	_, _ = m.run(context.Background(), "", "systemctl", "daemon-reload")
	return nil
}

// Unmount unmounts a data disk under /mnt or /media and drops its Procyon
// fstab line. An empty mount folder under MountRoot is removed; files are
// never deleted.
func (m *Module) Unmount(ctx context.Context, target string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	target = filepath.Clean(target)
	mounts, err := m.Mounts(ctx)
	if err != nil {
		return err
	}
	if !slices.ContainsFunc(mounts, func(mt Mount) bool { return mt.Target == target }) {
		return fmt.Errorf("nothing is mounted at %s: %w", target, ErrNotFound)
	}
	if role := m.poolRoleOfTarget(target); role != "" {
		return fmt.Errorf("%s is part of the pool (%s); remove it from the pool on the Pool tab instead", target, role)
	}
	if !m.unmountable(target) {
		return fmt.Errorf("%s is part of the system; Procyon only unmounts disks under /mnt or /media", target)
	}
	if _, err := m.run(ctx, "", "umount", target); err != nil {
		if strings.Contains(err.Error(), "busy") {
			return fmt.Errorf("%s is in use. Stop the apps and shares using it, then try again", target)
		}
		return err
	}
	if err := m.setFstab(target, ""); err != nil {
		return fmt.Errorf("unmounted, but updating fstab failed: %w", err)
	}
	if m.underRoot(target) {
		_ = os.Remove(target) // only succeeds when empty
	}
	return nil
}
