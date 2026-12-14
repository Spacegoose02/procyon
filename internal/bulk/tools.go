package bulk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// aiJob is a small summary of a run for the model.
type aiJob struct {
	Action string            `json:"action"`
	Done   bool              `json:"done"`
	Counts map[string]int    `json:"counts"`
	Apps   map[string]string `json:"apps"` // name: state (and why, when it failed or was skipped)
	Order  []string          `json:"order"`
}

func toAI(j Job) aiJob {
	a := aiJob{Action: j.Action, Done: j.Done, Counts: j.Counts(), Apps: map[string]string{}, Order: []string{}}
	for _, it := range j.Items {
		s := it.State
		if it.Detail != "" {
			s += ": " + it.Detail
		}
		a.Apps[it.Name] = s
		a.Order = append(a.Order, it.Name)
	}
	return a
}

// AITools lets the assistant start or stop every app (with approval) and
// follow the run.
func (m *Module) AITools() []ai.Tool {
	list := func(desc string) map[string]any {
		return map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": desc}
	}
	schema := map[string]any{"type": "object", "properties": map[string]any{
		"apps":   list("Only these apps (names from apps_list). Leave out for every app."),
		"except": list("Leave these apps alone."),
	}}
	begin := func(action string) func(ctx context.Context, input json.RawMessage) (any, error) {
		return func(ctx context.Context, input json.RawMessage) (any, error) {
			var in struct{ Apps, Except []string }
			if len(input) > 0 {
				if err := json.Unmarshal(input, &in); err != nil {
					return nil, fmt.Errorf("bad input: %v", err)
				}
			}
			only := in.Apps
			if len(in.Except) > 0 {
				items, err := m.Plan(ctx, action, in.Apps)
				if err != nil {
					return nil, err
				}
				only = []string{}
				for _, it := range items {
					if !slices.Contains(in.Except, it.Name) {
						only = append(only, it.Name)
					}
				}
				if len(only) == 0 {
					return "Nothing to " + action + ": every other app is already " + map[string]string{"start": "running", "stop": "stopped"}[action] + ".", nil
				}
			}
			j, err := m.Begin(ctx, action, only, "assistant")
			if errors.Is(err, ErrNothing) {
				return "Nothing to " + action + ": every app is already " + map[string]string{"start": "running", "stop": "stopped"}[action] + ".", nil
			}
			if err != nil {
				return nil, err
			}
			res := toAI(j)
			return map[string]any{"started": true, "note": "Runs in the background, one app at a time. Use apps_bulk_status to follow it.", "run": res}, nil
		}
	}
	return []ai.Tool{
		{
			Name: "apps_start_all",
			Description: "Start every stopped app (or the ones given), one at a time, in dependency order: an app starts after the apps it refers to, " +
				"such as its database or MQTT broker. Runs in the background.",
			Schema:  schema,
			Confirm: true,
			Run:     begin("start"),
		},
		{
			Name: "apps_stop_all",
			Description: "Stop every running app (or the ones given, or all except some), one at a time, in reverse dependency order. " +
				"App data is kept and the apps stay stopped after a reboot until started again. Runs in the background.",
			Schema:  schema,
			Confirm: true,
			Run:     begin("stop"),
		},
		{
			Name:        "apps_bulk_status",
			Description: "Show the progress or result of the last Start all or Stop all: each app's state (pending, working, done, failed, skipped) in order.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				j := m.Current()
				if j == nil {
					return "No Start all or Stop all has run since Procyon started.", nil
				}
				return toAI(*j), nil
			},
		},
	}
}
