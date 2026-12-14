package fun

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// Routes implements server.Module.
//
//	GET /api/fun           mood, streak, badges, recent celebrations and settings
//	PUT /api/fun/settings  {mascot, celebrations, badges, name}
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/fun", authed(func(w http.ResponseWriter, r *http.Request) {
		writeResp(w, 200, m.Status())
	}))
	mux.Handle("PUT /api/fun/settings", authed(func(w http.ResponseWriter, r *http.Request) {
		var s Settings
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&s); err != nil {
			writeResp(w, 400, map[string]string{"error": errBadInput.Error()})
			return
		}
		if err := m.SetSettings(s); err != nil {
			writeResp(w, 500, map[string]string{"error": err.Error()})
			return
		}
		writeResp(w, 200, m.Settings())
	}))
}

func writeResp(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

var _ ai.ToolProvider = (*Module)(nil)

// AITools reads the streak and badges, and turns the fun touches on or off.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "fun_status",
			Description: "The raccoon mascot's name and mood (from the latest Doctor report), the crash-free streak in days " +
				"(an app crash resets it), host uptime, finished backup and parity counts, earned badges and the next ones, " +
				"and which fun touches are on.",
			Run: func(context.Context, json.RawMessage) (any, error) {
				s := m.Status()
				s.Celebrations = nil
				return s, nil
			},
		},
		{
			Name: "fun_settings",
			Description: "Turn the fun touches on or off: mascot (the raccoon on the dashboard, sidebar, empty pages, errors and " +
				"beside the assistant's chat messages), celebrations (confetti when a backup or parity check finishes) and badges " +
				"(streak and badges on the dashboard), or rename the mascot (name, up to 24 characters; empty resets it to " +
				DefaultName + "). Omitted fields keep their current value.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"mascot":       map[string]any{"type": "boolean"},
				"celebrations": map[string]any{"type": "boolean"},
				"badges":       map[string]any{"type": "boolean"},
				"name":         map[string]any{"type": "string"},
			}},
			Confirm: true,
			Run: func(_ context.Context, input json.RawMessage) (any, error) {
				var in struct {
					Mascot, Celebrations, Badges *bool
					Name                         *string
				}
				if len(input) > 0 && json.Unmarshal(input, &in) != nil {
					return nil, errBadInput
				}
				s := m.Settings()
				for _, p := range []struct {
					v   *bool
					dst *bool
				}{{in.Mascot, &s.Mascot}, {in.Celebrations, &s.Celebrations}, {in.Badges, &s.Badges}} {
					if p.v != nil {
						*p.dst = *p.v
					}
				}
				if in.Name != nil {
					s.Name = *in.Name
				}
				if err := m.SetSettings(s); err != nil {
					return nil, err
				}
				return m.Settings(), nil
			},
		},
	}
}
