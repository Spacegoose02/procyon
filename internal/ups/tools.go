package ups

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools exposes the UPS to the assistant: a read-only status tool and a
// confirmed tool to change the shutdown rules.
func (m *Module) AITools() []ai.Tool {
	integer := func(d string) map[string]any { return map[string]any{"type": "integer", "description": d} }
	return []ai.Tool{
		{
			Name: "ups_status",
			Description: "The UPS (battery backup): how it's connected, whether the server is on mains or battery, battery charge, " +
				"runtime left, load, voltages, warnings (low or worn-out battery, overload), the shutdown rules, the lowest charge " +
				"and longest time on battery in the last 24 hours, and UPS-like USB devices that are plugged in.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) { return m.toolStatus(), nil },
		},
		{
			Name: "ups_set_rules",
			Description: "Change when the server shuts down on UPS battery. Each limit only applies while on battery; 0 turns it off. " +
				"The UPS's own low-battery signal always counts while enabled. Omitted fields keep their value.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"enabled":          map[string]any{"type": "boolean", "description": "Shut down automatically at all."},
				"batteryBelow":     integer("Shut down when the charge drops below this percent (0 to 95)."),
				"runtimeBelow":     integer("Shut down when the runtime left drops below this many minutes."),
				"onBatteryFor":     integer("Shut down after this many minutes on battery."),
				"vmTimeout":        integer("Seconds to wait for VMs to shut down before forcing them off."),
				"containerTimeout": integer("Seconds to wait for each container to stop."),
			}},
			Confirm: true,
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				s := m.Settings()
				if len(in) > 0 {
					if err := json.Unmarshal(in, &s.Shutdown); err != nil {
						return nil, err
					}
				}
				if err := m.saveRules(ctx, s); err != nil {
					return nil, err
				}
				return "Saved: " + rulesText(m.Settings().Shutdown), nil
			},
		},
	}
}

// saveRules stores settings without reconfiguring NUT (only the rules changed).
func (m *Module) saveRules(ctx context.Context, s Settings) error {
	old := m.Settings()
	s.Password, s.SharePassword = old.Password, old.SharePassword
	if err := s.Validate(); err != nil {
		return err
	}
	if s.Mode == ModeUSB {
		// Same NUT config as before: write settings only.
		b, _ := json.MarshalIndent(s, "", "  ")
		m.mu.Lock()
		m.settings = s
		m.mu.Unlock()
		return writeFile0600(m.Dir, "settings.json", b)
	}
	return m.Save(ctx, s)
}

func rulesText(r Rules) string {
	if !r.Enabled {
		return "automatic shutdown is off"
	}
	t := "shut down on battery when the UPS signals low battery"
	if r.BatteryBelow > 0 {
		t += fmt.Sprintf(", the charge is below %d%%", r.BatteryBelow)
	}
	if r.RuntimeBelow > 0 {
		t += fmt.Sprintf(", under %d min of runtime is left", r.RuntimeBelow)
	}
	if r.OnBatteryFor > 0 {
		t += fmt.Sprintf(", or after %d min on battery", r.OnBatteryFor)
	}
	return t
}

func (m *Module) toolStatus() map[string]any {
	st := m.state()
	res := map[string]any{"mode": st.Settings.Mode, "shutdownRules": rulesText(st.Settings.Shutdown)}
	if st.Settings.Mode == ModeOff {
		res["note"] = "No UPS is set up. Set one up on the UPS page."
		if usb := DetectUSB(m.USBRoot); len(usb) > 0 {
			res["usbDevices"] = usb
		}
		return res
	}
	if st.Settings.Mode != ModeUSB {
		res["server"] = st.Settings.addr()
	}
	if st.Error != "" {
		res["error"] = st.Error
	}
	if s := st.Status; s != nil {
		res["summary"] = st.Summary
		res["model"] = s.Model
		res["maker"] = s.Maker
		res["flags"] = s.Flags
		res["chargePercent"] = s.Charge
		res["runtimeSeconds"] = s.Runtime
		res["loadPercent"] = s.Load
		res["inputVoltage"] = s.InputV
		res["watts"] = s.Power
	}
	if st.OnBattSince != nil {
		res["onBatterySince"] = st.OnBattSince.Format(time.RFC3339)
	}
	if st.Shutdown != nil {
		res["shutdown"] = st.Shutdown
	}
	if ps, _, ok := m.hist.Range("day"); ok && len(ps) > 0 {
		low, batt := 101.0, 0.0
		for _, p := range ps {
			if p.Charge > 0 {
				low = min(low, p.Charge)
			}
			batt += p.OnBatt * 5
		}
		if low <= 100 {
			res["lowestCharge24h"] = low
		}
		res["minutesOnBattery24h"] = batt
	}
	return res
}
