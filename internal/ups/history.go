package ups

import (
	"sync"
)

// Point is one history value. Older tiers average points into buckets.
type Point struct {
	T       int64   `json:"t"` // unix seconds, start of the bucket
	Charge  float64 `json:"charge"`
	Load    float64 `json:"load"`
	Runtime float64 `json:"runtime"`   // seconds
	InputV  float64 `json:"inputV"`    // volts
	OnBatt  float64 `json:"onBattery"` // share of the bucket spent on battery, 0..1
	n       int
}

// Ranges and their resolution, like the Monitoring page.
var ranges = map[string]struct {
	step int64
	cap  int
	tier int
}{"hour": {10, 360, 0}, "day": {300, 288, 1}, "month": {3600, 720, 2}}

type tier struct {
	Step   int64   `json:"step"`
	Cap    int     `json:"cap"`
	Points []Point `json:"points"`
	cur    *Point
}

func (t *tier) add(p Point) {
	b := p.T - p.T%t.Step
	if t.cur != nil && t.cur.T != b {
		t.push(*t.cur)
		t.cur = nil
	}
	if t.cur == nil {
		t.cur = &Point{T: b}
	}
	c := t.cur
	c.n++
	f := 1 / float64(c.n)
	c.Charge += (p.Charge - c.Charge) * f
	c.Load += (p.Load - c.Load) * f
	c.Runtime += (p.Runtime - c.Runtime) * f
	c.InputV += (p.InputV - c.InputV) * f
	c.OnBatt += (p.OnBatt - c.OnBatt) * f
}

func (t *tier) push(p Point) {
	t.Points = append(t.Points, p)
	if over := len(t.Points) - t.Cap; over > 0 {
		t.Points = append(t.Points[:0:0], t.Points[over:]...)
	}
}

// History keeps UPS readings for an hour, a day and 30 days.
type History struct {
	mu    sync.RWMutex
	Tiers []*tier `json:"tiers"`
}

func newHistory() *History {
	h := &History{}
	for _, n := range []string{"hour", "day", "month"} {
		r := ranges[n]
		h.Tiers = append(h.Tiers, &tier{Step: r.step, Cap: r.cap})
	}
	return h
}

// Add records a reading.
func (h *History) Add(p Point) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, t := range h.Tiers {
		t.add(p)
	}
}

// Range returns the points of a range, including the bucket in progress.
func (h *History) Range(name string) ([]Point, int64, bool) {
	r, ok := ranges[name]
	if !ok {
		return nil, 0, false
	}
	h.mu.RLock()
	defer h.mu.RUnlock()
	t := h.Tiers[r.tier]
	res := append([]Point{}, t.Points...)
	if t.cur != nil {
		res = append(res, *t.cur)
	}
	return res, r.step, true
}

// adopt takes tiers read from disk when they match the layout.
func (h *History) adopt(ts []*tier) {
	if len(ts) != len(h.Tiers) {
		return
	}
	for i, t := range ts {
		if t == nil || t.Step != h.Tiers[i].Step {
			return
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for i, t := range ts {
		t.Cap = h.Tiers[i].Cap
		if len(t.Points) > t.Cap {
			t.Points = t.Points[len(t.Points)-t.Cap:]
		}
		h.Tiers[i] = t
	}
}
