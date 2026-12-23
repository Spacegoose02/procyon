package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

type part struct {
	name, fstype, uuid string
	size               int64
	mount              string
}

// lsblkJSON builds lsblk output: one disk per partition (sdb1 on sdb, ...)
// plus a system disk.
func lsblkJSON(parts ...part) []byte {
	devs := []map[string]any{{
		"name": "nvme0n1", "path": "/dev/nvme0n1", "type": "disk", "size": 500e9, "tran": "nvme", "mountpoints": []any{nil},
		"children": []map[string]any{{"name": "nvme0n1p1", "path": "/dev/nvme0n1p1", "type": "part", "size": 500e9, "fstype": "ext4", "uuid": "root", "mountpoints": []any{"/"}}},
	}}
	for _, p := range parts {
		var mounts []any = []any{nil}
		if p.mount != "" {
			mounts = []any{p.mount}
		}
		disk := strings.TrimRight(p.name, "0123456789")
		devs = append(devs, map[string]any{
			"name": disk, "path": "/dev/" + disk, "type": "disk", "size": p.size + 1e6, "rota": true, "tran": "sata", "serial": "S-" + disk, "mountpoints": []any{nil},
			"children": []map[string]any{{"name": p.name, "path": "/dev/" + p.name, "type": "part", "size": p.size, "fstype": p.fstype, "uuid": p.uuid, "mountpoints": mounts}},
		})
	}
	b, _ := json.Marshal(map[string]any{"blockdevices": devs})
	return b
}

// poolSystem fakes mount/umount by editing the mounts file.
type poolSystem struct {
	t       *testing.T
	m       *Module
	lsblk   []byte
	calls   []string
	fail    map[string]error
	outputs map[string]string
	xattrs  map[string]string
	mu      sync.Mutex
}

func (f *poolSystem) run(_ context.Context, _ string, name string, args ...string) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	cmd := strings.TrimSpace(name + " " + strings.Join(args, " "))
	if name == "lsblk" {
		return f.lsblk, nil
	}
	f.calls = append(f.calls, cmd)
	for prefix, err := range f.fail {
		if strings.HasPrefix(cmd, prefix) {
			return []byte(f.outputs[cmd]), err
		}
	}
	mounts, _ := os.ReadFile(f.m.MountsFile)
	switch {
	case name == "mount" && len(args) == 2:
		mounts = append(mounts, []byte(args[0]+" "+args[1]+" xfs rw 0 0\n")...)
	case name == "mount" && len(args) == 1:
		mounts = append(mounts, []byte("procyon-pool "+args[0]+" fuse.mergerfs rw 0 0\n")...)
	case name == "umount":
		f.lsblk = []byte(strings.ReplaceAll(string(f.lsblk), `"`+args[0]+`"`, "null"))
		var keep []string
		for _, l := range strings.Split(strings.TrimSpace(string(mounts)), "\n") {
			if fs := strings.Fields(l); len(fs) > 1 && fs[1] != args[0] {
				keep = append(keep, l)
			}
		}
		mounts = []byte(strings.Join(keep, "\n") + "\n")
	}
	os.WriteFile(f.m.MountsFile, mounts, 0o644)
	return []byte(f.outputs[cmd]), nil
}

func newPoolModule(t *testing.T, parts ...part) (*Module, *poolSystem) {
	dir := t.TempDir()
	m := &Module{
		MountRoot: filepath.Join(dir, "mnt/disks"), DiskRoot: filepath.Join(dir, "mnt"), PoolPath: filepath.Join(dir, "mnt/user"),
		Fstab: filepath.Join(dir, "fstab"), MountsFile: filepath.Join(dir, "mounts"), SnapraidConf: filepath.Join(dir, "snapraid.conf"),
		Dir: filepath.Join(dir, "state"), LookPath: func(s string) (string, error) { return s, nil }, Sleep: func(time.Duration) {},
	}
	os.WriteFile(m.MountsFile, []byte("/dev/nvme0n1p1 / ext4 rw 0 0\n"), 0o644)
	os.WriteFile(m.Fstab, []byte("UUID=root / ext4 defaults 0 1\n"), 0o644)
	f := &poolSystem{t: t, m: m, lsblk: lsblkJSON(parts...), fail: map[string]error{}, outputs: map[string]string{}, xattrs: map[string]string{}}
	m.Run = f.run
	m.SetXattr = func(path, name, value string) error {
		if !strings.HasSuffix(path, "/user/.mergerfs") {
			t.Errorf("xattr on %s", path)
		}
		f.xattrs[name] = value
		return nil
	}
	return m, f
}

