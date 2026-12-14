package network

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

// AITools exposes Docker networks and the server's own network settings.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{
		{
			Name: "network_list",
			Description: "List Docker networks (bridge, host, none, custom bridge, macvlan, ipvlan) with subnet, gateway, " +
				"IP range, parent interface, the apps and containers on each, used IPs and the next free IP. " +
				"Apps choose their network with the network/ipv4/mac/extraNetworks fields of the app.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.List(ctx) },
		},
		{
			Name: "network_create",
			Description: "Create a Docker network. bridge = private network where apps reach each other by name. " +
				"macvlan = apps get their own IP on the LAN (like Unraid br0; needs parent, subnet, gateway; set hostAccess " +
				"and an ipRange so the server can reach those apps). ipvlan = like macvlan but sharing the server's MAC. " +
				"Use network_host_get first to learn the LAN interface, subnet and gateway.",
			Schema: obj(map[string]any{
				"name":       str("Network name, e.g. br0 or proxy."),
				"driver":     map[string]any{"type": "string", "enum": []string{DriverBridge, DriverMacvlan, DriverIpvlan}},
				"subnet":     str("IPv4 CIDR, e.g. 192.168.1.0/24. Required for macvlan/ipvlan."),
				"gateway":    str("Router address, e.g. 192.168.1.1. Required for macvlan and ipvlan l2."),
				"ipRange":    str("CIDR inside the subnet that Docker hands out, outside the router's DHCP pool, e.g. 192.168.1.192/27."),
				"parent":     str("Host interface for macvlan/ipvlan, e.g. eth0, or eth0.20 for VLAN 20."),
				"mode":       map[string]any{"type": "string", "enum": []string{"l2", "l3"}, "description": "ipvlan only"},
				"internal":   map[string]any{"type": "boolean", "description": "No internet access for apps on it."},
				"hostAccess": map[string]any{"type": "boolean", "description": "macvlan only: let the server reach apps on it (needs ipRange)."},
			}, "name", "driver"),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var s Spec
				if err := decode(in, &s); err != nil {
					return nil, err
				}
				n, err := m.Create(ctx, s)
				if err != nil && n != nil {
					return map[string]any{"network": n, "warning": err.Error()}, nil
				}
				return n, err
			},
		},
		{
			Name:        "network_remove",
			Description: "Remove a custom Docker network. Refused while any app uses it.",
			Schema:      obj(map[string]any{"name": str("Network name.")}, "name"),
			Confirm:     true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Name string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				return "removed", m.Remove(ctx, p.Name)
			},
		},
		{
			Name: "network_host_get",
			Description: "Show the server's own network settings: interfaces with IPv4/IPv6 addresses, DHCP or static, gateway, " +
				"link speed, which network stack manages each (NetworkManager, netplan, ifupdown), the DNS servers, and any " +
				"IP change waiting for confirmation.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				st := m.HostState(ctx, "")
				if st.Pending != nil {
					st.Pending.Token = "" // the model never needs it
				}
				return st, nil
			},
		},
		{
			Name: "network_host_set_dns",
			Description: "Set the server's DNS servers (up to 3 IPs, e.g. [\"1.1.1.1\",\"9.9.9.9\"]), or [] to go back to the " +
				"DNS servers DHCP provides. Applies immediately.",
			Schema: obj(map[string]any{
				"interface": str("Interface to set DNS on (the one with the default route), from network_host_get."),
				"dns":       map[string]any{"type": "array", "items": map[string]any{"type": "string"}},
			}, "interface", "dns"),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					Interface string
					DNS       []string
				}
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				if p.DNS == nil {
					p.DNS = []string{}
				}
				if _, err := m.ApplyHost(ctx, HostChange{Interface: p.Interface, DNS: &p.DNS}, ""); err != nil {
					return nil, err
				}
				return "DNS updated", nil
			},
		},
		{
			Name: "network_host_set_ipv4",
			Description: "Change the server's IPv4 address: method dhcp, or static with address (CIDR, e.g. 192.168.1.10/24) " +
				"and gateway. This can cut off the browser, so it is reverted automatically after 3 minutes unless the user " +
				"opens the new address and clicks Keep on the Networks page. Tell the user that, and the new address.",
			Schema: obj(map[string]any{
				"interface": str("Interface name from network_host_get."),
				"method":    map[string]any{"type": "string", "enum": []string{"dhcp", "static"}},
				"address":   str("static only: IPv4 CIDR, e.g. 192.168.1.10/24"),
				"gateway":   str("static only: router address, e.g. 192.168.1.1"),
			}, "interface", "method"),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Interface, Method, Address, Gateway string }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				pi, err := m.ApplyHost(ctx, HostChange{Interface: p.Interface, IPv4: &IPv4Config{Method: p.Method, Address: p.Address, Gateway: p.Gateway}}, "")
				if err != nil {
					return nil, err
				}
				return map[string]any{
					"status":      "applying; reverts automatically unless confirmed",
					"secondsLeft": pi.SecondsLeft,
					"newAddress":  pi.NewAddress,
					"howToKeep":   "Open Procyon at the new address and click Keep on the Networks page (the page there shows a Keep button).",
				}, nil
			},
		},
		{
			Name: "network_web_port_get",
			Description: "Show the port Procyon's own web UI listens on, the port saved for the next restart, and why Procyon " +
				"may be on another port (the one it was given was taken at startup, by CasaOS for example).",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.webPortState(), nil },
		},
		{
			Name: "network_web_port_set",
			Description: "Move Procyon's own web UI to another port, e.g. 80 after removing CasaOS. Checks the port is free, " +
				"saves it in /etc/procyon/procyon.env and restarts Procyon a second later, which ends this chat. Apps keep " +
				"running. Tell the user the new address first (http://<server>:<port>, no port for 80).",
			Schema: obj(map[string]any{
				"port": map[string]any{"type": "integer", "description": "1 to 65535. 80 is the standard HTTP port."},
			}, "port"),
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct{ Port int }
				if err := decode(in, &p); err != nil {
					return nil, err
				}
				st, err := m.SetWebPort(p.Port)
				if err != nil {
					return nil, err
				}
				return map[string]any{"status": "saved; Procyon restarts on the new port in a second", "port": st.Saved}, nil
			},
		},
	}
}
