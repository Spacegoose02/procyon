package firstrun

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeSettings struct{ appData, tz string }

func (f *fakeSettings) AppDataRoot() string { return f.appData }
func (f *fakeSettings) Timezone() string    { return f.tz }
func (f *fakeSettings) Update(appData, tz string) error {
	if appData != "" {
		f.appData = appData
	}
	if tz != "" {
		f.tz = tz
	}
	return nil
}

func testModule(t *testing.T, needsSetup bool) (*Module, *[]string) {
	t.Helper()
	dir := t.TempDir()
	zi := filepath.Join(dir, "zoneinfo")
	os.MkdirAll(filepath.Join(zi, "Europe"), 0o755)
	os.WriteFile(filepath.Join(zi, "Europe", "London"), []byte("TZif"), 0o644)
	hosts := filepath.Join(dir, "hosts")
	os.WriteFile(hosts, []byte("127.0.0.1\tlocalhost\n127.0.1.1\tdebian.lan debian\n::1 localhost\n"), 0o644)
	var ran []string
	host := "debian"
	m := &Module{
		Dir: filepath.Join(dir, "state"), Settings: &fakeSettings{appData: "/srv/appdata", tz: "Etc/UTC"},
		NeedsSetup: func() bool { return needsSetup }, HostsFile: hosts, ZoneinfoDir: zi,
		Run: func(_ context.Context, name string, args ...string) error {
			ran = append(ran, name+" "+strings.Join(args, " "))
			if name == "hostnamectl" {
				host = args[len(args)-1]
			}
			return nil
		},
		Hostname: func() (string, error) { return host, nil },
	}
	if err := m.Init(); err != nil {
		t.Fatal(err)
	}
	return m, &ran
}

func TestPendingOnlyOnFreshInstall(t *testing.T) {
	fresh, _ := testModule(t, true)
	if !fresh.Pending() {
		t.Fatal("fresh install should show the wizard")
	}
	if err := fresh.Finish(true); err != nil {
		t.Fatal(err)
	}
	if fresh.Pending() {
		t.Fatal("wizard should be done after Finish")
	}
	// Init again (a restart) keeps "done".
	fresh.Init()
	if fresh.Pending() {
		t.Fatal("restart should not reopen the wizard")
	}
	fresh.Reopen()
	if !fresh.Pending() {
		t.Fatal("Reopen should make it pending")
	}

	existing, _ := testModule(t, false)
	if existing.Pending() {
		t.Fatal("an upgraded server that already had a password should not see the wizard")
	}
}

func TestRestoreFinishesWizard(t *testing.T) {
	m, _ := testModule(t, true)
	m.RestoredAt = func() time.Time { return time.Time{} }
	if !m.Pending() {
		t.Fatal("no restore yet: should be pending")
	}
	m.RestoredAt = func() time.Time { return time.Now().Add(-time.Hour) }
	if !m.Pending() {
		t.Fatal("a restore from before the wizard became pending doesn't count")
	}
	m.RestoredAt = func() time.Time { return time.Now().Add(time.Minute) }
	if m.Pending() {
		t.Fatal("a restore after install should finish the wizard")
	}
}

