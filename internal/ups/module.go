package ups

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// PollInterval is how often the UPS is read.
const PollInterval = 5 * time.Second

// commGrace is how long the UPS may be unreachable before it's reported,
// and commShutdown how long it may be unreachable while on battery before
// the server shuts down (the UPS server itself is probably going down).
const (
	commGrace    = 30 * time.Second
	commShutdown = 2 * time.Minute
)

// Notifier receives UPS events and alerts. The Monitoring module implements
// it, so they show in its event log, its alerts and on the dashboard.
type Notifier interface {
	Notify(level, kind, subject, text string)
	RaiseAlert(key, metric, subject, text string, since time.Time)
	ClearAlert(key string)
}

// Runner runs a command and returns its output; tests replace it.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs a command with an argument list (never a shell).
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	return out.Bytes(), err
}

// Module serves /api/ups/ and watches the UPS. It implements server.Module.
type Module struct {
	Dir        string // <data>/ups
	NutDir     string // /etc/nut
	USBRoot    string // /sys/bus/usb/devices
	PoolPath   string // the storage pool, unmounted before poweroff
	MountsFile string // /proc/self/mounts
	Alerts     Notifier
	Flush      func() // saves the event log before poweroff
	Run        Runner
	LookPath   func(string) (string, error)
	Dial       Dial
	Now        func() time.Time
	Sleep      func(time.Duration)

	hist *History

	stopMu      sync.Mutex // held while containers are stopped or started and stopped.json changes
	mu          sync.Mutex
	settings    Settings
	status      *Status
	lastErr     string
	lastOK      time.Time
	failSince   time.Time // first failed read in a row
	commAlerted bool
	onBattSince time.Time
	flags       map[string]bool // LB, RB, OVER we already alerted on
	lastHist    time.Time
	shutdown    *ShutdownState
	wake        chan struct{}
}

// New loads settings and history from <data>/ups.
func New(data string) *Module {
	m := &Module{
		Dir: filepath.Join(data, "ups"), NutDir: "/etc/nut", USBRoot: "/sys/bus/usb/devices",
		MountsFile: "/proc/self/mounts", Run: ExecRunner, LookPath: exec.LookPath, Dial: netDial,
		Now: time.Now, Sleep: time.Sleep, hist: newHistory(), settings: DefaultSettings(),
		flags: map[string]bool{}, wake: make(chan struct{}, 1),
	}
	if b, err := os.ReadFile(filepath.Join(m.Dir, "settings.json")); err == nil {
		s := DefaultSettings()
		if json.Unmarshal(b, &s) == nil && s.Validate() == nil {
			m.settings = s
		}
	}
	var h struct{ Tiers []*tier }
	if readGz(filepath.Join(m.Dir, "history.json.gz"), &h) == nil {
		m.hist.adopt(h.Tiers)
	}
	return m
}

// Settings returns the current settings.
func (m *Module) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

func (m *Module) notify(level, text string) {
	if m.Alerts != nil {
		m.Alerts.Notify(level, "ups", "UPS", text)
	}
}

func (m *Module) raise(key, text string, since time.Time) {
	if m.Alerts != nil {
		m.Alerts.RaiseAlert(key, "ups", "UPS", text, since)
	}
}

func (m *Module) clear(key string) {
	if m.Alerts != nil {
		m.Alerts.ClearAlert(key)
	}
}

// Read reads the UPS once with the given settings.
func (m *Module) Read(ctx context.Context, s Settings) (Status, error) {
	var st Status
	var err error
	switch s.Mode {
	case ModeOff:
		return Status{}, errors.New("no UPS is set up")
	case ModeApcupsd:
		st, err = ReadApcupsd(ctx, m.Dial, s.addr())
		if err == nil && st.Has("COMMLOST") {
			err = errors.New("apcupsd lost contact with the UPS")
		}
	case ModeUSB:
		st, err = ReadNUT(ctx, m.Dial, s.addr(), LocalName, "", "")
	default:
		st, err = ReadNUT(ctx, m.Dial, s.addr(), s.Name, s.User, s.Password)
	}
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) || strings.Contains(err.Error(), "connection refused") {
			err = fmt.Errorf("can't reach %s: %w", s.addr(), err)
		}
		return Status{}, err
	}
	st.T = m.Now().UTC()
	return st, nil
}

// RunLoop polls the UPS until ctx ends.
func (m *Module) RunLoop(ctx context.Context) {
	tick := time.NewTicker(PollInterval)
	defer tick.Stop()
	save := time.NewTicker(5 * time.Minute)
	defer save.Stop()
	// After a configuration restore (or a reinstall) the settings say USB
	// but /etc/nut isn't ours yet: set NUT up again.
	if s := m.Settings(); s.Mode == ModeUSB && !m.nutConfigured() {
		if err := m.configureNUT(ctx, s); err != nil {
			m.notify("warn", "UPS: couldn't set up NUT for the USB UPS: "+err.Error())
		}
	}
	for {
		m.poll(ctx)
		select {
		case <-ctx.Done():
			_ = m.saveHistory()
			return
		case <-save.C:
			_ = m.saveHistory()
		case <-m.wake:
		case <-tick.C:
		}
	}
}