const (
	tb16 = 16e12
	tb8  = 8e12
)

func TestPoolAddDisks(t *testing.T) {
	m, f := newPoolModule(t,
		part{"sdb1", "xfs", "uuid-b", tb8, ""},
		part{"sdc1", "xfs", "uuid-c", tb16, ""},
		part{"sdd1", "xfs", "uuid-d", tb16, ""},
		part{"sde1", "ext4", "uuid-e", tb8, ""},
	)
	ctx := context.Background()

	mb, err := m.AddDisk(ctx, "sdb1", "data")
	if err != nil {
		t.Fatal(err)
	}
	if mb.Name() != "disk1" {
		t.Errorf("first data disk = %s", mb.Name())
	}
	disk1 := filepath.Join(m.DiskRoot, "disk1")
	if !slices.Contains(f.calls, "mount /dev/sdb1 "+disk1) || !slices.Contains(f.calls, "mount "+m.PoolPath) {
		t.Fatalf("calls = %v", f.calls)
	}
	fstab, _ := os.ReadFile(m.Fstab)
	if !strings.Contains(string(fstab), "UUID=uuid-b "+disk1) ||
		!strings.Contains(string(fstab), disk1+" "+m.PoolPath+" fuse.mergerfs defaults,allow_other,cache.files=off,dropcacheonclose=true,moveonenospc=true,category.create=pfrd,minfreespace=20G,fsname=procyon-pool,x-systemd.wanted-by=local-fs.target 0 0 # procyon") {
		t.Fatalf("fstab:\n%s", fstab)
	}
	if _, err := os.Stat(m.SnapraidConf); err == nil {
		t.Error("snapraid.conf written without parity")
	}

	// A second data disk joins the running pool through xattrs.
	if _, err := m.AddDisk(ctx, "sdc1", "data"); err != nil {
		t.Fatal(err)
	}
	disk2 := filepath.Join(m.DiskRoot, "disk2")
	if f.xattrs["user.mergerfs.branches"] != disk1+":"+disk2 {
		t.Errorf("branches xattr = %q", f.xattrs["user.mergerfs.branches"])
	}
	fstab, _ = os.ReadFile(m.Fstab)
	if strings.Count(string(fstab), "fuse.mergerfs") != 1 || !strings.Contains(string(fstab), disk1+":"+disk2+" ") {
		t.Errorf("fstab:\n%s", fstab)
	}

	// Parity smaller than the biggest data disk is refused.
	if _, err := m.AddDisk(ctx, "sde1", "parity"); err == nil || !strings.Contains(err.Error(), "at least as big") {
		t.Errorf("small parity: %v", err)
	}
	if _, err := m.AddDisk(ctx, "sdd1", "parity"); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(m.SnapraidConf)
	for _, want := range []string{
		"parity " + filepath.Join(m.DiskRoot, "parity1", "snapraid.parity"),
		"content " + filepath.Join(m.Dir, "snapraid", "snapraid.content"),
		"content " + filepath.Join(disk1, ".snapraid.content"),
		"data d1 " + disk1 + "/",
		"data d2 " + disk2 + "/",
	} {
		if !strings.Contains(string(conf), want+"\n") {
			t.Errorf("snapraid.conf lacks %q:\n%s", want, conf)
		}
	}
	// A data disk bigger than parity is refused.
	m2, _ := newPoolModule(t, part{"sdb1", "xfs", "uuid-a", tb8, ""}, part{"sdc1", "xfs", "uuid-b", tb16, ""})
	if _, err := m2.AddDisk(ctx, "sdb1", "parity"); err != nil {
		t.Fatal(err)
	}
	if _, err := m2.AddDisk(ctx, "sdc1", "data"); err == nil || !strings.Contains(err.Error(), "bigger than parity") {
		t.Errorf("big data disk: %v", err)
	}
}

