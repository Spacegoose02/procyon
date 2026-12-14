package updates

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Progress is the live state of an app's latest update, for the update
// dialog: the steps, each image's download, the versions and the result.
// It is kept in memory only; the result also goes to the history.
type Progress struct {
	App      string      `json:"app"`
	Trigger  string      `json:"trigger"`
	Started  time.Time   `json:"started"`
	Steps    []Step      `json:"steps"`
	Images   []PullImage `json:"images,omitempty"`
	Versions []Version   `json:"versions,omitempty"`
	Log      []string    `json:"log,omitempty"` // the last things compose did
	Done     bool        `json:"done"`
	Result   *Result     `json:"result,omitempty"`
}

// Step is one stage of an update. State is pending, active, done, failed or
// skipped.
type Step struct {
	ID     string `json:"id"` // pull, recreate, health, rollback
	Label  string `json:"label"`
	State  string `json:"state"`
	Detail string `json:"detail,omitempty"`
}

// PullImage is the download of one image. Percent is 0 to 100.
type PullImage struct {
	Image   string `json:"image"`
	Status  string `json:"status"` // Pulling, Pulled, Error, ...
	Detail  string `json:"detail,omitempty"`
	Percent int    `json:"percent"`
	Layers  int    `json:"layers"`
	Done    int    `json:"layersDone"`
	Current int64  `json:"current"` // bytes downloaded of the layers with a known size
	Total   int64  `json:"total"`

	layers map[string]*layer
	order  []string
}

type layer struct {
	pct            int // 0-100 for the whole layer: download is 80, extract 20
	current, total int64
	done           bool
}

// Version is what one image was before the update and what the update
// brought (the same when nothing changed).
type Version struct {
	Image string `json:"image"`
	From  string `json:"from"`
	To    string `json:"to"`
}

const maxProgressLog = 40

var stepLabels = map[string]string{
	"pull":     "Download the new version",
	"recreate": "Recreate the containers",
	"health":   "Health check",
	"rollback": "Go back to the previous version",
}

// startProgress replaces the app's progress with a fresh one.
func (m *Module) startProgress(name, trigger string) {
	p := &Progress{App: name, Trigger: trigger, Started: m.now()}
	for _, id := range []string{"pull", "recreate", "health"} {
		p.Steps = append(p.Steps, Step{ID: id, Label: stepLabels[id], State: "pending"})
	}
	m.pmu.Lock()
	if m.progress == nil {
		m.progress = map[string]*Progress{}
	}
	m.progress[name] = p
	m.pmu.Unlock()
}

// withProgress runs fn on the app's progress while it is still going. A
// finished progress (say, after a rollback by hand) is left alone.
func (m *Module) withProgress(name string, fn func(p *Progress)) {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	if p := m.progress[name]; p != nil && !p.Done {
		fn(p)
	}
}

// step sets a step's state and detail, adding the step if it isn't listed
// (the rollback step appears only when one happens). Starting a step clears
// the detail left by the one before.
func (m *Module) step(name, id, state, detail string) {
	m.withProgress(name, func(p *Progress) {
		for i := range p.Steps {
			if p.Steps[i].ID == id {
				p.Steps[i].State, p.Steps[i].Detail = state, detail
				return
			}
		}
		p.Steps = append(p.Steps, Step{ID: id, Label: stepLabels[id], State: state, Detail: detail})
	})
}

// detail sets the detail of the step that is running.
func (m *Module) detail(name, text string) {
	m.withProgress(name, func(p *Progress) {
		for i := len(p.Steps) - 1; i >= 0; i-- {
			if p.Steps[i].State == "active" {
				p.Steps[i].Detail = text
				return
			}
		}
	})
}

func (m *Module) logLine(name, text string) {
	m.withProgress(name, func(p *Progress) { p.addLog(text) })
}

func (p *Progress) addLog(text string) {
	if text = strings.TrimSpace(text); text == "" {
		return
	}
	p.Log = append(p.Log, text)
	if len(p.Log) > maxProgressLog {
		p.Log = p.Log[len(p.Log)-maxProgressLog:]
	}
}

func (m *Module) setVersions(name string, v []Version) {
	m.withProgress(name, func(p *Progress) { p.Versions = v })
}

// finishProgress records the result. Steps still pending are skipped and a
// step still running gets the result's state.
func (m *Module) finishProgress(r Result) {
	m.withProgress(r.App, func(p *Progress) {
		end := "done"
		if r.Outcome == "failed" || r.Outcome == "rolled-back" {
			end = "failed"
		}
		for i := range p.Steps {
			switch p.Steps[i].State {
			case "pending":
				p.Steps[i].State = "skipped"
			case "active":
				p.Steps[i].State = end
			}
		}
		r.Output = ""
		p.Result, p.Done = &r, true
	})
}

// GetProgress returns a copy of the app's latest update progress, or nil.
func (m *Module) GetProgress(name string) *Progress {
	m.pmu.Lock()
	defer m.pmu.Unlock()
	p := m.progress[name]
	if p == nil {
		return nil
	}
	c := *p
	c.Steps = append([]Step(nil), p.Steps...)
	c.Images = append([]PullImage(nil), p.Images...)
	c.Versions = append([]Version(nil), p.Versions...)
	c.Log = append([]string(nil), p.Log...)
	return &c
}

