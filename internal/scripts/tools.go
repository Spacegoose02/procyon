package scripts

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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

const scheduleHelp = `"" to run only by hand, "@boot" for once at server start, "@pool" for when the storage pool is mounted, ` +
	`or a cron expression in the server's time zone (5 fields: minute hour day month weekday, or @hourly, @daily, @weekly, @monthly).`

// aiScript is a script summary for the model.
type aiScript struct {
	ID, Name, Description, Schedule, When string
	Paused                                bool   `json:",omitempty"`
	Running                               bool   `json:",omitempty"`
	Next                                  string `json:",omitempty"`
	Last                                  *Run   `json:",omitempty"`
}

// AITools exposes User Scripts to the assistant. Creating, editing, running
// and deleting scripts runs code as root, so each call needs the user's
// approval (Confirm).
func (m *Module) AITools() []ai.Tool {
	ref := str("The script's name or id (from scripts_list).")
	return []ai.Tool{
		{
			Name:        "scripts_list",
			Description: "List User Scripts: bash scripts that run as root by hand, on a cron schedule, at server start or when the storage pool starts. Shows each script's schedule, next run and last result.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				l, err := m.List()
				if err != nil {
					return nil, err
				}
				res := []aiScript{}
				for _, v := range l {
					a := aiScript{ID: v.ID, Name: v.Name, Description: v.Description, Schedule: v.Schedule, When: v.ScheduleText, Paused: v.Paused, Running: v.Running != nil}
					if !v.Next.IsZero() {
						a.Next = v.Next.Format("2006-01-02 15:04")
					}
					if len(v.Runs) > 0 {
						a.Last = &v.Runs[0]
					}
					res = append(res, a)
				}
				return res, nil
			},
		},
		{
			Name:        "scripts_get",
			Description: "Read a User Script's settings and its full script text.",
			Schema:      obj(map[string]any{"script": ref}, "script"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Script string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				d, err := m.Get(in.Script)
				if err != nil {
					return nil, err
				}
				return map[string]any{"id": d.ID, "name": d.Name, "description": d.Description, "schedule": d.Schedule,
					"when": d.ScheduleText, "paused": d.Paused, "timeoutMinutes": d.Timeout, "body": d.Body}, nil
			},
		},
		{
			Name:        "scripts_output",
			Description: "Read the output of a User Script's current or latest run (the last 8 KB), with its exit code and status.",
			Schema:      obj(map[string]any{"script": ref}, "script"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Script string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				o, err := m.Tail(in.Script, "", 8<<10)
				if err != nil {
					return nil, err
				}
				if o.Run == "" {
					return "The script has not run yet.", nil
				}
				return o, nil
			},
		},
		{
			Name: "scripts_save",
			Description: "Create a User Script, or change one when `script` names an existing one. The body is a bash script " +
				"(or any #! interpreter) that runs as root. Omitted fields of an existing script are kept.",
			Confirm: true,
			Schema: obj(map[string]any{
				"script":      str("Existing script's name or id to change. Leave out to create a new script."),
				"name":        str("Script name, 1-64 characters."),
				"description": str("What the script does."),
				"schedule":    str(scheduleHelp),
				"body":        str("The full script text."),
			}),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Script, Name string
					Description  *string
					Schedule     *string
					Body         *string
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				var cur Input
				if in.Script != "" {
					d, err := m.Get(in.Script)
					if err != nil {
						return nil, err
					}
					cur = Input{Name: d.Name, Description: d.Description, Schedule: d.Schedule, Paused: d.Paused, Timeout: d.Timeout}
				}
				if in.Name != "" {
					cur.Name = in.Name
				}
				if in.Description != nil {
					cur.Description = *in.Description
				}
				if in.Schedule != nil {
					cur.Schedule = *in.Schedule
				}
				cur.Body = in.Body
				d, err := m.Save(in.Script, cur)
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Saved script %q (%s).", d.Name, d.ScheduleText), nil
			},
		},
		{
			Name:        "scripts_run",
			Description: "Run a User Script now, wait up to 60 seconds for it to finish, and return its output.",
			Confirm:     true,
			Schema:      obj(map[string]any{"script": ref}, "script"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Script string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				run, err := m.RunNow(in.Script, "assistant")
				if err != nil {
					return nil, err
				}
				deadline := time.Now().Add(60 * time.Second)
				for time.Now().Before(deadline) {
					o, err := m.ReadOutput(in.Script, run, 0, 0)
					if err != nil || !o.Running {
						break
					}
					select {
					case <-ctx.Done():
						return nil, ctx.Err()
					case <-time.After(500 * time.Millisecond):
					}
				}
				o, err := m.Tail(in.Script, run, 8<<10)
				if err != nil {
					return nil, err
				}
				if o.Running {
					o.Text = "(still running after 60 seconds; use scripts_output later)\n" + o.Text
				}
				return o, nil
			},
		},
		{
			Name:        "scripts_stop",
			Description: "Stop a running User Script.",
			Confirm:     true,
			Schema:      obj(map[string]any{"script": ref}, "script"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Script string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return "Stopped.", m.Cancel(in.Script)
			},
		},
		{
			Name:        "scripts_delete",
			Description: "Delete a User Script with its run logs.",
			Confirm:     true,
			Schema:      obj(map[string]any{"script": ref}, "script"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Script string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return "Deleted.", m.Delete(in.Script)
			},
		},
	}
}
