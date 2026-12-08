package plugins

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var (
	_ ai.ToolProvider        = (*Module)(nil)
	_ ai.DynamicToolProvider = (*Module)(nil)
)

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

// AITools are the assistant's tools for managing plugins. Installing only
// works from plugin sources, never from a URL the model chose.
func (m *Module) AITools() []ai.Tool {
	id := str("The plugin id.")
	return []ai.Tool{
		{
			Name:        "plugins_list",
			Description: "List installed plugins: version, whether enabled, what they are allowed to do, their settings (secrets hidden), tools and service state.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.List(ctx)
			},
		},
		{
			Name:        "plugins_catalog",
			Description: "List plugins offered by the plugin sources, with installed versions and available updates.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				l, s, err := m.Catalog(ctx, false)
				return map[string]any{"plugins": l, "sources": s}, err
			},
		},
		{
			Name: "plugins_install",
			Description: "Install a plugin from the plugin sources, or update an installed one to the version its source offers. " +
				"Tell the user what the plugin will be allowed to do (plugins_catalog, then this tool's result lists it).",
			Confirm: true,
			Schema:  obj(map[string]any{"id": id}, "id"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ ID string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				ref := Ref{ID: in.ID}
				if r, err := m.UpdateRef(in.ID); err == nil {
					if r.URL != "" {
						return nil, fmt.Errorf("%s was installed from a URL; update it on the Plugins page", in.ID)
					}
					ref = r
				}
				rv, err := m.Review(ctx, ref)
				if err != nil {
					return nil, err
				}
				ref.SHA256 = rv.SHA256
				if _, err := m.Install(ctx, ref); err != nil {
					return nil, err
				}
				return map[string]any{"installed": rv.Manifest.Name + " " + rv.Manifest.Version, "permissions": rv.Permissions,
					"note": "Reload the web page to see the plugin's pages."}, nil
			},
		},
		{
			Name:        "plugins_set_enabled",
			Description: "Turn a plugin on or off. A disabled plugin's pages, tools and service are off.",
			Confirm:     true,
			Schema:      obj(map[string]any{"id": id, "enabled": map[string]any{"type": "boolean"}}, "id", "enabled"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					ID      string
					Enabled bool
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return "Done.", m.SetEnabled(ctx, in.ID, in.Enabled)
			},
		},
		{
			Name:        "plugins_remove",
			Description: "Remove a plugin and stop its service. The plugin's data folder is kept.",
			Confirm:     true,
			Schema:      obj(map[string]any{"id": id}, "id"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ ID string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return "Removed.", m.Remove(ctx, in.ID)
			},
		},
	}
}

// AIDynamicTools are the tools of enabled plugins. Each call POSTs the
// model's input to the plugin's service.
func (m *Module) AIDynamicTools() []ai.Tool {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil
	}
	var res []ai.Tool
	for _, p := range st.Plugins {
		if !p.Enabled {
			continue
		}
		mf, err := m.manifest(p.ID)
		if err != nil || mf.Service == nil {
			continue
		}
		for _, t := range mf.Tools {
			id, path := p.ID, t.Path
			res = append(res, ai.Tool{
				Name:        toolName(p.ID, t.Name),
				Description: "[Plugin " + mf.Name + "] " + t.Description,
				Schema:      t.Schema,
				Confirm:     t.Confirm,
				Run: func(ctx context.Context, input json.RawMessage) (any, error) {
					return m.callTool(ctx, id, path, input)
				},
			})
		}
	}
	return res
}

// callTool POSTs a tool call to a plugin's service. The response is
// returned as JSON when it is JSON, else as text, cut to 16 KB.
func (m *Module) callTool(ctx context.Context, id, path string, input json.RawMessage) (any, error) {
	p, mf, err := m.running(id)
	if err != nil {
		return nil, err
	}
	if len(input) == 0 {
		input = []byte("{}")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "POST", m.serviceURL(p, mf)+path, bytes.NewReader(input))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Procyon-Plugin-Token", p.Token)
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("the plugin's service is not answering: %v", err)
	}
	defer res.Body.Close()
	const max = 16 << 10
	b, _ := io.ReadAll(io.LimitReader(res.Body, max+1))
	cut := len(b) > max
	if cut {
		b = b[:max]
	}
	if res.StatusCode >= 300 {
		return nil, fmt.Errorf("plugin error (%s): %s", res.Status, strings.TrimSpace(string(b)))
	}
	if !cut && json.Valid(b) {
		return json.RawMessage(b), nil
	}
	s := string(b)
	if cut {
		s += "\n(cut at 16 KB)"
	}
	return s, nil
}
