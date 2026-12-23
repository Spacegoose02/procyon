package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// rebuildPool is a pool with disk1, disk2 and parity1, synced once, whose
// disk2 has died. sde1 is a formatted replacement.
func rebuildPool(t *testing.T, more ...part) (*Module, *poolSystem) {
	t.Helper()
	base := []part{
		{"sdb1", "xfs", "uuid-b", tb8, ""},
		{"sdc1", "xfs", "uuid-c", tb8, ""},
		{"sdd1", "xfs", "uuid-d", tb16, ""},
	}
	m, f := newPoolModule(t, base...)
	ctx := context.Background()
	for _, a := range [][2]string{{"sdb1", "data"}, {"sdc1", "data"}, {"sdd1", "parity"}} {
		if _, err := m.AddDisk(ctx, a[0], a[1]); err != nil {
			t.Fatal(err)
		}
	}
	os.WriteFile(filepath.Join(m.Dir, "snapraid", "snapraid.content"), []byte("x"), 0o600)
	f.lsblk = lsblkJSON(append([]part{
		{"sdb1", "xfs", "uuid-b", tb8, filepath.Join(m.DiskRoot, "disk1")},
		{"sdd1", "xfs", "uuid-d", tb16, filepath.Join(m.DiskRoot, "parity1")},
		{"sde1", "xfs", "uuid-e", tb8, ""},
	}, more...)...)
	unmountFake(t, m, "disk2")
	f.calls = nil
	return m, f
}

// unmountFake drops a member's line from the mounts file, as after a reboot
// without the disk.
func unmountFake(t *testing.T, m *Module, name string) {
	t.Helper()
	b, _ := os.ReadFile(m.MountsFile)
	var keep []string
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if !strings.Contains(l, " "+filepath.Join(m.DiskRoot, name)+" ") {
			keep = append(keep, l)
		}
	}
	os.WriteFile(m.MountsFile, []byte(strings.Join(keep, "\n")+"\n"), 0o644)
}