func TestPoolAddGuards(t *testing.T) {
	m, f := newPoolModule(t,
		part{"sdb1", "xfs", "uuid-b", tb8, ""},
		part{"sdc1", "LVM2_member", "pv", tb8, ""},
		part{"sdd1", "ext4", "uuid-d", tb8, "/srv/media"},
		part{"sdf1", "", "", tb8, ""},
	)
	ctx := context.Background()
	cases := []struct{ part, role, want string }{
		{"nvme0n1p1", "data", "system disk"},
		{"sdc1", "data", "format the disk first"},
		{"sdd1", "data", "unmount it first"},
		{"sdf1", "data", "format the disk first"},
		{"sdz1", "data", "not found"},
		{"sdb1", "cache", "role must be"},
	}
	for _, c := range cases {
		if _, err := m.AddDisk(ctx, c.part, c.role); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("add %s as %s: %v, want %q", c.part, c.role, err, c.want)
		}
	}
	m.LookPath = func(s string) (string, error) { return "", errors.New("missing") }
	if _, err := m.AddDisk(ctx, "sdb1", "data"); err == nil || !strings.Contains(err.Error(), "mergerfs isn't installed") {
		t.Errorf("no mergerfs: %v", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("refused adds ran commands: %v", f.calls)
	}
}

func TestPoolParityMustBeEmpty(t *testing.T) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-b", tb8, ""})
	parity1 := filepath.Join(m.DiskRoot, "parity1")
	orig := f.run
	m.Run = func(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
		out, err := orig(ctx, stdin, name, args...)
		if name == "mount" && len(args) == 2 && args[1] == parity1 {
			os.WriteFile(filepath.Join(parity1, "movie.mkv"), nil, 0o644)
		}
		return out, err
	}
	if _, err := m.AddDisk(context.Background(), "sdb1", "parity"); err == nil || !strings.Contains(err.Error(), "must be empty") {
		t.Fatalf("non-empty parity: %v", err)
	}
	if !slices.Contains(f.calls, "umount "+parity1) {
		t.Errorf("didn't unmount the refused parity disk: %v", f.calls)
	}
	if st, _ := m.loadPool(); len(st.Members) != 0 {
		t.Error("refused parity disk was saved")
	}
	if fs, _ := os.ReadFile(m.Fstab); strings.Contains(string(fs), "procyon") {
		t.Errorf("fstab changed:\n%s", fs)
	}
}

func TestPoolMovesFromMountRoot(t *testing.T) {
	m, f := newPoolModule(t)
	old := filepath.Join(m.MountRoot, "media")
	f.lsblk = lsblkJSON(part{"sdb1", "xfs", "uuid-b", tb8, old})
	os.MkdirAll(old, 0o755)
	os.WriteFile(m.Fstab, []byte("UUID=root / ext4 defaults 0 1\n"+fstabLine("uuid-b", old)+"\n"), 0o644)
	if _, err := m.AddDisk(context.Background(), "sdb1", "data"); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "umount "+old {
		t.Errorf("calls = %v", f.calls)
	}
	fs, _ := os.ReadFile(m.Fstab)
	if strings.Contains(string(fs), old) || !strings.Contains(string(fs), filepath.Join(m.DiskRoot, "disk1")) {
		t.Errorf("fstab:\n%s", fs)
	}
}

