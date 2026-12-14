// Package bulk starts and stops every app at once (Start all and Stop all on
// the dashboard's Apps section). Apps start in dependency order, so an app
// starts after the apps it refers to (its database, its MQTT broker, the VPN
// container it routes through), and stop in the reverse order. A run happens
// in the background, one app at a time; the dashboard follows it with
// GET /api/bulk. Update all reuses internal/updates. It implements
// server.Module and ai.ToolProvider.
package bulk

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// AppControl is the part of apps.Manager this module uses.
type AppControl interface {
	List(ctx context.Context) ([]apps.Status, error)
	Action(ctx context.Context, name, action string) (string, error)
}

// Notifier receives events (monitor.Module implements it).
type Notifier interface {
	Notify(level, kind, subject, text string)
}

// Item states.
const (
	Pending = "pending"
	Working = "working"
	Done    = "done"
	Failed  = "failed"
	Skipped = "skipped"
)

// Item is one app in a run.
type Item struct {
	Name  string `json:"name"`
	Title string `json:"title,omitempty"`
	Icon  string `json:"icon,omitempty"`
	State string `json:"state"`
	// After lists the apps in this run that this one waits for (start) or
	// that wait for it (stop), so the UI can say why the order is what it is.
	After  []string `json:"after,omitempty"`
	Detail string   `json:"detail,omitempty"`
}

// Job is one Start all or Stop all run.
type Job struct {
	Action   string    `json:"action"` // start or stop
	Trigger  string    `json:"trigger"`
	Started  time.Time `json:"started"`
	Finished time.Time `json:"finished,omitzero"`
	Done     bool      `json:"done"`
	Items    []Item    `json:"items"`
}

// Counts returns how many items ended in each state.
func (j Job) Counts() map[string]int {
	c := map[string]int{}
	for _, it := range j.Items {
		c[it.State]++
	}
	return c
}

// Module runs bulk start and stop.
type Module struct {
	Apps AppControl
	// Busy, when set, reports apps another feature is working on (an update
	// in progress). They are skipped.
	Busy   func(name string) bool
	Notify Notifier
	// AppTimeout limits one app's start or stop.
	AppTimeout time.Duration

	mu  sync.Mutex
	job *Job
	wg  sync.WaitGroup
}

// New returns a module for the given apps.
func New(a AppControl) *Module { return &Module{Apps: a, AppTimeout: 10 * time.Minute} }

var (
	// ErrBusy means a run is in progress.
	ErrBusy = errors.New("apps are already being started or stopped; wait for that to finish")
	// ErrNothing means no app needs starting or stopping.
	ErrNothing = errors.New("nothing to do")
)

// Eligible reports whether an app in this state is part of a run.
func Eligible(action, state string) bool {
	switch action {
	case "start":
		return state != "running" && state != "restarting"
	case "stop":
		return state == "running" || state == "partial" || state == "restarting" || state == "paused"
	}
	return false
}

// Plan returns the items a run would act on, in the order it would act.
// only, when not empty, limits the run to those apps.
func (m *Module) Plan(ctx context.Context, action string, only []string) ([]Item, error) {
	if action != "start" && action != "stop" {
		return nil, fmt.Errorf("unknown action %q (start or stop)", action)
	}
	list, err := m.Apps.List(ctx)
	if err != nil {
		return nil, err
	}
	byName := map[string]apps.Status{}
	all := make([]apps.App, 0, len(list))
	for _, s := range list {
		byName[s.Name] = s
		all = append(all, s.App)
	}
	for _, n := range only {
		if _, ok := byName[n]; !ok {
			return nil, fmt.Errorf("unknown app %q", n)
		}
	}
	order, deps := Order(all)
	if action == "stop" {
		slices.Reverse(order)
	}
	var picked []string
	for _, n := range order {
		if Eligible(action, byName[n].State) && (len(only) == 0 || slices.Contains(only, n)) {
			picked = append(picked, n)
		}
	}
	items := make([]Item, 0, len(picked))
	for _, n := range picked {
		s := byName[n]
		it := Item{Name: n, Title: s.Title, Icon: s.Icon, State: Pending}
		for _, o := range picked {
			if (action == "start" && deps[n][o]) || (action == "stop" && deps[o][n]) {
				it.After = append(it.After, o)
			}
		}
		if m.Busy != nil && m.Busy(n) {
			it.State, it.Detail = Skipped, "an update is running"
		}
		items = append(items, it)
	}
	return items, nil
}

