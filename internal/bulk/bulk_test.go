package bulk

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

type fakeApps struct {
	mu     sync.Mutex
	list   []apps.Status
	calls  []string
	fail   map[string]bool
	events []string
}

func (f *fakeApps) List(context.Context) ([]apps.Status, error) { return f.list, nil }

func (f *fakeApps) Action(_ context.Context, name, action string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, action+" "+name)
	if f.fail[name] {
		return "Container " + name + " Starting\nError response from daemon: port is already allocated\n", errors.New("exit status 1")
	}
	return "", nil
}

func (f *fakeApps) Notify(level, kind, subject, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.events = append(f.events, level+" "+kind+" "+subject+" "+text)
}

func app(name, state string, env ...string) apps.Status {
	a := apps.App{Name: name, Image: name + ":latest"}
	for _, e := range env {
		k, v, _ := strings.Cut(e, "=")
		a.Env = append(a.Env, apps.Env{Key: k, Value: v})
	}
	return apps.Status{App: a, State: state}
}

func names(items []Item) []string {
	var n []string
	for _, it := range items {
		n = append(n, it.Name)
	}
	return n
}

func TestOrder(t *testing.T) {
	list := []apps.App{
		{Name: "zigbee", Env: []apps.Env{{Value: "mqtt://mosquitto:1883"}}},
		{Name: "homeassistant"},
		{Name: "mosquitto"},
		{Name: "nodered", Env: []apps.Env{{Value: "http://homeassistant:8123"}, {Value: "mosquitto"}}},
		{Name: "qbittorrent", Network: "container:gluetun"},
		{Name: "gluetun"},
		{Name: "immich", Compose: "services:\n  server:\n    environment:\n      DB_HOSTNAME: postgres\n"},
		{Name: "postgres"},
		// Names inside longer words don't count.
		{Name: "db", Env: []apps.Env{{Value: "postgres-db"}, {Value: "mydb"}}},
	}
	order, deps := Order(list)
	pos := map[string]int{}
	for i, n := range order {
		pos[n] = i
	}
	if len(order) != len(list) {
		t.Fatalf("order %v", order)
	}
	for _, d := range [][2]string{{"mosquitto", "zigbee"}, {"homeassistant", "nodered"}, {"mosquitto", "nodered"}, {"gluetun", "qbittorrent"}, {"postgres", "immich"}} {
		if pos[d[0]] > pos[d[1]] {
			t.Errorf("%s should start before %s: %v", d[0], d[1], order)
		}
	}
	if len(deps["db"]) != 0 {
		t.Errorf("db deps = %v, want none", deps["db"])
	}
	if !deps["immich"]["postgres"] || deps["postgres"]["immich"] {
		t.Errorf("deps = %v", deps)
	}
	// Without references, the order is alphabetical.
	o2, _ := Order([]apps.App{{Name: "c"}, {Name: "a"}, {Name: "b"}})
	if !slices.Equal(o2, []string{"a", "b", "c"}) {
		t.Errorf("order = %v", o2)
	}
}

func TestOrderCycle(t *testing.T) {
	order, _ := Order([]apps.App{
		{Name: "a", Env: []apps.Env{{Value: "b"}}},
		{Name: "b", Env: []apps.Env{{Value: "a"}}},
		{Name: "c", Env: []apps.Env{{Value: "a"}}},
	})
	if len(order) != 3 || order[2] != "c" {
		t.Errorf("order = %v", order)
	}
}