func waitRebuild(t *testing.T, m *Module) PoolState {
	t.Helper()
	for i := 0; m.currentJob() != nil; i++ {
		if i > 500 {
			t.Fatal("the job never ended")
		}
		time.Sleep(10 * time.Millisecond)
	}
	st, err := m.loadPool()
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func TestRebuildDataDisk(t *testing.T) {
	m, f := rebuildPool(t)
	ctx := context.Background()
	disk1, disk2 := filepath.Join(m.DiskRoot, "disk1"), filepath.Join(m.DiskRoot, "disk2")
	// An app wrote into the empty mount folder while the disk was missing.
	os.MkdirAll(filepath.Join(disk2, "media"), 0o755)
	os.WriteFile(filepath.Join(disk2, "media", "new.mkv"), []byte("new"), 0o644)
	f.outputs["snapraid -d d2 fix"] = "Fixing...\n12%, 345 MB, 30 MB/s, 1:23 ETA\rrecovered media/a\nrecovered media\n100% completed\nEverything OK\n"

	branches := ""
	set := m.SetXattr
	m.SetXattr = func(p, n, v string) error {
		if n == "user.mergerfs.branches" {
			branches += v + "\n"
		}
		return set(p, n, v)
	}
	if err := m.StartRebuild(ctx, "disk2", "sde1", true); err != nil {
		t.Fatal(err)
	}
	st := waitRebuild(t, m)

	if st.Rebuild != nil || st.LastRebuild == nil || !st.LastRebuild.OK {
		t.Fatalf("state = %+v, last = %+v", st.Rebuild, st.LastRebuild)
	}
	if !strings.Contains(st.LastRebuild.Summary, "2 files and folders") {
		t.Errorf("summary = %q", st.LastRebuild.Summary)
	}
	// The slot stays disk2, now with the new filesystem.
	i, _ := m.memberIndex(st, "disk2")
	if st.Members[i].UUID != "uuid-e" {
		t.Errorf("member = %+v", st.Members[i])
	}
	fstab, _ := os.ReadFile(m.Fstab)
	if !strings.Contains(string(fstab), "UUID=uuid-e "+disk2) || strings.Contains(string(fstab), "uuid-c") {
		t.Errorf("fstab:\n%s", fstab)
	}
	// Out of the pool and read-only during the rebuild, normal afterwards.
	if branches != disk1+"=RO\n"+disk1+":"+disk2+"\n" {
		t.Errorf("branches over time:\n%s", branches)
	}
	if b, err := os.ReadFile(disk2 + ".before-rebuild/media/new.mkv"); err != nil || string(b) != "new" {
		t.Errorf("stray file: %q, %v", b, err)
	}
	if !strings.Contains(st.LastRebuild.Summary, disk2+".before-rebuild") {
		t.Errorf("summary doesn't say where stray files went: %q", st.LastRebuild.Summary)
	}
	if slices.Index(f.calls, "mount /dev/sde1 "+disk2) > slices.Index(f.calls, "snapraid -d d2 fix") {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestRebuildPartial(t *testing.T) {
	m, f := rebuildPool(t)
	ctx := context.Background()
	f.outputs["snapraid -d d2 fix"] = "recovered a\nunrecoverable b\n"
	f.fail["snapraid -d d2 fix"] = errors.New("snapraid: DANGER! Unrecoverable errors detected!")
	if err := m.StartRebuild(ctx, "disk2", "sde1", true); err != nil {
		t.Fatal(err)
	}
	st := waitRebuild(t, m)
	if st.Rebuild == nil || st.Rebuild.Last == nil || st.Rebuild.Last.Lost != 1 || !strings.Contains(st.Rebuild.Last.Output, "  b\n") {
		t.Fatalf("rebuild = %+v", st.Rebuild)
	}
	// Parity must survive until the user decides.
	for _, kind := range []string{"sync", "scrub"} {
		if err := m.StartParity(kind); err == nil || !strings.Contains(err.Error(), "being rebuilt") {
			t.Errorf("%s during a pending rebuild: %v", kind, err)
		}
	}
	m.Now = func() time.Time { return time.Date(2026, 1, 5, 3, 0, 0, 0, time.Local) }
	m.scheduleTick(ctx)
	waitRebuild(t, m)
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "snapraid sync") }) {
		t.Errorf("a scheduled sync ran: %v", f.calls)
	}
	if st, _ := m.loadPool(); st.LastSync == nil || !st.LastSync.Skipped {
		t.Errorf("last sync = %+v", st.LastSync)
	}
	if _, err := m.AddDisk(ctx, "sdz1", "data"); err == nil || !strings.Contains(err.Error(), "being rebuilt") {
		t.Errorf("add disk: %v", err)
	}
	if err := m.RemoveDisk(ctx, "disk1"); err == nil || !strings.Contains(err.Error(), "being rebuilt") {
		t.Errorf("remove another disk: %v", err)
	}

	// Trying again without errors finishes it.
	delete(f.fail, "snapraid -d d2 fix")
	f.outputs["snapraid -d d2 fix"] = "recovered b\n"
	f.lsblk = lsblkJSON(part{"sdb1", "xfs", "uuid-b", tb8, ""}, part{"sde1", "xfs", "uuid-e", tb8, filepath.Join(m.DiskRoot, "disk2")})
	n := len(f.calls)
	if err := m.ResumeRebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if st := waitRebuild(t, m); st.Rebuild != nil {
		t.Errorf("rebuild = %+v", st.Rebuild)
	}
	if slices.ContainsFunc(f.calls[n:], func(c string) bool { return strings.HasPrefix(c, "mount /dev") }) {
		t.Errorf("resume mounted again: %v", f.calls[n:])
	}
}

func TestRebuildAccept(t *testing.T) {
	m, f := rebuildPool(t)
	ctx := context.Background()
	f.fail["snapraid -d d2 fix"] = errors.New("snapraid: disk error")
	if err := m.StartRebuild(ctx, "disk2", "sde1", false); err != nil {
		t.Fatal(err)
	}
	waitRebuild(t, m)
	if err := m.AcceptRebuild(ctx); err == nil || !strings.Contains(err.Error(), "resume it first") {
		t.Errorf("accepting a rebuild that stopped early: %v", err)
	}
	f.outputs["snapraid -d d2 fix"] = "unrecoverable b\n"
	f.lsblk = lsblkJSON(part{"sde1", "xfs", "uuid-e", tb8, filepath.Join(m.DiskRoot, "disk2")})
	if err := m.ResumeRebuild(ctx); err != nil {
		t.Fatal(err)
	}
	waitRebuild(t, m)
	if err := m.AcceptRebuild(ctx); err != nil {
		t.Fatal(err)
	}
	if st, _ := m.loadPool(); st.Rebuild != nil {
		t.Error("still pending")
	}
	if got := f.xattrs["user.mergerfs.branches"]; got != filepath.Join(m.DiskRoot, "disk1")+":"+filepath.Join(m.DiskRoot, "disk2") {
		t.Errorf("branches = %q", got)
	}
}

