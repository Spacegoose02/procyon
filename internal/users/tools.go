package users

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
	"github.com/Spacegoose02/procyon/internal/shares"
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

// AITools exposes users to the assistant. Everything that changes state needs
// the user's approval. The admin's password and two-factor sign-in are
// deliberately not exposed.
func (m *Module) AITools() []ai.Tool {
	access := map[string]any{"type": "object",
		"additionalProperties": map[string]any{"type": "string", "enum": []string{shares.None, shares.Read, shares.Write}},
		"description":          "Map of share name to none, read (read-only) or write (read/write). Shares not listed are left as they are."}
	return []ai.Tool{
		{
			Name: "users_list",
			Description: "List user accounts: the admin (root, the only account that signs in to Procyon, and whether two-factor " +
				"sign-in is on) and the users for file sharing, with each user's access to every SMB share.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.List(ctx) },
		},
		{
			Name: "users_create",
			Description: "Add a user for file sharing (a Samba user with a no-login Linux account). They can't sign in to Procyon. " +
				"Ask the user for the password; never invent one.",
			Schema: obj(map[string]any{
				"name":        str("Lowercase user name."),
				"description": str("Optional, e.g. whose device it is."),
				"password":    str("At least 8 characters."),
				"access":      access,
			}, "name", "password"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var n NewUser
				if err := decode(input, &n); err != nil {
					return nil, err
				}
				return m.Create(ctx, n)
			},
		},
		{
			Name: "users_update",
			Description: "Change a user's description, password or share access. Only the fields you send change. " +
				"Ask the user for a new password; never invent one.",
			Schema: obj(map[string]any{
				"name":        str("User name."),
				"description": str("New description."),
				"password":    str("New password, at least 8 characters."),
				"access":      access,
			}, "name"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Name string `json:"name"`
					shares.UserChange
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return m.Update(ctx, in.Name, in.UserChange)
			},
		},
		{
			Name:        "users_delete",
			Description: "Remove a user from every share and from Samba. Their files are kept.",
			Schema:      obj(map[string]any{"name": str("User name.")}, "name"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.Delete(ctx, in.Name); err != nil {
					return nil, err
				}
				return "User " + in.Name + " removed.", nil
			},
		},
	}
}
