package monitor

import (
	"context"
	"encoding/csv"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// counters are cumulative values read from the host.
type counters struct {
	cpuBusy, cpuTotal  uint64
	memTotal, memAvail uint64
	load               float64
	rx, tx             uint64
	diskR, diskW       uint64 // bytes
}

// Disk is one mounted filesystem.
type Disk struct {
	Path   string `json:"path"`
	Device string `json:"device,omitempty"`
	FS     string `json:"fs,omitempty"`
	Total  uint64 `json:"total"`
	Used   uint64 `json:"used"`
	Free   uint64 `json:"free"` // available to non-root users
}

// Pct is the used share in percent, computed like df: used / (used +
// available), so blocks reserved for root count as unavailable.
func (d Disk) Pct() float64 {
	if d.Used+d.Free == 0 {
		return 0
	}
	return float64(d.Used) * 100 / float64(d.Used+d.Free)
}

func atou(s string) uint64 { v, _ := strconv.ParseUint(s, 10, 64); return v }

// parseProcStat returns busy and total jiffies from the "cpu" line.
func parseProcStat(s string) (busy, total uint64) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 5 || f[0] != "cpu" {
			continue
		}
		// user nice system idle iowait irq softirq steal (guest is inside user)
		for i, v := range f[1:] {
			if i >= 8 {
				break
			}
			n := atou(v)
			total += n
			if i != 3 && i != 4 { // idle, iowait
				busy += n
			}
		}
		return
	}
	return
}

func parseMeminfo(s string) (total, avail uint64) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 2 {
			continue
		}
		switch f[0] {
		case "MemTotal:":
			total = atou(f[1]) * 1024
		case "MemAvailable:":
			avail = atou(f[1]) * 1024
		}
	}
	return
}

// parseNetDev sums received and sent bytes over interfaces that keep(name).
func parseNetDev(s string, keep func(string) bool) (rx, tx uint64) {
	for _, line := range strings.Split(s, "\n") {
		name, rest, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		name = strings.TrimSpace(name)
		f := strings.Fields(rest)
		if len(f) < 9 || !keep(name) {
			continue
		}
		rx += atou(f[0])
		tx += atou(f[8])
	}
	return
}

// parseDiskstats sums bytes read and written over devices that keep(name).
func parseDiskstats(s string, keep func(string) bool) (r, w uint64) {
	for _, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if len(f) < 10 || !keep(f[2]) {
			continue
		}
		r += atou(f[5]) * 512
		w += atou(f[9]) * 512
	}
	return
}

// parseSize reads docker's human sizes: "1.5GiB", "648B", "12.3kB", "0B".
func parseSize(s string) uint64 {
	s = strings.TrimSpace(s)
	i := strings.IndexFunc(s, func(r rune) bool { return (r < '0' || r > '9') && r != '.' })
	if i < 0 {
		i = len(s)
	}
	v, err := strconv.ParseFloat(s[:i], 64)
	if err != nil {
		return 0
	}
	mult := map[string]float64{
		"": 1, "B": 1,
		"kB": 1e3, "KB": 1e3, "MB": 1e6, "GB": 1e9, "TB": 1e12,
		"KiB": 1 << 10, "MiB": 1 << 20, "GiB": 1 << 30, "TiB": 1 << 40,
	}[strings.TrimSpace(s[i:])]
	return uint64(v * mult)
}

// containerRow is one line of docker stats, network still cumulative.
type containerRow struct {
	Name  string
	CPU   float64
	Mem   uint64
	RxCum uint64
	TxCum uint64
}

// statsFormat is the docker stats --format template parseStats reads.
const statsFormat = "{{.Name}}\t{{.CPUPerc}}\t{{.MemUsage}}\t{{.NetIO}}"

func parseStats(out string) []containerRow {
	var res []containerRow
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 4 || f[0] == "" || f[0] == "--" {
			continue
		}
		cpu, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(f[1]), "%"), 64)
		mem, _, _ := strings.Cut(f[2], "/")
		rx, tx, _ := strings.Cut(f[3], "/")
		res = append(res, containerRow{Name: f[0], CPU: cpu, Mem: parseSize(mem), RxCum: parseSize(rx), TxCum: parseSize(tx)})
	}
	return res
}

// nvidiaQuery is the nvidia-smi query parseNvidia reads.
var nvidiaQuery = []string{"--query-gpu=name,utilization.gpu,memory.used,memory.total,temperature.gpu", "--format=csv,noheader,nounits"}

func parseNvidia(out string) []GPUSample {
	r := csv.NewReader(strings.NewReader(out))
	r.TrimLeadingSpace = true
	r.FieldsPerRecord = -1
	recs, _ := r.ReadAll()
	var res []GPUSample
	num := func(s string) float64 { v, _ := strconv.ParseFloat(strings.TrimSpace(s), 64); return v } // "[N/A]" -> 0
	for _, f := range recs {
		if len(f) < 5 {
			continue
		}
		res = append(res, GPUSample{
			Name: strings.TrimSpace(f[0]), Util: num(f[1]),
			Mem: uint64(num(f[2]) * (1 << 20)), MemTotal: uint64(num(f[3]) * (1 << 20)), Temp: num(f[4]),
		})
	}
	return res
}

// readGPUs asks nvidia-smi, then the amdgpu sysfs files. Intel iGPUs have
// no utilization counter without intel_gpu_top, so they are not listed.
func readGPUs(ctx context.Context) []GPUSample {
	var res []GPUSample
	if _, err := exec.LookPath("nvidia-smi"); err == nil {
		if out, err := exec.CommandContext(ctx, "nvidia-smi", nvidiaQuery...).Output(); err == nil {
			res = append(res, parseNvidia(string(out))...)
		}
	}
	return append(res, readAMD("/sys/class/drm")...)
}

func readAMD(root string) []GPUSample {
	cards, _ := filepath.Glob(filepath.Join(root, "card[0-9]*", "device", "gpu_busy_percent"))
	var res []GPUSample
	for _, busy := range cards {
		dev := filepath.Dir(busy)
		rd := func(name string) string {
			b, _ := os.ReadFile(filepath.Join(dev, name))
			return strings.TrimSpace(string(b))
		}
		g := GPUSample{Name: "AMD GPU " + filepath.Base(filepath.Dir(dev)), Util: float64(atou(rd("gpu_busy_percent"))),
			Mem: atou(rd("mem_info_vram_used")), MemTotal: atou(rd("mem_info_vram_total"))}
		if t, _ := filepath.Glob(filepath.Join(dev, "hwmon", "hwmon*", "temp1_input")); len(t) > 0 {
			b, _ := os.ReadFile(t[0])
			g.Temp = float64(atou(strings.TrimSpace(string(b)))) / 1000
		}
		res = append(res, g)
	}
	return res
}

var errNoDocker = errors.New("docker is not available")