func TestPoolRemove(t *testing.T) {
	m, f := newPoolModule(t,
		part{"sdb1", "xfs", "uuid-b", tb8, ""},
		part{"sdc1", "xfs", "uuid-c", tb8, ""},
		part{"sdd1", "xfs", "uuid-d", tb16, ""},
		part{"sde1", "xfs", "uuid-e", tb16, ""},
	)
	ctx := context.Background()
	for _, a := range [][2]string{{"sdb1", "data"}, {"sdc1", "data"}, {"sdd1", "parity"}, {"sde1", "parity"}} {
		if _, err := m.AddDisk(ctx, a[0], a[1]); err != nil {
			t.Fatal(err)
		}
	}
	conf, _ := os.ReadFile(m.SnapraidConf)
	if !strings.Contains(string(conf), "2-parity "+filepath.Join(m.DiskRoot, "parity2", "snapraid.2-parity")) {
		t.Errorf("no 2-parity:\n%s", conf)
	}
	if err := m.RemoveDisk(ctx, "parity1"); err == nil || !strings.Contains(err.Error(), "remove parity2 first") {
		t.Errorf("out-of-order parity removal: %v", err)
	}
	// Pool disks can't be unmounted on their own.
	if err := m.Unmount(ctx, filepath.Join(m.DiskRoot, "disk1")); err == nil || !strings.Contains(err.Error(), "part of the pool") {
		t.Errorf("unmount pool disk: %v", err)
	}
	// Removing a data disk with parity retires its slot and forces -E.
	f.calls = nil
	if err := m.RemoveDisk(ctx, "disk1"); err != nil {
		t.Fatal(err)
	}
	disk1, disk2 := filepath.Join(m.DiskRoot, "disk1"), filepath.Join(m.DiskRoot, "disk2")
	if f.xattrs["user.mergerfs.branches"] != disk2 {
		t.Errorf("branches = %q", f.xattrs["user.mergerfs.branches"])
	}
	if !slices.Contains(f.calls, "umount "+disk1) {
		t.Errorf("calls = %v", f.calls)
	}
	st, _ := m.loadPool()
	if !st.ForceEmpty || !slices.Equal(st.Retired, []int{1}) {
		t.Errorf("state = %+v", st)
	}
	conf, _ = os.ReadFile(m.SnapraidConf)
	if !strings.Contains(string(conf), "data d1 "+filepath.Join(m.Dir, "snapraid", "empty", "d1")+"/") {
		t.Errorf("retired disk not pointed at an empty folder:\n%s", conf)
	}
	if fs, _ := os.ReadFile(m.Fstab); strings.Contains(string(fs), "UUID=uuid-b") {
		t.Errorf("fstab keeps disk1:\n%s", fs)
	}
	// The next data disk doesn't reuse d1.
	f.lsblk = lsblkJSON(part{"sdb1", "xfs", "uuid-b", tb8, ""}, part{"sdc1", "xfs", "uuid-c", tb8, disk2},
		part{"sdd1", "xfs", "uuid-d", tb16, ""}, part{"sde1", "xfs", "uuid-e", tb16, ""})
	mb, err := m.AddDisk(ctx, "sdb1", "data")
	if err != nil {
		t.Fatal(err)
	}
	if mb.Name() != "disk3" {
		t.Errorf("re-added disk = %s, want disk3", mb.Name())
	}
	// Removing every data disk unmounts the pool and drops its fstab line.
	m.RemoveDisk(ctx, "disk2")
	if err := m.RemoveDisk(ctx, "disk3"); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "umount "+m.PoolPath) {
		t.Errorf("pool not unmounted: %v", f.calls)
	}
	if fs, _ := os.ReadFile(m.Fstab); strings.Contains(string(fs), "mergerfs") {
		t.Errorf("fstab keeps the pool:\n%s", fs)
	}
}

func TestPoolSettings(t *testing.T) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-b", tb8, ""})
	ctx := context.Background()
	if _, err := m.AddDisk(ctx, "sdb1", "data"); err != nil {
		t.Fatal(err)
	}
	s := defaultSettings()
	s.CreatePolicy, s.MinFreeGB = "mfs", 50
	if _, err := m.SetPoolSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	if f.xattrs["user.mergerfs.category.create"] != "mfs" || f.xattrs["user.mergerfs.minfreespace"] != "50G" {
		t.Errorf("xattrs = %v", f.xattrs)
	}
	fs, _ := os.ReadFile(m.Fstab)
	if !strings.Contains(string(fs), "category.create=mfs,minfreespace=50G") {
		t.Errorf("fstab:\n%s", fs)
	}
	for _, bad := range []func(*PoolSettings){
		func(s *PoolSettings) { s.CreatePolicy = "rand; rm" },
		func(s *PoolSettings) { s.SyncHour = 24 },
		func(s *PoolSettings) { s.ScrubDay = 7 },
		func(s *PoolSettings) { s.ScrubPercent = 0 },
		func(s *PoolSettings) { s.MinFreeGB = -1 },
	} {
		s := defaultSettings()
		bad(&s)
		if _, err := m.SetPoolSettings(ctx, s); err == nil {
			t.Errorf("accepted %+v", s)
		}
	}
}

