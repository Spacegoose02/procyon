package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// cachePool is a pool with one data disk and ArrayPath set.
func cachePool(t *testing.T, parts ...part) (*Module, *poolSystem) {
	t.Helper()
	m, f := newPoolModule(t, append([]part{{"sdb1", "xfs", "uuid-b", tb8, ""}}, parts...)...)
	m.ArrayPath = filepath.Join(m.DiskRoot, "user0")
	m.SystemRoot = t.TempDir()
	m.SetXattr = func(path, name, value string) error {
		f.xattrs[strings.TrimSuffix(path, "/.mergerfs")+" "+name] = value
		return nil
	}
	if _, err := m.AddDisk(context.Background(), "sdb1", "data"); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	return m, f
}

func TestCacheDisk(t *testing.T) {
	m, f := cachePool(t, part{"sdc1", "xfs", "uuid-ssd", 1e12, ""})
	ctx := context.Background()
	c, err := m.SetCache(ctx, "sdc1")
	if err != nil {
		t.Fatal(err)
	}
	if c.UUID != "uuid-ssd" || c.System {
		t.Errorf("cache = %+v", c)
	}
	cache, disk1 := filepath.Join(m.DiskRoot, "cache"), filepath.Join(m.DiskRoot, "disk1")
	if !slices.Contains(f.calls, "mount /dev/sdc1 "+cache) || !slices.Contains(f.calls, "mount "+m.ArrayPath) {
		t.Fatalf("calls = %v", f.calls)
	}
	// The running pool gets the cache first and the ff policy.
	if got := f.xattrs[m.PoolPath+" user.mergerfs.branches"]; got != cache+"=RW,20G:"+disk1 {
		t.Errorf("pool branches = %q", got)
	}
	if got := f.xattrs[m.PoolPath+" user.mergerfs.category.create"]; got != "ff" {
		t.Errorf("pool policy = %q", got)
	}
	fs, _ := os.ReadFile(m.Fstab)
	for _, want := range []string{
		"UUID=uuid-ssd " + cache + " ",
		cache + "=RW,20G:" + disk1 + " " + m.PoolPath + " fuse.mergerfs defaults,allow_other,cache.files=off,dropcacheonclose=true,moveonenospc=true,category.create=ff,",
		disk1 + " " + m.ArrayPath + " fuse.mergerfs defaults,allow_other,cache.files=off,dropcacheonclose=true,moveonenospc=true,category.create=pfrd,minfreespace=20G,fsname=procyon-array,x-systemd.wanted-by=local-fs.target",
	} {
		if !strings.Contains(string(fs), want) {
			t.Errorf("fstab lacks %q:\n%s", want, fs)
		}
	}
	if _, err := m.SetCache(ctx, "sdc1"); err == nil || !strings.Contains(err.Error(), "already has a cache") {
		t.Errorf("second cache: %v", err)
	}
	if _, err := m.AddDisk(ctx, "sdc1", "data"); err == nil {
		t.Error("cache disk added as data")
	}
	if err := m.RemoveDisk(ctx, "disk1"); err == nil || !strings.Contains(err.Error(), "remove the cache first") {
		t.Errorf("removing the last data disk: %v", err)
	}
	if err := m.Unmount(ctx, cache); err == nil || !strings.Contains(err.Error(), "part of the pool") {
		t.Errorf("unmount cache: %v", err)
	}
	p, err := m.GetPool(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if p.Cache == nil || p.Cache.Device != "sdc1" || p.ArrayPath != m.ArrayPath || slices.ContainsFunc(p.Candidates, func(c Partition) bool { return c.Name == "sdc1" }) {
		t.Errorf("pool = %+v / %+v", p.Cache, p.Candidates)
	}

	// Removing needs an empty cache.
	os.MkdirAll(filepath.Join(cache, "movies"), 0o755)
	os.WriteFile(filepath.Join(cache, "movies", "a.mkv"), []byte("x"), 0o644)
	if err := m.RemoveCache(ctx); err == nil || !strings.Contains(err.Error(), "movies/a.mkv") {
		t.Fatalf("remove non-empty cache: %v", err)
	}
	os.Remove(filepath.Join(cache, "movies", "a.mkv"))
	f.calls = nil
	if err := m.RemoveCache(ctx); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "umount "+m.ArrayPath) || !slices.Contains(f.calls, "umount "+cache) {
		t.Errorf("calls = %v", f.calls)
	}
	if got := f.xattrs[m.PoolPath+" user.mergerfs.branches"]; got != disk1 {
		t.Errorf("branches after removal = %q", got)
	}
	fs, _ = os.ReadFile(m.Fstab)
	if strings.Contains(string(fs), "procyon-array") || strings.Contains(string(fs), "uuid-ssd") {
		t.Errorf("fstab:\n%s", fs)
	}
}

