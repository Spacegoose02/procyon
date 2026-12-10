package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestParsers(t *testing.T) {
	busy, total := parseProcStat("cpu  100 0 50 800 50 0 0 0 0 0\ncpu0 1 2 3 4\n")
	if busy != 150 || total != 1000 {
		t.Fatalf("procstat %d %d", busy, total)
	}
	mt, ma := parseMeminfo("MemTotal:  1000 kB\nMemFree: 1 kB\nMemAvailable:   400 kB\n")
	if mt != 1024000 || ma != 409600 {
		t.Fatalf("meminfo %d %d", mt, ma)
	}
	nd := `Inter-|   Receive                                                |  Transmit
 face |bytes    packets errs drop fifo frame compressed multicast|bytes    packets errs drop fifo colls carrier compressed
    lo: 999 1 0 0 0 0 0 0 999 1 0 0 0 0 0 0
  eth0: 1000 10 0 0 0 0 0 0 2000 20 0 0 0 0 0 0
veth1: 5 1 0 0 0 0 0 0 5 1 0 0 0 0 0 0`
	rx, tx := parseNetDev(nd, func(n string) bool { return n == "eth0" })
	if rx != 1000 || tx != 2000 {
		t.Fatalf("netdev %d %d", rx, tx)
	}
	ds := "   8       0 sda 10 0 100 0 20 0 200 0 0 0 0\n   8       1 sda1 10 0 100 0 20 0 200 0 0 0 0\n"
	r, w := parseDiskstats(ds, func(n string) bool { return n == "sda" })
	if r != 51200 || w != 102400 {
		t.Fatalf("diskstats %d %d", r, w)
	}
	for in, want := range map[string]uint64{"1.5GiB": 1610612736, "648B": 648, "12.3kB": 12300, "0B": 0, " 2MB ": 2000000, "": 0} {
		if got := parseSize(in); got != want {
			t.Errorf("parseSize(%q) = %d, want %d", in, got, want)
		}
	}
	rows := parseStats("jellyfin\t12.50%\t512MiB / 31.2GiB\t1.2MB / 3kB\n--\t--\t--\t--\nbad line\n")
	if len(rows) != 1 || rows[0].Name != "jellyfin" || rows[0].CPU != 12.5 || rows[0].Mem != 512<<20 || rows[0].RxCum != 1200000 || rows[0].TxCum != 3000 {
		t.Fatalf("stats %+v", rows)
	}
	g := parseNvidia("NVIDIA GeForce RTX 3060, 37, 1024, 12288, 61\nTesla, [N/A], 0, 100, 40\n")
	if len(g) != 2 || g[0].Name != "NVIDIA GeForce RTX 3060" || g[0].Util != 37 || g[0].Mem != 1<<30 || g[0].Temp != 61 || g[1].Util != 0 {
		t.Fatalf("nvidia %+v", g)
	}
}

func TestCollectorRates(t *testing.T) {
	cs := []counters{{cpuBusy: 100, cpuTotal: 1000, memTotal: 1000, memAvail: 250, rx: 0, tx: 0, diskW: 0},
		{cpuBusy: 350, cpuTotal: 2000, memTotal: 1000, memAvail: 250, rx: 10000, tx: 5000, diskW: 20000}}
	i := 0
	ctrs := [][]containerRow{{{Name: "a", CPU: 5, Mem: 10, RxCum: 100, TxCum: 0}}, {{Name: "a", CPU: 7, Mem: 20, RxCum: 1100, TxCum: 500}}}
	c := &Collector{
		Host:       func() counters { return cs[i] },
		Containers: func(context.Context) ([]containerRow, error) { return ctrs[i], nil },
		GPUs:       func(context.Context) []GPUSample { return nil },
	}
	t0 := time.Unix(1000, 0)
	if _, ok := c.Sample(context.Background(), t0); ok {
		t.Fatal("first sample should only prime")
	}
	i = 1
	s, ok := c.Sample(context.Background(), t0.Add(10*time.Second))
	if !ok {
		t.Fatal("no sample")
	}
	if s.CPU != 25 || s.Mem != 750 || s.MemPct() != 75 || s.Rx != 1000 || s.Tx != 500 || s.DiskW != 2000 {
		t.Fatalf("sample %+v", s)
	}
	if a := s.Containers["a"]; a.CPU != 7 || a.Rx != 100 || a.Tx != 50 {
		t.Fatalf("container %+v", a)
	}
}