func TestForeignSnapraidConfKept(t *testing.T) {
	m, _ := newPoolModule(t, part{"sdb1", "xfs", "uuid-a", tb8, ""}, part{"sdc1", "xfs", "uuid-b", tb8, ""})
	os.WriteFile(m.SnapraidConf, []byte("parity /old/parity\n"), 0o644)
	ctx := context.Background()
	m.AddDisk(ctx, "sdb1", "data")
	if _, err := m.AddDisk(ctx, "sdc1", "parity"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(m.SnapraidConf + ".pre-procyon"); string(b) != "parity /old/parity\n" {
		t.Errorf("backup = %q", b)
	}
}

// parityPool is a pool with one data and one parity disk.
func parityPool(t *testing.T) (*Module, *poolSystem) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-a", tb8, ""}, part{"sdc1", "xfs", "uuid-b", tb8, ""})
	ctx := context.Background()
	if _, err := m.AddDisk(ctx, "sdb1", "data"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddDisk(ctx, "sdc1", "parity"); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return m, f
}

func TestScheduledSync(t *testing.T) {
	m, f := parityPool(t)
	ctx := context.Background()
	now := time.Date(2026, 12, 6, 3, 0, 0, 0, time.Local) // a Sunday, 03:00
	m.Now = func() time.Time { return now }
	f.outputs["snapraid diff"] = "   10 added\n   2 removed\n"
	f.fail["snapraid diff"] = errors.New("snapraid: exit status 2") // diff exits 2 when there are changes
	f.outputs["snapraid sync"] = "Saving state...\nEverything OK\n"

	if !m.scheduleTick(ctx) {
		t.Fatal("sync not started at 03:00")
	}
	waitJob(t, m)
	want := []string{"snapraid diff", "snapraid sync", "snapraid scrub -p 8 -o 10"}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls = %v, want %v", f.calls, want)
	}
	st, _ := m.loadPool()
	if st.LastSync == nil || !st.LastSync.OK || st.LastSync.Summary != "Everything OK" || st.LastScrub == nil || !st.LastScrub.OK {
		t.Errorf("runs = %+v / %+v", st.LastSync, st.LastScrub)
	}
	// Once a day.
	f.calls = nil
	if m.scheduleTick(ctx) || len(f.calls) != 0 {
		t.Errorf("second tick ran %v", f.calls)
	}
	// Not outside the sync hour.
	now = now.Add(26 * time.Hour)
	if m.scheduleTick(ctx) {
		t.Error("sync ran at 05:00")
	}
}

func TestScheduledSyncSkipsMassDelete(t *testing.T) {
	m, f := parityPool(t)
	m.Now = func() time.Time { return time.Date(2026, 12, 7, 3, 5, 0, 0, time.Local) }
	f.outputs["snapraid diff"] = "    0 added\n 4210 removed\n"
	f.fail["snapraid diff"] = errors.New("exit status 2")
	m.scheduleTick(context.Background())
	waitJob(t, m)
	if slices.Contains(f.calls, "snapraid sync") {
		t.Fatal("synced after 4210 deletions")
	}
	st, _ := m.loadPool()
	if st.LastSync == nil || !st.LastSync.Skipped || !strings.Contains(st.LastSync.Summary, "4210 files were deleted") {
		t.Errorf("last sync = %+v", st.LastSync)
	}
	// A manual sync still works, and doesn't check deletions.
	f.calls = nil
	if err := m.StartParity("sync"); err != nil {
		t.Fatal(err)
	}
	waitJob(t, m)
	if !slices.Equal(f.calls, []string{"snapraid sync"}) {
		t.Errorf("manual sync calls = %v", f.calls)
	}
}

