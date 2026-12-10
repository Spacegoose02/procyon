package monitor

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

// Metrics an alert rule can watch, with the unit of its threshold.
var Metrics = map[string]string{
	"cpu":              "%",  // host CPU
	"memory":           "%",  // host memory
	"disk":             "%",  // any filesystem (or Target = mount path)
	"gpu":              "%",  // GPU utilization
	"gpu_temp":         "°C", // GPU temperature
	"container_cpu":    "%",  // one container (or Target = name), percent of one core
	"container_memory": "MB", // one container's memory
}

var metricLabel = map[string]string{
	"cpu": "CPU usage", "memory": "Memory usage", "disk": "Disk usage", "gpu": "GPU usage",
	"gpu_temp": "GPU temperature", "container_cpu": "Container CPU", "container_memory": "Container memory",
}

// Rule raises an alert when Metric stays above Above for For minutes.
type Rule struct {
	ID      string  `json:"id"`
	Metric  string  `json:"metric"`
	Above   float64 `json:"above"`
	For     int     `json:"for"`              // minutes, 0 = at once
	Target  string  `json:"target,omitempty"` // container name or mount path; "" = any
	Enabled bool    `json:"enabled"`
}

// DefaultRules are used until the user saves their own.
func DefaultRules() []Rule {
	return []Rule{
		{ID: "cpu", Metric: "cpu", Above: 90, For: 5, Enabled: true},
		{ID: "memory", Metric: "memory", Above: 90, For: 5, Enabled: true},
		{ID: "disk", Metric: "disk", Above: 90, Enabled: true},
		{ID: "gpu-temp", Metric: "gpu_temp", Above: 85, For: 5, Enabled: true},
	}
}

var ruleID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)

// ValidateRules checks a rule set from the API.
func ValidateRules(rs []Rule) error {
	if len(rs) > 50 {
		return fmt.Errorf("at most 50 alert rules")
	}
	seen := map[string]bool{}
	for _, r := range rs {
		if !ruleID.MatchString(r.ID) {
			return fmt.Errorf("bad rule id %q", r.ID)
		}
		if seen[r.ID] {
			return fmt.Errorf("duplicate rule id %q", r.ID)
		}
		seen[r.ID] = true
		unit, ok := Metrics[r.Metric]
		if !ok {
			return fmt.Errorf("unknown metric %q", r.Metric)
		}
		if r.Above < 0 || (unit == "%" && r.Above > 100 && !strings.HasPrefix(r.Metric, "container_")) || r.Above > 1e7 {
			return fmt.Errorf("%s: threshold %v is out of range", r.ID, r.Above)
		}
		if r.For < 0 || r.For > 1440 {
			return fmt.Errorf("%s: duration must be 0 to 1440 minutes", r.ID)
		}
		if len(r.Target) > 255 || strings.ContainsAny(r.Target, "\x00\n") {
			return fmt.Errorf("%s: bad target", r.ID)
		}
	}
	return nil
}

// Alert is a rule that is currently firing for one subject.
type Alert struct {
	Rule    string    `json:"rule"`
	Metric  string    `json:"metric"`
	Subject string    `json:"subject"` // "host", a mount path, a GPU or container name
	Value   float64   `json:"value"`
	Above   float64   `json:"above"`
	Unit    string    `json:"unit"`
	Since   time.Time `json:"since"`
	Text    string    `json:"text"`
}

// Event is one entry in the event log.
type Event struct {
	T       time.Time `json:"t"`
	Level   string    `json:"level"` // info, warn, err
	Kind    string    `json:"kind"`  // alert, container, system
	Subject string    `json:"subject,omitempty"`
	Text    string    `json:"text"`
}

// Events is a bounded event log, newest last.
type Events struct {
	mu    sync.Mutex
	Max   int
	list  []Event
	dirty bool
	// OnAdd, when set, sees every new event (not ones loaded from disk).
	// Notifications hook in here. Set it before the module runs.
	OnAdd func(Event)
}