func TestHistoryDownsampling(t *testing.T) {
	h := NewHistory(10)
	for i := int64(0); i < 400; i++ { // 4000 s
		s := Sample{T: 1_000_200 + i*10, CPU: float64(i % 2 * 100), MemTotal: 100, Mem: 50}
		if i < 30 {
			s.Containers = map[string]CSample{"web": {CPU: 10, Mem: 100, Tx: 1}}
		}
		h.Add(s)
	}
	hour, step, _ := h.Range(RangeHour)
	if step != 10 || len(hour) != 360 {
		t.Fatalf("hour tier %d points step %d", len(hour), step)
	}
	day, step, _ := h.Range(RangeDay)
	if step != 300 {
		t.Fatal(step)
	}
	// 4000 s from 1_000_200 spans buckets starting at 1_000_200 (aligned to 300): 14 buckets incl. pending
	if len(day) != 14 {
		t.Fatalf("day tier %d points", len(day))
	}
	for _, s := range day[:len(day)-1] {
		if s.CPU != 50 || s.T%300 != 0 || s.MemPct() != 50 {
			t.Fatalf("bucket %+v", s)
		}
	}
	cs := Summarize(day, 300)
	if len(cs) != 1 || cs[0].Name != "web" || cs[0].CPU != 10 || cs[0].Mem != 100 {
		t.Fatalf("summary %+v", cs)
	}
	// 30 samples at 1 B/s for 10 s each = 300 bytes sent in total
	if cs[0].Sent < 299 || cs[0].Sent > 301 {
		t.Fatalf("sent %v", cs[0].Sent)
	}
	if _, _, ok := h.Range("year"); ok {
		t.Fatal("unknown range")
	}
}

func TestAlerts(t *testing.T) {
	ev := &Events{Max: 10}
	a := NewAlerter([]Rule{{ID: "cpu", Metric: "cpu", Above: 80, For: 1, Enabled: true}, {ID: "disk", Metric: "disk", Above: 90, Enabled: true},
		{ID: "c", Metric: "container_memory", Above: 100, Target: "db", Enabled: true}}, ev)
	t0 := time.Unix(0, 0)
	hot := Sample{CPU: 95, Containers: map[string]CSample{"db": {Mem: 200e6}, "web": {Mem: 500e6}}}
	disks := []Disk{{Path: "/", Total: 100, Used: 95, Free: 5}, {Path: "/srv", Total: 100, Used: 10, Free: 90}}
	a.Check(hot, disks, t0)
	act := a.Active()
	if len(act) != 2 { // disk and db fire at once, cpu needs a minute
		t.Fatalf("active %+v", act)
	}
	a.Check(hot, disks, t0.Add(61*time.Second))
	if len(a.Active()) != 3 {
		t.Fatalf("cpu should fire: %+v", a.Active())
	}
	a.Check(Sample{CPU: 10}, nil, t0.Add(2*time.Minute))
	if len(a.Active()) != 0 {
		t.Fatalf("all should resolve: %+v", a.Active())
	}
	evs := ev.List(100, "", 0)
	if len(evs) != 6 || !strings.HasPrefix(evs[0].Text, "Resolved") || evs[len(evs)-1].Level != "warn" {
		t.Fatalf("events %+v", evs)
	}
	if n := len(ev.List(100, "warn", 0)); n != 3 {
		t.Fatalf("warn events %d", n)
	}
	if ValidateRules([]Rule{{ID: "x", Metric: "nope"}}) == nil || ValidateRules([]Rule{{ID: "Bad id", Metric: "cpu"}}) == nil ||
		ValidateRules([]Rule{{ID: "x", Metric: "cpu", Above: 101}}) == nil || ValidateRules([]Rule{{ID: "x", Metric: "cpu"}, {ID: "x", Metric: "cpu"}}) == nil {
		t.Fatal("bad rules accepted")
	}
	if err := ValidateRules(append(DefaultRules(), Rule{ID: "c", Metric: "container_cpu", Above: 300})); err != nil {
		t.Fatal(err)
	}
}