func TestRebuildParity(t *testing.T) {
	m, f := rebuildPool(t)
	ctx := context.Background()
	disk1, disk2 := filepath.Join(m.DiskRoot, "disk1"), filepath.Join(m.DiskRoot, "disk2")
	f.lsblk = lsblkJSON(part{"sdb1", "xfs", "uuid-b", tb8, disk1}, part{"sdc1", "xfs", "uuid-c", tb8, disk2},
		part{"sde1", "xfs", "uuid-e", tb8 / 2, ""}, part{"sdf1", "xfs", "uuid-f", tb16, ""})
	unmountFake(t, m, "parity1")
	if err := m.StartRebuild(ctx, "parity1", "sdf1", true); err == nil || !strings.Contains(err.Error(), "disk2 isn't mounted") {
		t.Errorf("parity rebuild without disk2: %v", err)
	}
	b, _ := os.ReadFile(m.MountsFile)
	os.WriteFile(m.MountsFile, append(b, []byte("/dev/sdc1 "+disk2+" xfs rw 0 0\n")...), 0o644)
	if err := m.StartRebuild(ctx, "parity1", "sde1", true); err == nil || !strings.Contains(err.Error(), "at least as big") {
		t.Errorf("small parity: %v", err)
	}
	if err := m.StartRebuild(ctx, "parity1", "sdf1", true); err != nil {
		t.Fatal(err)
	}
	st := waitRebuild(t, m)
	if !slices.Contains(f.calls, "snapraid sync -F") || st.Rebuild != nil || st.LastSync == nil || !st.LastSync.OK || st.SyncedAt == nil {
		t.Errorf("calls = %v, state = %+v", f.calls, st)
	}
}

func TestRebuildGuards(t *testing.T) {
	m, f := rebuildPool(t,
		part{"sdf1", "xfs", "uuid-f", tb8 / 2, ""},
		part{"sdg1", "xfs", "uuid-g", tb16 * 2, ""},
		part{"sdh1", "", "", tb8, ""})
	ctx := context.Background()
	for _, c := range []struct{ disk, part, want string }{
		{"disk9", "sde1", "not found"},
		{"disk2", "sdz1", "not found"},
		{"disk2", "../sde1", "not found"},
		{"disk2", "nvme0n1p1", "system disk"},
		{"disk2", "sdb1", "is mounted at"},
		{"disk2", "sdf1", "smaller than disk2"},
		{"disk2", "sdg1", "bigger than parity"},
		{"disk2", "sdh1", "format the disk first"},
		{"disk1", "sde1", "disk2 isn't mounted either"},
	} {
		if err := m.StartRebuild(ctx, c.disk, c.part, true); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("rebuild %s on %s: %v, want %q", c.disk, c.part, err, c.want)
		}
	}
	// A sync with a disk missing would give up its parity.
	if err := m.StartParity("sync"); err == nil || !strings.Contains(err.Error(), "disk2 isn't mounted") {
		t.Errorf("sync without disk2: %v", err)
	}
	if len(f.calls) != 0 {
		t.Errorf("refused calls ran commands: %v", f.calls)
	}

	// A replacement with files on it is refused before anything changes.
	orig := f.run
	m.Run = func(ctx context.Context, in, name string, args ...string) ([]byte, error) {
		if name == "mount" && args[0] == "-o" {
			os.WriteFile(filepath.Join(args[3], "photo.jpg"), nil, 0o644)
			defer t.Cleanup(func() { os.RemoveAll(args[3]) })
		}
		return orig(ctx, in, name, args...)
	}
	before, _ := os.ReadFile(m.stateFile())
	if err := m.StartRebuild(ctx, "disk2", "sde1", true); err == nil || !strings.Contains(err.Error(), "isn't empty") {
		t.Errorf("non-empty replacement: %v", err)
	}
	if after, _ := os.ReadFile(m.stateFile()); string(after) != string(before) {
		t.Error("the pool changed")
	}
	if m.currentJob() != nil {
		t.Error("the job is still claimed")
	}
	os.Remove(filepath.Join(m.Dir, "snapraid", "snapraid.content"))
	if err := m.StartRebuild(ctx, "disk2", "sde1", true); err == nil || !strings.Contains(err.Error(), "never synced") {
		t.Errorf("never synced: %v", err)
	}
}