// composeEvent is one line of `docker compose --progress json`.
type composeEvent struct {
	ID      string `json:"id"`
	Parent  string `json:"parent_id"`
	Status  string `json:"status"` // Working, Done, Error, Warning
	Text    string `json:"text"`
	Details string `json:"details"`
	Current int64  `json:"current"`
	Total   int64  `json:"total"`
	Percent int    `json:"percent"`
	Error   bool   `json:"error"`
	Message string `json:"message"`
}

func parseEvent(line string) (composeEvent, bool) {
	var ev composeEvent
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, "{") || json.Unmarshal([]byte(line), &ev) != nil {
		return ev, false
	}
	return ev, ev.ID != "" || ev.Error
}

// summary is the readable line an event leaves in the update's output:
// finished or failed images, containers and networks, not layers.
func (ev composeEvent) summary() string {
	switch {
	case ev.Error:
		return ev.Message
	case ev.Parent != "":
		return ""
	case ev.Status == "Error" || ev.Status == "Warning":
		return strings.TrimSpace(ev.ID + " " + ev.Text + ": " + ev.Details)
	case ev.Status == "Done":
		return ev.ID + " " + ev.Text
	}
	return ""
}

// event applies one compose progress event to the app's progress.
func (m *Module) event(name string, ev composeEvent) {
	m.withProgress(name, func(p *Progress) {
		if s := ev.summary(); s != "" {
			p.addLog(s)
		}
		switch {
		case strings.HasPrefix(ev.Parent, "Image "):
			p.image(strings.TrimPrefix(ev.Parent, "Image ")).layer(ev)
		case strings.HasPrefix(ev.ID, "Image "):
			img := p.image(strings.TrimPrefix(ev.ID, "Image "))
			img.Status = ev.Text
			if ev.Status == "Error" || ev.Status == "Warning" {
				img.Detail = ev.Details
			}
			if ev.Status == "Done" {
				img.Percent = 100
			}
		case ev.Parent == "" && ev.ID != "" && ev.Text != "":
			// Containers and networks while recreating.
			for i := len(p.Steps) - 1; i >= 0; i-- {
				if p.Steps[i].State == "active" {
					p.Steps[i].Detail = strings.TrimPrefix(ev.ID, "Container ") + ": " + strings.ToLower(ev.Text)
					break
				}
			}
		}
	})
}

func (p *Progress) image(ref string) *PullImage {
	for i := range p.Images {
		if p.Images[i].Image == ref {
			return &p.Images[i]
		}
	}
	p.Images = append(p.Images, PullImage{Image: ref, Status: "Pulling"})
	return &p.Images[len(p.Images)-1]
}

// layer updates one layer of an image and works out the image's percent:
// downloading is the first 80% of a layer and extracting the rest.
func (img *PullImage) layer(ev composeEvent) {
	if img.layers == nil {
		img.layers = map[string]*layer{}
	}
	l := img.layers[ev.ID]
	if l == nil {
		l = &layer{}
		img.layers[ev.ID] = l
		img.order = append(img.order, ev.ID)
	}
	switch ev.Text {
	case "Downloading":
		l.current, l.total = ev.Current, ev.Total
		if ev.Total > 0 {
			l.pct = int(80 * ev.Current / ev.Total)
		}
	case "Verifying Checksum", "Download complete":
		l.pct = 80
		if l.total > 0 {
			l.current = l.total
		}
	case "Extracting":
		l.pct = max(l.pct, 85)
	case "Pull complete", "Already exists":
		l.pct, l.done = 100, true
		if l.total > 0 {
			l.current = l.total
		}
	}
	img.Layers, img.Done, img.Current, img.Total = len(img.order), 0, 0, 0
	sum := 0
	for _, id := range img.order {
		l := img.layers[id]
		sum += l.pct
		if l.done {
			img.Done++
		}
		img.Current += l.current
		img.Total += l.total
	}
	img.Percent = min(sum/len(img.order), 99) // 100 when compose says Pulled
}

// compose runs a compose command for an update step. When the app store can
// stream, compose's JSON progress feeds the update dialog and the returned
// output is the readable summary; older compose without JSON progress runs
// the plain command.
func (m *Module) compose(ctx context.Context, name string, args ...string) (string, error) {
	cl, ok := m.Apps.(ComposeLiner)
	if !ok {
		return m.Apps.Compose(ctx, name, args...)
	}
	var text strings.Builder
	sawJSON := false
	raw, err := cl.ComposeLines(ctx, name, func(line string) {
		ev, ok := parseEvent(line)
		if !ok {
			if strings.TrimSpace(line) != "" {
				text.WriteString(line + "\n")
				m.logLine(name, line)
			}
			return
		}
		sawJSON = true
		m.event(name, ev)
		if s := ev.summary(); s != "" {
			text.WriteString(s + "\n")
		}
	}, append([]string{"--progress", "json"}, args...)...)
	if err != nil && !sawJSON && strings.Contains(raw, "progress") {
		return m.Apps.Compose(ctx, name, args...)
	}
	return strings.TrimSpace(text.String()), err
}