func TestPlan(t *testing.T) {
	f := &fakeApps{list: []apps.Status{
		app("web", "exited", "DB=db:5432"),
		app("db", "exited"),
		app("cache", "running"),
		app("half", "partial"),
		app("new", "missing"),
	}}
	m := New(f)
	ctx := context.Background()
	start, err := m.Plan(ctx, "start", nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := names(start); !slices.Equal(got, []string{"db", "half", "new", "web"}) {
		t.Errorf("start plan = %v", got)
	}
	if !slices.Equal(start[3].After, []string{"db"}) {
		t.Errorf("web after = %v", start[3].After)
	}
	stop, _ := m.Plan(ctx, "stop", nil)
	if got := names(stop); !slices.Equal(got, []string{"half", "cache"}) {
		t.Errorf("stop plan = %v", got)
	}
	only, _ := m.Plan(ctx, "start", []string{"web", "cache"})
	if got := names(only); !slices.Equal(got, []string{"web"}) {
		t.Errorf("start only = %v", got)
	}
	if _, err := m.Plan(ctx, "start", []string{"nope"}); err == nil {
		t.Error("unknown app accepted")
	}
	if _, err := m.Plan(ctx, "restart", nil); err == nil {
		t.Error("unknown action accepted")
	}
}

func TestRunStopsInReverseOrder(t *testing.T) {
	f := &fakeApps{list: []apps.Status{
		app("web", "running", "DB=db:5432"),
		app("db", "running"),
		app("updating", "running"),
	}}
	m := New(f)
	m.Busy = func(n string) bool { return n == "updating" }
	j, err := m.Begin(context.Background(), "stop", nil, "manual")
	if err != nil {
		t.Fatal(err)
	}
	if got := names(j.Items); !slices.Equal(got, []string{"web", "updating", "db"}) {
		t.Errorf("plan = %v", got)
	}
	m.Wait()
	if !slices.Equal(f.calls, []string{"stop web", "stop db"}) {
		t.Errorf("calls = %v", f.calls)
	}
	cur := m.Current()
	if !cur.Done || cur.Finished.IsZero() {
		t.Errorf("job not done: %+v", cur)
	}
	if c := cur.Counts(); c[Done] != 2 || c[Skipped] != 1 {
		t.Errorf("counts = %v", c)
	}
}

func TestRunReportsFailures(t *testing.T) {
	f := &fakeApps{list: []apps.Status{app("a", "exited"), app("b", "exited")}, fail: map[string]bool{"a": true}}
	m := New(f)
	m.Notify = f
	if _, err := m.Begin(context.Background(), "start", nil, "manual"); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	cur := m.Current()
	if cur.Items[0].State != Failed || !strings.Contains(cur.Items[0].Detail, "port is already allocated") {
		t.Errorf("a = %+v", cur.Items[0])
	}
	if cur.Items[1].State != Done {
		t.Errorf("b = %+v (a failure must not stop the run)", cur.Items[1])
	}
	if len(f.events) != 1 || !strings.Contains(f.events[0], "warning apps a Start all couldn't start a") {
		t.Errorf("events = %v", f.events)
	}
}

func TestBeginNothingAndBusy(t *testing.T) {
	f := &fakeApps{list: []apps.Status{app("a", "running")}}
	m := New(f)
	if _, err := m.Begin(context.Background(), "start", nil, "manual"); !errors.Is(err, ErrNothing) {
		t.Errorf("err = %v, want ErrNothing", err)
	}
	m.job = &Job{Action: "stop"}
	if _, err := m.Begin(context.Background(), "stop", nil, "manual"); !errors.Is(err, ErrBusy) {
		t.Errorf("err = %v, want ErrBusy", err)
	}
}

func TestHTTP(t *testing.T) {
	f := &fakeApps{list: []apps.Status{app("a", "exited"), app("b", "exited"), app("c", "running")}}
	m := New(f)
	mux := http.NewServeMux()
	m.Routes(mux, func(h http.HandlerFunc) http.Handler { return h })
	do := func(method, path, body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(method, path, strings.NewReader(body)))
		var v map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &v)
		return rec.Code, v
	}
	if code, v := do("GET", "/api/bulk", ""); code != 200 || v["job"] != nil {
		t.Errorf("before: %d %v", code, v)
	}
	if code, v := do("GET", "/api/bulk/plan/stop", ""); code != 200 || len(v["items"].([]any)) != 1 {
		t.Errorf("plan: %d %v", code, v)
	}
	if code, _ := do("POST", "/api/bulk/start", `{"apps":["b"]}`); code != 202 {
		t.Errorf("start: %d", code)
	}
	m.Wait()
	if !slices.Equal(f.calls, []string{"start b"}) {
		t.Errorf("calls = %v", f.calls)
	}
	if code, _ := do("POST", "/api/bulk/start", `{"apps":["c"]}`); code != 409 {
		t.Errorf("nothing to start: %d", code)
	}
	if code, _ := do("POST", "/api/bulk/start", `{"apps":["zzz"]}`); code != 400 {
		t.Errorf("unknown app: %d", code)
	}
	if code, _ := do("POST", "/api/bulk/start", ""); code != 202 {
		t.Errorf("start all, empty body: %d", code)
	}
	m.Wait()
	if code, v := do("GET", "/api/bulk", ""); code != 200 || v["job"].(map[string]any)["done"] != true {
		t.Errorf("after: %d %v", code, v)
	}
}

func TestAITools(t *testing.T) {
	f := &fakeApps{list: []apps.Status{app("a", "running"), app("b", "running"), app("c", "running")}}
	m := New(f)
	tools := map[string]func(context.Context, json.RawMessage) (any, error){}
	for _, tl := range m.AITools() {
		tools[tl.Name] = tl.Run
		if tl.Name != "apps_bulk_status" && !tl.Confirm {
			t.Errorf("%s must need approval", tl.Name)
		}
	}
	if _, err := tools["apps_stop_all"](context.Background(), json.RawMessage(`{"except":["b"]}`)); err != nil {
		t.Fatal(err)
	}
	m.Wait()
	if !slices.Equal(f.calls, []string{"stop c", "stop a"}) {
		t.Errorf("calls = %v", f.calls)
	}
	res, _ := tools["apps_bulk_status"](context.Background(), nil)
	if j, ok := res.(aiJob); !ok || !j.Done || j.Counts[Done] != 2 {
		t.Errorf("status = %#v", res)
	}
}