// A failing disk that is still in use can't be swapped; the pool goes back
// to how it was.
func TestRebuildBusyOldDisk(t *testing.T) {
	m, f := rebuildPool(t)
	disk2 := filepath.Join(m.DiskRoot, "disk2")
	b, _ := os.ReadFile(m.MountsFile)
	os.WriteFile(m.MountsFile, append(b, []byte("/dev/sdc1 "+disk2+" xfs rw 0 0\n")...), 0o644)
	f.lsblk = lsblkJSON(part{"sdc1", "xfs", "uuid-c", tb8, disk2}, part{"sde1", "xfs", "uuid-e", tb8, ""})
	f.fail["umount "+disk2] = errors.New("umount: target is busy")
	if err := m.StartRebuild(context.Background(), "disk2", "sde1", true); err == nil || !strings.Contains(err.Error(), "still in use") {
		t.Fatalf("busy: %v", err)
	}
	st, _ := m.loadPool()
	i, _ := m.memberIndex(st, "disk2")
	if st.Rebuild != nil || st.Members[i].UUID != "uuid-c" || m.currentJob() != nil {
		t.Errorf("state = %+v", st)
	}
	fstab, _ := os.ReadFile(m.Fstab)
	if !strings.Contains(string(fstab), "UUID=uuid-c "+disk2) || strings.Contains(string(fstab), "=RO") {
		t.Errorf("fstab:\n%s", fstab)
	}
	if got := f.xattrs["user.mergerfs.branches"]; got != filepath.Join(m.DiskRoot, "disk1")+":"+disk2 {
		t.Errorf("branches = %q", got)
	}
}

func TestFixLog(t *testing.T) {
	var got []string
	l := &fixLog{progress: func(p int, eta string) { got = append(got, eta) }}
	w := &lineWriter{fn: l.line}
	w.Write([]byte("Fixing...\n0%, 0 MB    \r42%, 1234 MB, 180 MB/s, 700 stripe/s, CPU 5%, 3:1"))
	w.Write([]byte("2 ETA\rrecovered a b\nunrecoverable c\nReading data from missing file 'x' at offset 0.\n"))
	if !slices.Equal(got, []string{"", "3:12"}) || l.recovered != 1 || l.lost != 1 || !slices.Equal(l.lines, []string{"Fixing..."}) {
		t.Errorf("progress %q, log %+v", got, l)
	}
}

func TestOwners(t *testing.T) {
	old, repl, other := t.TempDir(), t.TempDir(), t.TempDir()
	rec := filepath.Join(t.TempDir(), "owners", "d1.gz")
	os.MkdirAll(filepath.Join(old, "media"), 0o755)
	os.WriteFile(filepath.Join(old, "media", "a"), nil, 0o644)
	os.WriteFile(filepath.Join(old, "key"), nil, 0o600)
	os.Chmod(filepath.Join(old, "media"), 0o775|fs.ModeSetgid)
	if err := recordOwners(old, rec); err != nil {
		t.Fatal(err)
	}
	// What snapraid fix leaves: everything 0600.
	os.MkdirAll(filepath.Join(repl, "media"), 0o755)
	os.MkdirAll(filepath.Join(repl, "tv"), 0o755)
	os.MkdirAll(filepath.Join(other, "tv"), 0o775)
	os.Chmod(filepath.Join(other, "tv"), 0o770)
	for _, f := range []string{"media/a", "media/unrecorded", "key", "tv/b", "top"} {
		os.WriteFile(filepath.Join(repl, f), nil, 0o600)
	}
	rep, err := restoreOwners(repl, rec, []string{other})
	if err != nil {
		t.Fatal(err)
	}
	// ".", media, media/a and key; tv, tv/b and media/unrecorded; top.
	if rep != (OwnerReport{Restored: 4, Guessed: 3, Unknown: 1}) {
		t.Errorf("report = %+v", rep)
	}
	for f, want := range map[string]fs.FileMode{"media": 0o775 | fs.ModeSetgid, "media/a": 0o644, "key": 0o600, "tv": 0o770, "tv/b": 0o600, "media/unrecorded": 0o600} {
		fi, _ := os.Stat(filepath.Join(repl, f))
		if fi.Mode()&modeBits != want {
			t.Errorf("%s mode = %v, want %v", f, fi.Mode()&modeBits, want)
		}
	}
}

// SnapRAID refuses a plain sync after a parity disk joins a synced array.
func TestSecondParityForcesFullSync(t *testing.T) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-b", tb8, ""}, part{"sdc1", "xfs", "uuid-c", tb8, ""}, part{"sdd1", "xfs", "uuid-d", tb8, ""})
	ctx := context.Background()
	m.AddDisk(ctx, "sdb1", "data")
	m.AddDisk(ctx, "sdc1", "parity")
	if st, _ := m.loadPool(); st.ForceFull {
		t.Error("the first sync doesn't need -F")
	}
	os.WriteFile(m.contentFile(), []byte("x"), 0o600)
	if _, err := m.AddDisk(ctx, "sdd1", "parity"); err != nil {
		t.Fatal(err)
	}
	if err := m.StartParity("sync"); err != nil {
		t.Fatal(err)
	}
	if st := waitRebuild(t, m); st.ForceFull || !slices.Contains(f.calls, "snapraid sync -F") {
		t.Errorf("calls = %v, state = %+v", f.calls, st)
	}
}
