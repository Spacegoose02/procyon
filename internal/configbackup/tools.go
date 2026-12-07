package configbackup

import (
	"context"
	"encoding/json"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools exposes config backups to the assistant. Restoring is left to
// the user in Settings: it replaces the server's configuration and restarts
// Procyon, so it is not something to do from a chat.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "configbackup_info",
			Description: "Describe Procyon's configuration backup: which apps, custom networks and share users a backup would include, " +
				"backups already saved on this server, and the result of the last restore. App data folders are not part of a config backup.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.Info(ctx), nil
			},
		},
		{
			Name: "configbackup_save",
			Description: "Save a configuration backup on this server under <state folder>/config-backups (the newest 10 are kept). " +
				"Tell the user to download it from Settings > Configuration backup, or copy it off the server, so it survives a dead disk.",
			Confirm: true,
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				p, err := m.SaveCopy(ctx)
				if err != nil {
					return nil, err
				}
				return map[string]string{"saved": p}, nil
			},
		},
	}
}
