package ai

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/apps"
)

func TestSetLimitsTool(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	m := &apps.Manager{Dir: t.TempDir()}
	ctx := context.Background()
	for _, a := range []*apps.App{
		{Name: "web", Image: "nginx", Env: []apps.Env{{Key: "PASS", Value: "s3cret", Secret: true}}},
		{Name: "stack", Compose: "services:\n  db:\n    image: postgres\n  web:\n    image: nginx\n"},
	} {
		if _, err := m.Save(ctx, a, true); err != nil {
			t.Fatal(err)
		}
	}
	tool := setLimitsTool(m)
	if !tool.Confirm {
		t.Fatal("changing limits must need approval")
	}
	run := func(in string) error { _, err := tool.Run(ctx, json.RawMessage(in)); return err }
	for _, in := range []string{`{"name":"web","cpus":2,"memory_mib":512}`, `{"name":"web","cpus":0}`, `{"name":"stack","service":"db","memory_mib":1024}`} {
		if err := run(in); err != nil {
			t.Fatalf("%s: %v", in, err)
		}
	}
	web, _ := m.Get("web")
	if web.Limits == nil || *web.Limits != (apps.Limits{MemoryMiB: 512}) || web.Env[0].Value != "s3cret" {
		t.Errorf("web: %+v %+v", web.Limits, web.Env)
	}
	if st, _ := m.Get("stack"); st.ServiceLimits["db"].MemoryMiB != 1024 {
		t.Errorf("stack: %+v", st.ServiceLimits)
	}
	for in, want := range map[string]string{
		`{"name":"web"}`:                                "give cpus",
		`{"name":"stack","cpus":1}`:                     "db, web",
		`{"name":"web","service":"x","cpus":1}`:         "one container",
		`{"name":"web","memory_mib":1}`:                 "at least 6 MB",
		`{"name":"nope","cpus":1}`:                      "not found",
		`{"name":"stack","service":"cache","cpus":1.5}`: "db, web",
	} {
		if err := run(in); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
}