func TestSyncForceEmpty(t *testing.T) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-a", tb8, ""}, part{"sdc1", "xfs", "uuid-b", tb8, ""}, part{"sdd1", "xfs", "uuid-c", tb8, ""})
	ctx := context.Background()
	m.AddDisk(ctx, "sdb1", "data")
	m.AddDisk(ctx, "sdc1", "data")
	m.AddDisk(ctx, "sdd1", "parity")
	if err := m.RemoveDisk(ctx, "disk2"); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	f.fail["snapraid sync -E"] = errors.New("snapraid: boom")
	if err := m.StartParity("sync"); err != nil {
		t.Fatal(err)
	}
	waitJob(t, m)
	st, _ := m.loadPool()
	if !slices.Equal(f.calls, []string{"snapraid sync -E"}) || !st.ForceEmpty || st.LastSync.OK {
		t.Fatalf("calls %v, state %+v", f.calls, st.LastSync)
	}
	delete(f.fail, "snapraid sync -E")
	m.StartParity("sync")
	waitJob(t, m)
	if st, _ = m.loadPool(); st.ForceEmpty || !st.LastSync.OK {
		t.Errorf("force-empty not cleared: %+v", st)
	}
}

func TestParityNeedsDisks(t *testing.T) {
	m, _ := newPoolModule(t, part{"sdb1", "xfs", "uuid-a", tb8, ""})
	if err := m.StartParity("sync"); err == nil || !strings.Contains(err.Error(), "parity disk") {
		t.Errorf("sync without parity: %v", err)
	}
	if err := m.StartParity("fix"); err == nil {
		t.Error("accepted kind fix")
	}
	m.AddDisk(context.Background(), "sdb1", "data")
	if m.scheduleTick(context.Background()) {
		t.Error("scheduled a sync without parity")
	}
}

