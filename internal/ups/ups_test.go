package ups

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeNUT answers NUT protocol lines from a map of UPS name -> variables.
func fakeNUT(t *testing.T, upses map[string]map[string]string) Dial {
	return func(ctx context.Context, addr string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			r := bufio.NewReader(b)
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return
				}
				l = strings.TrimSpace(l)
				var out []string
				switch {
				case l == "LIST UPS":
					out = append(out, "BEGIN LIST UPS")
					for n := range upses {
						out = append(out, `UPS `+n+` "Test \"UPS\""`)
					}
					out = append(out, "END LIST UPS")
				case strings.HasPrefix(l, "LIST VAR "):
					n := strings.TrimPrefix(l, "LIST VAR ")
					vars, ok := upses[n]
					if !ok {
						out = append(out, "ERR UNKNOWN-UPS")
						break
					}
					out = append(out, "BEGIN LIST VAR "+n)
					for k, v := range vars {
						out = append(out, "VAR "+n+" "+k+` "`+v+`"`)
					}
					out = append(out, "END LIST VAR "+n)
				case strings.HasPrefix(l, "USERNAME"), strings.HasPrefix(l, "PASSWORD"):
					out = append(out, "OK")
				case l == "LOGOUT":
					_, _ = io.WriteString(b, "OK Goodbye\n")
					return
				}
				if _, err := io.WriteString(b, strings.Join(out, "\n")+"\n"); err != nil {
					return
				}
			}
		}()
		return a, nil
	}
}

var onlineVars = map[string]string{
	"ups.status": "OL CHRG", "battery.charge": "100", "battery.runtime": "1800", "ups.load": "23",
	"input.voltage": "230.0", "ups.realpower.nominal": "900", "device.mfr": "American Power Conversion", "device.model": "Back-UPS ES 1500",
}

func TestSplitQuoted(t *testing.T) {
	got := splitQuoted(`VAR ups device.model "Back \"UPS\" ES"`)
	want := []string{"VAR", "ups", "device.model", `Back "UPS" ES`}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
	if got := splitQuoted(`VAR ups x ""`); len(got) != 4 || got[3] != "" {
		t.Fatalf("empty value: %q", got)
	}
}

