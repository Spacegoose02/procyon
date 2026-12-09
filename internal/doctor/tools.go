package doctor

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// toolResult is a compact result for the model.
type toolResult struct {
	ID      string   `json:"id"`
	Group   string   `json:"group"`
	Title   string   `json:"title"`
	Status  string   `json:"status"`
	Summary string   `json:"summary"`
	Details []string `json:"details,omitempty"`
	Fix     *Fix     `json:"fix,omitempty"`
}

func compact(rep *Report, all bool) map[string]any {
	var rs []toolResult
	for _, r := range rep.Results {
		if !all && r.Status == OK {
			continue
		}
		rs = append(rs, toolResult{r.ID, r.Group, r.Title, r.Status, r.Summary, r.Details, r.Fix})
	}
	return map[string]any{"time": rep.Time, "counts": rep.Counts, "results": rs,
		"note": "Statuses: fail and warn need attention; info is for the user to know; skip means the check couldn't run. " +
			"A result with a fix can be fixed with doctor_fix (the user approves it)."}
}

// AITools lets the assistant run the health checks and apply their fixes.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "doctor_check",
			Description: "Run Procyon Doctor's health checks (Docker, apps, port conflicts, disk space, S.M.A.R.T., the pool and parity, " +
				"backups, DNS, internet, clock, memory, failed services, certificates, UPS, updates) and return the problems found, " +
				"each with an id, a summary, details and an optional fix. Use it first when the user asks what's wrong with the server.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"all":     map[string]any{"type": "boolean", "description": "Include passing checks too (default false: problems and notes only)."},
				"refresh": map[string]any{"type": "boolean", "description": "Run the checks again instead of using a report from the last 10 minutes."},
			}},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ All, Refresh bool }
				if len(in) > 0 {
					if err := json.Unmarshal(in, &p); err != nil {
						return nil, err
					}
				}
				rep := m.Last()
				if p.Refresh || rep == nil || m.now().Sub(rep.Time) > maxAge {
					var err error
					if rep, err = m.Run(ctx); err != nil {
						return nil, err
					}
				}
				return compact(rep, p.All), nil
			},
		},
		{
			Name: "doctor_fix",
			Description: "Apply the fix that Procyon Doctor offers for one check, such as starting a stopped app, restarting Docker or a failed " +
				"service, removing unused image layers, syncing parity, running a failed backup, renewing a certificate or turning on time sync. " +
				"Pass the check's id and its fix's action and target exactly as doctor_check returned them. The checks run again afterwards.",
			Confirm: true,
			Schema: map[string]any{"type": "object", "required": []string{"id", "action"}, "properties": map[string]any{
				"id":     map[string]any{"type": "string", "description": "The check's id."},
				"action": map[string]any{"type": "string", "description": "fix.action from doctor_check."},
				"target": map[string]any{"type": "string", "description": "fix.target from doctor_check, if any."},
			}},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ ID, Action, Target string }
				if err := json.Unmarshal(in, &p); err != nil {
					return nil, err
				}
				if len(p.ID) > 300 || len(p.Action) > 40 || len(p.Target) > 300 {
					return nil, fmt.Errorf("input too long")
				}
				out, rep, err := m.ApplyFix(ctx, p.ID, p.Action, p.Target)
				if err != nil {
					if out != "" {
						return nil, fmt.Errorf("%w\n%s", err, out)
					}
					return nil, err
				}
				res := compact(rep, false)
				res["output"] = out
				if r, ok := rep.find(p.ID); ok {
					res["check"] = r.Status + ": " + r.Summary
				} else {
					res["check"] = "The check no longer reports a problem."
				}
				return res, nil
			},
		},
	}
}
