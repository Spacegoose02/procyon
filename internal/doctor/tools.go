package doctor

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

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
	// Dismissed is "snoozed until <time>" or "ignored" when the user hid it.
	Dismissed string `json:"dismissed,omitempty"`
}

func compact(rep *Report, all bool) map[string]any {
	var rs []toolResult
	for _, r := range rep.Results {
		if !all && r.Status == OK {
			continue
		}
		tr := toolResult{ID: r.ID, Group: r.Group, Title: r.Title, Status: r.Status, Summary: r.Summary, Details: r.Details, Fix: r.Fix}
		if d := r.Dismissed; d != nil {
			tr.Dismissed = "ignored"
			if d.Until != nil {
				tr.Dismissed = "snoozed until " + d.Until.Format(time.RFC3339)
			}
		}
		rs = append(rs, tr)
	}
	return map[string]any{"time": rep.Time, "counts": rep.Counts, "results": rs,
		"note": "Statuses: fail and warn need attention; info is for the user to know; skip means the check couldn't run. " +
			"A result with a fix can be fixed with doctor_fix (the user approves it). " +
			"A result marked dismissed was snoozed or ignored by the user: mention it only if it matters to the question."}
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
		{
			Name: "doctor_dismiss",
			Description: "Snooze, ignore or restore one Procyon Doctor finding. mode snooze hides a current problem or warning for " +
				"hours (1 to 2160); ignore hides it until restored; restore brings a snoozed or ignored one back. A hidden finding " +
				"doesn't count in the dashboard banner and logs no events, and comes back if it gets worse. Use the id from doctor_check.",
			Confirm: true,
			Schema: map[string]any{"type": "object", "required": []string{"id", "mode"}, "properties": map[string]any{
				"id":    map[string]any{"type": "string", "description": "The check's id."},
				"mode":  map[string]any{"type": "string", "enum": []string{"snooze", "ignore", "restore"}},
				"hours": map[string]any{"type": "number", "description": "For snooze: how long, 1 to 2160 hours (default 24)."},
			}},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					ID, Mode string
					Hours    float64
				}
				if err := json.Unmarshal(in, &p); err != nil {
					return nil, err
				}
				if len(p.ID) > 300 {
					return nil, fmt.Errorf("input too long")
				}
				var err error
				switch p.Mode {
				case "snooze":
					if p.Hours == 0 {
						p.Hours = 24
					}
					if p.Hours < 1 || p.Hours > MaxSnooze.Hours() {
						return nil, ErrBadSnooze
					}
					_, err = m.Dismiss(p.ID, time.Duration(p.Hours*float64(time.Hour)))
				case "ignore":
					_, err = m.Dismiss(p.ID, 0)
				case "restore":
					_, err = m.Restore(p.ID)
				default:
					return nil, fmt.Errorf("mode must be snooze, ignore or restore")
				}
				if err != nil {
					return nil, err
				}
				return map[string]any{"ok": true, "dismissals": m.Dismissals()}, nil
			},
		},
	}
}