// Add appends an event.
func (e *Events) Add(ev Event) {
	if ev.T.IsZero() {
		ev.T = time.Now().UTC()
	}
	e.mu.Lock()
	e.list = append(e.list, ev)
	if over := len(e.list) - e.Max; over > 0 {
		e.list = append(e.list[:0:0], e.list[over:]...)
	}
	e.dirty = true
	hook := e.OnAdd
	e.mu.Unlock()
	if hook != nil {
		hook(ev)
	}
}

// List returns up to limit events, newest first, filtered by minimum level
// and age (0 = any).
func (e *Events) List(limit int, level string, since time.Duration) []Event {
	e.mu.Lock()
	defer e.mu.Unlock()
	rank := map[string]int{"info": 0, "warn": 1, "err": 2}
	min := rank[level]
	res := []Event{}
	for i := len(e.list) - 1; i >= 0 && len(res) < limit; i-- {
		ev := e.list[i]
		if since > 0 && time.Since(ev.T) > since {
			break
		}
		if rank[ev.Level] >= min {
			res = append(res, ev)
		}
	}
	// Docker events carry their own time and can arrive slightly out of order.
	sort.SliceStable(res, func(i, j int) bool { return res[i].T.After(res[j].T) })
	return res
}

func (e *Events) snapshot() ([]Event, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	d := e.dirty
	e.dirty = false
	return append([]Event(nil), e.list...), d
}

func (e *Events) load(l []Event) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.list = l
	if over := len(e.list) - e.Max; over > 0 {
		e.list = e.list[over:]
	}
}

// Alerter evaluates rules against samples.
type Alerter struct {
	mu     sync.Mutex
	rules  []Rule
	over   map[string]time.Time // key -> first time seen above
	active map[string]Alert
	// external alerts come from other modules (UPS) through Raise and Clear.
	external map[string]Alert
	Events   *Events
}

// NewAlerter starts with the given rules.
func NewAlerter(rules []Rule, ev *Events) *Alerter {
	return &Alerter{rules: rules, over: map[string]time.Time{}, active: map[string]Alert{}, external: map[string]Alert{}, Events: ev}
}

// Raise fires (or updates) an alert owned by another module, such as the
// UPS being on battery. It shows with the rule alerts until Clear. Raise
// and Clear log no events: the caller logs its own.
func (a *Alerter) Raise(key string, al Alert) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.external[key] = al
}

// Clear resolves an alert raised with Raise.
func (a *Alerter) Clear(key string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.external, key)
}

// Rules returns the configured rules.
func (a *Alerter) Rules() []Rule {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]Rule{}, a.rules...)
}

// SetRules replaces the rules. Alerts of removed or changed rules resolve
// quietly and are re-evaluated on the next sample.
func (a *Alerter) SetRules(rs []Rule) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rules = rs
	a.over = map[string]time.Time{}
	a.active = map[string]Alert{}
}

// Active lists firing alerts, oldest first.
func (a *Alerter) Active() []Alert {
	a.mu.Lock()
	defer a.mu.Unlock()
	res := make([]Alert, 0, len(a.active)+len(a.external))
	for _, al := range a.active {
		res = append(res, al)
	}
	for _, al := range a.external {
		res = append(res, al)
	}
	sort.Slice(res, func(i, j int) bool {
		if !res[i].Since.Equal(res[j].Since) {
			return res[i].Since.Before(res[j].Since)
		}
		return res[i].Subject < res[j].Subject
	})
	return res
}

// state and restore carry firing alerts across a restart, so an alert that
// is still firing doesn't log a second event.
func (a *Alerter) state() map[string]Alert {
	a.mu.Lock()
	defer a.mu.Unlock()
	res := make(map[string]Alert, len(a.active))
	for k, v := range a.active {
		res[k] = v
	}
	return res
}

func (a *Alerter) restore(st map[string]Alert) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, v := range st {
		rule, _, _ := strings.Cut(k, "|")
		for _, r := range a.rules {
			if r.ID == rule && r.Enabled {
				a.active[k] = v
				a.over[k] = v.Since
			}
		}
	}
}

