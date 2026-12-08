// Package monitor collects server and container resource usage, keeps a
// lightweight downsampled history (three ring buffers, persisted as gzipped
// JSON), raises threshold alerts and records an event log. It serves the
// Monitoring page under /api/monitor/ and read-only AI tools.
package monitor

import (
	"math"
	"sort"
	"sync"
)

// Sample is one point of history. Rates are bytes per second.
type Sample struct {
	T          int64              `json:"t"` // unix seconds
	CPU        float64            `json:"cpu"`
	Mem        uint64             `json:"mem"` // used bytes (total - available)
	MemTotal   uint64             `json:"memTotal"`
	Load       float64            `json:"load"`
	Rx         float64            `json:"rx"`
	Tx         float64            `json:"tx"`
	DiskR      float64            `json:"dr"`
	DiskW      float64            `json:"dw"`
	GPUs       []GPUSample        `json:"gpus,omitempty"`
	Containers map[string]CSample `json:"c,omitempty"`
}

// GPUSample is one GPU's usage. Fields a driver doesn't report stay zero.
type GPUSample struct {
	Name     string  `json:"name"`
	Util     float64 `json:"util"`
	Mem      uint64  `json:"mem"`
	MemTotal uint64  `json:"memTotal"`
	Temp     float64 `json:"temp"`
}

// CSample is one container's usage.
type CSample struct {
	CPU float64 `json:"cpu"` // percent of one core, like docker stats
	Mem uint64  `json:"mem"`
	Rx  float64 `json:"rx"`
	Tx  float64 `json:"tx"`
}

// MemPct is memory use in percent.
func (s Sample) MemPct() float64 {
	if s.MemTotal == 0 {
		return 0
	}
	return float64(s.Mem) * 100 / float64(s.MemTotal)
}

// Tier is a ring of samples at a fixed step. Tiers with a step larger than
// the collection interval average incoming samples into buckets.
type Tier struct {
	Name    string   `json:"name"`
	Step    int64    `json:"step"` // seconds
	Cap     int      `json:"cap"`
	Samples []Sample `json:"samples"`
	Pending []Sample `json:"pending,omitempty"` // the bucket being filled
}

func (t *Tier) add(s Sample, raw bool) {
	if raw {
		t.push(s)
		return
	}
	if len(t.Pending) > 0 && t.Pending[0].T/t.Step != s.T/t.Step {
		avg := Average(t.Pending)
		avg.T = t.Pending[0].T / t.Step * t.Step
		t.push(avg)
		t.Pending = t.Pending[:0]
	}
	t.Pending = append(t.Pending, s)
}

func (t *Tier) push(s Sample) {
	t.Samples = append(t.Samples, s)
	if over := len(t.Samples) - t.Cap; over > 0 {
		t.Samples = append(t.Samples[:0:0], t.Samples[over:]...)
	}
}

// Average merges samples into one. Host values and container CPU and memory
// are averaged over the samples that have them; container network rates are
// averaged over all samples so totals (rate x step) stay right.
func Average(ss []Sample) Sample {
	var r Sample
	if len(ss) == 0 {
		return r
	}
	n := float64(len(ss))
	var mem, memTotal float64
	type cacc struct {
		cpu, mem, rx, tx float64
		n                int
	}
	cs := map[string]*cacc{}
	var gpus []GPUSample
	var gpuN []float64
	var gmem []float64
	for _, s := range ss {
		r.CPU += s.CPU
		mem += float64(s.Mem)
		memTotal = float64(s.MemTotal)
		r.Load += s.Load
		r.Rx += s.Rx
		r.Tx += s.Tx
		r.DiskR += s.DiskR
		r.DiskW += s.DiskW
		for i, g := range s.GPUs {
			for len(gpus) <= i {
				gpus = append(gpus, GPUSample{})
				gpuN = append(gpuN, 0)
				gmem = append(gmem, 0)
			}
			gpus[i].Name, gpus[i].MemTotal = g.Name, g.MemTotal
			gpus[i].Util += g.Util
			gpus[i].Temp += g.Temp
			gmem[i] += float64(g.Mem)
			gpuN[i]++
		}
		for name, c := range s.Containers {
			a := cs[name]
			if a == nil {
				a = &cacc{}
				cs[name] = a
			}
			a.cpu += c.CPU
			a.mem += float64(c.Mem)
			a.rx += c.Rx
			a.tx += c.Tx
			a.n++
		}
	}
	r.T = ss[len(ss)-1].T
	r.CPU /= n
	r.Load /= n
	r.Rx /= n
	r.Tx /= n
	r.DiskR /= n
	r.DiskW /= n
	r.Mem, r.MemTotal = uint64(math.Round(mem/n)), uint64(memTotal)
	for i := range gpus {
		gpus[i].Util /= gpuN[i]
		gpus[i].Temp /= gpuN[i]
		gpus[i].Mem = uint64(gmem[i] / gpuN[i])
	}
	if len(gpus) > 0 {
		r.GPUs = gpus
	}
	if len(cs) > 0 {
		r.Containers = make(map[string]CSample, len(cs))
		for name, a := range cs {
			k := float64(a.n)
			r.Containers[name] = CSample{CPU: a.cpu / k, Mem: uint64(math.Round(a.mem / k)), Rx: a.rx / n, Tx: a.tx / n}
		}
	}
	return r
}

