package mcp

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// ownTools is the prefix of this module's tools. They are for the built-in
// assistant only: an agent can't see or revoke other agents' tokens.
const ownTools = "mcp_"

// AITools lists and revokes access tokens. The assistant can't make one,
// because the secret would end up in the chat.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "mcp_tokens_list",
			Description: "List the access tokens that let AI agents outside Procyon (Claude Code and other MCP clients) use this " +
				"server: id, name, access (read, control = start, stop and restart, or full), expiry and last use, never the token itself. To add an agent, tell the " +
				"user to open Settings > AI agents.",
			Run: func(context.Context, json.RawMessage) (any, error) { return m.tokens.list(), nil },
		},
		{
			Name:        "mcp_tokens_revoke",
			Description: "Revoke an outside AI agent's access token, so it can no longer use this server.",
			Confirm:     true,
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"id": map[string]any{"type": "string", "description": "The token's id, from mcp_tokens_list."},
			}, "required": []string{"id"}},
			Run: func(_ context.Context, input json.RawMessage) (any, error) {
				var in struct{ ID string }
				if json.Unmarshal(input, &in) != nil || in.ID == "" {
					return nil, errors.New("id is required")
				}
				if err := m.revoke(in.ID); err != nil {
					return nil, err
				}
				return "Revoked.", nil
			},
		},
	}
}