func TestReadNUT(t *testing.T) {
	dial := fakeNUT(t, map[string]map[string]string{"ups": onlineVars})
	st, err := ReadNUT(context.Background(), dial, "x:3493", "", "monuser", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if st.Name != "ups" || st.OnBattery || st.Charge != 100 || st.Runtime != 1800 || st.Load != 23 || st.Model != "Back-UPS ES 1500" {
		t.Fatalf("status %+v", st)
	}
	if st.Power != 207 {
		t.Fatalf("power %v, want 23%% of 900 W", st.Power)
	}
	if s := st.Summary(); s != "Online, battery 100%, 30 min left, load 23%" {
		t.Fatalf("summary %q", s)
	}
	if _, err := ReadNUT(context.Background(), dial, "x:3493", "nope", "", ""); err == nil || !strings.Contains(err.Error(), "no UPS by that name") {
		t.Fatalf("unknown ups: %v", err)
	}
	names, err := NUTList(context.Background(), dial, "x:3493")
	if err != nil || names["ups"] != `Test "UPS"` {
		t.Fatalf("list %v %v", names, err)
	}
}

func TestReadApcupsd(t *testing.T) {
	dial := func(ctx context.Context, addr string) (net.Conn, error) {
		a, b := net.Pipe()
		go func() {
			defer b.Close()
			var n uint16
			if binary.Read(b, binary.BigEndian, &n) != nil {
				return
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(b, buf); err != nil || string(buf) != "status" {
				return
			}
			for _, l := range []string{"APC      : 001,036,0855\n", "STATUS   : ONBATT LOWBATT \n", "BCHARGE  : 8.0 Percent\n",
				"TIMELEFT : 2.5 Minutes\n", "LOADPCT  : 40.0 Percent\n", "LINEV    : 0.0 Volts\n", "NOMPOWER : 865 Watts\n", "MODEL    : Back-UPS XS 1500G \n"} {
				_ = binary.Write(b, binary.BigEndian, uint16(len(l)))
				_, _ = b.Write([]byte(l))
			}
			_ = binary.Write(b, binary.BigEndian, uint16(0))
		}()
		return a, nil
	}
	st, err := ReadApcupsd(context.Background(), dial, "x:3551")
	if err != nil {
		t.Fatal(err)
	}
	if !st.OnBattery || !st.LowBatt || st.Charge != 8 || st.Runtime != 150 || st.Load != 40 || st.Power != 346 || st.Maker != "APC" {
		t.Fatalf("status %+v", st)
	}
}

func TestDecide(t *testing.T) {
	r := DefaultSettings().Shutdown
	now := time.Now()
	ob := Status{Flags: []string{"OB"}, OnBattery: true, Charge: 50, Runtime: 1200, Load: 20}
	cases := []struct {
		name  string
		r     Rules
		st    Status
		since time.Duration
		want  string
	}{
		{"online", r, Status{Flags: []string{"OL"}, Charge: 5, Runtime: 10}, 0, ""},
		{"on battery, fine", r, ob, time.Minute, ""},
		{"battery low %", r, Status{Flags: []string{"OB"}, OnBattery: true, Charge: 9, Runtime: 1200}, time.Minute, "below 10%"},
		{"runtime low", r, Status{Flags: []string{"OB"}, OnBattery: true, Charge: 50, Runtime: 200}, time.Minute, "below 5 min"},
		{"LB flag", r, Status{Flags: []string{"OB", "LB"}, OnBattery: true, LowBatt: true, Charge: 50, Runtime: 1200}, 0, "low battery"},
		{"FSD", r, Status{Flags: []string{"OL", "FSD"}, Charge: 100}, 0, "forced shutdown"},
		{"unknown values", r, Status{Flags: []string{"OB"}, OnBattery: true, Charge: -1, Runtime: -1}, time.Minute, ""},
		{"time on battery", Rules{Enabled: true, OnBatteryFor: 3}, ob, 4 * time.Minute, "on battery for 3 min"},
		{"time on battery, not yet", Rules{Enabled: true, OnBatteryFor: 3}, ob, 2 * time.Minute, ""},
		{"disabled", Rules{BatteryBelow: 90}, Status{Flags: []string{"OB", "LB"}, OnBattery: true, LowBatt: true, Charge: 1}, time.Hour, ""},
	}
	for _, c := range cases {
		got := Decide(c.r, c.st, now.Add(-c.since), now)
		if (c.want == "") != (got == "") || !strings.Contains(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}

func TestValidate(t *testing.T) {
	ok := []Settings{
		DefaultSettings(),
		{Mode: ModeNUT, Host: "192.168.1.5", Name: "ups", User: "monuser", Password: "secret", Shutdown: DefaultSettings().Shutdown},
		{Mode: ModeApcupsd, Host: "nas.local", Port: 3551},
		{Mode: ModeUSB, VendorID: "051d", ProductID: "0002", Share: true, ShareUser: "monuser", SharePassword: "secret"},
	}
	for i := range ok {
		if err := ok[i].Validate(); err != nil {
			t.Errorf("ok %d: %v", i, err)
		}
	}
	if ok[3].Driver != "usbhid-ups" {
		t.Errorf("default driver %q", ok[3].Driver)
	}
	bad := []Settings{
		{Mode: "serial"},
		{Mode: ModeNUT},
		{Mode: ModeNUT, Host: "a b"},
		{Mode: ModeNUT, Host: "h", Name: "ups\nLIST"},
		{Mode: ModeNUT, Host: "h", Password: "a b"},
		{Mode: ModeNUT, Host: "h", Password: `a"b`},
		{Mode: ModeUSB, Driver: "rm -rf"},
		{Mode: ModeUSB, VendorID: "51d"},
		{Mode: ModeUSB, Share: true, ShareUser: "monuser"},
		{Mode: ModeUSB, Share: true, ShareUser: "mon user", SharePassword: "x"},
		{Shutdown: Rules{BatteryBelow: 99}},
		{Shutdown: Rules{RuntimeBelow: -1}},
		{Shutdown: Rules{VMTimeout: 9999}},
	}
	for i, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("bad %d accepted: %+v", i, s)
		}
	}
}

func TestNutFiles(t *testing.T) {
	s := Settings{Mode: ModeUSB, Driver: "usbhid-ups", VendorID: "051d", Share: true, ShareUser: "monuser", SharePassword: "secret"}
	f := nutFiles(s)
	if !strings.Contains(f["nut.conf"], "MODE=netserver") || !strings.Contains(f["upsd.conf"], "LISTEN 0.0.0.0 3493") {
		t.Fatalf("share: %q %q", f["nut.conf"], f["upsd.conf"])
	}
	if !strings.Contains(f["ups.conf"], "[ups]\n  driver = usbhid-ups\n  port = auto") || !strings.Contains(f["ups.conf"], "vendorid = 051d") || strings.Contains(f["ups.conf"], "productid") {
		t.Fatalf("ups.conf: %q", f["ups.conf"])
	}
	if !strings.Contains(f["upsd.users"], "[monuser]\n  password = secret\n  upsmon slave") {
		t.Fatalf("users: %q", f["upsd.users"])
	}
	s.Share = false
	f = nutFiles(s)
	if !strings.Contains(f["nut.conf"], "MODE=standalone") || !strings.Contains(f["upsd.conf"], "LISTEN 127.0.0.1 3493") || strings.Contains(f["upsd.users"], "monuser") {
		t.Fatalf("local: %v", f)
	}
}

func TestDetectUSB(t *testing.T) {
	root := t.TempDir()
	dev := func(name string, kv map[string]string) {
		d := filepath.Join(root, name)
		_ = os.MkdirAll(d, 0o755)
		for k, v := range kv {
			_ = os.WriteFile(filepath.Join(d, k), []byte(v+"\n"), 0o644)
		}
	}
	dev("1-1", map[string]string{"idVendor": "051d", "idProduct": "0002", "product": "Back-UPS ES 700G FW:871.O4 .I USB FW:O4"})
	dev("1-1:1.0", map[string]string{"bInterfaceClass": "03"})
	dev("1-2", map[string]string{"idVendor": "046d", "idProduct": "c52b", "manufacturer": "Logitech", "product": "USB Receiver"})
	dev("1-3", map[string]string{"idVendor": "0665", "idProduct": "5161", "product": "USB to Serial"})
	dev("1-4", map[string]string{"idVendor": "1234", "idProduct": "5678", "product": "Generic UPS"})
	got := DetectUSB(root)
	if len(got) != 3 {
		t.Fatalf("got %+v", got)
	}
	if got[0].VendorID != "051d" || got[0].Maker != "APC" || got[0].Driver != "usbhid-ups" {
		t.Fatalf("apc: %+v", got[0])
	}
	if got[1].VendorID != "0665" || got[1].Driver != "nutdrv_qx" || got[2].VendorID != "1234" {
		t.Fatalf("others: %+v", got[1:])
	}
}

type note struct{ level, text string }

type fakeNotifier struct {
	mu     sync.Mutex
	events []note
	alerts map[string]string
}

func (f *fakeNotifier) Notify(level, kind, subject, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, note{level, text})
}
func (f *fakeNotifier) RaiseAlert(key, metric, subject, text string, since time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.alerts[key] = text
}
func (f *fakeNotifier) ClearAlert(key string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.alerts, key)
}

