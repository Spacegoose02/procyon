package configbackup

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/network"
)

func write(t *testing.T, p, s string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), mode); err != nil {
		t.Fatal(err)
	}
}

type fakeApps struct{ started []string }

func (f *fakeApps) Action(_ context.Context, name, action string) (string, error) {
	f.started = append(f.started, name+":"+action)
	return "", nil
}

type fakeNets struct {
	list    []network.Network
	created []network.Spec
}

func (f *fakeNets) List(context.Context) ([]network.Network, error) { return f.list, nil }
func (f *fakeNets) Create(_ context.Context, s network.Spec) (*network.Network, error) {
	f.created = append(f.created, s)
	return &network.Network{Name: s.Name}, nil
}

type fakeShares struct {
	export   []byte
	imported []byte
	reapply  int
}

func (f *fakeShares) ExportPassdb(context.Context) ([]byte, error)   { return f.export, nil }
func (f *fakeShares) ImportPassdb(_ context.Context, b []byte) error { f.imported = b; return nil }
func (f *fakeShares) Reapply(context.Context) error                  { f.reapply++; return nil }

func sourceServer(t *testing.T) *Module {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "config.json"), `{"passwordHash":"x"}`, 0o600)
	write(t, filepath.Join(dir, "apps/jellyfin/app.json"), `{"name":"jellyfin"}`, 0o644)
	write(t, filepath.Join(dir, "apps/jellyfin/compose.yaml"), "services: {}\n", 0o644)
	write(t, filepath.Join(dir, "ssh/id_ed25519"), "KEY", 0o600)
	write(t, filepath.Join(dir, "store-cache/big.json"), "cache", 0o644)
	write(t, filepath.Join(dir, "network-pending.json"), "{}", 0o600)
	write(t, filepath.Join(dir, "backups/cache/x"), "restic cache", 0o600)
	write(t, filepath.Join(dir, "backups.json"), "{}", 0o600)
	write(t, filepath.Join(dir, "monitor/history.json.gz"), "h", 0o600)
	write(t, filepath.Join(dir, "monitor/alerts.json"), "[]", 0o600)
	write(t, filepath.Join(dir, "shares.json"), `{"shares":[],"users":[]}`, 0o600)
	env := filepath.Join(t.TempDir(), "procyon.env")
	write(t, env, "PROCYON_LISTEN=:80\n", 0o600)
	nets := &fakeNets{list: []network.Network{
		{Name: "bridge", Builtin: true},
		{Name: "br0", Driver: "macvlan", Managed: true, Subnet: "192.168.1.0/24", Gateway: "192.168.1.1", Parent: "eth0", HostAccess: "192.168.1.250"},
		{Name: "procyon-x_default", Managed: false, AppDefault: "x"},
	}}
	return &Module{Dir: dir, EnvFile: env, Version: "v9", Apps: &fakeApps{}, Networks: nets,
		Shares: &fakeShares{export: []byte("alice:1000:XX:YY:[U]:LCT-0:\n")}}
}

func TestBackupRestoreRoundTrip(t *testing.T) {
	src := sourceServer(t)
	var buf bytes.Buffer
	if err := src.Build(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}

	dst := t.TempDir()
	write(t, filepath.Join(dst, "config.json"), `{"new":true}`, 0o600)
	write(t, filepath.Join(dst, "apps/onlyhere/app.json"), `{"name":"onlyhere"}`, 0o644)
	apps, nets, shares := &fakeApps{}, &fakeNets{}, &fakeShares{}
	m := &Module{Dir: dst, Apps: apps, Networks: nets, Shares: shares, Restart: func() {}}
	mf, err := m.Restore(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if mf.Version != "v9" || len(mf.Apps) != 1 || mf.Apps[0] != "jellyfin" || len(mf.Networks) != 1 || !mf.ShareUsers {
		t.Fatalf("manifest: %+v", mf)
	}
	if mf.Networks[0].Name != "br0" || !mf.Networks[0].HostAccess {
		t.Fatalf("network spec: %+v", mf.Networks[0])
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "config.json")); string(b) != `{"passwordHash":"x"}` {
		t.Fatalf("config.json not restored: %s", b)
	}
	if fi, err := os.Stat(filepath.Join(dst, "ssh/id_ed25519")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("ssh key: %v %v", fi, err)
	}
	for _, p := range []string{"backups.json", "monitor/alerts.json"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err != nil {
			t.Fatalf("%s should be restored", p)
		}
	}
	for _, p := range []string{"store-cache/big.json", "network-pending.json", stagingDir, "backups/cache/x", "monitor/history.json.gz"} {
		if _, err := os.Stat(filepath.Join(dst, p)); err == nil {
			t.Fatalf("%s should not be restored", p)
		}
	}
	if _, err := os.Stat(filepath.Join(dst, "apps/onlyhere/app.json")); err != nil {
		t.Fatal("an app only on the new server must be left alone")
	}
	if got := m.lastResult(); got == nil || !got.Pending {
		t.Fatalf("want pending result, got %+v", got)
	}

	// After the restart.
	m.ResumeAtBoot(context.Background())
	if string(shares.imported) != "alice:1000:XX:YY:[U]:LCT-0:\n" || shares.reapply != 1 {
		t.Fatalf("shares: %+v", shares)
	}
	if len(nets.created) != 1 || nets.created[0].Name != "br0" {
		t.Fatalf("networks: %+v", nets.created)
	}
	if strings.Join(apps.started, ",") != "jellyfin:start" {
		t.Fatalf("started %v (onlyhere must not be touched)", apps.started)
	}
	r := m.lastResult()
	if r == nil || r.Pending || r.From == "" || len(r.Apps) != 1 {
		t.Fatalf("result: %+v", r)
	}
	if _, err := os.Stat(filepath.Join(dst, pendingFile)); err == nil {
		t.Fatal("pending marker left behind")
	}
}

