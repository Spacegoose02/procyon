package monitor

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"sync"
	"time"
)

// Collector samples the host, GPUs and containers every Interval.
type Collector struct {
	Interval time.Duration
	// Hooks for tests; nil means the real readers.
	Host       func() counters
	Containers func(ctx context.Context) ([]containerRow, error)
	GPUs       func(ctx context.Context) []GPUSample

	mu        sync.Mutex
	prev      counters
	prevT     time.Time
	prevNet   map[string][2]uint64 // container -> rx, tx cumulative
	dockerErr string
}

func dockerStats(ctx context.Context) ([]containerRow, error) {
	if _, err := exec.LookPath("docker"); err != nil {
		return nil, errNoDocker
	}
	out, err := exec.CommandContext(ctx, "docker", "stats", "--no-stream", "--format", statsFormat).Output()
	if err != nil {
		var ee *exec.ExitError
		if errors.As(err, &ee) && len(ee.Stderr) > 0 {
			msg := strings.TrimSpace(string(ee.Stderr))
			if i := strings.LastIndex(msg, "\n"); i >= 0 {
				msg = msg[i+1:]
			}
			return nil, fmt.Errorf("docker stats: %s", msg)
		}
		return nil, err
	}
	return parseStats(string(out)), nil
}

// DockerError is the last error from docker stats, or "".
func (c *Collector) DockerError() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.dockerErr
}

// Sample takes one sample. The first call only primes the counters and
// returns ok=false.
func (c *Collector) Sample(ctx context.Context, now time.Time) (Sample, bool) {
	host, ctrs, gpus := c.Host, c.Containers, c.GPUs
	if host == nil {
		host = hostCounters
	}
	if ctrs == nil {
		ctrs = dockerStats
	}
	if gpus == nil {
		gpus = readGPUs
	}
	// docker stats and nvidia-smi are slow-ish; run them alongside.
	var rows []containerRow
	var derr error
	var gs []GPUSample
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); rows, derr = ctrs(ctx) }()
	go func() { defer wg.Done(); gs = gpus(ctx) }()
	cur := host()
	wg.Wait()

	c.mu.Lock()
	defer c.mu.Unlock()
	prev, prevT, prevNet := c.prev, c.prevT, c.prevNet
	c.prev, c.prevT = cur, now
	c.dockerErr = ""
	if derr != nil {
		c.dockerErr = derr.Error()
	}
	net := map[string][2]uint64{}
	for _, r := range rows {
		net[r.Name] = [2]uint64{r.RxCum, r.TxCum}
	}
	if derr == nil {
		c.prevNet = net
	}
	if prevT.IsZero() {
		return Sample{}, false
	}
	secs := now.Sub(prevT).Seconds()
	if secs <= 0 {
		return Sample{}, false
	}
	rate := func(a, b uint64) float64 {
		if b < a { // counter reset
			return 0
		}
		return float64(b-a) / secs
	}
	s := Sample{T: now.Unix(), MemTotal: cur.memTotal, Load: cur.load, GPUs: gs}
	if cur.memTotal > cur.memAvail {
		s.Mem = cur.memTotal - cur.memAvail
	}
	if dt := cur.cpuTotal - prev.cpuTotal; cur.cpuTotal > prev.cpuTotal && cur.cpuBusy >= prev.cpuBusy {
		s.CPU = float64(cur.cpuBusy-prev.cpuBusy) * 100 / float64(dt)
	}
	s.Rx, s.Tx = rate(prev.rx, cur.rx), rate(prev.tx, cur.tx)
	s.DiskR, s.DiskW = rate(prev.diskR, cur.diskR), rate(prev.diskW, cur.diskW)
	if len(rows) > 0 {
		s.Containers = make(map[string]CSample, len(rows))
		for _, r := range rows {
			cs := CSample{CPU: r.CPU, Mem: r.Mem}
			if p, ok := prevNet[r.Name]; ok {
				cs.Rx, cs.Tx = rate(p[0], r.RxCum), rate(p[1], r.TxCum)
			}
			s.Containers[r.Name] = cs
		}
	}
	return s, true
}