type reading struct {
	subject string
	value   float64
}

// readings lists the values a rule looks at in this sample.
func readings(r Rule, s Sample, disks []Disk) []reading {
	var res []reading
	match := func(name string) bool { return r.Target == "" || r.Target == name }
	switch r.Metric {
	case "cpu":
		res = append(res, reading{"host", s.CPU})
	case "memory":
		res = append(res, reading{"host", s.MemPct()})
	case "disk":
		for _, d := range disks {
			if match(d.Path) {
				res = append(res, reading{d.Path, d.Pct()})
			}
		}
	case "gpu", "gpu_temp":
		for i, g := range s.GPUs {
			name := fmt.Sprintf("GPU %d (%s)", i, g.Name)
			v := g.Util
			if r.Metric == "gpu_temp" {
				v = g.Temp
			}
			res = append(res, reading{name, v})
		}
	case "container_cpu", "container_memory":
		for name, c := range s.Containers {
			if !match(name) {
				continue
			}
			v := c.CPU
			if r.Metric == "container_memory" {
				v = float64(c.Mem) / 1e6
			}
			res = append(res, reading{name, v})
		}
	}
	return res
}

func fmtVal(v float64, unit string) string {
	if unit == "MB" && v >= 1000 {
		return fmt.Sprintf("%.1f GB", v/1000)
	}
	if unit == "%" {
		return fmt.Sprintf("%.0f%%", v)
	}
	return fmt.Sprintf("%.0f %s", v, unit)
}

// Check evaluates every rule against a sample and current disk usage,
// firing and resolving alerts (each logs an event).
func (a *Alerter) Check(s Sample, disks []Disk, now time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := map[string]bool{}
	for _, r := range a.rules {
		if !r.Enabled {
			continue
		}
		unit := Metrics[r.Metric]
		for _, rd := range readings(r, s, disks) {
			key := r.ID + "|" + rd.subject
			seen[key] = true
			if rd.value <= r.Above {
				delete(a.over, key)
				if al, ok := a.active[key]; ok {
					delete(a.active, key)
					a.Events.Add(Event{T: now, Level: "info", Kind: "alert", Subject: rd.subject,
						Text: fmt.Sprintf("Resolved: %s on %s is back to %s (was above %s for %s)", metricLabel[r.Metric], rd.subject, fmtVal(rd.value, unit), fmtVal(r.Above, unit), now.Sub(al.Since).Round(time.Minute))})
				}
				continue
			}
			first, ok := a.over[key]
			if !ok {
				first = now
				a.over[key] = now
			}
			if al, ok := a.active[key]; ok {
				al.Value = rd.value
				a.active[key] = al
				continue
			}
			if now.Sub(first) < time.Duration(r.For)*time.Minute {
				continue
			}
			text := fmt.Sprintf("%s on %s is %s, above %s", metricLabel[r.Metric], rd.subject, fmtVal(rd.value, unit), fmtVal(r.Above, unit))
			if r.For > 0 {
				text += fmt.Sprintf(" for %d min", r.For)
			}
			a.active[key] = Alert{Rule: r.ID, Metric: r.Metric, Subject: rd.subject, Value: rd.value, Above: r.Above, Unit: unit, Since: first, Text: text}
			a.Events.Add(Event{T: now, Level: "warn", Kind: "alert", Subject: rd.subject, Text: text})
		}
	}
	// A subject that disappeared (container removed, disk unmounted) resolves.
	for key, al := range a.active {
		if !seen[key] {
			delete(a.active, key)
			a.Events.Add(Event{T: now, Level: "info", Kind: "alert", Subject: al.Subject, Text: "Resolved: " + metricLabel[al.Metric] + " on " + al.Subject + " (no longer reported)"})
		}
	}
	for key := range a.over {
		if !seen[key] {
			delete(a.over, key)
		}
	}
}