func (m *Module) poll(ctx context.Context) {
	s := m.Settings()
	if s.Mode == ModeOff {
		m.reset()
		return
	}
	rctx, cancel := context.WithTimeout(ctx, PollInterval*2)
	st, err := m.Read(rctx, s)
	cancel()
	m.observe(s, st, err)
}

// reset forgets the UPS state (no UPS configured).
func (m *Module) reset() {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.status, m.lastErr, m.failSince, m.onBattSince = nil, "", time.Time{}, time.Time{}
	if m.commAlerted {
		m.commAlerted = false
		m.clear("ups-comm")
	}
	for f := range m.flags {
		m.clear("ups-" + strings.ToLower(f))
	}
	m.clear("ups-power")
	m.flags = map[string]bool{}
}

var flagText = map[string]string{
	"LB":     "UPS battery is low",
	"RB":     "UPS says its battery needs replacing",
	"OVER":   "UPS is overloaded",
	"BYPASS": "UPS is on bypass: the load isn't protected",
}

// observe updates state from one reading (or failed reading), logs events,
// raises and clears alerts, and starts a shutdown when a rule says so.
func (m *Module) observe(s Settings, st Status, err error) {
	now := m.Now()
	var reason string
	m.mu.Lock()
	if err != nil {
		m.lastErr = err.Error()
		if m.failSince.IsZero() {
			m.failSince = now
		}
		down := now.Sub(m.failSince)
		if down >= commGrace && !m.commAlerted {
			m.commAlerted = true
			m.notify("warn", "UPS: lost contact: "+err.Error())
			m.raise("ups-comm", "Lost contact with the UPS: "+err.Error(), m.failSince)
		}
		if m.status != nil && m.status.OnBattery && down >= commShutdown && s.Shutdown.Enabled {
			reason = fmt.Sprintf("contact with the UPS was lost for %s while it was on battery", fmtDur(down))
		}
		m.mu.Unlock()
		if reason != "" {
			go m.shutdownServer(reason, s.Shutdown)
		}
		return
	}
	m.lastErr, m.failSince, m.lastOK = "", time.Time{}, now
	if m.commAlerted {
		m.commAlerted = false
		m.notify("info", "UPS: contact restored")
		m.clear("ups-comm")
	}
	if st.OnBattery && m.onBattSince.IsZero() {
		m.onBattSince = now
		m.notify("warn", "UPS: power lost, running on battery ("+st.Summary()+")")
		m.raise("ups-power", "Power lost: the UPS is on battery", now)
	} else if !st.OnBattery && !m.onBattSince.IsZero() {
		m.notify("info", "UPS: power restored after "+fmtDur(now.Sub(m.onBattSince))+" on battery")
		m.clear("ups-power")
		m.onBattSince = time.Time{}
	}
	for f, text := range flagText {
		key := "ups-" + strings.ToLower(f)
		if st.Has(f) && !m.flags[f] {
			m.flags[f] = true
			m.notify("warn", text)
			m.raise(key, text, now)
		} else if !st.Has(f) && m.flags[f] {
			delete(m.flags, f)
			m.notify("info", "Resolved: "+text)
			m.clear(key)
		}
	}
	m.status = &st
	since := m.onBattSince
	if now.Sub(m.lastHist) >= 10*time.Second {
		m.lastHist = now
		p := Point{T: now.Unix(), Charge: max(st.Charge, 0), Load: max(st.Load, 0), Runtime: float64(max(st.Runtime, 0)), InputV: st.InputV}
		if st.OnBattery {
			p.OnBatt = 1
		}
		m.hist.Add(p)
	}
	m.mu.Unlock()
	if reason := Decide(s.Shutdown, st, since, now); reason != "" {
		go m.shutdownServer(reason, s.Shutdown)
	}
}

// State is GET /api/ups.
type State struct {
	Settings    Settings       `json:"settings"`
	Status      *Status        `json:"status"`
	Summary     string         `json:"summary,omitempty"`
	Error       string         `json:"error,omitempty"`
	LastOK      *time.Time     `json:"lastOk,omitempty"`
	OnBattSince *time.Time     `json:"onBatterySince,omitempty"`
	Shutdown    *ShutdownState `json:"shutdown,omitempty"`
	Drivers     []string       `json:"drivers"`
}

// passwordMask stands in for a saved password in GET responses. Sending it
// back in a PUT keeps the saved password.
const passwordMask = "********"

