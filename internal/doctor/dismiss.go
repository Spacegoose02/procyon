package doctor

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// A finding the user doesn't want to hear about can be snoozed ("Remind me
// later") or ignored. Either way it moves out of the problem list into the
// page's "Snoozed and ignored" section, stops counting in the dashboard banner
// and Baxter's mood, and logs no events. It comes back when:
//
//   - the snooze ends;
//   - it gets worse (a warning that becomes a problem);
//   - for a snooze only, the check passes in between (so a later failure is
//     news again);
//   - the user restores it.
//
// Dismissals are keyed by result ID ("app:plex", "disk-space:/"), so ignoring
// one app's crash doesn't hide another's. They live in doctor-dismissed.json
// in the state folder (included in configuration backups).

// Dismissal is one snoozed or ignored finding.
type Dismissal struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	// Status is the finding's status when it was dismissed: warn or fail.
	Status string    `json:"status"`
	At     time.Time `json:"at"`
	// Until is when a snooze ends. Nil means ignored until restored.
	Until *time.Time `json:"until,omitempty"`
}

// Ignored reports whether this is a permanent ignore rather than a snooze.
func (d Dismissal) Ignored() bool { return d.Until == nil }

// covers reports whether d hides a finding with this status at time now.
func (d Dismissal) covers(status string, now time.Time) bool {
	if status != Warn && status != Fail {
		return false
	}
	if severity[status] > severity[d.Status] {
		return false // got worse
	}
	return d.Until == nil || now.Before(*d.Until)
}

// MaxSnooze is the longest "Remind me later".
const MaxSnooze = 90 * 24 * time.Hour

// Errors from Dismiss and Restore.
var (
	ErrNotDismissable = errors.New("that finding isn't a current problem or warning; run the checks again")
	ErrBadSnooze      = errors.New("snooze for between 1 hour and 90 days")
	ErrNotDismissed   = errors.New("that finding isn't snoozed or ignored")
	ErrNoStateDir     = errors.New("snoozing isn't available on this server")
)

const dismissFile = "doctor-dismissed.json"

func (m *Module) dismissPath() string { return filepath.Join(m.Dir, dismissFile) }

// loadDismissals reads the dismissals. The file is tiny and read each time,
// so a configuration restore takes effect at once. Callers hold dismissMu.
func (m *Module) loadDismissals() map[string]Dismissal {
	res := map[string]Dismissal{}
	if m.Dir == "" {
		return res
	}
	b, err := os.ReadFile(m.dismissPath())
	if err != nil {
		return res
	}
	var list []Dismissal
	if json.Unmarshal(b, &list) != nil {
		return res
	}
	for _, d := range list {
		if d.ID != "" {
			res[d.ID] = d
		}
	}
	return res
}

// saveDismissals writes the dismissals. Callers hold dismissMu.
func (m *Module) saveDismissals(ds map[string]Dismissal) error {
	if m.Dir == "" {
		return ErrNoStateDir
	}
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(sortedDismissals(ds), "", "  ")
	tmp := m.dismissPath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, m.dismissPath())
}

func sortedDismissals(ds map[string]Dismissal) []Dismissal {
	list := make([]Dismissal, 0, len(ds))
	for _, d := range ds {
		list = append(list, d)
	}
	sort.Slice(list, func(i, j int) bool {
		if !list[i].At.Equal(list[j].At) {
			return list[i].At.After(list[j].At)
		}
		return list[i].ID < list[j].ID
	})
	return list
}

// current drops snoozes that have ended.
func current(ds map[string]Dismissal, now time.Time) map[string]Dismissal {
	for id, d := range ds {
		if d.Until != nil && !now.Before(*d.Until) {
			delete(ds, id)
		}
	}
	return ds
}

// Dismissals returns the snoozed and ignored findings, newest first.
func (m *Module) Dismissals() []Dismissal {
	m.dismissMu.Lock()
	defer m.dismissMu.Unlock()
	return sortedDismissals(current(m.loadDismissals(), m.now()))
}

// Dismiss snoozes a finding in the latest report for d (1 hour to 90 days),
// or ignores it when d is 0. It returns the latest report with the change.
func (m *Module) Dismiss(id string, d time.Duration) (*Report, error) {
	if d != 0 && (d < time.Hour || d > MaxSnooze) {
		return nil, ErrBadSnooze
	}
	m.mu.Lock()
	raw := m.last
	m.mu.Unlock()
	if raw == nil {
		return nil, ErrNotDismissable
	}
	r, ok := raw.find(id)
	if !ok || (r.Status != Warn && r.Status != Fail) {
		return nil, ErrNotDismissable
	}
	now := m.now().UTC()
	dis := Dismissal{ID: r.ID, Title: r.Title, Status: r.Status, At: now}
	if d != 0 {
		until := now.Add(d)
		dis.Until = &until
	}
	m.dismissMu.Lock()
	ds := m.loadDismissals()
	ds[id] = dis
	err := m.saveDismissals(ds)
	m.dismissMu.Unlock()
	if err != nil {
		return nil, err
	}
	return m.Last(), nil
}

// Restore puts a snoozed or ignored finding back. It returns the latest
// report (nil before the first run).
func (m *Module) Restore(id string) (*Report, error) {
	m.dismissMu.Lock()
	ds := m.loadDismissals()
	if _, ok := ds[id]; !ok {
		m.dismissMu.Unlock()
		return nil, ErrNotDismissed
	}
	delete(ds, id)
	err := m.saveDismissals(ds)
	m.dismissMu.Unlock()
	if err != nil {
		return nil, err
	}
	return m.Last(), nil
}

// pruneDismissals drops snoozes that ended, that the finding outgrew, or
// whose check passes now. Ignores stay until the user restores them. Run
// calls it after each run.
func (m *Module) pruneDismissals(rep *Report) {
	if m.Dir == "" {
		return
	}
	m.dismissMu.Lock()
	defer m.dismissMu.Unlock()
	ds := m.loadDismissals()
	now := m.now()
	changed := false
	for id, d := range ds {
		if d.Ignored() {
			continue
		}
		r, ok := rep.find(id)
		if !ok || !d.covers(r.Status, now) {
			delete(ds, id)
			changed = true
		}
	}
	if changed {
		_ = m.saveDismissals(ds)
	}
}

// view returns a copy of a raw report with the current dismissals applied:
// dismissed results carry Dismissed, and Counts leaves them out of warn and
// fail (counting them under "dismissed" instead).
func (m *Module) view(raw *Report) *Report {
	if raw == nil {
		return nil
	}
	now := m.now()
	m.dismissMu.Lock()
	ds := current(m.loadDismissals(), now)
	m.dismissMu.Unlock()
	rep := *raw
	rep.Results = make([]Result, len(raw.Results))
	rep.Counts = map[string]int{OK: 0, Info: 0, Skip: 0, Warn: 0, Fail: 0, "dismissed": 0}
	for i, r := range raw.Results {
		if d, ok := ds[r.ID]; ok && d.covers(r.Status, now) {
			d := d
			r.Dismissed = &d
			rep.Counts["dismissed"]++
		} else {
			rep.Counts[r.Status]++
		}
		rep.Results[i] = r
	}
	rep.Dismissals = sortedDismissals(ds)
	return &rep
}
