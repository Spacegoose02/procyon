package registries

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools lists and removes registry logins. Adding one needs a password,
// which shouldn't pass through a chat, so the assistant sends the user to
// Settings > Registry logins instead.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "registries_list",
			Description: "List the container registries this server has a saved login for (server and user name, never the password). " +
				"An image pull that fails with 'unauthorized' or 'denied' usually needs one. To add a login, tell the user to open " +
				"Settings > Registry logins; don't ask for the password in the chat.",
			Run: func(context.Context, json.RawMessage) (any, error) { return m.List() },
		},
		{
			Name:        "registries_remove",
			Description: "Sign out of a container registry, removing its saved login. Empty server means Docker Hub.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"server": map[string]any{"type": "string", "description": "Registry host, e.g. ghcr.io. Empty for Docker Hub."},
			}},
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Server string }
				if len(input) > 0 && json.Unmarshal(input, &in) != nil {
					return nil, errors.New("bad input")
				}
				if err := m.Remove(ctx, in.Server); err != nil {
					return nil, err
				}
				return "signed out", nil
			},
		},
	}
}
