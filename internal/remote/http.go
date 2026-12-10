package remote

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

// State is GET /api/remote.
type State struct {
	Tailscale TSState `json:"tailscale"`
	WireGuard WGState `json:"wireguard"`
	LAN       *LAN    `json:"lan,omitempty"`
}

// State reads both services.
func (m *Module) State(ctx context.Context) State {
	m.mu.Lock()
	override := m.wg.LANIface
	m.mu.Unlock()
	res := State{Tailscale: m.TailscaleState(ctx), WireGuard: m.WireGuardState(ctx)}
	if l, err := m.lan(override); err == nil {
		res.LAN = &l
	}
	return res
}

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/remote", authed(func(w http.ResponseWriter, r *http.Request) { writeJSON(w, 200, m.State(r.Context())) }))
	mux.Handle("GET /api/remote/public-ip", authed(func(w http.ResponseWriter, r *http.Request) {
		ip, err := m.PublicIP(r.Context())
		if err != nil {
			writeErr(w, 502, err)
			return
		}
		writeJSON(w, 200, map[string]string{"ip": ip})
	}))

	mux.Handle("POST /api/remote/tailscale/install", authed(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		out, err := m.InstallTailscale(ctx)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error(), "output": out})
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	mux.Handle("PUT /api/remote/tailscale", authed(func(w http.ResponseWriter, r *http.Request) {
		var s TSSettings
		if !decode(w, r, &s) {
			return
		}
		if err := m.SaveTailscale(r.Context(), s); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	mux.Handle("POST /api/remote/tailscale/up", authed(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Settings *TSSettings `json:"settings"`
			AuthKey  string      `json:"authKey"`
		}
		if !decode(w, r, &in) {
			return
		}
		if _, err := m.Connect(r.Context(), in.Settings, in.AuthKey); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	for _, c := range []string{"down", "logout"} {
		logout := c == "logout"
		mux.Handle("POST /api/remote/tailscale/"+c, authed(func(w http.ResponseWriter, r *http.Request) {
			if err := m.Disconnect(r.Context(), logout); err != nil {
				writeErr(w, 500, err)
				return
			}
			writeJSON(w, 200, m.State(r.Context()))
		}))
	}

	mux.Handle("POST /api/remote/wireguard/install", authed(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Minute)
		defer cancel()
		out, err := m.InstallWireGuard(ctx)
		if err != nil {
			writeJSON(w, 500, map[string]string{"error": err.Error(), "output": out})
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	mux.Handle("PUT /api/remote/wireguard", authed(func(w http.ResponseWriter, r *http.Request) {
		var s WGPublic
		if !decode(w, r, &s) {
			return
		}
		if err := m.SaveWireGuard(r.Context(), s); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	mux.Handle("POST /api/remote/wireguard/peers", authed(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name      string `json:"name"`
			Access    string `json:"access"`
			PublicKey string `json:"publicKey"`
		}
		if !decode(w, r, &in) {
			return
		}
		p, err := m.AddPeer(r.Context(), in.Name, in.Access, in.PublicKey)
		if err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, p)
	}))
	mux.Handle("PUT /api/remote/wireguard/peers/{name}", authed(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Access string `json:"access"`
		}
		if !decode(w, r, &in) {
			return
		}
		if err := m.SetPeerAccess(r.Context(), r.PathValue("name"), in.Access); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	mux.Handle("DELETE /api/remote/wireguard/peers/{name}", authed(func(w http.ResponseWriter, r *http.Request) {
		if err := m.RemovePeer(r.Context(), r.PathValue("name")); err != nil {
			writeErr(w, 400, err)
			return
		}
		writeJSON(w, 200, m.State(r.Context()))
	}))
	// The config holds the peer's private key: JSON (so only the page's own
	// script reads it), never cached.
	mux.Handle("GET /api/remote/wireguard/peers/{name}/config", authed(func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		conf, err := m.PeerConfig(name)
		if err != nil {
			writeErr(w, 404, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		file := name
		if len(file) > 15 {
			file = file[:15] // wg-quick names the interface after the file
		}
		writeJSON(w, 200, map[string]string{"name": name, "filename": strings.ToLower(file) + ".conf", "config": conf})
	}))
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		writeErr(w, 400, err)
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}
