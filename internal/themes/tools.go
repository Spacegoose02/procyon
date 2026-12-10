package themes

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools lets the assistant list and switch themes. Switching changes how
// Procyon looks for everyone, so it asks first.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name:        "themes_list",
			Description: "List Procyon's color themes (built-in ones such as Procyon, Light, Modern, Phosphor, Wasteland, Reactor, Civil Defense, 8-Bit Arcade and Atomic Age; the user's own; and community themes from App Store sources), and which one is active.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				ov, err := m.List(ctx)
				if err != nil {
					return nil, err
				}
				type item struct {
					ID          string `json:"id"`
					Name        string `json:"name"`
					Description string `json:"description,omitempty"`
					Base        string `json:"base"`
					Source      string `json:"source"`
				}
				res := struct {
					Active string `json:"active"`
					Themes []item `json:"themes"`
				}{Active: ov.Active, Themes: []item{}}
				for _, t := range ov.Themes {
					res.Themes = append(res.Themes, item{t.ID, t.Name, t.Description, t.Base, t.Source})
				}
				return res, nil
			},
		},
		{
			Name:        "themes_apply",
			Description: "Switch Procyon's color theme for every browser. The page picks it up on the next load (tell the user to reload).",
			Schema: map[string]any{"type": "object", "required": []string{"id"}, "properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "Theme id from themes_list, e.g. phosphor."},
			}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var r struct {
					ID string `json:"id"`
				}
				if err := json.Unmarshal(in, &r); err != nil {
					return nil, fmt.Errorf("bad input: %v", err)
				}
				t, err := m.Apply(ctx, r.ID)
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("%s is now the active theme. Reload the page to see it.", t.Name), nil
			},
		},
	}
}