// testModule has a fake clock, notifier and runner that records commands.
// The poweroff channel closes when "systemctl poweroff" runs.
var poweroff = map[*Module]chan struct{}{}

func testModule(t *testing.T) (*Module, *fakeNotifier, *[]string, *time.Time) {
	m := New(t.TempDir())
	n := &fakeNotifier{alerts: map[string]string{}}
	now := time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	var cmds []string
	m.Alerts, m.Now, m.Sleep = n, func() time.Time { return now }, func(time.Duration) {}
	m.MountsFile = filepath.Join(t.TempDir(), "mounts")
	_ = os.WriteFile(m.MountsFile, []byte("mergerfs /mnt/user fuse.mergerfs rw 0 0\n"), 0o644)
	m.PoolPath = "/mnt/user"
	m.LookPath = func(s string) (string, error) {
		if s == "virsh" {
			return "/usr/bin/virsh", nil
		}
		return "", errors.New("not found")
	}
	off := make(chan struct{})
	poweroff[m] = off
	vmsRunning := 1 // running at the first look, gone at the second
	m.Run = func(ctx context.Context, name string, args ...string) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()
		c := strings.TrimSpace(name + " " + strings.Join(args, " "))
		cmds = append(cmds, c)
		switch {
		case c == "virsh list --name --state-running":
			if vmsRunning > 0 {
				vmsRunning--
				return []byte("win11\nhome assistant\n\n"), nil
			}
			return nil, nil
		case c == "docker ps -q --no-trunc":
			return []byte("abc\ndef\n"), nil
		case strings.HasPrefix(c, "docker inspect"):
			return []byte("abc|true|0001-01-01T00:00:00Z|unless-stopped\ndef|true|0001-01-01T00:00:00Z|no\n"), nil
		case c == "systemctl poweroff":
			close(off)
		}
		return nil, nil
	}
	return m, n, &cmds, &now
}

