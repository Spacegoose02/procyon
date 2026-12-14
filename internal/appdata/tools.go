package appdata

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools lets the assistant see where app data lives, plan and run a
// tidy-up, fix folder owners and set who can open app data. Anything that
// changes the server asks the user first.
func (m *Module) AITools() []ai.Tool {
	obj := func(props map[string]any, req ...string) map[string]any {
		s := map[string]any{"type": "object", "properties": props}
		if len(req) > 0 {
			s["required"] = req
		}
		return s
	}
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	parse := func(in json.RawMessage, v any) error {
		if len(in) == 0 {
			return nil
		}
		if err := json.Unmarshal(in, v); err != nil {
			return fmt.Errorf("bad input: %v", err)
		}
		return nil
	}
	return []ai.Tool{
		{
			Name: "appdata_overview",
			Description: "Show the app data folders (such as /srv/appdata and CasaOS's /DATA/AppData), which apps keep data in each, " +
				"whether app data is split across folders, copies left behind by a tidy-up, and the users who get access to all app data.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.Overview(ctx) },
		},
		{
			Name: "appdata_plan",
			Description: "Preview a tidy-up that gathers every app's data folders into one app data folder: which folders move (same disk) " +
				"or are copied (another disk), which apps stop and start together, what is skipped and why, and other settings " +
				"(backups, shares) that name the old folders. Changes nothing.",
			Schema: obj(map[string]any{"target": str("Folder to gather app data in. Leave out for the current app data folder.")}),
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var b struct{ Target string }
				if err := parse(in, &b); err != nil {
					return nil, err
				}
				return m.Plan(ctx, b.Target)
			},
		},
		{
			Name: "appdata_tidy",
			Description: "Run the tidy-up from appdata_plan in the background: for each app, stop it, move or copy its folders, point " +
				"the app at the new place, start it and check it is healthy; anything that fails is put back as it was. The target " +
				"becomes the app data folder for new apps. Originals of copied folders are kept. Follow it with appdata_status.",
			Schema:  obj(map[string]any{"target": str("Folder to gather app data in. Leave out for the current app data folder.")}),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var b struct{ Target string }
				if err := parse(in, &b); err != nil {
					return nil, err
				}
				j, err := m.Begin(ctx, b.Target, "assistant")
				if err != nil {
					return nil, err
				}
				return map[string]any{"started": true, "target": j.Target, "steps": len(j.Steps)}, nil
			},
		},
		{
			Name:        "appdata_status",
			Description: "Show the progress or result of the last app data tidy-up, step by step.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				j := m.Current()
				if j == nil {
					return "No tidy-up has run since Procyon started.", nil
				}
				return j, nil
			},
		},
		{
			Name: "appdata_owner_problems",
			Description: "Find app data folders owned by root while the app's container runs as another user, which makes the app " +
				"fail with PermissionError or permission denied.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.Problems(ctx) },
		},
		{
			Name:        "appdata_fix_owner",
			Description: "Give a folder reported by appdata_owner_problems to the user its container runs as (chown -R) and restart the app.",
			Schema:      obj(map[string]any{"path": str("The folder, exactly as appdata_owner_problems reports it.")}, "path"),
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var b struct{ Path string }
				if err := parse(in, &b); err != nil {
					return nil, err
				}
				return m.FixOwner(ctx, b.Path)
			},
		},
		{
			Name: "appdata_set_access",
			Description: "Set the server users (login accounts, not root) who can open all app data, including folders created later. " +
				"Replaces the list. write gives read and write access; database folders and private files stay as they are.",
			Schema: obj(map[string]any{
				"users": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "User names, e.g. [\"alex\"]. Empty removes everyone's access."},
				"write": map[string]any{"type": "boolean", "description": "Read and write (true) or read only (false)."},
			}, "users"),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var b struct {
					Users []string
					Write bool
				}
				if err := parse(in, &b); err != nil {
					return nil, err
				}
				return m.SetAccess(ctx, b.Users, b.Write)
			},
		},
	}
}
