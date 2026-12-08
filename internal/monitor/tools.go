package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

// AITools exposes read-only monitoring tools to the AI assistant.
func (m *Module) AITools() []ai.Tool {
	rangeProp := map[string]any{"type": "string", "enum": []string{RangeHour, RangeDay, RangeMonth},
		"description": "hour = last hour at 10 s resolution, day = last 24 hours at 5 min, month = last 30 days at 1 hour. Default hour."}
	return []ai.Tool{
		{
			Name:        "monitor_now",
			Description: "Current server resource usage: CPU, memory, load, network and disk I/O rates, disk space per filesystem, GPUs, the containers using the most CPU and memory right now, and firing alerts. Use it for questions like \"what's using my CPU\" or \"is my disk full\".",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return m.toolNow(), nil
			},
		},
		{
			Name:        "monitor_history",
			Description: "Resource usage over a time range: average and peak CPU, memory, network and disk I/O (with the time of each peak), GPU averages, and per-container average CPU and memory and network totals, busiest first. Use it for questions like \"what was slow last night\" or \"which app uses the most bandwidth\".",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"range": rangeProp,
				"top":   map[string]any{"type": "integer", "description": "How many containers to list (default 10, max 50)."},
			}},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					Range string
					Top   int
				}
				if len(in) > 0 {
					if err := json.Unmarshal(in, &p); err != nil {
						return nil, err
					}
				}
				if p.Range == "" {
					p.Range = RangeHour
				}
				if p.Top <= 0 {
					p.Top = 10
				}
				p.Top = min(p.Top, 50)
				return m.toolHistory(p.Range, p.Top)
			},
		},
		{
			Name:        "monitor_events",
			Description: "The monitoring event log, newest first: alerts firing and resolving, containers starting, stopping, crashing (non-zero exit), running out of memory or turning unhealthy.",
			Schema: map[string]any{"type": "object", "properties": map[string]any{
				"level": map[string]any{"type": "string", "enum": []string{"info", "warn", "err"}, "description": "Minimum level (default info = everything)."},
				"since": map[string]any{"type": "string", "description": "Only events newer than this Go duration, e.g. 1h, 24h, 168h."},
				"limit": map[string]any{"type": "integer", "description": "Default 50, max 200."},
			}},
			Run: func(ctx context.Context, in json.RawMessage) (any, error) {
				var p struct {
					Level, Since string
					Limit        int
				}
				if len(in) > 0 {
					if err := json.Unmarshal(in, &p); err != nil {
						return nil, err
					}
				}
				if p.Level != "" && p.Level != "info" && p.Level != "warn" && p.Level != "err" {
					return nil, fmt.Errorf("level must be info, warn or err")
				}
				var since time.Duration
				if p.Since != "" {
					d, err := time.ParseDuration(p.Since)
					if err != nil || d < 0 {
						return nil, fmt.Errorf("bad since %q", p.Since)
					}
					since = d
				}
				if p.Limit <= 0 {
					p.Limit = 50
				}
				return m.Events.List(min(p.Limit, 200), p.Level, since), nil
			},
		},
		{
			Name:        "monitor_alerts",
			Description: "The alert rules (metric, threshold, how many minutes it must last, target) and the alerts firing right now. Rules are changed by the user on the Monitoring page.",
			Run: func(ctx context.Context, _ json.RawMessage) (any, error) {
				return alertsResp{Rules: m.Alerter.Rules(), Active: m.Alerter.Active(), Metrics: Metrics}, nil
			},
		},
	}
}

func pct(v float64) string { return fmt.Sprintf("%.1f%%", v) }

func human(n float64) string {
	u := []string{"B", "KB", "MB", "GB", "TB", "PB"}
	i := 0
	for n >= 1024 && i < len(u)-1 {
		n /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", n)
	}
	return fmt.Sprintf("%.1f %s", n, u[i])
}