func TestValidHostname(t *testing.T) {
	for _, ok := range []string{"tower", "Tower", "home-server", "nas01", "a"} {
		if _, err := ValidHostname(ok); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "-tower", "tower-", "my server", "tower.lan", "1234", "a_b", strings.Repeat("a", 64), "x;rm"} {
		if _, err := ValidHostname(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
}

func TestSetHostnameRewritesHosts(t *testing.T) {
	m, ran := testModule(t, true)
	n, err := m.SetHostname(context.Background(), "Tower")
	if err != nil || n != "tower" {
		t.Fatalf("got %q, %v", n, err)
	}
	if len(*ran) != 1 || (*ran)[0] != "hostnamectl set-hostname tower" {
		t.Fatalf("ran %v", *ran)
	}
	b, _ := os.ReadFile(m.HostsFile)
	want := "127.0.0.1\tlocalhost\n127.0.1.1\ttower\n::1 localhost\n"
	if string(b) != want {
		t.Fatalf("hosts:\n%s", b)
	}
	// Same name again: nothing runs.
	m.SetHostname(context.Background(), "tower")
	if len(*ran) != 1 {
		t.Fatalf("renaming to the current name ran %v", *ran)
	}
}

func TestRewriteHostsAddsLine(t *testing.T) {
	p := filepath.Join(t.TempDir(), "hosts")
	os.WriteFile(p, []byte("127.0.0.1 localhost\n"), 0o644)
	if err := rewriteHosts(p, "tower"); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if string(b) != "127.0.0.1 localhost\n127.0.1.1\ttower\n" {
		t.Fatalf("hosts:\n%s", b)
	}
}

func TestApplySystem(t *testing.T) {
	m, ran := testModule(t, true)
	ctx := context.Background()
	if err := m.ApplySystem(ctx, SystemRequest{Hostname: "tower", Timezone: "Mars/Olympus"}); err == nil {
		t.Fatal("unknown timezone should fail")
	}
	if len(*ran) != 0 {
		t.Fatalf("nothing should run when validation fails, ran %v", *ran)
	}
	for _, bad := range []string{"../etc/passwd", "Europe/../../x", "Europe"} {
		if err := m.ValidTimezone(bad); err == nil {
			t.Errorf("%q should be rejected", bad)
		}
	}
	if err := m.ApplySystem(ctx, SystemRequest{AppDataRoot: "relative"}); err == nil {
		t.Fatal("relative app data folder should fail")
	}
	if err := m.ApplySystem(ctx, SystemRequest{Hostname: "tower", Timezone: "Europe/London", AppDataRoot: "/mnt/pool/appdata"}); err != nil {
		t.Fatal(err)
	}
	want := []string{"hostnamectl set-hostname tower", "timedatectl set-timezone Europe/London"}
	if strings.Join(*ran, "|") != strings.Join(want, "|") {
		t.Fatalf("ran %v", *ran)
	}
	s := m.Settings.(*fakeSettings)
	if s.tz != "Europe/London" || s.appData != "/mnt/pool/appdata" {
		t.Fatalf("settings %+v", s)
	}
}

func TestDefaultGateway(t *testing.T) {
	p := filepath.Join(t.TempDir(), "route")
	os.WriteFile(p, []byte("Iface\tDestination\tGateway \tFlags\tRefCnt\tUse\tMetric\tMask\t\tMTU\tWindow\tIRTT\n"+
		"enp1s0\t0001A8C0\t00000000\t0001\t0\t0\t0\t00FFFFFF\t0\t0\t0\n"+
		"enp1s0\t00000000\t0101A8C0\t0003\t0\t0\t0\t00000000\t0\t0\t0\n"), 0o644)
	if gw := defaultGateway(p); gw != "192.168.1.1" {
		t.Fatalf("gateway %q", gw)
	}
}

func TestAddressMethods(t *testing.T) {
	res := map[string]string{}
	parseIfupdown("auto lo\niface lo inet loopback\nallow-hotplug enp1s0\niface enp1s0 inet dhcp\niface eno2 inet static\n  address 10.0.0.5/24\n", res)
	parseNetplan("network:\n  version: 2\n  ethernets:\n    ens18:\n      dhcp4: true\n    ens19:\n      addresses: [10.0.0.9/24]\n      routes:\n        - to: default\n          via: 10.0.0.1\n", res)
	want := map[string]string{"enp1s0": "dhcp", "eno2": "static", "ens18": "dhcp", "ens19": "static"}
	for k, v := range want {
		if res[k] != v {
			t.Errorf("%s: got %q want %q (all %v)", k, res[k], v, res)
		}
	}
	if _, ok := res["lo"]; ok {
		t.Error("loopback should not be listed")
	}
}

func TestToolsRegister(t *testing.T) {
	m, _ := testModule(t, false)
	for _, tl := range m.AITools() {
		if tl.Name == "" || tl.Description == "" || tl.Run == nil {
			t.Fatalf("bad tool %+v", tl)
		}
		if strings.HasPrefix(tl.Name, "setup_set") && !tl.Confirm {
			t.Errorf("%s changes the server and needs Confirm", tl.Name)
		}
	}
}
