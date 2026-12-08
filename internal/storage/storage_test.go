package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func read(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseLsblk(t *testing.T) {
	disks, err := ParseLsblk(read(t, "lsblk.json"))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, d := range disks {
		names = append(names, d.Name)
	}
	if want := []string{"sda", "sdb", "sdc", "sdd", "nvme0n1"}; !slices.Equal(names, want) {
		t.Fatalf("disks = %v, want %v (zram and rom skipped)", names, want)
	}
	by := map[string]Disk{}
	for _, d := range disks {
		by[d.Name] = d
	}
	sda := by["sda"]
	if sda.Kind != "hdd" || sda.Vendor != "ATA" || sda.Serial != "ZR7025DW" || sda.Size != 16000900661248 || sda.System || sda.Busy != "" {
		t.Errorf("sda = %+v", sda)
	}
	if len(sda.Partitions) != 1 || sda.Partitions[0].FSType != "xfs" || sda.Partitions[0].Label != "disk1" {
		t.Errorf("sda partitions = %+v", sda.Partitions)
	}
	if d := by["sdb"]; len(d.Partitions) != 0 || d.Busy != "" {
		t.Errorf("blank sdb = %+v", d)
	}
	if d := by["sdc"]; d.System || !strings.Contains(d.Busy, "/mnt/disks/media") {
		t.Errorf("mounted sdc = %+v", d)
	}
	if d := by["sdd"]; !strings.Contains(d.Busy, "vg0-data") || len(d.Partitions) != 1 || d.Partitions[0].FSType != "LVM2_member" {
		t.Errorf("whole-disk LVM sdd = %+v", d)
	}
	nv := by["nvme0n1"]
	if nv.Kind != "nvme" || !nv.System || !strings.Contains(nv.Busy, "system disk") {
		t.Errorf("nvme0n1 = %+v", nv)
	}
	if p := nv.Partitions[1]; !slices.Contains(p.Mounts, "/") || p.Holder != "debian--vg-root" {
		t.Errorf("root LV not attributed to its partition: %+v", p)
	}
}

func TestParseLsblkOld(t *testing.T) {
	disks, err := ParseLsblk(read(t, "lsblk-old.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(disks) != 1 || !disks[0].System || disks[0].Size != 1000204886016 || disks[0].Kind != "hdd" {
		t.Fatalf("old lsblk = %+v", disks)
	}
}

func TestParseSmart(t *testing.T) {
	cases := []struct {
		file, status string
		temp         int
		warnings     int
	}{
		{"smart-ata.json", "ok", 35, 0},
		{"smart-ata-bad.json", "warning", 41, 2},
		{"smart-nvme.json", "ok", 44, 0},
		{"smart-standby.json", "standby", 0, 0},
		{"smart-virtio.json", "unknown", 0, 0},
	}
	for _, c := range cases {
		r, err := ParseSmart(read(t, c.file))
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		if r.Status != c.status || r.Temp != c.temp || len(r.Warnings) != c.warnings {
			t.Errorf("%s: status=%s temp=%d warnings=%v", c.file, r.Status, r.Temp, r.Warnings)
		}
	}
	r, _ := ParseSmart(read(t, "smart-ata.json"))
	if r.PowerOnHours != 21034 || len(r.Attributes) != 4 || !r.Attributes[1].Watch || r.Attributes[1].Name != "Reallocated Sector Ct" ||
		len(r.SelfTests) != 1 || !r.SelfTests[0].Passed || r.TestRunning != "" {
		t.Errorf("ata report = %+v", r)
	}
	r, _ = ParseSmart(read(t, "smart-ata-bad.json"))
	if r.TestRunning == "" || r.Remaining != 90 {
		t.Errorf("running self-test not seen: %+v", r)
	}
	r, _ = ParseSmart(read(t, "smart-nvme.json"))
	if len(r.NVMe) == 0 || r.NVMe[3].Value != "23.06 TB" || r.PowerCycles != 312 {
		t.Errorf("nvme report = %+v", r.NVMe)
	}
	if _, err := ParseSmart([]byte("garbage")); err == nil {
		t.Error("garbage parsed")
	}
}

func TestParseSmartFailing(t *testing.T) {
	r, _ := ParseSmart([]byte(`{"smartctl":{"exit_status":8},"smart_status":{"passed":false}}`))
	if r.Status != "failing" {
		t.Errorf("status = %s", r.Status)
	}
	r, _ = ParseSmart([]byte(`{"smartctl":{"exit_status":0},"smart_status":{"passed":true},"nvme_smart_health_information_log":{"critical_warning":4,"available_spare":100,"available_spare_threshold":10}}`))
	if r.Status != "failing" {
		t.Errorf("nvme critical warning status = %s", r.Status)
	}
}

func TestParseMounts(t *testing.T) {
	ms := ParseMounts(string(read(t, "mounts.txt")))
	var targets []string
	for _, m := range ms {
		targets = append(targets, m.Target)
	}
	want := []string{"/", "/boot/efi", "/mnt/disks/media", "/media/usb stick", "/mnt/nas"}
	if !slices.Equal(targets, want) {
		t.Fatalf("targets = %q, want %q", targets, want)
	}
	if !ms[0].System || !ms[1].System || ms[2].System || !ms[3].ReadOnly {
		t.Errorf("flags wrong: %+v", ms)
	}
}

func TestFstab(t *testing.T) {
	orig := "# /etc/fstab\nUUID=r / ext4 errors=remount-ro 0 1\n"
	a := FstabSet(orig, "/mnt/disks/media", "aaaa-bbbb")
	if !strings.HasPrefix(a, orig) || !strings.Contains(a, "UUID=aaaa-bbbb /mnt/disks/media auto defaults,nofail") || !strings.HasSuffix(a, "# procyon\n") {
		t.Fatalf("add:\n%s", a)
	}
	b := FstabSet(a, "/mnt/disks/media", "cccc")
	if strings.Contains(b, "aaaa") || strings.Count(b, "# procyon") != 1 {
		t.Fatalf("replace:\n%s", b)
	}
	c := FstabSet(FstabSet(b, "/mnt/disks/my disk", "dddd"), "/mnt/disks/media", "")
	if !slices.Equal(FstabTargets(c), []string{"/mnt/disks/my disk"}) || !strings.Contains(c, `/mnt/disks/my\040disk`) {
		t.Fatalf("remove:\n%s", c)
	}
	// A hand-written line for the same folder isn't Procyon's to remove.
	hand := orig + "UUID=z /mnt/disks/media ext4 defaults 0 2\n"
	if FstabSet(hand, "/mnt/disks/media", "") != hand {
		t.Error("removed a line Procyon doesn't own")
	}
}

// fakeSystem records commands and answers lsblk from a fixture.
type fakeSystem struct {
	lsblk  []byte
	calls  []string
	stdin  []string
	failOn string
	after  func(cmd string) // lets a test change lsblk after a command runs
}

func (f *fakeSystem) run(_ context.Context, stdin, name string, args ...string) ([]byte, error) {
	cmd := strings.TrimSpace(name + " " + strings.Join(args, " "))
	if name == "lsblk" {
		return f.lsblk, nil
	}
	f.calls = append(f.calls, cmd)
	f.stdin = append(f.stdin, stdin)
	if f.failOn != "" && strings.HasPrefix(cmd, f.failOn) {
		return nil, errors.New(name + ": boom")
	}
	if f.after != nil {
		f.after(cmd)
	}
	return nil, nil
}

func newTestModule(t *testing.T, f *fakeSystem) *Module {
	t.Helper()
	dir := t.TempDir()
	mounts := filepath.Join(dir, "mounts")
	if err := os.WriteFile(mounts, read(t, "mounts.txt"), 0o644); err != nil {
		t.Fatal(err)
	}
	fstab := filepath.Join(dir, "fstab")
	if err := os.WriteFile(fstab, []byte("UUID=r / ext4 defaults 0 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	return &Module{
		MountRoot: filepath.Join(dir, "disks"), Fstab: fstab, MountsFile: mounts,
		Run: f.run, LookPath: func(s string) (string, error) { return "/usr/sbin/" + s, nil },
		Sleep: func(time.Duration) {},
	}
}

func TestFormatGuards(t *testing.T) {
	f := &fakeSystem{lsblk: read(t, "lsblk.json")}
	m := newTestModule(t, f)
	ctx := context.Background()
	ok := FormatRequest{Filesystem: "xfs", Label: "disk2", Confirm: "sdb", Serial: "71A0A063FVNG"}
	cases := []struct {
		disk string
		mod  func(*FormatRequest)
		want string
	}{
		{"nvme0n1", func(r *FormatRequest) { r.Confirm, r.Serial = "nvme0n1", "S4EVNX0N" }, "system disk"},
		{"sdc", func(r *FormatRequest) { r.Confirm, r.Serial = "sdc", "WD-WCC7K1" }, "Unmount it first"},
		{"sdd", func(r *FormatRequest) { r.Confirm, r.Serial = "sdd", "OLD1" }, "In use by"},
		{"sdb", func(r *FormatRequest) { r.Confirm = "sda" }, "type the disk name"},
		{"sdb", func(r *FormatRequest) { r.Serial = "ZR7025DW" }, "serial number doesn't match"},
		{"sdb", func(r *FormatRequest) { r.Filesystem = "ntfs" }, "filesystem must be"},
		{"sdb", func(r *FormatRequest) { r.Label = "far-too-long-for-xfs" }, "label must be 1-12"},
		{"sdb", func(r *FormatRequest) { r.Label = "-x" }, "label must be"},
		{"../sda", func(r *FormatRequest) {}, "not found"},
		{"sdz", func(r *FormatRequest) {}, "not found"},
	}
	for _, c := range cases {
		req := ok
		c.mod(&req)
		_, err := m.Format(ctx, c.disk, req)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("format %s %+v: err = %v, want %q", c.disk, req, err, c.want)
		}
	}
	if len(f.calls) != 0 {
		t.Fatalf("a refused format ran commands: %v", f.calls)
	}
	m.LookPath = func(s string) (string, error) {
		if s == "mkfs.xfs" {
			return "", errors.New("missing")
		}
		return s, nil
	}
	if _, err := m.Format(ctx, "sdb", ok); err == nil || !strings.Contains(err.Error(), "apt install xfsprogs") {
		t.Errorf("missing mkfs.xfs: %v", err)
	}
}

// withPartition is lsblk output after sfdisk made sdb1 on the blank sdb.
func withPartition(t *testing.T, base []byte, uuid string) []byte {
	var v map[string][]map[string]any
	if err := json.Unmarshal(base, &v); err != nil {
		t.Fatal(err)
	}
	for _, d := range v["blockdevices"] {
		if d["name"] == "sdb" {
			d["children"] = []map[string]any{{"name": "sdb1", "path": "/dev/sdb1", "type": "part", "size": 8001562173440, "fstype": "xfs", "label": "disk2", "uuid": uuid, "mountpoints": []any{nil}}}
		}
	}
	b, _ := json.Marshal(v)
	return b
}

func TestFormatAndMount(t *testing.T) {
	base := read(t, "lsblk.json")
	f := &fakeSystem{lsblk: base}
	f.after = func(cmd string) {
		if strings.HasPrefix(cmd, "sfdisk") {
			f.lsblk = withPartition(t, base, "1111-2222")
		}
	}
	m := newTestModule(t, f)
	p, err := m.Format(context.Background(), "sdb", FormatRequest{Filesystem: "xfs", Label: "disk2", Confirm: "sdb", Serial: "71A0A063FVNG", Mount: true})
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(m.MountRoot, "disk2")
	want := []string{
		"wipefs -a /dev/sdb",
		"sfdisk --wipe always --wipe-partitions always /dev/sdb",
		"udevadm settle",
		"mkfs.xfs -f -L disk2 /dev/sdb1",
		"udevadm settle",
		"mount /dev/sdb1 " + target,
		"systemctl daemon-reload",
	}
	if !slices.Equal(f.calls, want) {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(f.calls, "\n"), strings.Join(want, "\n"))
	}
	if f.stdin[1] != "label: gpt\n,,L\n" {
		t.Errorf("sfdisk script = %q", f.stdin[1])
	}
	if p.Name != "sdb1" || !slices.Equal(p.Mounts, []string{target}) {
		t.Errorf("partition = %+v", p)
	}
	fs, _ := os.ReadFile(m.Fstab)
	if !strings.HasPrefix(string(fs), "UUID=r / ext4 defaults 0 1\n") || !slices.Equal(FstabTargets(string(fs)), []string{target}) {
		t.Errorf("fstab:\n%s", fs)
	}
	if _, err := os.Stat(m.Fstab + ".procyon-bak"); err != nil {
		t.Error("no fstab backup")
	}
}

func TestFormatExt4(t *testing.T) {
	base := read(t, "lsblk.json")
	f := &fakeSystem{lsblk: base}
	f.after = func(cmd string) {
		if strings.HasPrefix(cmd, "sfdisk") {
			f.lsblk = withPartition(t, base, "u")
		}
	}
	m := newTestModule(t, f)
	if _, err := m.Format(context.Background(), "sdb", FormatRequest{Filesystem: "ext4", Label: "data", Confirm: "sdb", Serial: "71A0A063FVNG"}); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(f.calls, "mkfs.ext4 -F -m 0 -L data /dev/sdb1") || slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, "mount") }) {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestMount(t *testing.T) {
	f := &fakeSystem{lsblk: read(t, "lsblk.json")}
	m := newTestModule(t, f)
	ctx := context.Background()
	bad := []struct{ dev, name, want string }{
		{"sdc1", "x", "already mounted"},
		{"nvme0n1p2", "x", "in use by"},
		{"sdd", "x", "can't be mounted directly"},
		{"sda1", "../etc", "mount name"},
		{"sda1", "", "mount name"},
		{"sdq1", "x", "not found"},
	}
	for _, c := range bad {
		if _, err := m.Mount(ctx, c.dev, c.name, false); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("mount %s %s: %v, want %q", c.dev, c.name, err, c.want)
		}
	}
	// A non-empty folder is never mounted over.
	full := filepath.Join(m.MountRoot, "full")
	os.MkdirAll(full, 0o755)
	os.WriteFile(filepath.Join(full, "f"), nil, 0o644)
	if _, err := m.Mount(ctx, "sda1", "full", false); err == nil || !strings.Contains(err.Error(), "isn't empty") {
		t.Errorf("mount over non-empty: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("refused mounts ran commands: %v", f.calls)
	}
	// Failed mount removes the folder it created.
	f.failOn = "mount"
	if _, err := m.Mount(ctx, "sda1", "disk1", true); err == nil {
		t.Fatal("expected mount failure")
	}
	if _, err := os.Stat(filepath.Join(m.MountRoot, "disk1")); !os.IsNotExist(err) {
		t.Error("left an empty folder after a failed mount")
	}
	fs, _ := os.ReadFile(m.Fstab)
	if strings.Contains(string(fs), "procyon") {
		t.Error("fstab changed after a failed mount")
	}
	f.failOn = ""
	if _, err := m.Mount(ctx, "sda1", "disk1", false); err != nil {
		t.Fatal(err)
	}
	fs, _ = os.ReadFile(m.Fstab)
	if strings.Contains(string(fs), "procyon") {
		t.Error("fstab changed without atBoot")
	}
}

func TestUnmount(t *testing.T) {
	f := &fakeSystem{lsblk: read(t, "lsblk.json")}
	m := newTestModule(t, f)
	ctx := context.Background()
	target := filepath.Join(m.MountRoot, "media")
	os.MkdirAll(target, 0o755)
	os.WriteFile(m.MountsFile, []byte("/dev/mapper/root / ext4 rw 0 0\n/dev/nvme0n1p1 /boot/efi vfat rw 0 0\n/dev/sdc1 "+target+" ext4 rw 0 0\n/dev/sde1 /media/usb exfat rw 0 0\n"), 0o644)
	os.WriteFile(m.Fstab, []byte("UUID=r / ext4 defaults 0 1\n"+fstabLine("aaaa-bbbb", target)+"\n"), 0o644)

	for _, tg := range []string{"/", "/boot/efi"} {
		if err := m.Unmount(ctx, tg); err == nil || !strings.Contains(err.Error(), "part of the system") {
			t.Errorf("unmount %s: %v", tg, err)
		}
	}
	if err := m.Unmount(ctx, "/mnt/nothing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unmount of nothing: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("refused unmounts ran commands: %v", f.calls)
	}
	f.failOn = "umount"
	f.after = nil
	m.Run = func(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
		if name == "umount" {
			return nil, errors.New("umount: target is busy.")
		}
		return f.run(ctx, stdin, name, args...)
	}
	if err := m.Unmount(ctx, target); err == nil || !strings.Contains(err.Error(), "in use") {
		t.Errorf("busy unmount: %v", err)
	}
	m.Run = f.run
	f.failOn = ""
	if err := m.Unmount(ctx, target+"/"); err != nil {
		t.Fatal(err)
	}
	if fs, _ := os.ReadFile(m.Fstab); string(fs) != "UUID=r / ext4 defaults 0 1\n" {
		t.Errorf("fstab after unmount:\n%s", fs)
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Error("empty mount folder kept")
	}
	if err := m.Unmount(ctx, "/media/usb"); err != nil {
		t.Errorf("unmount /media/usb: %v", err)
	}
}

func TestDisksOverview(t *testing.T) {
	f := &fakeSystem{lsblk: read(t, "lsblk.json")}
	m := newTestModule(t, f)
	smart := map[string]string{"/dev/sda": "smart-ata.json", "/dev/sdb": "smart-standby.json", "/dev/nvme0n1": "smart-nvme.json"}
	var n atomic.Int32
	m.Run = func(ctx context.Context, stdin, name string, args ...string) ([]byte, error) {
		if name == "smartctl" {
			n.Add(1)
			if file, ok := smart[args[len(args)-1]]; ok {
				return read(t, file), nil
			}
			return nil, errors.New("smartctl: no device")
		}
		return f.run(ctx, stdin, name, args...)
	}
	ov, err := m.Disks(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, d := range ov.Disks {
		got[d.Name] = d.Smart.Status
	}
	if got["sda"] != "ok" || got["sdb"] != "standby" || got["nvme0n1"] != "ok" || got["sdc"] != "unknown" {
		t.Errorf("health = %v", got)
	}
	if !ov.Smartctl || !ov.Tools["mkfs.xfs"] {
		t.Errorf("overview = %+v", ov)
	}
	before := n.Load()
	m.Disks(context.Background())
	if n.Load() != before {
		t.Error("health wasn't cached")
	}
}

func TestAITools(t *testing.T) {
	m := newTestModule(t, &fakeSystem{lsblk: read(t, "lsblk.json")})
	seen := map[string]bool{}
	for _, tool := range m.AITools() {
		seen[tool.Name] = true
		readOnly := slices.Contains([]string{"storage_disks", "storage_smart", "storage_mounts", "storage_pool", "storage_parity_status"}, tool.Name)
		if tool.Confirm == readOnly {
			t.Errorf("%s: Confirm = %v", tool.Name, tool.Confirm)
		}
	}
	for _, n := range []string{"storage_disks", "storage_smart", "storage_selftest", "storage_mounts", "storage_mount", "storage_unmount", "storage_format"} {
		if !seen[n] {
			t.Errorf("missing tool %s", n)
		}
	}
}

func TestFstabFromEmpty(t *testing.T) {
	if got := FstabSet("", "/mnt/disks/a", "u-1"); strings.HasPrefix(got, "\n") || strings.Count(got, "\n") != 1 {
		t.Errorf("got %q", got)
	}
}
