package apps

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Limits caps what one container may use. Zero means no limit.
type Limits struct {
	CPUs      float64 `json:"cpus,omitempty"`      // in cores: 1.5 is one and a half
	MemoryMiB int     `json:"memoryMiB,omitempty"` // Docker kills the container above this
}

// Docker refuses memory limits under 6 MiB and CPU limits under 0.01. The
// upper bounds only catch typos; Docker checks CPUs against the real host.
const (
	minMemoryMiB = 6
	maxMemoryMiB = 16 << 20 // 16 TiB
	minCPUs      = 0.01
	maxCPUs      = 1024
)

// IsZero reports whether nothing is limited.
func (l Limits) IsZero() bool { return l == Limits{} }

// Validate checks both values.
func (l Limits) Validate() error {
	if l.CPUs != 0 && !(l.CPUs >= minCPUs && l.CPUs <= maxCPUs) {
		return fmt.Errorf("CPU limit must be between %v and %d CPUs, or empty for no limit", minCPUs, maxCPUs)
	}
	if l.MemoryMiB != 0 && (l.MemoryMiB < minMemoryMiB || l.MemoryMiB > maxMemoryMiB) {
		return fmt.Errorf("memory limit must be at least %d MB and at most %d TB, or empty for no limit", minMemoryMiB, maxMemoryMiB>>20)
	}
	return nil
}

func (l Limits) memString() string {
	if l.MemoryMiB == 0 {
		return ""
	}
	return strconv.Itoa(l.MemoryMiB) + "m"
}

// normalizeLimits drops limits that don't apply: the kind the app doesn't
// use, empty ones, and those of services no longer in the compose YAML.
func (a *App) normalizeLimits() {
	if !a.IsStack() {
		a.ServiceLimits = nil
		if a.Limits != nil && a.Limits.IsZero() {
			a.Limits = nil
		}
		return
	}
	a.Limits = nil
	if len(a.ServiceLimits) == 0 {
		a.ServiceLimits = nil
		return
	}
	svcs, err := ComposeServices(a.Compose)
	if err != nil {
		return // Validate reports the broken YAML
	}
	keep := map[string]Limits{}
	for _, s := range svcs {
		if l := a.ServiceLimits[s.Name]; !l.IsZero() {
			keep[s.Name] = l
		}
	}
	if len(keep) == 0 {
		keep = nil
	}
	a.ServiceLimits = keep
}

// ComposeService is one service of a stack, with the limits its YAML sets.
type ComposeService struct {
	Name  string `json:"name"`
	Image string `json:"image"`
	// Limits are the ones written in the YAML. App.ServiceLimits override them.
	Limits Limits `json:"limits"`
}

// ComposeServices lists the services in compose YAML, sorted by name.
func ComposeServices(src string) ([]ComposeService, error) {
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(src), &doc); err != nil {
		return nil, fmt.Errorf("compose YAML: %v", err)
	}
	if len(doc.Services) == 0 {
		return nil, errors.New("compose YAML needs at least one service under services:")
	}
	res := make([]ComposeService, 0, len(doc.Services))
	for name, svc := range doc.Services {
		img, _ := svc["image"].(string)
		l, _ := LimitsFromService(svc)
		res = append(res, ComposeService{Name: name, Image: img, Limits: l})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res, nil
}

// LimitsFromService reads the limits of a compose service, written either as
// cpus/mem_limit or under deploy.resources.limits. ok is false when a value
// is there but can't be read, such as a ${VARIABLE}.
func LimitsFromService(svc map[string]any) (l Limits, ok bool) {
	cpus, mem := svc["cpus"], svc["mem_limit"]
	if d := deployLimits(svc); d != nil {
		if cpus == nil {
			cpus = d["cpus"]
		}
		if mem == nil {
			mem = d["memory"]
		}
	}
	ok = true
	if cpus != nil {
		v, err := strconv.ParseFloat(strings.TrimSpace(fmt.Sprint(cpus)), 64)
		if err != nil || !(v >= 0 && v <= maxCPUs) {
			ok = false
		} else {
			l.CPUs = v
		}
	}
	if mem != nil {
		v, err := parseMiB(fmt.Sprint(mem))
		if err != nil {
			ok = false
		} else {
			l.MemoryMiB = v
		}
	}
	return l, ok
}

func deployLimits(svc map[string]any) map[string]any {
	dep, _ := svc["deploy"].(map[string]any)
	res, _ := dep["resources"].(map[string]any)
	lim, _ := res["limits"].(map[string]any)
	return lim
}

// parseMiB reads a compose byte value (512m, 1.5gb, 1073741824) as MiB,
// rounded up.
func parseMiB(s string) (int, error) {
	s = strings.ToLower(strings.TrimSpace(s))
	num := strings.TrimRight(s, "kmgtib")
	mult, known := map[string]float64{"": 1, "b": 1, "k": 1 << 10, "m": 1 << 20, "g": 1 << 30, "t": 1 << 40}[strings.TrimSuffix(strings.TrimSuffix(s[len(num):], "b"), "i")]
	v, err := strconv.ParseFloat(strings.TrimSpace(num), 64)
	if err != nil || !known || !(v >= 0) || v*mult > maxMemoryMiB<<20 {
		return 0, fmt.Errorf("%q is not a memory size", s)
	}
	return int(math.Ceil(v * mult / (1 << 20))), nil
}

// applyLimits writes l into a stack's service, replacing whatever the YAML
// says about the same resource. Compose rejects cpus or mem_limit beside a
// deploy.resources.limits block that doesn't repeat them, so when the YAML has
// that block the limits go there. Docker rejects cpus with cpu_quota.
func applyLimits(svc map[string]any, l Limits) {
	d := deployLimits(svc)
	if l.CPUs != 0 {
		delete(svc, "cpu_quota")
		delete(svc, "cpu_period")
		if d != nil {
			delete(svc, "cpus")
			d["cpus"] = strconv.FormatFloat(l.CPUs, 'f', -1, 64) // a string in the compose spec
		} else {
			svc["cpus"] = l.CPUs
		}
	}
	if l.MemoryMiB != 0 {
		if d != nil {
			delete(svc, "mem_limit")
			d["memory"] = l.memString()
		} else {
			svc["mem_limit"] = l.memString()
		}
	}
}
