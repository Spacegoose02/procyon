package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools lets the assistant check CasaOS apps and migrate (or retry) one.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "migrate_casaos_scan",
			Description: "List the CasaOS apps on this server and whether each can be moved into Procyon " +
				"(status ready, migrated, conflict or error), with the error of a failed last attempt. " +
				"lastStage 'pull' means an image download failed and CasaOS was left as it was.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				found, list, err := m.Scan(ctx)
				if err != nil {
					return nil, err
				}
				type row struct {
					Name, Title, State, Status, Error, LastError, LastStage string
				}
				rows := []row{}
				for _, c := range list {
					rows = append(rows, row{c.Name, c.Title, c.State, c.Status, c.Error, c.LastError, c.LastStage})
				}
				return map[string]any{"found": found, "apps": rows}, nil
			},
		},
		{
			Name: "migrate_casaos_app",
			Description: "Move one CasaOS app into Procyon, or retry one that failed. Images are downloaded first; if that fails, " +
				"nothing changes. Then the CasaOS copy is stopped and the app starts in Procyon on the same data.",
			Schema: map[string]any{"type": "object", "required": []string{"name"}, "properties": map[string]any{
				"name": map[string]any{"type": "string", "description": "Procyon name from migrate_casaos_scan"},
			}},
			Confirm: true,
			Run: func(ctx context.Context, input json.RawMessage) (any, error) {
				var in struct{ Name string }
				if json.Unmarshal(input, &in) != nil || in.Name == "" {
					return nil, errors.New("name is required")
				}
				ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Minute)
				defer cancel()
				out, err := m.Migrate(ctx, in.Name)
				out = tail(out, 30)
				if err != nil {
					return map[string]string{"error": err.Error(), "log": out}, nil
				}
				return map[string]string{"result": "migrated", "log": out}, nil
			},
		},
	}
}
