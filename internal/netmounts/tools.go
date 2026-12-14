package netmounts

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

var typeEnum = map[string]any{"type": "string", "enum": []string{SMB, NFS}, "description": "smb (Windows, Samba, most NAS) or nfs"}

// AITools lets the assistant find and mount shares from other machines.
// Anything that mounts, unmounts or changes fstab needs the user's approval.
func (m *Module) AITools() []ai.Tool {
	nameOnly := obj(map[string]any{"name": str("The network share's folder name under /mnt/remotes.")}, "name")
	return []ai.Tool{
		{
			Name:        "netmounts_list",
			Description: "List SMB and NFS shares from other machines that are set up to mount under /mnt/remotes, with mount status, space used and whether they mount at boot. Also says whether the SMB and NFS client tools are installed.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.List()
			},
		},
		{
			Name:        "netmounts_scan",
			Description: "Search the local network for machines that answer on the SMB (445) or NFS (2049) port. Takes up to 20 seconds.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.Scan(ctx)
			},
		},
		{
			Name:        "netmounts_browse",
			Description: "List the shares an SMB server offers, or the exports of an NFS server. SMB servers often need a user name and password; without them the server is asked as a guest.",
			Schema: obj(map[string]any{
				"type": typeEnum, "host": str("Server name or IPv4 address."),
				"username": str("SMB user name (optional)."), "password": str("SMB password (optional)."),
				"domain": str("SMB domain or workgroup (optional)."),
			}, "type", "host"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var req BrowseRequest
				if err := decode(input, &req); err != nil {
					return nil, err
				}
				req.Name = ""
				return m.Browse(ctx, req)
			},
		},
		{
			Name: "netmounts_add",
			Description: "Mount a share from another machine at /mnt/remotes/<name> and remember it. With atBoot it is added to fstab (nofail) and retried every 5 minutes. " +
				"Use netmounts_browse first to get the exact share name.",
			Confirm: true,
			Schema: obj(map[string]any{
				"name": str("Folder name under /mnt/remotes: letters, digits, _ . - (max 64)."),
				"type": typeEnum, "host": str("Server name or IPv4 address."),
				"share":    str("SMB share name (like Media), or NFS export path (like /volume1/media)."),
				"username": str("SMB user name; empty mounts as guest."), "password": str("SMB password."),
				"domain":   str("SMB domain (optional)."),
				"readOnly": map[string]any{"type": "boolean"},
				"atBoot":   map[string]any{"type": "boolean", "description": "Mount again after a restart (default true)."},
			}, "name", "type", "host", "share"),
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var b struct {
					Remote
					Password *string `json:"password"`
					AtBoot   *bool   `json:"atBoot"`
				}
				if err := decode(input, &b); err != nil {
					return nil, err
				}
				b.Remote.AtBoot = b.AtBoot == nil || *b.AtBoot
				return m.Save(ctx, "", b.Remote, b.Password)
			},
		},
		{
			Name:        "netmounts_remove",
			Description: "Unmount a network share and forget it (removes its fstab line and saved login). Files on the other machine are not touched.",
			Confirm:     true,
			Schema:      nameOnly,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var b struct{ Name string }
				if err := decode(input, &b); err != nil {
					return nil, err
				}
				return "removed", m.Delete(ctx, b.Name)
			},
		},
		{
			Name:        "netmounts_mount",
			Description: "Mount a saved network share now (for example after the other machine was off).",
			Confirm:     true,
			Schema:      nameOnly,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var b struct{ Name string }
				if err := decode(input, &b); err != nil {
					return nil, err
				}
				return m.SetMounted(ctx, b.Name, true)
			},
		},
		{
			Name:        "netmounts_unmount",
			Description: "Unmount a saved network share now. It stays saved and mounts again at boot if set to.",
			Confirm:     true,
			Schema:      nameOnly,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var b struct{ Name string }
				if err := decode(input, &b); err != nil {
					return nil, err
				}
				return m.SetMounted(ctx, b.Name, false)
			},
		},
	}
}