func TestPoolStatus(t *testing.T) {
	m, f := parityPool(t)
	f.lsblk = lsblkJSON(part{"sdb1", "xfs", "uuid-a", tb8, filepath.Join(m.DiskRoot, "disk1")}, part{"sdx1", "xfs", "uuid-spare", tb8, ""},
		part{"sdy1", "", "", tb8, ""}, part{"sdz1", "ext4", "uuid-z", tb8, "/srv/media"})
	m.AppData = func() string { return "/srv/appdata" }
	p, err := m.GetPool(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !p.Mounted || len(p.Data) != 1 || len(p.Parity) != 1 {
		t.Fatalf("pool = %+v", p)
	}
	if d := p.Data[0]; d.Name != "disk1" || d.Device != "sdb1" || !d.Mounted || d.Missing {
		t.Errorf("disk1 = %+v", d)
	}
	if !p.Parity[0].Missing {
		t.Errorf("parity1 should be missing: %+v", p.Parity[0])
	}
	if len(p.Candidates) != 1 || p.Candidates[0].Name != "sdx1" {
		t.Errorf("candidates = %+v", p.Candidates)
	}
	if p.System == nil || p.System.Name != "nvme0n1" || p.System.AppData != "/srv/appdata" {
		t.Errorf("system disk = %+v", p.System)
	}
	if !slices.Equal(p.Unformatted, []string{"sdy"}) || len(p.Busy) != 1 || !strings.HasPrefix(p.Busy[0], "sdz: Mounted at /srv/media") {
		t.Errorf("unformatted = %v, busy = %v", p.Unformatted, p.Busy)
	}
	ov, _ := m.Disks(context.Background())
	for _, d := range ov.Disks {
		for _, pt := range d.Partitions {
			if pt.Name == "sdb1" && pt.Pool != "disk1" {
				t.Errorf("sdb1 pool = %q", pt.Pool)
			}
		}
	}
	if _, err := m.Mount(context.Background(), "sdb1", "x", false); err == nil {
		t.Error("mounted a pool disk elsewhere")
	}
}

func waitJob(t *testing.T, m *Module) {
	t.Helper()
	for i := 0; i < 200; i++ {
		if m.currentJob() == nil {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal(fmt.Sprint("job still running: ", m.currentJob()))
}

func TestSystemDiskInPool(t *testing.T) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-b", tb8, ""}, part{"sdc1", "xfs", "uuid-c", 1e9, ""})
	m.SystemRoot = t.TempDir()
	ctx := context.Background()
	if _, err := m.SetSystemInPool(ctx, true, 5); err == nil || !strings.Contains(err.Error(), "at least 20 GB") {
		t.Errorf("tiny reserve: %v", err)
	}
	// One-disk server: the pool is just the system disk folder.
	if _, err := m.SetSystemInPool(ctx, true, 50); err != nil {
		t.Fatal(err)
	}
	disk0 := filepath.Join(m.DiskRoot, "disk0")
	if fi, err := os.Stat(disk0); err != nil || !fi.IsDir() {
		t.Fatal("disk0 folder not created")
	}
	fs, _ := os.ReadFile(m.Fstab)
	if !strings.Contains(string(fs), disk0+"=RW,50G "+m.PoolPath+" fuse.mergerfs") || !slices.Contains(f.calls, "mount "+m.PoolPath) {
		t.Fatalf("fstab:\n%s\ncalls %v", fs, f.calls)
	}
	// A real disk joins alongside it.
	if _, err := m.AddDisk(ctx, "sdb1", "data"); err != nil {
		t.Fatal(err)
	}
	disk1 := filepath.Join(m.DiskRoot, "disk1")
	if f.xattrs["user.mergerfs.branches"] != disk1+":"+disk0+"=RW,50G" {
		t.Errorf("branches = %q", f.xattrs["user.mergerfs.branches"])
	}
	if m.poolRoleOfTarget(disk0) != "disk0" {
		t.Error("disk0 not recognised as a pool folder")
	}
	// Parity must cover the system disk too; a 1 GB disk can't.
	if _, err := m.AddDisk(ctx, "sdc1", "parity"); err == nil || !strings.Contains(err.Error(), "system disk") && !strings.Contains(err.Error(), "at least as big") {
		t.Errorf("tiny parity: %v", err)
	}
	// Leaving keeps the folder and its files.
	os.WriteFile(filepath.Join(disk0, "keep.txt"), []byte("x"), 0o644)
	if _, err := m.SetSystemInPool(ctx, false, 50); err != nil {
		t.Fatal(err)
	}
	if f.xattrs["user.mergerfs.branches"] != disk1 {
		t.Errorf("branches after leaving = %q", f.xattrs["user.mergerfs.branches"])
	}
	if _, err := os.Stat(filepath.Join(disk0, "keep.txt")); err != nil {
		t.Error("files in disk0 were removed")
	}
	p, err := m.GetPool(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.System == nil || p.System.InPool || p.System.ReserveGB != 50 || p.System.Path != disk0 {
		t.Errorf("system = %+v", p.System)
	}
}

func TestSystemDiskSnapraid(t *testing.T) {
	m, _ := newPoolModule(t, part{"sdb1", "xfs", "uuid-b", tb8, ""})
	m.SystemRoot = t.TempDir() // small: a temp folder's filesystem
	ctx := context.Background()
	if _, err := m.SetSystemInPool(ctx, true, 50); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddDisk(ctx, "sdb1", "parity"); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(m.SnapraidConf)
	if !strings.Contains(string(conf), "data d0 "+filepath.Join(m.DiskRoot, "disk0")+"/\n") {
		t.Fatalf("snapraid.conf:\n%s", conf)
	}
	if err := m.parityReady(); err != nil && !strings.Contains(err.Error(), "SnapRAID") {
		t.Errorf("parityReady: %v", err)
	}
	if _, err := m.SetSystemInPool(ctx, false, 50); err != nil {
		t.Fatal(err)
	}
	st, _ := m.loadPool()
	if !st.ForceEmpty || !slices.Equal(st.Retired, []int{0}) {
		t.Errorf("state after leaving with parity: %+v", st)
	}
	// Coming back un-retires d0.
	if _, err := m.SetSystemInPool(ctx, true, 50); err != nil {
		t.Fatal(err)
	}
	if st, _ = m.loadPool(); len(st.Retired) != 0 {
		t.Errorf("retired = %v", st.Retired)
	}
}
