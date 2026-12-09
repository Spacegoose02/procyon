package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"
)

const (
	// DedupeWindow drops a repeat of the same event (kind, subject and text)
	// within this time, such as an app in a crash loop.
	DedupeWindow = 15 * time.Minute
	// HourlyLimit is how many messages one channel sends in an hour. More
	// are dropped and counted, so a flood can't get the channel blocked.
	HourlyLimit = 30
	queueSize   = 200
	historySize = 50
)

// retryAfter is the wait before each retry of a failed delivery.
var retryAfter = []time.Duration{30 * time.Second, 2 * time.Minute}

// Status is what the UI shows for each channel.
type Status struct {
	LastSent  *time.Time `json:"lastSent,omitempty"`
	LastError string     `json:"lastError,omitempty"`
	ErrorAt   *time.Time `json:"errorAt,omitempty"`
	Sent      int        `json:"sent"`
	Dropped   int        `json:"dropped"` // over the hourly limit
}

// Delivery is one entry in the recent deliveries list.
type Delivery struct {
	T       time.Time `json:"t"`
	Channel string    `json:"channel"` // channel name
	Level   string    `json:"level"`
	Title   string    `json:"title"`
	Error   string    `json:"error,omitempty"`
}

// Module serves /api/notify/ and sends notifications. Call go m.Run(ctx),
// then Send from anywhere.
type Module struct {
	Dir      string // <data>/notify
	Hostname func() string
	Now      func() time.Time
	Sender   *Sender
	// Deliver is Sender.Deliver unless a test replaces it.
	Deliver func(ctx context.Context, c Channel, host string, m Message) error

	queue   chan Message
	pending atomic.Int64 // queued or being sent for the first time

	mu       sync.Mutex
	settings Settings
	status   map[string]*Status
	recent   map[string]time.Time   // dedupe key -> last queued
	sent     map[string][]time.Time // channel -> send times in the last hour
	history  []Delivery             // newest first
	overflow int                    // messages dropped because the queue was full
}

// New loads <data>/notify/settings.json.
func New(data, version string) *Module {
	s := &Sender{Version: version}
	m := &Module{
		Dir: filepath.Join(data, "notify"), Sender: s, Deliver: s.Deliver,
		Hostname: func() string { h, _ := os.Hostname(); return h },
		Now:      time.Now,
		queue:    make(chan Message, queueSize),
		status:   map[string]*Status{}, recent: map[string]time.Time{}, sent: map[string][]time.Time{},
	}
	if st, err := Load(data); err == nil {
		m.settings = st
	}
	return m
}

// Load reads saved settings from the Procyon state folder.
func Load(data string) (Settings, error) {
	var st Settings
	b, err := os.ReadFile(filepath.Join(data, "notify", "settings.json"))
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return Settings{}, err
	}
	if err := st.Validate(); err != nil {
		return Settings{}, err
	}
	return st, nil
}

func (m *Module) host() string {
	if h := m.Hostname(); h != "" {
		return h
	}
	return "procyon"
}

// Settings returns a copy of the settings, secrets included.
func (m *Module) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return Settings{Channels: append([]Channel(nil), m.settings.Channels...)}
}

// Save validates and stores settings. Masked secrets keep their saved value.
func (m *Module) Save(st Settings) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range st.Channels {
		if err := st.Channels[i].Unmask(m.settings.Channels); err != nil {
			return err
		}
	}
	if err := st.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	tmp := filepath.Join(m.Dir, "settings.json.tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, filepath.Join(m.Dir, "settings.json")); err != nil {
		return err
	}
	m.settings = st
	return nil
}

// Send queues a message for every channel that wants it. It never blocks:
// when the queue is full the message is dropped. A repeat of the same
// message within DedupeWindow is dropped too.
func (m *Module) Send(msg Message) {
	if msg.Time.IsZero() {
		msg.Time = m.Now()
	}
	if _, ok := levelRank[msg.Level]; !ok {
		msg.Level = "info"
	}
	key := msg.Kind + "\x00" + msg.Subject + "\x00" + msg.Title + "\x00" + msg.Text
	m.mu.Lock()
	if len(m.settings.Channels) == 0 {
		m.mu.Unlock()
		return
	}
	if t, ok := m.recent[key]; ok && msg.Time.Sub(t) < DedupeWindow && msg.Time.Sub(t) >= 0 {
		m.mu.Unlock()
		return
	}
	m.recent[key] = msg.Time
	if len(m.recent) > 500 {
		for k, t := range m.recent {
			if msg.Time.Sub(t) >= DedupeWindow {
				delete(m.recent, k)
			}
		}
	}
	m.mu.Unlock()
	m.pending.Add(1)
	select {
	case m.queue <- msg:
	default:
		m.pending.Add(-1)
		m.mu.Lock()
		m.overflow++
		m.mu.Unlock()
	}
}

// Run delivers queued messages until ctx ends.
func (m *Module) Run(ctx context.Context) {
	for {
		select {
		case <-ctx.Done():
			return
		case msg := <-m.queue:
			m.dispatch(ctx, msg)
			m.pending.Add(-1)
		}
	}
}

// Drain waits up to d for queued messages to go out (first attempts only),
// such as before a shutdown on UPS battery.
func (m *Module) Drain(d time.Duration) {
	end := time.Now().Add(d)
	for m.pending.Load() > 0 && time.Now().Before(end) {
		time.Sleep(50 * time.Millisecond)
	}
}