func (m *Module) state() State {
	m.mu.Lock()
	defer m.mu.Unlock()
	s := m.settings
	if s.Password != "" {
		s.Password = passwordMask
	}
	if s.SharePassword != "" {
		s.SharePassword = passwordMask
	}
	res := State{Settings: s, Error: m.lastErr, Drivers: Drivers}
	if m.status != nil {
		st := *m.status
		st.Raw = nil
		res.Status, res.Summary = &st, st.Summary()
	}
	if !m.lastOK.IsZero() {
		t := m.lastOK
		res.LastOK = &t
	}
	if !m.onBattSince.IsZero() {
		t := m.onBattSince
		res.OnBattSince = &t
	}
	if m.shutdown != nil {
		sd := *m.shutdown
		res.Shutdown = &sd
	}
	return res
}

// Save validates and stores settings, and configures the local NUT server
// for a USB UPS (or stops it when the UPS is no longer USB).
func (m *Module) Save(ctx context.Context, s Settings) error {
	old := m.Settings()
	if s.Password == passwordMask {
		s.Password = old.Password
	}
	if s.SharePassword == passwordMask {
		s.SharePassword = old.SharePassword
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(s, "", "  ")
	if err := os.WriteFile(filepath.Join(m.Dir, "settings.json"), b, 0o600); err != nil {
		return err
	}
	m.mu.Lock()
	m.settings = s
	m.mu.Unlock()
	var err error
	if s.Mode == ModeUSB {
		err = m.configureNUT(ctx, s)
	} else if old.Mode == ModeUSB {
		m.unconfigureNUT(ctx)
	}
	if old.Mode != s.Mode || old.addr() != s.addr() || old.Name != s.Name {
		m.reset()
	}
	select {
	case m.wake <- struct{}{}:
	default:
	}
	return err
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/ups", authed(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, m.state()) }))
	mux.Handle("PUT /api/ups", authed(m.put))
	mux.Handle("POST /api/ups/test", authed(m.test))
	mux.Handle("GET /api/ups/usb", authed(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, nonNil(DetectUSB(m.USBRoot)))
	}))
	mux.Handle("GET /api/ups/history", authed(m.history))
}

func nonNil(d []USBDevice) []USBDevice {
	if d == nil {
		return []USBDevice{}
	}
	return d
}

func decodeSettings(w http.ResponseWriter, r *http.Request) (Settings, error) {
	s := DefaultSettings()
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16*1024))
	dec.DisallowUnknownFields()
	err := dec.Decode(&s)
	return s, err
}

func (m *Module) put(w http.ResponseWriter, r *http.Request) {
	s, err := decodeSettings(w, r)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := m.Save(r.Context(), s); err != nil {
		code := 500
		if m.Settings().Mode != s.Mode || s.Validate() != nil {
			code = 400
		}
		writeErr(w, code, err)
		return
	}
	writeJSON(w, 200, m.state())
}

// TestResult is POST /api/ups/test: one reading with unsaved settings.
type TestResult struct {
	Status  *Status           `json:"status,omitempty"`
	Summary string            `json:"summary,omitempty"`
	Names   map[string]string `json:"names,omitempty"` // UPSes on a NUT server
}

func (m *Module) test(w http.ResponseWriter, r *http.Request) {
	s, err := decodeSettings(w, r)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	if s.Password == passwordMask {
		s.Password = m.Settings().Password
	}
	if s.SharePassword == passwordMask {
		s.SharePassword = m.Settings().SharePassword
	}
	if err := s.Validate(); err != nil {
		writeErr(w, 400, err)
		return
	}
	if s.Mode == ModeOff {
		writeErr(w, 400, errors.New("choose how the UPS is connected"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	res := TestResult{}
	if s.Mode == ModeNUT {
		res.Names, _ = NUTList(ctx, m.Dial, s.addr())
	}
	st, err := m.Read(ctx, s)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	st.Raw = nil
	res.Status, res.Summary = &st, st.Summary()
	writeJSON(w, 200, res)
}

// HistoryResp is GET /api/ups/history.
type HistoryResp struct {
	Range  string  `json:"range"`
	Step   int64   `json:"step"`
	Points []Point `json:"points"`
}

func (m *Module) history(w http.ResponseWriter, r *http.Request) {
	name := r.URL.Query().Get("range")
	if name == "" {
		name = "hour"
	}
	ps, step, ok := m.hist.Range(name)
	if !ok {
		writeErr(w, 400, fmt.Errorf("unknown range %q (use hour, day or month)", name))
		return
	}
	writeJSON(w, 200, HistoryResp{Range: name, Step: step, Points: ps})
}

func (m *Module) saveHistory() error {
	if m.Settings().Mode == ModeOff {
		return nil
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	m.hist.mu.RLock()
	defer m.hist.mu.RUnlock()
	return writeGz(filepath.Join(m.Dir, "history.json.gz"), m.hist)
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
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

func writeFile0600(dir, name string, b []byte) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, name), b, 0o600)
}

// Snapshot is what GET /api/ups returns, for other modules (Doctor).
func (m *Module) Snapshot() State { return m.state() }
