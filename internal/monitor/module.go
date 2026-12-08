package monitor

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"
)

// Interval is how often a sample is taken.
const Interval = 10 * time.Second

// Module serves /api/monitor/ and runs the collector.
type Module struct {
	Dir     string        // state folder: <Dir>/monitor/
	AppData func() string // app data root, always reported as a disk

	Hist    *History
	Col     *Collector
	Events  *Events
	Alerter *Alerter

	mu    sync.RWMutex
	disks []Disk
}

// New loads saved history, events and rules from <data>/monitor.
func New(data string, appdata func() string) *Module {
	m := &Module{
		Dir:     filepath.Join(data, "monitor"),
		AppData: appdata,
		Hist:    NewHistory(int64(Interval / time.Second)),
		Col:     &Collector{Interval: Interval},
		Events:  &Events{Max: 1000},
	}
	var tiers struct{ Tiers []*Tier }
	if readGz(filepath.Join(m.Dir, "history.json.gz"), &tiers) == nil {
		m.Hist.adopt(tiers.Tiers)
	}
	var evs []Event
	if readGz(filepath.Join(m.Dir, "events.json.gz"), &evs) == nil {
		m.Events.load(evs)
	}
	rules := DefaultRules()
	if b, err := os.ReadFile(filepath.Join(m.Dir, "alerts.json")); err == nil {
		var rs []Rule
		if json.Unmarshal(b, &rs) == nil && ValidateRules(rs) == nil {
			rules = rs
		}
	}
	m.Alerter = NewAlerter(rules, m.Events)
	var active map[string]Alert
	if readGz(filepath.Join(m.Dir, "active.json.gz"), &active) == nil {
		m.Alerter.restore(active)
	}
	return m
}

// Run samples until ctx ends and saves state every few minutes.
func (m *Module) Run(ctx context.Context) {
	m.Events.Add(Event{Level: "info", Kind: "system", Text: "Procyon started"})
	go watchDocker(ctx, m.Events)
	tick := time.NewTicker(Interval)
	defer tick.Stop()
	lastSave := time.Now()
	sample := func() {
		sctx, cancel := context.WithTimeout(ctx, Interval-time.Second)
		defer cancel()
		now := time.Now()
		s, ok := m.Col.Sample(sctx, now)
		disks := diskUsage(m.AppData())
		m.mu.Lock()
		m.disks = disks
		m.mu.Unlock()
		if !ok {
			return
		}
		m.Hist.Add(s)
		m.Alerter.Check(s, disks, now)
	}
	sample()
	for {
		select {
		case <-ctx.Done():
			_ = m.save(true)
			return
		case <-tick.C:
			sample()
			full := time.Since(lastSave) >= 5*time.Minute
			if err := m.save(full); err == nil && full {
				lastSave = time.Now()
			}
		}
	}
}

// save writes the event log when it changed and, when full, the history.
func (m *Module) save(full bool) error {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	if evs, dirty := m.Events.snapshot(); dirty {
		if err := writeGz(filepath.Join(m.Dir, "events.json.gz"), evs); err != nil {
			return err
		}
		// Alerts only change together with an event.
		if err := writeGz(filepath.Join(m.Dir, "active.json.gz"), m.Alerter.state()); err != nil {
			return err
		}
	}
	if !full {
		return nil
	}
	m.Hist.mu.RLock()
	defer m.Hist.mu.RUnlock()
	return writeGz(filepath.Join(m.Dir, "history.json.gz"), m.Hist)
}

func writeGz(path string, v any) error {
	tmp := path + ".tmp"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	zw := gzip.NewWriter(f)
	err = json.NewEncoder(zw).Encode(v)
	if cerr := zw.Close(); err == nil {
		err = cerr
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, path)
}

func readGz(path string, v any) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	return json.NewDecoder(zr).Decode(v)
}

// Disks is the latest disk usage.
func (m *Module) Disks() []Disk {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return append([]Disk{}, m.disks...)
}

