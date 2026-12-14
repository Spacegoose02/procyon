package netmounts

import (
	"context"
	"errors"
	"net/netip"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fake struct {
	calls  [][]string
	mounts *string // /proc/self/mounts content the fake keeps up to date
	fail   map[string]error
	out    map[string]string
}

func (f *fake) run(_ context.Context, name string, args ...string) (string, error) {
	f.calls = append(f.calls, append([]string{name}, args...))
	if err := f.fail[name]; err != nil {
		return f.out[name], err
	}
	switch name {
	case "mount":
		src, tgt := args[len(args)-2], args[len(args)-1]
		*f.mounts += escape(src) + " " + escape(tgt) + " " + args[1] + " rw 0 0\n"
	case "umount":
		var keep []string
		for _, l := range strings.Split(strings.TrimRight(*f.mounts, "\n"), "\n") {
			if fs := strings.Fields(l); len(fs) > 1 && unescape(fs[1]) == args[0] {
				continue
			}
			keep = append(keep, l)
		}
		*f.mounts = strings.Join(keep, "\n") + "\n"
	}
	return f.out[name], nil
}

func setup(t *testing.T) (*Module, *fake) {
	t.Helper()
	dir := t.TempDir()
	mounts := ""
	f := &fake{mounts: &mounts, fail: map[string]error{}, out: map[string]string{}}
	m := &Module{Dir: filepath.Join(dir, "state"), CredDir: filepath.Join(dir, "cred"), MountRoot: filepath.Join(dir, "remotes"),
		Fstab: filepath.Join(dir, "fstab"), MountsFile: filepath.Join(dir, "mounts"),
		LookPath: func(string) (string, error) { return "/usr/bin/x", nil }}
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		out, err := f.run(ctx, name, args...)
		_ = os.WriteFile(m.MountsFile, []byte(*f.mounts), 0o644)
		return out, err
	}
	_ = os.WriteFile(m.Fstab, []byte("UUID=abc / ext4 defaults 0 1\n"), 0o644)
	return m, f
}

func ptr(s string) *string { return &s }

func TestValidate(t *testing.T) {
	good := []Remote{
		{Name: "nas-media", Type: SMB, Host: "192.168.1.20", Share: "Media"},
		{Name: "tv", Type: SMB, Host: "nas.local", Share: "TV Shows", Username: "alice smith"},
		{Name: "backups", Type: NFS, Host: "nas", Share: "/volume1/backups"},
	}
	for _, r := range good {
		if err := r.Validate(); err != nil {
			t.Errorf("%+v: %v", r, err)
		}
	}
	badOnes := []Remote{
		{Name: "../etc", Type: SMB, Host: "nas", Share: "x"},
		{Name: "a", Type: SMB, Host: "-oevil", Share: "x"},
		{Name: "a", Type: SMB, Host: "nas", Share: "a,b"},
		{Name: "a", Type: SMB, Host: "nas", Share: "a/b"},
		{Name: "a", Type: SMB, Host: "nas", Share: "x", Username: "bob,uid=0"},
		{Name: "a", Type: SMB, Host: "nas", Share: "x", Username: "bob\npassword=x"},
		{Name: "a", Type: NFS, Host: "nas", Share: "volume1"},
		{Name: "a", Type: NFS, Host: "nas", Share: "/v,rw"},
		{Name: "a", Type: "ftp", Host: "nas", Share: "/v"},
		{Name: "a", Type: SMB, Host: "nas;reboot", Share: "x"},
	}
	for _, r := range badOnes {
		if err := r.Validate(); !errors.Is(err, ErrBad) {
			t.Errorf("%+v: want ErrBad, got %v", r, err)
		}
	}
	if err := ValidPassword("a\nb"); err == nil {
		t.Error("password with a newline accepted")
	}
}