// Begin plans a run and starts it in the background.
func (m *Module) Begin(ctx context.Context, action string, only []string, trigger string) (Job, error) {
	items, err := m.Plan(ctx, action, only)
	if err != nil {
		return Job{}, err
	}
	if len(items) == 0 {
		return Job{}, ErrNothing
	}
	m.mu.Lock()
	if m.job != nil && !m.job.Done {
		m.mu.Unlock()
		return Job{}, ErrBusy
	}
	j := &Job{Action: action, Trigger: trigger, Started: time.Now(), Items: items}
	m.job = j
	snap := m.snapshot()
	m.mu.Unlock()
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.run(j)
	}()
	return snap, nil
}

// Wait blocks until the current run ends (tests).
func (m *Module) Wait() { m.wg.Wait() }

// Current returns the last run, or nil if none ran since Procyon started.
func (m *Module) Current() *Job {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.job == nil {
		return nil
	}
	j := m.snapshot()
	return &j
}

// snapshot copies the job; m.mu is held.
func (m *Module) snapshot() Job {
	j := *m.job
	j.Items = append([]Item(nil), m.job.Items...)
	return j
}

func (m *Module) set(j *Job, i int, state, detail string) {
	m.mu.Lock()
	j.Items[i].State, j.Items[i].Detail = state, detail
	m.mu.Unlock()
}

func (m *Module) run(j *Job) {
	verb := map[string]string{"start": "Start all", "stop": "Stop all"}[j.Action]
	timeout := m.AppTimeout
	if timeout <= 0 {
		timeout = 10 * time.Minute
	}
	for i := range j.Items {
		m.mu.Lock()
		it := j.Items[i]
		m.mu.Unlock()
		if it.State != Pending {
			continue
		}
		// An update may have begun since the plan.
		if m.Busy != nil && m.Busy(it.Name) {
			m.set(j, i, Skipped, "an update is running")
			continue
		}
		m.set(j, i, Working, "")
		ctx, cancel := context.WithTimeout(context.Background(), timeout)
		out, err := m.Apps.Action(ctx, it.Name, j.Action)
		cancel()
		if err != nil {
			msg := lastLine(out)
			if msg == "" {
				msg = err.Error()
			}
			m.set(j, i, Failed, msg)
			if m.Notify != nil {
				m.Notify.Notify("warning", "apps", it.Name, fmt.Sprintf("%s couldn't %s %s: %s", verb, j.Action, it.Name, msg))
			}
			continue
		}
		m.set(j, i, Done, "")
	}
	m.mu.Lock()
	j.Done, j.Finished = true, time.Now()
	m.mu.Unlock()
}

// lastLine returns the last non-empty line of compose output, which holds
// the error.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			if len(l) > 300 {
				l = l[:300] + "…"
			}
			return l
		}
	}
	return ""
}

// Order sorts apps so each one comes after the apps it refers to, and
// returns the order with the dependencies it found (deps[a][b]: a needs b).
// An app refers to another when the other's name appears as a host name in
// its environment values, its network setting or its compose file
// (DB_HOST=postgres, MQTT_URL=mqtt://mosquitto:1883, network_mode:
// container:gluetun). Ties and cycles fall back to alphabetical order.
func Order(list []apps.App) ([]string, map[string]map[string]bool) {
	names := make([]string, 0, len(list))
	for _, a := range list {
		names = append(names, a.Name)
	}
	sort.Strings(names)
	res := make(map[string]*regexp.Regexp, len(names))
	for _, n := range names {
		res[n] = regexp.MustCompile(`(?i)(?:^|[^a-z0-9_-])` + regexp.QuoteMeta(n) + `(?:$|[^a-z0-9_-])`)
	}
	deps := map[string]map[string]bool{}
	for _, a := range list {
		text := refText(a)
		for _, n := range names {
			if n != a.Name && res[n].MatchString(text) {
				if deps[a.Name] == nil {
					deps[a.Name] = map[string]bool{}
				}
				deps[a.Name][n] = true
			}
		}
	}
	// Kahn's algorithm, picking the alphabetically first ready app each
	// time; on a cycle, the alphabetically first remaining app goes next.
	placed := map[string]bool{}
	order := make([]string, 0, len(names))
	for len(order) < len(names) {
		next := ""
		for _, n := range names {
			if placed[n] {
				continue
			}
			ready := true
			for d := range deps[n] {
				if !placed[d] {
					ready = false
					break
				}
			}
			if ready {
				next = n
				break
			}
		}
		if next == "" {
			for _, n := range names {
				if !placed[n] {
					next = n
					break
				}
			}
		}
		placed[next] = true
		order = append(order, next)
	}
	return order, deps
}

// refText is the part of an app definition that can name another app.
func refText(a apps.App) string {
	var b strings.Builder
	b.WriteString(a.Network)
	b.WriteByte('\n')
	for _, e := range a.Env {
		b.WriteString(e.Value)
		b.WriteByte('\n')
	}
	b.WriteString(a.Compose)
	return b.String()
}