// Notify logs an event from another module (kind "ups", ...).
func (m *Module) Notify(level, kind, subject, text string) {
	m.Events.Add(Event{Level: level, Kind: kind, Subject: subject, Text: text})
}

// RaiseAlert shows an alert from another module until ClearAlert.
func (m *Module) RaiseAlert(key, metric, subject, text string, since time.Time) {
	m.Alerter.Raise(key, Alert{Rule: key, Metric: metric, Subject: subject, Since: since.UTC(), Text: text})
}

// ClearAlert resolves an alert raised with RaiseAlert.
func (m *Module) ClearAlert(key string) { m.Alerter.Clear(key) }

// Flush writes the event log now (before a poweroff).
func (m *Module) Flush() { _ = m.save(false) }

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/monitor/now", authed(m.now))
	mux.Handle("GET /api/monitor/history", authed(m.history))
	mux.Handle("GET /api/monitor/events", authed(m.events))
	mux.Handle("GET /api/monitor/alerts", authed(m.alerts))
	mux.Handle("PUT /api/monitor/alerts", authed(m.putAlerts))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// Now is the current state: latest sample, disks and firing alerts.
type Now struct {
	Sample      *Sample `json:"sample"`
	Disks       []Disk  `json:"disks"`
	Alerts      []Alert `json:"alerts"`
	DockerError string  `json:"dockerError,omitempty"`
	Interval    int     `json:"interval"`
}

func (m *Module) snapshotNow() Now {
	n := Now{Disks: m.Disks(), Alerts: m.Alerter.Active(), DockerError: m.Col.DockerError(), Interval: int(Interval / time.Second)}
	if s, ok := m.Hist.Latest(); ok {
		n.Sample = &s
	}
	return n
}

func (m *Module) now(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, m.snapshotNow()) }

// HistoryResp is a range of samples (without per-container detail) plus the
// per-container summary over the range.
type HistoryResp struct {
	Range      string          `json:"range"`
	Step       int64           `json:"step"`
	Samples    []Sample        `json:"samples"`
	Containers []ContainerStat `json:"containers"`
}

func (m *Module) rangeData(name string) (HistoryResp, error) {
	ss, step, ok := m.Hist.Range(name)
	if !ok {
		return HistoryResp{}, fmt.Errorf("unknown range %q (use hour, day or month)", name)
	}
	res := HistoryResp{Range: name, Step: step, Containers: Summarize(ss, step), Samples: make([]Sample, len(ss))}
	for i, s := range ss {
		s.Containers = nil
		res.Samples[i] = s
	}
	return res, nil
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = RangeHour
	}
	res, err := m.rangeData(name)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, res)
}

func (m *Module) events(w http.ResponseWriter, r *http.Request) {
	limit := 200
	if s := r.URL.Query().Get("limit"); s != "" {
		n, err := strconv.Atoi(s)
		if err != nil || n < 1 || n > 1000 {
			writeErr(w, 400, errors.New("limit must be 1 to 1000"))
			return
		}
		limit = n
	}
	writeJSON(w, 200, m.Events.List(limit, r.URL.Query().Get("level"), 0))
}

type alertsResp struct {
	Rules   []Rule            `json:"rules"`
	Active  []Alert           `json:"active"`
	Metrics map[string]string `json:"metrics"`
}

func (m *Module) alerts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, alertsResp{Rules: m.Alerter.Rules(), Active: m.Alerter.Active(), Metrics: Metrics})
}

func (m *Module) putAlerts(w http.ResponseWriter, r *http.Request) {
	var rs []Rule
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64*1024))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rs); err != nil {
		writeErr(w, 400, err)
		return
	}
	if rs == nil {
		rs = []Rule{}
	}
	if err := ValidateRules(rs); err != nil {
		writeErr(w, 400, err)
		return
	}
	b, _ := json.MarshalIndent(rs, "", "  ")
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		writeErr(w, 500, err)
		return
	}
	if err := os.WriteFile(filepath.Join(m.Dir, "alerts.json"), b, 0o644); err != nil {
		writeErr(w, 500, err)
		return
	}
	m.Alerter.SetRules(rs)
	m.alerts(w, r)
}