func TestObservePowerEvents(t *testing.T) {
	m, n, cmds, now := testModule(t)
	s := Settings{Mode: ModeNUT, Host: "h", Shutdown: DefaultSettings().Shutdown}
	ol := FromNUT(onlineVars)
	m.observe(s, ol, nil)
	if len(n.events) != 0 || len(n.alerts) != 0 {
		t.Fatalf("online start logged %v %v", n.events, n.alerts)
	}
	ob := FromNUT(map[string]string{"ups.status": "OB DISCHRG RB", "battery.charge": "80", "battery.runtime": "900"})
	*now = now.Add(time.Minute)
	m.observe(s, ob, nil)
	if n.alerts["ups-power"] == "" || n.alerts["ups-rb"] == "" || len(n.events) != 2 {
		t.Fatalf("on battery: %v %v", n.events, n.alerts)
	}
	if st := m.state(); st.OnBattSince == nil || st.Status == nil || !st.Status.OnBattery {
		t.Fatalf("state %+v", st)
	}
	*now = now.Add(3 * time.Minute)
	m.observe(s, ol, nil)
	if n.alerts["ups-power"] != "" || n.alerts["ups-rb"] != "" || !strings.Contains(n.events[len(n.events)-1].text, "") {
		t.Fatalf("restored: %v %v", n.events, n.alerts)
	}
	found := false
	for _, e := range n.events {
		found = found || strings.Contains(e.text, "power restored after 3 min")
	}
	if !found {
		t.Fatalf("no restore event: %v", n.events)
	}
	if len(*cmds) != 0 {
		t.Fatalf("ran %v", *cmds)
	}
	// Losing contact is reported after the grace period, and restored.
	m.observe(s, Status{}, errors.New("can't reach h:3493"))
	*now = now.Add(commGrace)
	m.observe(s, Status{}, errors.New("can't reach h:3493"))
	if n.alerts["ups-comm"] == "" {
		t.Fatalf("no comm alert: %v", n.alerts)
	}
	m.observe(s, ol, nil)
	if n.alerts["ups-comm"] != "" {
		t.Fatal("comm alert not cleared")
	}
	if ps, _, _ := m.hist.Range("hour"); len(ps) < 2 {
		t.Fatalf("history %v", ps)
	}
}

func waitShutdown(t *testing.T, m *Module) *ShutdownState {
	t.Helper()
	select {
	case <-poweroff[m]:
		return m.state().Shutdown
	case <-time.After(5 * time.Second):
		t.Fatal("shutdown didn't finish")
		return nil
	}
}

