package apps

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestPatch(t *testing.T) {
	base := App{Name: "db", Image: "postgres:16", Devices: []string{"/dev/dri"},
		Ports:   []Port{{Host: 5432, Container: 5432, Protocol: "tcp", Label: "SQL"}, {Host: 9000, Container: 9000}},
		Volumes: []Volume{{Host: "/srv/db", Container: "/data", Label: "Data"}},
		Env:     []Env{{Key: "DB_PASSWORD", Value: "hunter22", Secret: true}, {Key: "TZ", Value: "UTC"}}}
	a := base
	err := a.Patch(json.RawMessage(`{"image":"postgres:17","ports":[{"host":5433,"container":5432},{"host":80,"container":80}],
		"env":[{"key":"DB_PASSWORD","value":"(hidden)"},{"key":"NEW","value":"1"}]}`), Remove{Ports: []int{9000}, Env: []string{"TZ"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(a.Ports) != 2 || a.Ports[0] != (Port{Host: 5433, Container: 5432, Protocol: "tcp", Label: "SQL"}) || a.Ports[1].Label != "" {
		t.Errorf("ports %+v", a.Ports)
	}
	if len(a.Env) != 2 || a.Env[0].Value != "hunter22" || !a.Env[0].Secret || a.Env[1].Key != "NEW" {
		t.Errorf("env %+v", a.Env)
	}
	if len(a.Volumes) != 1 || len(a.Devices) != 1 || a.Image != "postgres:17" {
		t.Errorf("lost settings: %+v", a)
	}
	if base.Ports[0].Host != 5432 || base.Env[0].Value != "hunter22" {
		t.Error("the original changed")
	}
	d := Diff(&base, &a)
	for _, want := range []string{"- Image: postgres:16", "+ Image: postgres:17", "+ Port: 5433 → 5432/tcp", "- Variable: TZ=UTC", "+ Variable: NEW=1"} {
		if !strings.Contains(d, want) {
			t.Errorf("diff lacks %q:\n%s", want, d)
		}
	}
	if strings.Contains(d, "DB_PASSWORD") {
		t.Errorf("unchanged password in diff:\n%s", d)
	}
	b := a
	if err := b.Patch(json.RawMessage(`{"env":[{"key":"DB_PASSWORD","value":"correct-horse"}]}`), Remove{}); err != nil {
		t.Fatal(err)
	}
	if d := Diff(&a, &b); d != "+ Variable: DB_PASSWORD gets a new hidden value" {
		t.Errorf("password diff %q", d)
	}
	for _, bad := range []string{`{"env":[{"key":"OTHER_KEY","value":"(hidden)"}]}`, `{"nope":1}`, `[]`} {
		if err := b.Patch(json.RawMessage(bad), Remove{}); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}

func TestEditCompose(t *testing.T) {
	a := App{Name: "s", Compose: `services:
  db: # the database
    image: postgres:16
    environment:
      - POSTGRES_PASSWORD=hunter22
      - POSTGRES_USER=me
  web:
    image: web:1
    ports: ["8080:80"]
    environment:
      API_KEY: abcdef123
`}
	old := a
	err := a.EditCompose([]ComposeEdit{
		{Path: []string{"services", "db", "image"}, Value: "postgres:17"},
		{Path: []string{"services", "db", "environment"}, Value: []any{"POSTGRES_PASSWORD=(hidden)", "POSTGRES_USER=you"}},
		{Path: []string{"services", "web", "environment", "DEBUG"}, Value: "1"},
		{Path: []string{"services", "web", "ports"}, Remove: true},
		{Path: []string{"services", "web", "mem"}, Value: float64(8080)},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"# the database", "postgres:17", "POSTGRES_PASSWORD=hunter22", "POSTGRES_USER=you", "API_KEY: abcdef123", `DEBUG: "1"`, "mem: 8080"} {
		if !strings.Contains(a.Compose, want) {
			t.Errorf("lacks %q:\n%s", want, a.Compose)
		}
	}
	if strings.Contains(a.Compose, "8080:80") || strings.Contains(a.Compose, Hidden) {
		t.Errorf("got:\n%s", a.Compose)
	}
	if d := Diff(&old, &a); strings.Contains(d, "hunter22") || !strings.Contains(d, "postgres:17") {
		t.Errorf("diff:\n%s", d)
	}
	for _, bad := range []ComposeEdit{
		{Path: []string{"services"}, Value: "x"},
		{Path: []string{"services", "nope", "image"}, Remove: true},
		{Path: []string{"services", "web", "environment", "OTHER"}, Value: "(hidden)"},
		{Path: []string{"services", "db", "environment", "X"}, Value: "1"}, // a list
	} {
		if err := a.EditCompose([]ComposeEdit{bad}); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

// Everything in an App must show on the approval card, new fields included.
func TestSummaryShowsEveryField(t *testing.T) {
	for _, base := range []App{{Name: "a", Image: "i"}, {Name: "a", Compose: "services: {a: {image: b}}"}} {
		typ := reflect.TypeOf(base)
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i).Name
			if base.IsStack() != (f == "ServiceLimits") && f != "Name" && f != "Widget" {
				continue // stacks ignore the single-container fields, and the reverse
			}
			if f == "Compose" {
				continue
			}
			a := *base.Clone()
			v := reflect.ValueOf(&a).Elem().Field(i)
			switch v.Kind() {
			case reflect.String:
				v.SetString("x")
			case reflect.Int:
				v.SetInt(7)
			case reflect.Bool:
				v.SetBool(true)
			case reflect.Slice:
				v.Set(reflect.MakeSlice(v.Type(), 1, 1))
				if v.Type().Elem().Kind() == reflect.String {
					v.Index(0).SetString("x")
				}
			case reflect.Pointer:
				v.Set(reflect.New(v.Type().Elem()))
			case reflect.Map:
				v.Set(reflect.MakeMap(v.Type()))
				v.SetMapIndex(reflect.ValueOf("x"), reflect.Zero(v.Type().Elem()))
			default:
				t.Fatalf("%s: teach this test about %s", f, v.Kind())
			}
			if reflect.DeepEqual(a.Summary(), base.Summary()) {
				t.Errorf("Summary doesn't show %s", f)
			}
		}
	}
}

func TestPatchLeavesLimitsOfOriginal(t *testing.T) {
	a := App{Name: "a", Image: "i", Limits: &Limits{MemoryMiB: 100}}
	b := a
	if err := b.Patch(json.RawMessage(`{"limits":{"memoryMiB":200}}`), Remove{}); err != nil {
		t.Fatal(err)
	}
	if a.Limits.MemoryMiB != 100 || b.Limits.MemoryMiB != 200 || !strings.Contains(Diff(&a, &b), "200") {
		t.Errorf("a %+v b %+v", a.Limits, b.Limits)
	}
}