func TestSaveMountsAndWritesFstab(t *testing.T) {
	m, f := setup(t)
	r, err := m.Save(context.Background(), "", Remote{Name: "media", Type: SMB, Host: "nas", Share: "TV Shows", Username: "alice", AtBoot: true}, ptr("s3cret pw"))
	if err != nil {
		t.Fatal(err)
	}
	if !r.Mounted || !r.HasPassword || r.Path != filepath.Join(m.MountRoot, "media") {
		t.Fatalf("got %+v", r)
	}
	mount := f.calls[len(f.calls)-1]
	want := []string{"mount", "-t", "cifs", "-o", "rw,credentials=" + m.credFile("media") + ",iocharset=utf8,file_mode=0777,dir_mode=0777,noperm", "//nas/TV Shows", r.Path}
	if strings.Join(mount, "|") != strings.Join(want, "|") {
		t.Fatalf("mount args\n got %q\nwant %q", mount, want)
	}
	cred, _ := os.ReadFile(m.credFile("media"))
	if string(cred) != "username=alice\npassword=s3cret pw\n" {
		t.Fatalf("cred %q", cred)
	}
	if fi, _ := os.Stat(m.credFile("media")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("cred mode %v", fi.Mode())
	}
	fstab, _ := os.ReadFile(m.Fstab)
	if !strings.HasPrefix(string(fstab), "UUID=abc / ext4 defaults 0 1\n") ||
		!strings.Contains(string(fstab), `//nas/TV\040Shows `+escape(r.Path)+` cifs rw,credentials=`) ||
		!strings.Contains(string(fstab), ",_netdev,nofail,x-systemd.mount-timeout=30 0 0 # procyon-remote media\n") {
		t.Fatalf("fstab:\n%s", fstab)
	}
	data, _ := os.ReadFile(filepath.Join(m.Dir, "netmounts.json"))
	if strings.Contains(string(data), "s3cret") {
		t.Fatal("password saved in netmounts.json")
	}

	// Edit without a password keeps it; turning off at-boot removes the fstab line.
	r.AtBoot = false
	if _, err := m.Save(context.Background(), "media", r, nil); err != nil {
		t.Fatal(err)
	}
	cred, _ = os.ReadFile(m.credFile("media"))
	if !strings.Contains(string(cred), "password=s3cret pw\n") {
		t.Fatalf("password lost: %q", cred)
	}
	fstab, _ = os.ReadFile(m.Fstab)
	if strings.Contains(string(fstab), "procyon-remote") {
		t.Fatalf("fstab line kept:\n%s", fstab)
	}
}