func TestCacheGuards(t *testing.T) {
	m, f := newPoolModule(t, part{"sdb1", "xfs", "uuid-b", tb8, ""})
	m.ArrayPath = filepath.Join(m.DiskRoot, "user0")
	ctx := context.Background()
	if _, err := m.SetCache(ctx, "sdb1"); err == nil || !strings.Contains(err.Error(), "add a data disk first") {
		t.Errorf("cache without data: %v", err)
	}
	m.SystemRoot = t.TempDir()
	m.SetSystemInPool(ctx, true, 50)
	if _, err := m.SetCache(ctx, "system"); err == nil || !strings.Contains(err.Error(), "already a data disk") {
		t.Errorf("system as both: %v", err)
	}
	if _, err := m.SetCache(ctx, "nvme0n1p1"); err == nil || !strings.Contains(err.Error(), "system disk") {
		t.Errorf("system partition: %v", err)
	}
	m.LookPath = func(s string) (string, error) {
		if s == "rsync" {
			return "", errors.New("missing")
		}
		return s, nil
	}
	if _, err := m.SetCache(ctx, "sdb1"); err == nil || !strings.Contains(err.Error(), "rsync") {
		t.Errorf("no rsync: %v", err)
	}
	_ = f
}

func TestSystemCache(t *testing.T) {
	m, f := cachePool(t)
	ctx := context.Background()
	if _, err := m.SetCache(ctx, "system"); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(m.DiskRoot, "cache")
	// The system disk keeps its reserve (50 GB default) even though the
	// cache reserve is 20 GB.
	if got := f.xattrs[m.PoolPath+" user.mergerfs.branches"]; !strings.HasPrefix(got, cache+"=RW,50G:") {
		t.Errorf("branches = %q", got)
	}
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "mount /dev/") }) {
		t.Errorf("mounted a device for the system cache: %v", f.calls)
	}
	if _, err := m.SetSystemInPool(ctx, true, 50); err == nil || !strings.Contains(err.Error(), "cache") {
		t.Errorf("system as both: %v", err)
	}
	if err := m.RemoveCache(ctx); err != nil {
		t.Fatal(err)
	}
	if slices.Contains(f.calls, "umount "+cache) {
		t.Error("unmounted the system cache folder")
	}
}

func TestMoverFiles(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	write := func(rel string, age time.Duration) {
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte("x"), 0o644)
		os.Chtimes(p, now.Add(-age), now.Add(-age))
	}
	write("movies/old.mkv", 48*time.Hour)
	write("movies/new.mkv", time.Hour)
	write("appdata/plex/db", 72*time.Hour)
	write("lost+found/x", 72*time.Hour)
	write(".snapraid.content", 72*time.Hour)
	write("top.txt", 72*time.Hour)
	got := moverFiles(dir, []string{"appdata"}, 24*time.Hour, now)
	if want := []string{"movies/old.mkv", "top.txt"}; !slices.Equal(got, want) {
		t.Errorf("moverFiles = %v, want %v", got, want)
	}
	if got := moverFiles(dir, nil, 0, now); len(got) != 4 {
		t.Errorf("no age, no keep = %v", got)
	}
}

func TestMoverRun(t *testing.T) {
	m, f := cachePool(t, part{"sdc1", "xfs", "uuid-ssd", 1e12, ""})
	ctx := context.Background()
	if _, err := m.SetCache(ctx, "sdc1"); err != nil {
		t.Fatal(err)
	}
	cache := filepath.Join(m.DiskRoot, "cache")
	os.MkdirAll(filepath.Join(cache, "tv"), 0o755)
	os.WriteFile(filepath.Join(cache, "tv", "ep1.mkv"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(cache, "appdata"), 0o755)
	os.WriteFile(filepath.Join(cache, "appdata", "db"), []byte("x"), 0o644)

	var stdin string
	orig := f.run
	m.Run = func(ctx context.Context, in, name string, args ...string) ([]byte, error) {
		if name == "rsync" {
			stdin = in
		}
		return orig(ctx, in, name, args...)
	}
	f.calls = nil
	if err := m.StartMover(); err != nil {
		t.Fatal(err)
	}
	waitJob(t, m)
	want := "rsync -aHAX --preallocate --remove-source-files --files-from=- " + cache + "/ " + m.ArrayPath + "/"
	if !slices.Contains(f.calls, want) || stdin != "tv/ep1.mkv\n" {
		t.Fatalf("calls %v, stdin %q", f.calls, stdin)
	}
	st, _ := m.loadPool()
	if st.LastMove == nil || !st.LastMove.OK || st.LastMove.Summary != "Moved 1 file to the array." {
		t.Errorf("last move = %+v", st.LastMove)
	}

	// Never writes into an unmounted /mnt/user0.
	os.WriteFile(m.MountsFile, []byte("/dev/nvme0n1p1 / ext4 rw 0 0\n"), 0o644)
	f.calls = nil
	m.StartMover()
	waitJob(t, m)
	if slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "rsync") }) {
		t.Fatal("rsync ran without /mnt/user0 mounted")
	}
	if st, _ = m.loadPool(); st.LastMove.OK || !strings.Contains(st.LastMove.Summary, "isn't mounted") {
		t.Errorf("last move = %+v", st.LastMove)
	}
}