// dispatch starts one delivery per channel that wants msg.
func (m *Module) dispatch(ctx context.Context, msg Message) {
	host := m.host()
	var wg sync.WaitGroup
	for _, c := range m.Settings().Channels {
		if !c.Accepts(msg) || !m.allow(c.ID, msg.Time) {
			continue
		}
		wg.Add(1)
		go func(c Channel) {
			defer wg.Done()
			m.deliverWithRetry(ctx, c, host, msg)
		}(c)
	}
	// Wait only for the first attempt so Drain means "sent once"; retries
	// continue in the background.
	wg.Wait()
}

// allow applies the hourly limit for one channel.
func (m *Module) allow(id string, now time.Time) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	keep := m.sent[id][:0]
	for _, t := range m.sent[id] {
		if now.Sub(t) < time.Hour {
			keep = append(keep, t)
		}
	}
	m.sent[id] = keep
	if len(keep) >= HourlyLimit {
		m.st(id).Dropped++
		return false
	}
	m.sent[id] = append(keep, now)
	return true
}

func (m *Module) st(id string) *Status {
	s := m.status[id]
	if s == nil {
		s = &Status{}
		m.status[id] = s
	}
	return s
}

// deliverWithRetry makes the first attempt now and retries failures in
// the background.
func (m *Module) deliverWithRetry(ctx context.Context, c Channel, host string, msg Message) {
	err := m.Deliver(ctx, c, host, msg)
	m.record(c, msg, err)
	if err == nil {
		return
	}
	go func() {
		for _, wait := range retryAfter {
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
			// The channel may have been removed or turned off meanwhile.
			cur, ok := m.channel(c.ID)
			if !ok || !cur.Enabled {
				return
			}
			err := m.Deliver(ctx, cur, host, msg)
			m.record(cur, msg, err)
			if err == nil {
				return
			}
		}
		log.Printf("notify: giving up on %q for %q: %v", c.Name, msg.title(), err)
	}()
}

func (m *Module) channel(id string) (Channel, bool) {
	for _, c := range m.Settings().Channels {
		if c.ID == id {
			return c, true
		}
	}
	return Channel{}, false
}

func (m *Module) record(c Channel, msg Message, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.Now()
	s := m.st(c.ID)
	d := Delivery{T: now, Channel: c.Name, Level: msg.Level, Title: msg.title()}
	if err != nil {
		s.LastError, s.ErrorAt = err.Error(), &now
		d.Error = err.Error()
	} else {
		s.LastSent, s.LastError, s.ErrorAt = &now, "", nil
		s.Sent++
	}
	m.history = append([]Delivery{d}, m.history...)
	if len(m.history) > historySize {
		m.history = m.history[:historySize]
	}
}

// Test sends a test message to one channel right away and returns the
// result. Masked secrets are filled in from the saved channel.
func (m *Module) Test(ctx context.Context, c Channel) error {
	if err := c.Unmask(m.Settings().Channels); err != nil {
		return err
	}
	c.Enabled = true
	if err := c.Validate(); err != nil {
		return err
	}
	msg := Message{Level: "info", Kind: "test", Title: "Test notification",
		Text: "Notifications from Procyon reach you here. 🎉", Time: m.Now()}
	err := m.Deliver(ctx, c, m.host(), msg)
	m.record(c, msg, err)
	return err
}

// SendNow delivers msg to every matching channel and waits, without the
// queue, dedupe or limits. The `procyon notify` command uses it.
func (m *Module) SendNow(ctx context.Context, msg Message) (sent int, err error) {
	if msg.Time.IsZero() {
		msg.Time = m.Now()
	}
	var errs []error
	for _, c := range m.Settings().Channels {
		if !c.Accepts(msg) {
			continue
		}
		if e := m.Deliver(ctx, c, m.host(), msg); e != nil {
			errs = append(errs, fmt.Errorf("%s: %w", c.Name, e))
		} else {
			sent++
		}
	}
	return sent, errors.Join(errs...)
}

// View is GET /api/notify/settings.
type View struct {
	Channels []Channel           `json:"channels"`
	Status   map[string]Status   `json:"status"`
	Recent   []Delivery          `json:"recent"`
	Dropped  int                 `json:"dropped,omitempty"` // queue overflow
	Kinds    []map[string]string `json:"kinds"`
	Limits   map[string]int      `json:"limits"`
}

func (m *Module) view() View {
	st := m.Settings()
	m.mu.Lock()
	defer m.mu.Unlock()
	v := View{Channels: []Channel{}, Status: map[string]Status{}, Recent: append([]Delivery{}, m.history...), Dropped: m.overflow,
		Limits: map[string]int{"hourly": HourlyLimit, "dedupeMinutes": int(DedupeWindow / time.Minute)}}
	for _, c := range st.Channels {
		v.Channels = append(v.Channels, c.Masked())
		if s, ok := m.status[c.ID]; ok {
			v.Status[c.ID] = *s
		}
	}
	for _, k := range Kinds {
		v.Kinds = append(v.Kinds, map[string]string{"id": k.ID, "label": k.Label})
	}
	return v
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/notify/settings", authed(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, m.view())
	}))
	mux.Handle("PUT /api/notify/settings", authed(func(w http.ResponseWriter, r *http.Request) {
		var st Settings
		if err := decodeBody(r, &st); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := m.Save(st); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		writeJSON(w, http.StatusOK, m.view())
	}))
	mux.Handle("POST /api/notify/test", authed(func(w http.ResponseWriter, r *http.Request) {
		var c Channel
		if err := decodeBody(r, &c); err != nil {
			writeErr(w, http.StatusBadRequest, err)
			return
		}
		if err := m.Test(r.Context(), c); err != nil {
			writeErr(w, http.StatusBadGateway, err)
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
	}))
}

func decodeBody(r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(nil, r.Body, 256<<10))
	if err := dec.Decode(v); err != nil {
		return fmt.Errorf("bad request: %v", err)
	}
	return nil
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