func (m *Module) toolNow() map[string]any {
	n := m.snapshotNow()
	res := map[string]any{"alerts": n.Alerts}
	if n.DockerError != "" {
		res["dockerError"] = n.DockerError
	}
	var disks []map[string]any
	for _, d := range n.Disks {
		disks = append(disks, map[string]any{"path": d.Path, "used": human(float64(d.Used)), "size": human(float64(d.Total)), "free": human(float64(d.Free)), "usedPct": pct(d.Pct())})
	}
	res["disks"] = disks
	if n.Sample == nil {
		res["note"] = "No samples yet: monitoring starts collecting when Procyon starts."
		return res
	}
	s := *n.Sample
	res["time"] = time.Unix(s.T, 0).UTC()
	res["cpu"] = pct(s.CPU)
	res["load1"] = s.Load
	res["memory"] = fmt.Sprintf("%s of %s (%s)", human(float64(s.Mem)), human(float64(s.MemTotal)), pct(s.MemPct()))
	res["network"] = fmt.Sprintf("receiving %s/s, sending %s/s", human(s.Rx), human(s.Tx))
	res["diskIO"] = fmt.Sprintf("reading %s/s, writing %s/s", human(s.DiskR), human(s.DiskW))
	var gpus []string
	for _, g := range s.GPUs {
		gpus = append(gpus, fmt.Sprintf("%s: %s busy, VRAM %s of %s, %.0f°C", g.Name, pct(g.Util), human(float64(g.Mem)), human(float64(g.MemTotal)), g.Temp))
	}
	res["gpus"] = gpus
	type row struct {
		Name   string `json:"name"`
		CPU    string `json:"cpu"`
		Memory string `json:"memory"`
		cpu    float64
		mem    uint64
	}
	var rows []row
	for name, c := range s.Containers {
		rows = append(rows, row{Name: name, CPU: pct(c.CPU), Memory: human(float64(c.Mem)), cpu: c.CPU, mem: c.Mem})
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].cpu > rows[j].cpu })
	res["topCPU"] = rows[:min(len(rows), 10)]
	byMem := append([]row(nil), rows...)
	sort.Slice(byMem, func(i, j int) bool { return byMem[i].mem > byMem[j].mem })
	res["topMemory"] = byMem[:min(len(byMem), 10)]
	res["containerCount"] = len(rows)
	res["note"] = "Container CPU is percent of one core (200% = two cores busy), like docker stats."
	return res
}

type stat struct {
	Avg    string    `json:"avg"`
	Peak   string    `json:"peak"`
	PeakAt time.Time `json:"peakAt"`
}

func summarize(ss []Sample, get func(Sample) float64, f func(float64) string) stat {
	var sum, peak float64
	var at int64
	for _, s := range ss {
		v := get(s)
		sum += v
		if v >= peak {
			peak, at = v, s.T
		}
	}
	return stat{Avg: f(sum / float64(len(ss))), Peak: f(peak), PeakAt: time.Unix(at, 0).UTC()}
}

func (m *Module) toolHistory(name string, top int) (any, error) {
	h, err := m.rangeData(name)
	if err != nil {
		return nil, err
	}
	if len(h.Samples) == 0 {
		return map[string]any{"note": "No samples in this range yet."}, nil
	}
	ss := h.Samples
	rate := func(v float64) string { return human(v) + "/s" }
	res := map[string]any{
		"range": name, "from": time.Unix(ss[0].T, 0).UTC(), "to": time.Unix(ss[len(ss)-1].T, 0).UTC(), "points": len(ss),
		"cpu":       summarize(ss, func(s Sample) float64 { return s.CPU }, pct),
		"memory":    summarize(ss, Sample.MemPct, pct),
		"netRecv":   summarize(ss, func(s Sample) float64 { return s.Rx }, rate),
		"netSent":   summarize(ss, func(s Sample) float64 { return s.Tx }, rate),
		"diskRead":  summarize(ss, func(s Sample) float64 { return s.DiskR }, rate),
		"diskWrite": summarize(ss, func(s Sample) float64 { return s.DiskW }, rate),
	}
	if n := len(ss[len(ss)-1].GPUs); n > 0 {
		var gpus []map[string]any
		for i := 0; i < n; i++ {
			get := func(f func(GPUSample) float64) func(Sample) float64 {
				return func(s Sample) float64 {
					if i < len(s.GPUs) {
						return f(s.GPUs[i])
					}
					return 0
				}
			}
			gpus = append(gpus, map[string]any{
				"name": ss[len(ss)-1].GPUs[i].Name,
				"util": summarize(ss, get(func(g GPUSample) float64 { return g.Util }), pct),
				"temp": summarize(ss, get(func(g GPUSample) float64 { return g.Temp }), func(v float64) string { return fmt.Sprintf("%.0f°C", v) }),
			})
		}
		res["gpus"] = gpus
	}
	cs := h.Containers
	list := func(less func(a, b ContainerStat) bool) []map[string]string {
		c := append([]ContainerStat(nil), cs...)
		sort.Slice(c, func(i, j int) bool { return less(c[i], c[j]) })
		var out []map[string]string
		for _, x := range c[:min(len(c), top)] {
			out = append(out, map[string]string{"name": x.Name, "avgCPU": pct(x.CPU), "peakCPU": pct(x.CPUMax), "avgMemory": human(float64(x.Mem)), "sent": human(x.Sent), "received": human(x.Recv)})
		}
		return out
	}
	res["containersByCPU"] = list(func(a, b ContainerStat) bool { return a.CPU > b.CPU })
	res["containersByMemory"] = list(func(a, b ContainerStat) bool { return a.Mem > b.Mem })
	res["containersByNetwork"] = list(func(a, b ContainerStat) bool { return a.Sent+a.Recv > b.Sent+b.Recv })
	res["note"] = "Container CPU is percent of one core. Averages cover the time each container was running."
	return res, nil
}