func TestShutdownSequence(t *testing.T) {
	m, n, cmds, _ := testModule(t)
	flushed := false
	m.Flush = func() { flushed = true }
	s := Settings{Mode: ModeNUT, Host: "h", Shutdown: DefaultSettings().Shutdown}
	m.observe(s, FromNUT(map[string]string{"ups.status": "OB DISCHRG", "battery.charge": "7", "battery.runtime": "900"}), nil)
	sd := waitShutdown(t, m)
	if !strings.Contains(sd.Reason, "7%") {
		t.Fatalf("reason %q", sd.Reason)
	}
	want := []string{
		"virsh list --name --state-running", "virsh shutdown win11", "virsh shutdown home assistant", "virsh list --name --state-running",
		"docker ps -q --no-trunc", "docker inspect --type container -f " + inspectFormat + " abc def", "docker stop -t 30 abc def", "systemctl stop smbd.service", "systemctl stop nmbd.service",
		"umount /mnt/user", "sync", "systemctl poweroff",
	}
	if !slices.Equal(*cmds, want) {
		t.Fatalf("commands\n got %q\nwant %q", *cmds, want)
	}
	if !flushed || !strings.Contains(n.events[1].text, "shutting the server down because the battery is at 7%") {
		t.Fatalf("flushed %v events %v", flushed, n.events)
	}
	// A second trigger does nothing.
	m.observe(s, FromNUT(map[string]string{"ups.status": "OB LB"}), nil)
	time.Sleep(20 * time.Millisecond)
	if len(*cmds) != len(want) {
		t.Fatalf("ran again: %q", *cmds)
	}
}

func TestShutdownWhenContactLostOnBattery(t *testing.T) {
	m, _, cmds, now := testModule(t)
	s := Settings{Mode: ModeNUT, Host: "h", Shutdown: DefaultSettings().Shutdown}
	m.observe(s, FromNUT(map[string]string{"ups.status": "OB", "battery.charge": "60"}), nil)
	m.observe(s, Status{}, errors.New("can't reach"))
	*now = now.Add(time.Minute)
	m.observe(s, Status{}, errors.New("can't reach"))
	time.Sleep(20 * time.Millisecond)
	if len(*cmds) != 0 {
		t.Fatalf("shut down too early: %q", *cmds)
	}
	*now = now.Add(time.Minute)
	m.observe(s, Status{}, errors.New("can't reach"))
	if sd := waitShutdown(t, m); !strings.Contains(sd.Reason, "contact with the UPS was lost") {
		t.Fatalf("reason %q", sd.Reason)
	}
}

func TestSaveMasksPasswords(t *testing.T) {
	m, _, _, _ := testModule(t)
	m.Dial = fakeNUT(t, nil)
	s := Settings{Mode: ModeNUT, Host: "h", User: "monuser", Password: "secret", Shutdown: DefaultSettings().Shutdown}
	if err := m.Save(context.Background(), s); err != nil {
		t.Fatal(err)
	}
	st := m.state()
	if st.Settings.Password != passwordMask {
		t.Fatalf("password shown: %q", st.Settings.Password)
	}
	s2 := st.Settings
	s2.Shutdown.BatteryBelow = 20
	if err := m.Save(context.Background(), s2); err != nil {
		t.Fatal(err)
	}
	if got := m.Settings(); got.Password != "secret" || got.Shutdown.BatteryBelow != 20 {
		t.Fatalf("saved %+v", got)
	}
	// Reloaded from disk.
	if got := New(filepath.Dir(m.Dir)).Settings(); got.Password != "secret" || got.Host != "h" {
		t.Fatalf("reloaded %+v", got)
	}
}

func TestHistoryTiers(t *testing.T) {
	h := newHistory()
	base := int64(1_800_000_000)
	for i := int64(0); i < 40; i++ {
		h.Add(Point{T: base + i*10, Charge: float64(100 - i), OnBatt: 1})
	}
	ps, step, _ := h.Range("hour")
	if step != 10 || len(ps) != 40 {
		t.Fatalf("hour: %d points step %d", len(ps), step)
	}
	ps, _, _ = h.Range("day")
	if len(ps) < 2 || ps[0].OnBatt != 1 {
		t.Fatalf("day %+v", ps)
	}
	if _, _, ok := h.Range("year"); ok {
		t.Fatal("year accepted")
	}
}
