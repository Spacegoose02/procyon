package proxy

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

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

func obj(props map[string]any, required ...string) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var tlsEnum = map[string]any{"type": "string", "enum": []string{"", TLSACME, TLSLocal, TLSOff},
	"description": `Certificate: "" auto (Let's Encrypt for public domains, local CA for .lan/.local names), acme, local, or off (HTTP only).`}

// AITools exposes the reverse proxy to the assistant.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "proxy_status",
			Description: "Show the reverse proxy: HTTPS on/off, ports and whether they're open, Procyon's own hostname, " +
				"every hostname route with the app or URL it goes to, certificate issuer/expiry and any Let's Encrypt error.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.Status(ctx), nil },
		},
		{
			Name: "proxy_route_set",
			Description: "Give an app (or any URL) a hostname, e.g. jellyfin.example.com → app jellyfin port 8096. " +
				"Port is the app's published host port (its webuiPort usually). The hostname's DNS must point at this server. " +
				"Set old to rename or change an existing route.",
			Schema: obj(map[string]any{
				"hostname":    str("Full hostname, e.g. jellyfin.example.com or jellyfin.lan."),
				"app":         str("Procyon app name. Leave empty when using url."),
				"port":        map[string]any{"type": "integer", "description": "App port (published host port, or container port if none is published)."},
				"url":         str("Target URL for something that isn't a Procyon app, e.g. http://192.168.1.20:8123."),
				"tls":         tlsEnum,
				"upstreamTls": map[string]any{"type": "boolean", "description": "The app itself only serves HTTPS."},
				"old":         str("Existing hostname of the route to replace."),
			}, "hostname"),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					Route
					Old string `json:"old"`
				}
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				return m.PutRoute(p.Old, p.Route)
			},
		},
		{
			Name:        "proxy_route_remove",
			Description: "Remove a hostname route. The app keeps running and stays reachable on its port.",
			Schema:      obj(map[string]any{"hostname": str("Hostname of the route.")}, "hostname"),
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Hostname string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				return "removed", m.DeleteRoute(p.Hostname)
			},
		},
		{
			Name: "proxy_settings_set",
			Description: "Change reverse proxy settings. Only the fields given change. https turns on the HTTPS listener. " +
				"challenge: http (Let's Encrypt connects to port 80; forward it on the router), tls (port 443), or " +
				"cloudflare (DNS; needs cloudflareToken, works for LAN-only names on a real domain). hostname is Procyon's own name.",
			Schema: obj(map[string]any{
				"https":           map[string]any{"type": "boolean"},
				"httpPort":        map[string]any{"type": "integer"},
				"httpsPort":       map[string]any{"type": "integer"},
				"redirectHttp":    map[string]any{"type": "boolean", "description": "Send HTTP to HTTPS for names with a certificate."},
				"hostname":        str("Procyon's own hostname, e.g. procyon.example.com. Empty string clears it."),
				"hostnameTls":     tlsEnum,
				"email":           str("Contact email for Let's Encrypt (optional)."),
				"challenge":       map[string]any{"type": "string", "enum": []string{ChallengeHTTP, ChallengeTLS, ChallengeCloudflare}},
				"staging":         map[string]any{"type": "boolean", "description": "Use Let's Encrypt's staging CA (test certificates)."},
				"cloudflareToken": str("Cloudflare API token with Zone.DNS edit permission."),
			}),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				s := m.Settings()
				if err := decode(in, &s); err != nil { // fields not given keep their values
					return nil, err
				}
				if err := m.SetSettings(s); err != nil {
					return nil, err
				}
				return m.Status(ctx).Settings, nil
			},
		},
		{
			Name:        "proxy_renew",
			Description: "Request a Let's Encrypt certificate for a hostname now, ignoring the retry wait after a failure. Takes up to a few minutes.",
			Schema:      obj(map[string]any{"hostname": str("Hostname with a Let's Encrypt certificate.")}, "hostname"),
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Hostname string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				if err := m.Renew(ctx, p.Hostname); err != nil {
					return nil, err
				}
				return "certificate issued", nil
			},
		},
	}
}
