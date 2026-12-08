package firstrun

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/firstrun", authed(m.hGet))
	mux.Handle("GET /api/firstrun/network", authed(m.hNetwork))
	mux.Handle("PUT /api/firstrun/system", authed(m.hSystem))
	mux.Handle("POST /api/firstrun/done", authed(m.hDone))
	mux.Handle("POST /api/firstrun/reopen", authed(m.hReopen))
}

// Info is what the wizard starts from.
type Info struct {
	Pending     bool   `json:"pending"`
	Hostname    string `json:"hostname"`
	Timezone    string `json:"timezone"`
	AppDataRoot string `json:"appDataRoot"`
}

func (m *Module) info() Info {
	host, _ := m.Hostname()
	return Info{Pending: m.Pending(), Hostname: host, Timezone: m.Settings.Timezone(), AppDataRoot: m.Settings.AppDataRoot()}
}

func (m *Module) hGet(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, m.info()) }

func (m *Module) hNetwork(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, CheckNetwork(r.Context()))
}

// SystemRequest is the "About this server" step. Empty fields are left alone.
type SystemRequest struct {
	Hostname    string `json:"hostname"`
	Timezone    string `json:"timezone"`
	AppDataRoot string `json:"appDataRoot"`
}

// ApplySystem validates everything first, then applies each change.
func (m *Module) ApplySystem(ctx context.Context, req SystemRequest) error {
	if req.Hostname != "" {
		if _, err := ValidHostname(req.Hostname); err != nil {
			return err
		}
	}
	if req.Timezone != "" && req.Timezone != m.Settings.Timezone() {
		if err := m.ValidTimezone(req.Timezone); err != nil {
			return err
		}
	}
	if req.AppDataRoot != "" && !filepath.IsAbs(req.AppDataRoot) {
		return errors.New("app data folder must be an absolute path, like /srv/appdata")
	}
	if req.Hostname != "" {
		if _, err := m.SetHostname(ctx, req.Hostname); err != nil {
			return err
		}
	}
	if req.Timezone != "" && req.Timezone != m.Settings.Timezone() {
		if err := m.SetTimezone(ctx, req.Timezone); err != nil {
			return err
		}
	}
	if req.AppDataRoot != "" {
		return m.Settings.Update(req.AppDataRoot, "")
	}
	return nil
}

func (m *Module) hSystem(w http.ResponseWriter, r *http.Request) {
	var req SystemRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	if err := m.ApplySystem(ctx, req); err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, m.info())
}

func (m *Module) hDone(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Skipped bool `json:"skipped"`
	}
	_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body)
	if err := m.Finish(body.Skipped); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, m.info())
}

func (m *Module) hReopen(w http.ResponseWriter, r *http.Request) {
	if err := m.Reopen(); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, m.info())
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// AITools implements ai.ToolProvider.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name:        "setup_network_check",
			Description: "Check this server's network: its IPv4 addresses (and whether each is DHCP or static), the default gateway, and whether DNS, Docker Hub and ghcr.io can be reached. Use it when installs fail to pull images or the user asks what address the server has.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return CheckNetwork(ctx), nil
			},
		},
		{
			Name:        "setup_set_server_name",
			Description: "Rename the server (its host name). Letters, digits and hyphens, up to 63 characters.",
			Schema: map[string]any{"type": "object", "required": []string{"name"},
				"properties": map[string]any{"name": map[string]any{"type": "string", "description": "New host name, e.g. tower"}}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := json.Unmarshal(in, &p); err != nil {
					return nil, err
				}
				n, err := m.SetHostname(ctx, p.Name)
				if err != nil {
					return nil, err
				}
				return "Server renamed to " + n + ".", nil
			},
		},
		{
			Name:        "setup_set_timezone",
			Description: "Set the server's timezone (an IANA name such as Europe/London or America/Chicago). It also becomes the default TZ for newly installed apps.",
			Schema: map[string]any{"type": "object", "required": []string{"timezone"},
				"properties": map[string]any{"timezone": map[string]any{"type": "string"}}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Timezone string }
				if err := json.Unmarshal(in, &p); err != nil {
					return nil, err
				}
				if err := m.SetTimezone(ctx, p.Timezone); err != nil {
					return nil, err
				}
				return "Timezone set to " + p.Timezone + ".", nil
			},
		},
		{
			Name:        "setup_open_wizard",
			Description: "Open the welcome wizard (server name, timezone, network check, storage, AI and starter apps) in the user's browser.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				if err := m.Reopen(); err != nil {
					return nil, err
				}
				return ai.UIAction{Kind: "navigate", Data: "#/welcome", Note: "Opened the welcome wizard."}, nil
			},
		},
	}
}