// History holds the three tiers.
type History struct {
	mu    sync.RWMutex
	Tiers []*Tier `json:"tiers"`
}

// Ranges, as offered by the UI and the API.
const (
	RangeHour  = "hour"  // raw samples, 1 hour
	RangeDay   = "day"   // 5 minute averages, 24 hours
	RangeMonth = "month" // 1 hour averages, 30 days
)

// NewHistory makes empty tiers for the given collection interval (seconds).
func NewHistory(interval int64) *History {
	return &History{Tiers: []*Tier{
		{Name: RangeHour, Step: interval, Cap: int(3600 / interval)},
		{Name: RangeDay, Step: 300, Cap: 288},
		{Name: RangeMonth, Step: 3600, Cap: 720},
	}}
}

// Add records a sample in every tier.
func (h *History) Add(s Sample) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, t := range h.Tiers {
		t.add(s, i == 0)
	}
}

// Latest is the newest raw sample.
func (h *History) Latest() (Sample, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	t := h.Tiers[0]
	if len(t.Samples) == 0 {
		return Sample{}, false
	}
	return t.Samples[len(t.Samples)-1], true
}

// Range returns a copy of a tier's samples, with the partly filled bucket
// averaged in as the last point so charts reach the present.
func (h *History) Range(name string) (samples []Sample, step int64, ok bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	for _, t := range h.Tiers {
		if t.Name != name {
			continue
		}
		res := append([]Sample(nil), t.Samples...)
		if len(t.Pending) > 0 {
			avg := Average(t.Pending)
			avg.T = t.Pending[0].T / t.Step * t.Step
			res = append(res, avg)
		}
		return res, t.Step, true
	}
	return nil, 0, false
}

// adopt replaces the tiers with loaded ones whose shape matches.
func (h *History) adopt(loaded []*Tier) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, l := range loaded {
		for i, t := range h.Tiers {
			if t.Name == l.Name && t.Step == l.Step {
				l.Cap = t.Cap
				if over := len(l.Samples) - l.Cap; over > 0 {
					l.Samples = l.Samples[over:]
				}
				h.Tiers[i] = l
			}
		}
	}
}

// ContainerStat summarizes one container over a range.
type ContainerStat struct {
	Name   string  `json:"name"`
	CPU    float64 `json:"cpu"`    // average percent
	CPUMax float64 `json:"cpuMax"` // highest point
	Mem    uint64  `json:"mem"`    // average bytes
	Sent   float64 `json:"sent"`   // bytes over the range
	Recv   float64 `json:"recv"`
}

// Summarize computes per-container averages and network totals.
func Summarize(ss []Sample, step int64) []ContainerStat {
	type acc struct {
		cpu, cpuMax, mem, tx, rx float64
		n                        int
	}
	m := map[string]*acc{}
	for _, s := range ss {
		for name, c := range s.Containers {
			a := m[name]
			if a == nil {
				a = &acc{}
				m[name] = a
			}
			a.cpu += c.CPU
			a.cpuMax = max(a.cpuMax, c.CPU)
			a.mem += float64(c.Mem)
			a.tx += c.Tx * float64(step)
			a.rx += c.Rx * float64(step)
			a.n++
		}
	}
	res := make([]ContainerStat, 0, len(m))
	for name, a := range m {
		k := float64(a.n)
		res = append(res, ContainerStat{Name: name, CPU: a.cpu / k, CPUMax: a.cpuMax, Mem: uint64(math.Round(a.mem / k)), Sent: a.tx, Recv: a.rx})
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res
}
