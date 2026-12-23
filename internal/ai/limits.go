package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// setLimitsTool changes an installed app's CPU and memory limits.
func setLimitsTool(m *apps.Manager) Tool {
	return Tool{
		Name: "app_set_limits",
		Description: "Set or clear an installed app's CPU and memory limits, which recreates its containers. Leave out a value to keep it; 0 removes that limit. " +
			"Read current limits with get_app, the server's size with system_info and real usage with monitor_history first: an app that goes over its memory limit is killed.",
		Confirm: true,
		Schema: obj(map[string]any{
			"name":       str("The app's name."),
			"service":    str("Multi-container apps only: the service to limit, as named in the app's compose YAML."),
			"cpus":       map[string]any{"type": "number", "description": "CPU cores, e.g. 1.5. 0 removes the limit."},
			"memory_mib": map[string]any{"type": "integer", "description": "Memory in MiB, e.g. 2048 for 2 GB. 0 removes the limit."},
		}, "name"),
		Run: func(ctx context.Context, in json.RawMessage) (any, error) {
			var p struct {
				Name, Service string
				CPUs          *float64 `json:"cpus"`
				MemoryMiB     *int     `json:"memory_mib"`
			}
			if err := decode(in, &p); err != nil {
				return nil, err
			}
			if p.CPUs == nil && p.MemoryMiB == nil {
				return nil, errors.New("give cpus, memory_mib or both")
			}
			a, err := m.Get(p.Name)
			if err != nil {
				return nil, err
			}
			var l apps.Limits
			if a.IsStack() {
				if err := checkService(a, p.Service); err != nil {
					return nil, err
				}
				l = a.ServiceLimits[p.Service]
			} else if p.Service != "" {
				return nil, errors.New("this app has one container; leave out service")
			} else if a.Limits != nil {
				l = *a.Limits
			}
			if p.CPUs != nil {
				l.CPUs = *p.CPUs
			}
			if p.MemoryMiB != nil {
				l.MemoryMiB = *p.MemoryMiB
			}
			if a.IsStack() {
				if a.ServiceLimits == nil {
					a.ServiceLimits = map[string]apps.Limits{}
				}
				a.ServiceLimits[p.Service] = l
			} else {
				a.Limits = &l
			}
			out, err := m.Save(ctx, a, false)
			if err != nil {
				return nil, fmt.Errorf("%v\n%s", err, tail(out, 4000))
			}
			return map[string]any{"limits": l, "note": "Saved and the containers were recreated. A zero or missing value means Procyon sets no limit; one written in a multi-container app's compose YAML still applies."}, nil
		},
	}
}

func checkService(a *apps.App, service string) error {
	svcs, err := apps.ComposeServices(a.Compose)
	if err != nil {
		return err
	}
	var names []string
	for _, s := range svcs {
		if s.Name == service {
			return nil
		}
		names = append(names, s.Name)
	}
	sort.Strings(names)
	return fmt.Errorf("this app has several containers; service must be one of: %s", strings.Join(names, ", "))
}
