package remote

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

func decodeTool(in json.RawMessage, v any) error {
	if len(in) == 0 {
		in = []byte("{}")
	}
	if err := json.Unmarshal(in, v); err != nil {
		return fmt.Errorf("bad input: %v", err)
	}
	return nil
}

func str(d string) map[string]any { return map[string]any{"type": "string", "description": d} }

var accessSchema = map[string]any{"type": "string", "enum": []string{AccessServer, AccessLAN, AccessFull},
	"description": "server: only this server and its apps. lan: the server and the home network (default). full: all the device's traffic, internet included, goes through home."}

// AITools exposes remote access to the assistant. Keys and peer configs
// never go to the model: the user scans or downloads them on the page.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "remote_status",
			Description: "Remote access to this server from outside the home network: Tailscale (installed, logged in, tailnet, " +
				"this server's Tailscale name and IPs, shared subnets and whether they're approved, exit node, devices online) " +
				"and the WireGuard server (on/off, port, public address, peers with what they can reach and their last handshake).",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.toolStatus(ctx), nil },
		},
		{
			Name: "remote_tailscale_connect",
			Description: "Connect this server to Tailscale (tailscale up) with these settings, or apply changed settings. Tailscale " +
				"must be installed (Remote access page). Without an auth key it returns a login link the user must open. " +
				"Omitted fields keep their value.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"hostname":     str("Name on the tailnet (a-z, 0-9, -). Empty: the server's own name."),
				"advertiseLan": map[string]any{"type": "boolean", "description": "Share the home network with the tailnet (subnet router)."},
				"routes":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Extra subnets to share, like 192.168.20.0/24."},
				"exitNode":     map[string]any{"type": "boolean", "description": "Offer this server as an exit node."},
				"acceptDns":    map[string]any{"type": "boolean", "description": "Use the tailnet's DNS on this server (usually off for servers)."},
			}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				m.mu.Lock()
				s := m.ts
				m.mu.Unlock()
				s.Routes = append([]string(nil), s.Routes...)
				if err := decodeTool(in, &s); err != nil {
					return nil, err
				}
				st, err := m.Connect(ctx, &s, "")
				if err != nil {
					return nil, err
				}
				switch {
				case st.AuthURL != "":
					return "Open this link to log the server in to Tailscale: " + st.AuthURL, nil
				case st.BackendState == "Running":
					return fmt.Sprintf("Connected as %s (%v) on tailnet %s.", st.DNSName, st.IPs, st.Tailnet), nil
				case st.Error != "":
					return nil, fmt.Errorf("%s", st.Error)
				}
				return "Tailscale is " + st.BackendState + ".", nil
			},
		},
		{
			Name:        "remote_tailscale_disconnect",
			Description: "Disconnect this server from Tailscale. logout also signs it out of the tailnet (it then needs a new login).",
			Schema:      map[string]any{"type": "object", "properties": map[string]any{"logout": map[string]any{"type": "boolean"}}},
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Logout bool }
				if err := decodeTool(in, &p); err != nil {
					return nil, err
				}
				if err := m.Disconnect(ctx, p.Logout); err != nil {
					return nil, err
				}
				return "Tailscale disconnected.", nil
			},
		},
		{
			Name: "remote_wireguard_add_peer",
			Description: "Add a device (phone, laptop) to the WireGuard server. The server must be on. The user then scans the " +
				"QR code or downloads the config on the Remote access page; the keys are not shown here.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"name":   str("Peer name: letters, digits, - or _, e.g. phone or work-laptop."),
				"access": accessSchema,
			}, "required": []string{"name"}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name, Access string }
				if err := decodeTool(in, &p); err != nil {
					return nil, err
				}
				peer, err := m.AddPeer(ctx, p.Name, p.Access, "")
				if err != nil {
					return nil, err
				}
				return fmt.Sprintf("Added %s at %s with %s access. Open Remote access → WireGuard and choose Show QR code on it.", peer.Name, peer.Address, peer.Access), nil
			},
		},
		{
			Name:        "remote_wireguard_set_access",
			Description: "Change what a WireGuard peer can reach. Devices with access full must re-import their config.",
			Schema:      map[string]any{"type": "object", "properties": map[string]any{"name": str("Peer name."), "access": accessSchema}, "required": []string{"name", "access"}},
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name, Access string }
				if err := decodeTool(in, &p); err != nil {
					return nil, err
				}
				if err := m.SetPeerAccess(ctx, p.Name, p.Access); err != nil {
					return nil, err
				}
				return "Saved. The device needs its config again if the routes it sends changed.", nil
			},
		},
		{
			Name:        "remote_wireguard_remove_peer",
			Description: "Remove a WireGuard peer. Its device can no longer connect.",
			Schema:      map[string]any{"type": "object", "properties": map[string]any{"name": str("Peer name.")}, "required": []string{"name"}},
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := decodeTool(in, &p); err != nil {
					return nil, err
				}
				if err := m.RemovePeer(ctx, p.Name); err != nil {
					return nil, err
				}
				return "Removed " + p.Name + ".", nil
			},
		},
	}
}

func (m *Module) toolStatus(ctx context.Context) map[string]any {
	st := m.State(ctx)
	ts := st.Tailscale
	t := map[string]any{"installed": ts.Installed}
	if ts.Installed {
		t["state"] = ts.BackendState
		t["name"], t["dnsName"], t["ips"], t["tailnet"] = ts.Name, ts.DNSName, ts.IPs, ts.Tailnet
		t["sharedSubnets"], t["approvedSubnets"], t["exitNode"] = ts.Advertised, ts.ApprovedRoutes, ts.Settings.ExitNode
		if ts.AuthURL != "" {
			t["loginLink"] = ts.AuthURL
		}
		if ts.Error != "" {
			t["error"] = ts.Error
		}
		if len(ts.Health) > 0 {
			t["health"] = ts.Health
		}
		online := []string{}
		for _, p := range ts.Peers {
			if p.Online {
				online = append(online, p.Name)
			}
		}
		t["devices"], t["devicesOnline"] = len(ts.Peers), online
	}
	wg := st.WireGuard
	w := map[string]any{"installed": wg.Installed, "enabled": wg.Settings.Enabled, "up": wg.Up}
	if wg.Settings.Enabled {
		w["port"], w["publicAddress"], w["tunnel"] = wg.Settings.ListenPort, wg.Settings.Endpoint, wg.Settings.Address
		w["note"] = fmt.Sprintf("The router must forward UDP port %d to this server.", wg.Settings.ListenPort)
	}
	if wg.Error != "" {
		w["error"] = wg.Error
	}
	peers := []map[string]any{}
	for _, p := range wg.Peers {
		e := map[string]any{"name": p.Name, "access": p.Access, "address": p.Address}
		if p.LastHandshake != nil {
			e["lastHandshake"] = p.LastHandshake.Format(time.RFC3339)
		}
		peers = append(peers, e)
	}
	w["peers"] = peers
	res := map[string]any{"tailscale": t, "wireguard": w}
	if st.LAN != nil {
		res["homeNetwork"] = st.LAN.Subnet
	}
	return res
}