func TestMoverSchedule(t *testing.T) {
	m, f := cachePool(t, part{"sdc1", "xfs", "uuid-ssd", 1e12, ""})
	ctx := context.Background()
	if _, err := m.SetCache(ctx, "sdc1"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 2, 0, 0, 0, time.Local)
	m.Now = func() time.Time { return now }
	f.calls = nil
	if !m.moverTick(ctx) {
		t.Fatal("mover not run at 02:00")
	}
	waitJob(t, m)
	if m.moverTick(ctx) {
		t.Error("mover ran twice in a day")
	}
	now = now.Add(time.Hour)
	if m.moverTick(ctx) {
		t.Error("mover ran at 03:00")
	}
	st, _ := m.loadPool()
	if st.LastMove == nil || st.LastMove.Summary != "Nothing to move." || !st.LastMove.Auto {
		t.Errorf("last move = %+v", st.LastMove)
	}
	// Threshold: an empty cache is under 50% full.
	s := st.Settings
	s.MoverThreshold = 50
	if _, err := m.SetPoolSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	now = now.Add(23 * time.Hour)
	m.moverTick(ctx)
	waitJob(t, m)
	if st, _ = m.loadPool(); !st.LastMove.Skipped {
		t.Errorf("threshold not applied: %+v", st.LastMove)
	}
}

func TestCacheSettingsValidate(t *testing.T) {
	for _, bad := range []func(*PoolSettings){
		func(s *PoolSettings) { s.MoverHour = 24 },
		func(s *PoolSettings) { s.MoverThreshold = 100 },
		func(s *PoolSettings) { s.CacheReserveGB = 0 },
		func(s *PoolSettings) { s.KeepOnCache = []string{"../etc"} },
		func(s *PoolSettings) { s.KeepOnCache = []string{"a/b"} },
	} {
		s := defaultSettings()
		bad(&s)
		if s.Validate() == nil {
			t.Errorf("accepted %+v", s)
		}
	}
	if err := defaultSettings().Validate(); err != nil {
		t.Error(err)
	}
}

// A mover whose hour comes during a long sync runs once the sync is done,
// and doesn't get in between the sync and its weekly scrub.
func TestMoverWaitsForSync(t *testing.T) {
	m, _ := cachePool(t, part{"sdc1", "xfs", "uuid-ssd", 1e12, ""})
	ctx := context.Background()
	if _, err := m.SetCache(ctx, "sdc1"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 12, 8, 2, 0, 0, 0, time.Local)
	m.Now = func() time.Time { return now }
	if !m.claimJob("sync", true) {
		t.Fatal("slot taken")
	}
	if m.moverTick(ctx) {
		t.Fatal("mover ran during a sync")
	}
	now = now.Add(9 * time.Hour) // the sync ends at 11:00, long past the mover's hour
	m.recordRunThen(ParityRun{Kind: "sync", OK: true, Started: now}, &ParityRun{Kind: "scrub"})
	if m.moverTick(ctx) {
		t.Fatal("mover ran between the sync and the scrub")
	}
	m.recordRun(ParityRun{Kind: "scrub", OK: true, Started: now})
	if !m.moverTick(ctx) {
		t.Fatal("the waiting mover didn't run")
	}
	waitJob(t, m)
	if m.moverTick(ctx) {
		t.Error("the mover ran twice")
	}

	// Turning the schedule off drops a waiting run.
	now = now.Add(15 * time.Hour) // 02:00 the next day
	m.claimJob("sync", true)
	m.moverTick(ctx)
	st, _ := m.loadPool()
	s := st.Settings
	s.MoverHour = -1
	if _, err := m.SetPoolSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	m.recordRun(ParityRun{Kind: "sync", OK: true, Started: now})
	m.moverTick(ctx)
	s.MoverHour = 2
	if _, err := m.SetPoolSettings(ctx, s); err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Hour)
	if m.moverTick(ctx) {
		t.Error("a dropped run still started")
	}
}

// Scheduled jobs run in the background, so the schedule and the disk health
// checks go on during a sync that takes days.
func TestScheduledSyncDoesNotBlock(t *testing.T) {
	m, _ := parityPool(t)
	m.Now = func() time.Time { return time.Date(2026, 12, 7, 3, 0, 0, 0, time.Local) }
	run, gate := m.Run, make(chan struct{})
	m.Run = func(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
		if name == "snapraid" {
			<-gate
		}
		return run(ctx, stdin, name, args...)
	}
	if !m.scheduleTick(context.Background()) {
		t.Fatal("sync not started")
	}
	if j := m.currentJob(); j == nil || j.Kind != "sync" || !j.Auto {
		t.Errorf("job = %+v", j)
	}
	if m.scheduleTick(context.Background()) {
		t.Error("a second sync started")
	}
	close(gate)
	waitJob(t, m)
}