func tarGz(t *testing.T, files map[string]string, extra ...*tar.Header) []byte {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		_ = tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write([]byte(body))
	}
	for _, h := range extra {
		_ = tw.WriteHeader(h)
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func TestUnpackRejectsUnsafe(t *testing.T) {
	mf, _ := json.Marshal(Manifest{Format: Format})
	ok := map[string]string{"manifest.json": string(mf), "data/config.json": "{}"}
	cases := map[string][]byte{
		"traversal":  tarGz(t, map[string]string{"manifest.json": string(mf), "data/config.json": "{}", "data/../../etc/passwd": "x"}),
		"absolute":   tarGz(t, map[string]string{"manifest.json": string(mf), "data/config.json": "{}", "/etc/passwd": "x"}),
		"symlink":    tarGz(t, ok, &tar.Header{Name: "data/link", Typeflag: tar.TypeSymlink, Linkname: "/etc/shadow"}),
		"unexpected": tarGz(t, map[string]string{"manifest.json": string(mf), "data/config.json": "{}", "etc/shadow": "x"}),
		"no config":  tarGz(t, map[string]string{"manifest.json": string(mf)}),
		"format":     tarGz(t, map[string]string{"manifest.json": `{"format":99}`, "data/config.json": "{}"}),
		"not gzip":   []byte("hello"),
	}
	for name, b := range cases {
		dir := filepath.Join(t.TempDir(), "stage")
		if _, err := Unpack(bytes.NewReader(b), dir); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := Unpack(bytes.NewReader(tarGz(t, ok)), filepath.Join(t.TempDir(), "s")); err != nil {
		t.Fatalf("valid archive rejected: %v", err)
	}
}

func TestSaveCopyKeepsNewest(t *testing.T) {
	m := sourceServer(t)
	p, err := m.SaveCopy(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(filepath.Base(p), "procyon-config-") {
		t.Fatal(p)
	}
	// A saved copy must not end up inside the next backup.
	var buf bytes.Buffer
	if err := m.Build(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	u, err := Unpack(&buf, filepath.Join(t.TempDir(), "s"))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range u.Files {
		if strings.HasPrefix(f, "config-backups/") {
			t.Fatalf("backup includes %s", f)
		}
	}
	if in := m.Info(context.Background()); len(in.Saved) != 1 || in.Networks != 1 || !in.ShareUsers {
		t.Fatalf("info: %+v", in)
	}
}

// Before the first password, a restore needs the setup code: it brings its
// own admin password, so it claims the server just like setup does.
func TestFirstRunRestoreNeedsSetupCode(t *testing.T) {
	var buf bytes.Buffer
	if err := sourceServer(t).Build(context.Background(), &buf); err != nil {
		t.Fatal(err)
	}
	login := func(http.HandlerFunc) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	}
	restarted := make(chan bool, 1)
	m := &Module{Dir: t.TempDir(), Apps: &fakeApps{}, Restart: func() { restarted <- true },
		NeedsSetup: func() bool { return true }}
	do := func(code string) int {
		mux := http.NewServeMux()
		m.Routes(mux, login)
		r := httptest.NewRequest("POST", "/api/configbackup/restore", bytes.NewReader(buf.Bytes()))
		r.Header.Set("X-Procyon", "1")
		if code != "" {
			r.Header.Set(SetupCodeHeader, code)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Code
	}
	if c := do("GOOD"); c != http.StatusUnauthorized {
		t.Fatalf("without a code check: got %d, want a login", c)
	}
	m.SetupAllowed = func(w http.ResponseWriter, _ *http.Request, code string) bool {
		if code != "GOOD" {
			w.WriteHeader(http.StatusForbidden)
		}
		return code == "GOOD"
	}
	for _, code := range []string{"", "BAD"} {
		if c := do(code); c != http.StatusForbidden {
			t.Fatalf("code %q: got %d", code, c)
		}
	}
	if _, err := os.Stat(filepath.Join(m.Dir, "config.json")); err == nil {
		t.Fatal("restored without the code")
	}
	if c := do("GOOD"); c != 200 {
		t.Fatalf("right code: got %d", c)
	}
	<-restarted
}
