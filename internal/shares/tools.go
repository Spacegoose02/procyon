package shares

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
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

var accessEnum = map[string]any{"type": "string", "enum": []string{None, Read, Write},
	"description": "none = no access, read = read-only, write = read/write"}

// AITools exposes SMB shares to the AI assistant. Everything that changes
// state needs the user's approval (Confirm).
func (m *Module) AITools() []ai.Tool {
	shareSchema := obj(map[string]any{
		"name":    str("Share name seen on the network: letters, digits, _ . - (max 64)."),
		"path":    str("Absolute folder to share, e.g. /srv/media. Created if missing. System folders are refused."),
		"comment": str("Optional description."),
		"security": map[string]any{"type": "string", "enum": []string{Private, Secure, Public},
			"description": "private = only listed users; secure = guests read, listed users per their access; public = everyone reads and writes."},
		"hidden": map[string]any{"type": "boolean", "description": "Hide from network browsing."},
		"access": map[string]any{"type": "object", "additionalProperties": accessEnum,
			"description": "Map of share user name to none, read or write."},
	}, "name", "path")
	return []ai.Tool{
		{
			Name:        "shares_list",
			Description: "List SMB (Samba) shares with their folder, security mode and per-user access, the share users, and whether Samba is installed and running.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.List(ctx)
			},
		},
		{
			Name:        "shares_create",
			Description: "Create an SMB share for a folder. Use shares_list first to see existing users and shares.",
			Schema:      shareSchema,
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var s Share
				if err := decode(input, &s); err != nil {
					return nil, err
				}
				return m.SaveShare(ctx, "", s)
			},
		},
		{
			Name: "shares_update",
			Description: "Replace an existing SMB share's settings (or rename it with a new name). Send the full share as " +
				"returned by shares_list with your changes; omitted access entries mean no access.",
			Schema: obj(map[string]any{
				"current_name": str("The share's current name."),
				"share":        shareSchema,
			}, "current_name", "share"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct {
					CurrentName string `json:"current_name"`
					Share       Share  `json:"share"`
				}
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if in.CurrentName == "" {
					return nil, fmt.Errorf("current_name is required")
				}
				return m.SaveShare(ctx, in.CurrentName, in.Share)
			},
		},
		{
			Name:        "shares_delete",
			Description: "Stop sharing an SMB share. The folder and its files are kept.",
			Schema:      obj(map[string]any{"name": str("Share name.")}, "name"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.DeleteShare(ctx, in.Name); err != nil {
					return nil, err
				}
				return "Share " + in.Name + " removed. The folder was kept.", nil
			},
		},
		{
			Name:        "shares_set_access",
			Description: "Set one share user's access on one SMB share: none, read (read-only) or write (read/write).",
			Schema: obj(map[string]any{"share": str("Share name."), "user": str("Share user name."), "access": accessEnum},
				"share", "user", "access"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Share, User, Access string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.SetAccess(ctx, in.Share, in.User, in.Access); err != nil {
					return nil, err
				}
				return fmt.Sprintf("%s now has %s access on %s.", in.User, in.Access, in.Share), nil
			},
		},
		{
			Name: "shares_add_user",
			Description: "Add an SMB share user (a Samba user with a no-login Linux account). Ask the user for the password; " +
				"never invent one. An empty password adopts an existing Samba user as is.",
			Schema: obj(map[string]any{
				"name":        str("Lowercase user name."),
				"description": str("Optional, e.g. whose device it is."),
				"password":    str("At least 8 characters."),
			}, "name"),
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name, Description, Password string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				return m.AddUser(ctx, User{Name: in.Name, Description: in.Description}, in.Password)
			},
		},
		{
			Name:        "shares_set_password",
			Description: "Change an SMB share user's password. Ask the user for the new password; never invent one.",
			Schema:      obj(map[string]any{"name": str("Share user name."), "password": str("At least 8 characters.")}, "name", "password"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name, Password string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.SetUserPassword(ctx, in.Name, in.Password); err != nil {
					return nil, err
				}
				return "Password changed for " + in.Name + ".", nil
			},
		},
		{
			Name:        "shares_delete_user",
			Description: "Remove an SMB share user from every share and from Samba. Files are kept.",
			Schema:      obj(map[string]any{"name": str("Share user name.")}, "name"),
			Confirm:     true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name string }
				if err := decode(input, &in); err != nil {
					return nil, err
				}
				if err := m.DeleteUser(ctx, in.Name); err != nil {
					return nil, err
				}
				return "Share user " + in.Name + " removed.", nil
			},
		},
	}
}