func TestDockerEvent(t *testing.T) {
	var d dockerEvent
	_ = json.Unmarshal([]byte(`{"Action":"die","Actor":{"Attributes":{"name":"web","exitCode":"137"}},"time":5}`), &d)
	e, ok := d.toEvent()
	if !ok || e.Level != "warn" || e.Text != "web exited with code 137" {
		t.Fatalf("%+v", e)
	}
	d.Action = "exec_start: sh"
	if _, ok := d.toEvent(); ok {
		t.Fatal("exec should be skipped")
	}
}

func TestPersistAndAPI(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, func() string { return "/" })
	m.Hist.Add(Sample{T: 100, CPU: 12, Containers: map[string]CSample{"web": {CPU: 1}}})
	m.Events.Add(Event{Level: "info", Text: "hello"})
	m.Alerter.Check(Sample{}, []Disk{{Path: "/", Total: 100, Used: 99, Free: 1}}, time.Now())
	if err := m.save(true); err != nil {
		t.Fatal(err)
	}
	m2 := New(dir, func() string { return "/" })
	if s, ok := m2.Hist.Latest(); !ok || s.CPU != 12 {
		t.Fatalf("history not restored: %+v", s)
	}
	if l := m2.Events.List(5, "", 0); len(l) != 2 {
		t.Fatalf("events not restored: %+v", l)
	}
	// The disk alert is still firing after the restart and logs nothing new.
	m2.Alerter.Check(Sample{}, []Disk{{Path: "/", Total: 100, Used: 99, Free: 1}}, time.Now())
	if len(m2.Alerter.Active()) != 1 || len(m2.Events.List(5, "", 0)) != 2 {
		t.Fatalf("alert not restored: %+v", m2.Events.List(5, "", 0))
	}

	mux := http.NewServeMux()
	m2.Routes(mux, func(f http.HandlerFunc) http.Handler { return f })
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
		return w
	}
	w := get("/api/monitor/history?range=hour")
	var hr HistoryResp
	_ = json.Unmarshal(w.Body.Bytes(), &hr)
	if w.Code != 200 || len(hr.Samples) != 1 || hr.Samples[0].Containers != nil || len(hr.Containers) != 1 {
		t.Fatalf("history %d %s", w.Code, w.Body)
	}
	if w := get("/api/monitor/history?range=bad"); w.Code != 400 {
		t.Fatal(w.Code)
	}
	put := func(body string) int {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("PUT", "/api/monitor/alerts", strings.NewReader(body)))
		return w.Code
	}
	if c := put(`[{"id":"x","metric":"cpu","above":50,"enabled":true}]`); c != 200 {
		t.Fatal(c)
	}
	if c := put(`[{"id":"x","metric":"rm -rf","above":50}]`); c != 400 {
		t.Fatal(c)
	}
	if m3 := New(dir, func() string { return "/" }); len(m3.Alerter.Rules()) != 1 {
		t.Fatal("rules not saved")
	}
	// AI tools run and stay small
	for _, tool := range m2.AITools() {
		out, err := tool.Run(context.Background(), json.RawMessage(`{}`))
		if err != nil {
			t.Fatalf("%s: %v", tool.Name, err)
		}
		b, _ := json.Marshal(out)
		if len(b) > 12*1024 || tool.Confirm {
			t.Fatalf("%s: %d bytes, confirm %v", tool.Name, len(b), tool.Confirm)
		}
	}
}

func TestEventsOnAdd(t *testing.T) {
	var got []Event
	e := &Events{Max: 10}
	e.load([]Event{{Kind: "system", Text: "old"}})
	e.OnAdd = func(ev Event) {
		got = append(got, ev)
		_ = e.List(10, "", 0) // the hook may read the log (no deadlock)
	}
	e.Add(Event{Level: "warn", Kind: "backup", Text: "failed"})
	if len(got) != 1 || got[0].Text != "failed" || got[0].T.IsZero() {
		t.Fatalf("hook got %+v", got)
	}
}