func TestNFSGuestAndDelete(t *testing.T) {
	m, f := setup(t)
	ctx := context.Background()
	if _, err := m.Save(ctx, "", Remote{Name: "pub", Type: SMB, Host: "10.0.0.5", Share: "Public", ReadOnly: true}, nil); err != nil {
		t.Fatal(err)
	}
	if got := f.calls[len(f.calls)-1][4]; got != "ro,guest,iocharset=utf8,file_mode=0777,dir_mode=0777,noperm" {
		t.Fatalf("guest options %q", got)
	}
	if _, err := os.Stat(m.credFile("pub")); err == nil {
		t.Fatal("guest got a credentials file")
	}
	r, err := m.Save(ctx, "", Remote{Name: "nfs", Type: NFS, Host: "nas", Share: "/volume1/media", AtBoot: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls[len(f.calls)-1], " "); got != "mount -t nfs -o rw nas:/volume1/media "+r.Path {
		t.Fatalf("nfs mount %q", got)
	}
	// A file under the mount folder belongs to the server; Delete must not touch it.
	if err := m.Delete(ctx, "nfs"); err != nil {
		t.Fatal(err)
	}
	if last := f.calls[len(f.calls)-1]; last[0] != "umount" || last[1] != r.Path {
		t.Fatalf("delete ran %q", last)
	}
	fstab, _ := os.ReadFile(m.Fstab)
	if strings.Contains(string(fstab), "procyon-remote nfs") {
		t.Fatal("fstab line kept after delete")
	}
	ov, _ := m.List()
	if len(ov.Remotes) != 1 || ov.Remotes[0].Name != "pub" {
		t.Fatalf("list %+v", ov.Remotes)
	}
}

func TestSaveRefusesFolderWithFiles(t *testing.T) {
	m, _ := setup(t)
	t.Setenv("X", "")
	_ = os.MkdirAll(m.target("media"), 0o755)
	_ = os.WriteFile(filepath.Join(m.target("media"), "keep.txt"), []byte("x"), 0o644)
	_, err := m.Save(context.Background(), "", Remote{Name: "media", Type: SMB, Host: "nas", Share: "Media"}, nil)
	if !errors.Is(err, ErrBad) {
		t.Fatalf("want ErrBad, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.target("media"), "keep.txt")); err != nil {
		t.Fatal("file touched")
	}
}

func TestMountFailureIsSavedAndWatched(t *testing.T) {
	m, f := setup(t)
	f.fail["mount"] = errors.New("mount: mount error(112): Host is down")
	ev := &events{}
	m.Events = ev
	r, err := m.Save(context.Background(), "", Remote{Name: "pc", Type: SMB, Host: "pc", Share: "D", AtBoot: true}, nil)
	if err == nil || !strings.Contains(err.Error(), "couldn't reach the server") || r.Mounted {
		t.Fatalf("got %+v %v", r, err)
	}
	m.ensure(context.Background())
	m.ensure(context.Background())
	if len(ev.got) != 1 || !strings.HasPrefix(ev.got[0], "warn") {
		t.Fatalf("events %q", ev.got)
	}
	delete(f.fail, "mount")
	m.ensure(context.Background())
	if len(ev.got) != 2 || !strings.HasPrefix(ev.got[1], "info") {
		t.Fatalf("events %q", ev.got)
	}
}

func TestEnsureRestoresFstab(t *testing.T) {
	m, _ := setup(t)
	if err := m.save([]Remote{{Name: "media", Type: NFS, Host: "nas", Share: "/m", AtBoot: true}}); err != nil {
		t.Fatal(err)
	}
	m.ensure(context.Background())
	fstab, _ := os.ReadFile(m.Fstab)
	if !strings.Contains(string(fstab), "# procyon-remote media\n") {
		t.Fatalf("fstab:\n%s", fstab)
	}
	m.ensure(context.Background())
	fstab2, _ := os.ReadFile(m.Fstab)
	if string(fstab) != string(fstab2) {
		t.Fatal("ensure changed fstab twice")
	}
}

type events struct{ got []string }

func (e *events) Notify(level, kind, subject, text string) { e.got = append(e.got, level+" "+text) }

func TestBrowse(t *testing.T) {
	m, f := setup(t)
	f.out["smbclient"] = "Disk|Media|Movies and TV\nDisk|IPC$|IPC Service\nDisk|backups|\nPrinter|hp|\n"
	got, err := m.Browse(context.Background(), BrowseRequest{Type: SMB, Host: "nas", Username: "alice", Password: "pw"})
	if err != nil || len(got) != 2 || got[0].Name != "backups" || got[1].Comment != "Movies and TV" {
		t.Fatalf("%+v %v", got, err)
	}
	call := f.calls[len(f.calls)-1]
	if call[0] != "smbclient" || call[4] != "-A" || strings.Contains(strings.Join(call, " "), "pw") {
		t.Fatalf("smbclient args %q", call)
	}
	if _, err := os.Stat(call[5]); !os.IsNotExist(err) {
		t.Fatal("auth file left behind")
	}
	f.fail["smbclient"] = errors.New("smbclient: session setup failed: NT_STATUS_LOGON_FAILURE")
	f.out["smbclient"] = ""
	if _, err := m.Browse(context.Background(), BrowseRequest{Type: SMB, Host: "nas", Username: "alice", Password: "bad"}); err == nil || !strings.Contains(err.Error(), "wrong user name or password") {
		t.Fatal(err)
	}
	f.out["showmount"] = "/volume1/media 192.168.1.0/24\n/volume1/backup *\n"
	got, err = m.Browse(context.Background(), BrowseRequest{Type: NFS, Host: "nas"})
	if err != nil || len(got) != 2 || got[0].Name != "/volume1/backup" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestScanPrefix(t *testing.T) {
	if p := ScanPrefix(netip.MustParseAddr("192.168.1.20"), 16); p.String() != "192.168.1.0/24" {
		t.Fatal(p)
	}
	if p := ScanPrefix(netip.MustParseAddr("10.0.0.9"), 28); p.String() != "10.0.0.0/28" {
		t.Fatal(p)
	}
	if !skipIface("docker0") || !skipIface("br-1234") || skipIface("eth0") || skipIface("enp3s0") {
		t.Fatal("skipIface")
	}
}

func TestEscapeRoundTrip(t *testing.T) {
	for _, s := range []string{"//nas/TV Shows", `a\b`, "plain"} {
		if unescape(escape(s)) != s {
			t.Errorf("%q", s)
		}
	}
}
