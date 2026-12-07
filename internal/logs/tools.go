package logs

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
)

// Tool matches ai.Tool from the AI assistant's registry (internal/ai).
// Once that package is on main this becomes `type Tool = ai.Tool`.
type Tool struct {
	Name        string
	Description string
	Schema      map[string]any
	Confirm     bool
	Run         func(ctx context.Context, input json.RawMessage) (any, error)
}

// maxToolOutput keeps tool results small enough for the model.
const maxToolOutput = 12 * 1024

// AITools exposes read-only log tools to the AI assistant.
func (m *Module) AITools() []Tool {
	sourceDesc := "Log source: system (whole journal), kernel, procyon (Procyon's own log), containers (all containers merged), unit:<systemd unit> e.g. unit:ssh.service, or container:<container name>."
	return []Tool{
		{
			Name:        "logs_sources",
			Description: "List the log sources on this server: every Docker container with its state, and systemd services (failed ones first). Use it to find the right name before calling logs_read.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				res := map[string]any{}
				if cs, err := m.R.Containers(ctx); err != nil {
					res["dockerError"] = err.Error()
				} else {
					res["containers"] = cs
				}
				if us, err := m.R.Units(ctx); err != nil {
					res["unitsError"] = err.Error()
				} else {
					var failed, other []string
					for _, u := range us {
						if u.Active == "failed" {
							failed = append(failed, u.Name)
						} else {
							other = append(other, u.Name+" ("+u.Sub+")")
						}
					}
					res["failedUnits"] = failed
					res["units"] = other
				}
				return capJSON(res)
			},
		},
		{
			Name:        "logs_read",
			Description: "Read the newest lines of a server or container log, optionally filtered by time, level and text. Returns plain text, oldest first.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"source": map[string]any{"type": "string", "description": sourceDesc},
					"lines":  map[string]any{"type": "integer", "description": "How many lines (default 200, max 500)."},
					"since":  map[string]any{"type": "string", "description": "Only lines newer than this, e.g. 15m, 1h, 24h, 7d."},
					"level":  map[string]any{"type": "string", "enum": []string{"all", "warn", "err"}, "description": "warn = warnings and errors, err = errors only."},
					"grep":   map[string]any{"type": "string", "description": "Case-insensitive text to search for."},
				},
				"required": []string{"source"},
			},
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Source, Since, Level, Grep string
					Lines                      int
				}
				if err := json.Unmarshal(input, &in); err != nil {
					return nil, fmt.Errorf("bad input: %v", err)
				}
				d, err := ParseSince(in.Since)
				if err != nil {
					return nil, err
				}
				if in.Lines <= 0 {
					in.Lines = 200
				}
				q := Query{Source: in.Source, Lines: in.Lines, Since: d, Level: in.Level, Grep: in.Grep}
				if err := q.Normalize(500); err != nil {
					return nil, err
				}
				lines, err := m.R.Read(ctx, q)
				if err != nil {
					return nil, err
				}
				if len(lines) == 0 {
					return "(no matching lines)", nil
				}
				return textTail(lines), nil
			},
		},
		{
			Name:        "logs_problems",
			Description: "Summarize what looks wrong on the server: failed systemd services, recent warning and error lines from the system journal, and containers that crashed, keep restarting or logged errors. Start here when the user asks what's wrong or why something broke.",
			Schema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"since": map[string]any{"type": "string", "description": "Look back this far (default 1h), e.g. 30m, 6h, 24h."},
				},
			},
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Since string }
				if len(input) > 0 {
					if err := json.Unmarshal(input, &in); err != nil {
						return nil, fmt.Errorf("bad input: %v", err)
					}
				}
				d, err := ParseSince(in.Since)
				if err != nil {
					return nil, err
				}
				return problemsText(m.R.Problems(ctx, d, 30)), nil
			},
		},
	}
}

// textTail renders lines as text, keeping the newest that fit.
func textTail(lines []Line) string {
	var b bytes.Buffer
	_ = WriteText(&b, lines)
	s := b.String()
	if len(s) > maxToolOutput {
		s = s[len(s)-maxToolOutput:]
		if i := strings.IndexByte(s, '\n'); i >= 0 {
			s = s[i+1:]
		}
		s = "(older lines cut)\n" + s
	}
	return s
}

func problemsText(p Problems) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Problems in the last %s\n\n", p.Since)
	if len(p.FailedUnits) > 0 {
		b.WriteString("Failed services:\n")
		for _, u := range p.FailedUnits {
			fmt.Fprintf(&b, "- %s: %s\n", u.Name, u.Description)
		}
		b.WriteString("\n")
	}
	if p.DockerError != "" {
		fmt.Fprintf(&b, "Docker: %s\n\n", p.DockerError)
	}
	for _, c := range p.Containers {
		fmt.Fprintf(&b, "Container %s (%s, %s, image %s):\n", c.Name, c.State, c.Status, c.Image)
		_ = WriteText(&b, tail(c.Lines, 15))
		b.WriteString("\n")
	}
	if p.SystemError != "" {
		fmt.Fprintf(&b, "System journal: %s\n", p.SystemError)
	} else if len(p.System) > 0 {
		b.WriteString("System journal warnings and errors:\n")
		_ = WriteText(&b, tail(p.System, 40))
	}
	if len(p.FailedUnits) == 0 && len(p.Containers) == 0 && len(p.System) == 0 && p.SystemError == "" && p.DockerError == "" {
		b.WriteString("Nothing wrong found.\n")
	}
	s := b.String()
	if len(s) > maxToolOutput {
		s = s[:maxToolOutput] + "\n(cut)"
	}
	return s
}

func capJSON(v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	if len(b) > maxToolOutput {
		return string(b[:maxToolOutput]) + "…(cut)", nil
	}
	return v, nil
}
