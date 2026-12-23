package apps

import (
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func renderService(t *testing.T, a App, name string) map[string]any {
	t.Helper()
	a.Normalize()
	if err := a.Validate(); err != nil {
		t.Fatal(err)
	}
	b, err := a.RenderCompose(false)
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Services map[string]map[string]any `yaml:"services"`
	}
	if err := yaml.Unmarshal(b, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Services[name]
}

func TestLimitsSingleContainer(t *testing.T) {
	s := renderService(t, App{Name: "web", Image: "nginx", GPU: GPUNvidia, Limits: &Limits{CPUs: 1.5, MemoryMiB: 512}}, "web")
	if s["cpus"] != 1.5 || s["mem_limit"] != "512m" || s["deploy"] == nil {
		t.Errorf("limits not rendered beside the GPU: %v", s)
	}
	s = renderService(t, App{Name: "web", Image: "nginx", Limits: &Limits{}}, "web")
	if _, ok := s["cpus"]; ok || s["mem_limit"] != nil {
		t.Errorf("no limit should render nothing: %v", s)
	}
}

func TestLimitsValidate(t *testing.T) {
	for _, l := range []Limits{{CPUs: -1}, {CPUs: 0.001}, {CPUs: 5000}, {MemoryMiB: -5}, {MemoryMiB: 5}, {MemoryMiB: 1 << 30}} {
		one := App{Name: "a", Image: "x", Limits: &l}
		stack := App{Name: "a", Compose: "services:\n  db:\n    image: x\n", ServiceLimits: map[string]Limits{"db": l}}
		for _, a := range []App{one, stack} {
			a.Normalize()
			if a.Validate() == nil {
				t.Errorf("%+v should be rejected (stack %v)", l, a.IsStack())
			}
		}
	}
}

const limitStack = `services:
  db:
    image: postgres:16
    cpu_quota: 50000
    cpu_period: 100000
    deploy:
      resources:
        limits: {cpus: "2", memory: 1G, pids: 100}
        reservations: {memory: 128M}
  web:
    image: nginx
    mem_limit: 300m
`

func TestLimitsStack(t *testing.T) {
	a := App{Name: "s", Compose: limitStack, Limits: &Limits{CPUs: 9},
		ServiceLimits: map[string]Limits{"db": {CPUs: 0.5, MemoryMiB: 2048}, "gone": {CPUs: 1}, "web": {}}}
	db := renderService(t, a, "db")
	if db["cpus"] != nil || db["mem_limit"] != nil || db["cpu_quota"] != nil || db["cpu_period"] != nil {
		t.Errorf("compose rejects these beside deploy limits: %v", db)
	}
	if d := deployLimits(db); d["cpus"] != "0.5" || d["memory"] != "2048m" || d["pids"] != 100 {
		t.Errorf("deploy limits: %v", d)
	}
	if web := renderService(t, a, "web"); web["mem_limit"] != "300m" || web["cpus"] != nil {
		t.Errorf("a service without its own limit keeps the YAML's: %v", web)
	}
	a.ServiceLimits["web"] = Limits{CPUs: 0.5, MemoryMiB: 100}
	if web := renderService(t, a, "web"); web["mem_limit"] != "100m" || web["cpus"] != 0.5 {
		t.Errorf("web: %v", web)
	}
	delete(a.ServiceLimits, "web")
	a.Normalize()
	if a.Limits != nil || len(a.ServiceLimits) != 1 {
		t.Errorf("stale and empty limits should be dropped: %v %v", a.Limits, a.ServiceLimits)
	}
}

func TestComposeServices(t *testing.T) {
	l, err := ComposeServices(limitStack)
	if err != nil || len(l) != 2 || l[0].Name != "db" || l[0].Limits != (Limits{2, 1024}) || l[1].Limits != (Limits{0, 300}) {
		t.Fatalf("%+v %v", l, err)
	}
	for _, bad := range []string{"", "services: {}", "a: [", "services: [x]"} {
		if _, err := ComposeServices(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestParseMiB(t *testing.T) {
	for in, want := range map[string]int{"512m": 512, "1.5gb": 1536, "2GiB": 2048, "1073741824": 1024, "700k": 1, "64 M": 64} {
		if got, err := parseMiB(in); err != nil || got != want {
			t.Errorf("%q = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "m", "-1", "${MEM}", "1x", "99999999t", "NaN"} {
		if v, err := parseMiB(in); err == nil {
			t.Errorf("%q = %d, want an error", in, v)
		}
	}
	if _, ok := LimitsFromService(map[string]any{"cpus": strings.Repeat("x", 3)}); ok {
		t.Error("unreadable cpus should not be ok")
	}
}
