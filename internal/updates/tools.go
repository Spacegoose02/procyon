package updates

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

func decode(input json.RawMessage, v any) error {
	if len(input) == 0 {
		input = []byte("{}")
	}
	if err := json.Unmarshal(input, v); err != nil {
		return fmt.Errorf("bad input: %v", err)
	}
	return nil
}

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// aiApp is a small app summary for the model.
type aiApp struct {
	App         string   `json:"app"`
	Status      string   `json:"status"` // update available, up to date, ...
	Images      []string `json:"images"`
	Auto        bool     `json:"autoUpdate,omitempty"`
	CanRollback bool     `json:"canRollback,omitempty"`
	Checked     string   `json:"checked,omitempty"`
	Last        string   `json:"lastResult,omitempty"`
}

func toAI(v AppView) aiApp {
	a := aiApp{App: v.Name, Auto: v.Auto, CanRollback: v.CanRollback, Images: []string{}}
	switch {
	case v.Busy != "":
		a.Status = v.Busy
	case v.Available:
		a.Status = "update available"
	case v.Skipped:
		a.Status = "newer version failed its health check before; skipped"
	case v.Checked.IsZero():
		a.Status = "not checked yet"
	default:
		a.Status = "up to date"
	}
	for _, i := range v.Images {
		s := i.Image + ": " + i.Status
		switch {
		case i.Latest != "":
			s += " (" + i.Version + " → " + i.Latest + ")"
		case i.Version != "":
			s += " (" + i.Version + ")"
		}
		if i.Error != "" {
			s += " (" + i.Error + ")"
		}
		a.Images = append(a.Images, s)
	}
	if !v.Checked.IsZero() {
		a.Checked = v.Checked.Format("2006-01-02 15:04")
	}
	if v.Last != nil {
		a.Last = v.Last.Time.Format("2006-01-02 15:04") + " " + v.Last.Outcome + ": " + v.Last.Text
	}
	return a
}

// AITools exposes app updates to the assistant. Checking only reads
// registries; updating, rolling back and changing settings need approval.
func (m *Module) AITools() []ai.Tool {
	app := str("The app's name (from apps_list or updates_list).")
	return []ai.Tool{
		{
			Name:        "updates_list",
			Description: "List every app with its update status from the last check (update available, up to date, skipped because the new version failed its health check), whether it updates automatically, and the update settings.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				o, err := m.Overview(ctx)
				if err != nil {
					return nil, err
				}
				res := map[string]any{"settings": o.Settings, "apps": []aiApp{}}
				list := []aiApp{}
				for _, v := range o.Apps {
					list = append(list, toAI(v))
				}
				res["apps"] = list
				if !o.LastCheck.IsZero() {
					res["lastCheck"] = o.LastCheck.Format("2006-01-02 15:04")
				}
				if o.Cleanup != nil {
					res["lastImageCleanup"] = o.Cleanup.Time.Format("2006-01-02 15:04") + ": " + o.Cleanup.Text
				}
				return res, nil
			},
		},
		{
			Name:        "updates_system",
			Description: "List the updates for the server itself: Debian packages (security updates first, from the package lists apt last fetched), whether a restart is needed, and whether a newer Procyon is out. Changes nothing. App updates are in updates_list.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.CheckSystem(ctx), nil
			},
		},
		{
			Name:        "updates_check",
			Description: "Ask the image registries whether newer images exist, for one app or (without app) for every app. Changes nothing on the server.",
			Schema:      obj(map[string]any{"app": app}),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ App string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if in.App != "" {
					v, err := m.CheckApp(ctx, in.App)
					if err != nil {
						return nil, err
					}
					return toAI(v), nil
				}
				list, err := m.CheckAll(ctx)
				if err != nil {
					return nil, err
				}
				res := []aiApp{}
				for _, v := range list {
					res = append(res, toAI(v))
				}
				return res, nil
			},
		},
		{
			Name: "updates_update",
			Description: "Update one app to its newest images. If the app was running, Procyon waits for it to be healthy and goes back to the previous version automatically if it isn't. " +
				"Takes up to a few minutes.",
			Schema:  obj(map[string]any{"app": app}, "app"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ App string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				r, err := m.Update(ctx, in.App, "assistant")
				if err != nil && r.Outcome == "" {
					return nil, err
				}
				return map[string]string{"outcome": r.Outcome, "text": r.Text, "output": tail(r.Output, 1500)}, nil
			},
		},
		{
			Name:        "updates_progress",
			Description: "Show the progress of an app's latest update since Procyon started: each step (download, recreate, health check, rollback), image downloads, versions before and after, and the result once done.",
			Schema:      obj(map[string]any{"app": app}, "app"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ App string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				p := m.GetProgress(in.App)
				if p == nil {
					return nil, fmt.Errorf("no update has run for %s since Procyon started", in.App)
				}
				if len(p.Log) > 10 {
					p.Log = p.Log[len(p.Log)-10:]
				}
				return p, nil
			},
		},
		{
			Name:        "updates_rollback",
			Description: "Go back to the version an app had before its last update (only when updates_list shows canRollback). Automatic updates then skip the version rolled back from.",
			Schema:      obj(map[string]any{"app": app}, "app"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ App string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				r, err := m.Rollback(ctx, in.App, "assistant")
				if err != nil && r.Outcome == "" {
					return nil, err
				}
				return map[string]string{"outcome": r.Outcome, "text": r.Text, "output": tail(r.Output, 1500)}, nil
			},
		},
		{
			Name: "updates_cleanup",
			Description: "Remove every Docker image that no container uses (like docker image prune -a), except the images kept so an update can be rolled back. " +
				"Volumes, containers and app data are never touched. Returns how many images were removed and the disk space freed.",
			Confirm: true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				c, err := m.Cleanup(ctx, "assistant")
				if err != nil && c.Text == "" {
					return nil, err
				}
				return map[string]any{"text": c.Text, "removed": c.Removed, "count": c.Count, "freedBytes": c.Freed}, nil
			},
		},
		{
			Name: "updates_settings",
			Description: "Change update settings. Pass only what changes. checkHours: how often to check (0 = by hand only). autoSchedule: cron expression in the server's time zone " +
				"for automatic updates, e.g. \"0 4 * * *\" for 4 AM daily, or \"\" to turn them off. autoAll: update every app on the schedule. autoApps: the apps that update automatically when autoAll is false. " +
				"healthSeconds: how long an updated app has to become healthy before it is rolled back (10 to 900). " +
				"cleanupSchedule: cron expression for removing Docker images no container uses (\"\" turns it off; default weekly, \"30 3 * * 0\"). " +
				"cleanupAfterUpdate: also remove unused images after an update succeeds.",
			Schema: obj(map[string]any{
				"checkHours":         map[string]any{"type": "integer"},
				"autoSchedule":       str("Cron expression, or empty to turn automatic updates off."),
				"autoAll":            map[string]any{"type": "boolean"},
				"autoApps":           map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
				"healthSeconds":      map[string]any{"type": "integer"},
				"cleanupSchedule":    str("Cron expression for the image cleanup, or empty to turn the scheduled cleanup off."),
				"cleanupAfterUpdate": map[string]any{"type": "boolean"},
			}),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				s := m.Settings()
				if err := decode(input, &s); err != nil {
					return nil, err
				}
				return m.SaveSettings(s)
			},
		},
	}
}
