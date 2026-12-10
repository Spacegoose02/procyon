package bundles

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

func str(desc string) map[string]any { return map[string]any{"type": "string", "description": desc} }

// reqSchema is the JSON Schema of a bundle install request.
func reqSchema() map[string]any {
	return map[string]any{"type": "object", "required": []string{"bundle"}, "properties": map[string]any{
		"bundle":   str("Bundle id from bundles_list, e.g. media-server."),
		"apps":     map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "App names to install. Omit for the bundle's defaults."},
		"paths":    map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}, "description": "Folder per path key, e.g. {\"DATA\": \"/mnt/user/data\"}. Omit for the defaults."},
		"puid":     map[string]any{"type": "integer", "description": "User ID the apps run as and that owns new folders (default 1000)."},
		"pgid":     map[string]any{"type": "integer", "description": "Group ID (default 1000)."},
		"gpu":      str("GPU for hardware transcoding in the media server: \"\", nvidia, intel or amd."),
		"ports":    map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "integer"}, "description": "Move an app's web UI to another host port, e.g. {\"qbittorrent\": 8081}."},
		"noShares": map[string]any{"type": "boolean", "description": "Skip creating the bundle's SMB share."},
	}}
}

type toolReq struct {
	Bundle string `json:"bundle"`
	Request
}

func decode(in json.RawMessage) (toolReq, error) {
	var r toolReq
	if len(in) == 0 {
		in = []byte("{}")
	}
	if err := json.Unmarshal(in, &r); err != nil {
		return r, fmt.Errorf("bad input: %v", err)
	}
	return r, nil
}

// aiBundle is a small summary for the model.
type aiBundle struct {
	ID, Title, Description string
	Apps                   []string          `json:"apps"`
	DefaultApps            []string          `json:"defaultApps"`
	Folders                map[string]string `json:"defaultFolders"`
	Installed              []string          `json:"installed,omitempty"`
	// Source names the App Store source of a community bundle.
	Source string `json:"source,omitempty"`
}

// AITools exposes bundles to the assistant. Installing and removing change
// the server, so they ask the user first.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name:        "bundles_list",
			Description: "List app bundles: sets of apps installed together and wired up (shared data folder, a Docker network so they reach each other by name, an SMB share), such as a media server with Jellyfin, Sonarr, Radarr, Prowlarr and qBittorrent, photos (Immich), home automation (Home Assistant), a password manager (Vaultwarden) or a private cloud (Nextcloud). Community bundles from App Store sources have a source. Shows which are installed and their finishing steps.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				l, _, err := m.List(ctx)
				if err != nil {
					return nil, err
				}
				res := []aiBundle{}
				for _, v := range l {
					b := aiBundle{ID: v.ID, Title: v.Title, Description: v.Description, Folders: v.Defaults, Installed: v.Installed, Source: v.Source}
					for _, a := range v.Apps {
						b.Apps = append(b.Apps, a.Name+" ("+a.Role+")")
						if a.Default {
							b.DefaultApps = append(b.DefaultApps, a.Name)
						}
					}
					res = append(res, b)
				}
				return res, nil
			},
		},
		{
			Name:        "bundles_plan",
			Description: "Check a bundle install without changing anything: the apps, ports, folders, network and share it would create, plus warnings and problems. Use it before bundles_install.",
			Schema:      reqSchema(),
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				r, err := decode(in)
				if err != nil {
					return nil, err
				}
				p, err := m.Plan(ctx, r.Bundle, r.Request)
				if err != nil {
					return nil, err
				}
				return planSummary(p), nil
			},
		},
		{
			Name:        "bundles_install",
			Description: "Install an app bundle. It runs in the background (image pulls take minutes); check progress with bundles_status.",
			Schema:      reqSchema(),
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				r, err := decode(in)
				if err != nil {
					return nil, err
				}
				j, err := m.Start(ctx, r.Bundle, r.Request)
				if err != nil {
					return nil, err
				}
				return ai.UIAction{Kind: "navigate", Data: "#/bundles", Note: fmt.Sprintf("Started installing %s (%d steps). Progress shows on the Bundles page; check it with bundles_status.", j.Title, len(j.Steps))}, nil
			},
		},
		{
			Name:        "bundles_status",
			Description: "Progress of the current or last bundle install: each step, errors, and the finishing steps once it is done.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				j := m.CurrentJob()
				if j == nil {
					return "No bundle install has run since Procyon started.", nil
				}
				for i := range j.Steps {
					j.Steps[i].Output = tail(j.Steps[i].Output, 400)
				}
				return j, nil
			},
		},
		{
			Name:        "bundles_remove",
			Description: "Remove the apps a bundle installed. Their data, the bundle's folders, network and share are kept.",
			Schema:      map[string]any{"type": "object", "required": []string{"bundle"}, "properties": map[string]any{"bundle": str("Bundle id.")}},
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				r, err := decode(in)
				if err != nil {
					return nil, err
				}
				removed, err := m.Remove(ctx, r.Bundle)
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Removed %v. Data folders were kept.", removed), nil
			},
		},
	}
}

func planSummary(p *Plan) map[string]any {
	type app struct {
		Name  string   `json:"name"`
		Ports []string `json:"ports,omitempty"`
		Paths []string `json:"paths,omitempty"`
		GPU   string   `json:"gpu,omitempty"`
	}
	as := []app{}
	for _, a := range p.Apps {
		x := app{Name: a.Name, GPU: a.GPU}
		for _, pt := range a.Ports {
			x.Ports = append(x.Ports, fmt.Sprintf("%d→%d/%s", pt.Host, pt.Container, pt.Protocol))
		}
		for _, v := range a.Volumes {
			x.Paths = append(x.Paths, v.Host+" → "+v.Container)
		}
		as = append(as, x)
	}
	folders := []string{}
	for _, f := range p.Folders {
		if !f.Exists {
			folders = append(folders, f.Path)
		}
	}
	shares := []string{}
	for _, s := range p.Shares {
		shares = append(shares, s.Name+" ("+s.Path+")")
	}
	return map[string]any{"apps": as, "alreadyInstalled": p.Skipped, "newFolders": folders, "owner": fmt.Sprintf("%d:%d", p.PUID, p.PGID),
		"network": p.Network, "newShares": shares, "warnings": p.Warnings, "finishingSteps": p.Notes}
}
