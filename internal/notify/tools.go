package notify

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// aiChannel is a channel for the model: no secrets, no addresses.
type aiChannel struct {
	ID, Name, Type, MinLevel string
	Enabled                  bool
	Kinds                    []string `json:",omitempty"`
	Target                   string   `json:",omitempty"` // ntfy server or email server (topics and addresses stay private)
	Status                   *Status  `json:",omitempty"`
}

// AITools exposes notifications to the assistant. Listing is read-only;
// sending a test or a message needs the user's approval.
func (m *Module) AITools() []ai.Tool {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	return []ai.Tool{
		{
			Name: "notify_channels",
			Description: "List the notification channels (ntfy, email, Discord, webhook) that send Procyon's events outside Procyon: " +
				"which levels and kinds each gets, when it last sent, its last error, and the most recent deliveries. Secrets are never shown.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				v := m.view()
				res := map[string]any{"recent": v.Recent}
				if len(v.Recent) > 10 {
					res["recent"] = v.Recent[:10]
				}
				var list []aiChannel
				for _, c := range v.Channels {
					a := aiChannel{ID: c.ID, Name: c.Name, Type: c.Type, MinLevel: c.MinLevel, Enabled: c.Enabled, Kinds: c.Kinds}
					switch c.Type {
					case TypeNtfy:
						if u, err := url.Parse(c.URL); err == nil {
							a.Target = u.Host
						}
					case TypeEmail:
						a.Target = fmt.Sprintf("%d recipient(s) via %s", len(c.To), c.Host)
					}
					if s, ok := v.Status[c.ID]; ok {
						a.Status = &s
					}
					list = append(list, a)
				}
				res["channels"] = list
				if len(list) == 0 {
					res["note"] = "No channels yet. The user adds them in Settings, Notifications."
				}
				return res, nil
			},
		},
		{
			Name:        "notify_test",
			Description: "Send a test notification to one channel now and report whether it arrived at the service.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"channel": str("The channel's id or name (from notify_channels)."),
			}, "required": []string{"channel"}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Channel string }
				if err := json.Unmarshal(in, &p); err != nil {
					return nil, err
				}
				for _, c := range m.Settings().Channels {
					if c.ID == p.Channel || strings.EqualFold(c.Name, p.Channel) {
						if err := m.Test(ctx, c.Masked()); err != nil {
							return nil, err
						}
						return "Test sent to " + c.Name + ".", nil
					}
				}
				return nil, fmt.Errorf("no channel %q", p.Channel)
			},
		},
		{
			Name: "notify_send",
			Description: "Send a message to the user through their notification channels (those that accept the level), " +
				"for example a summary they asked to receive on their phone.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"title": str("A short headline."),
				"text":  str("The message, up to 2000 characters."),
				"level": map[string]any{"type": "string", "enum": []string{"info", "warn", "err"}, "description": "Default info."},
			}, "required": []string{"text"}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Title, Text, Level string }
				if err := json.Unmarshal(in, &p); err != nil {
					return nil, err
				}
				p.Text = strings.TrimSpace(p.Text)
				if p.Text == "" || len(p.Text) > 2000 || len(p.Title) > 200 {
					return nil, errors.New("text is required (up to 2000 characters), title up to 200")
				}
				if p.Level == "" {
					p.Level = "info"
				}
				if _, ok := levelRank[p.Level]; !ok {
					return nil, errors.New("level must be info, warn or err")
				}
				n, err := m.SendNow(ctx, Message{Level: p.Level, Kind: "assistant", Title: oneLine(p.Title, 200), Text: p.Text})
				if n == 0 && err == nil {
					return "No channel accepts this level. Nothing was sent.", nil
				}
				if err != nil {
					return nil, fmt.Errorf("sent to %d channel(s); failed: %w", n, err)
				}
				return fmt.Sprintf("Sent to %d channel(s).", n), nil
			},
		},
	}
}
