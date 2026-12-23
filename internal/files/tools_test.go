package files

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/ai"
)

// Every path here is inside the test's temporary folder: the module's data
// folder stands in for a protected path, so a broken guard can't harm the
// machine running the tests.
func TestAITools(t *testing.T) {
	tmp := t.TempDir()
	data := filepath.Join(tmp, "data")
	os.MkdirAll(data, 0o755)
	os.WriteFile(filepath.Join(data, "ai.json"), []byte(`{"anthropicKey":"sk"}`), 0o600)
	m := New(data, func() string { return tmp })
	tools := map[string]ai.Tool{}
	for _, tl := range m.AITools() {
		tools[tl.Name] = tl
		if tl.Confirm != (tl.Name != "files_list") {
			t.Errorf("%s: Confirm = %v", tl.Name, tl.Confirm)
		}
	}
	// call previews first, like the assistant does, then runs the tool.
	call := func(name string, in any) (string, string, error) {
		b, _ := json.Marshal(in)
		tl := tools[name]
		pv := ""
		if tl.Preview != nil {
			var err error
			if pv, err = tl.Preview(context.Background(), b); err != nil {
				return "", "", err
			}
		}
		out, err := tl.Run(context.Background(), b)
		s, _ := out.(string)
		return s, pv, err
	}
	type M = map[string]any
	f := filepath.Join(tmp, "app", "config.yml")

	if _, pv, err := call("files_write", M{"path": f, "content": "port: 80\nname: x\n"}); err != nil || !strings.HasPrefix(pv, "Create "+f) {
		t.Fatalf("write: %v %q", err, pv)
	}
	if _, _, err := call("files_write", M{"path": f, "content": "gone"}); err == nil {
		t.Error("overwrote without overwrite")
	}
	_, pv, err := call("files_edit", M{"path": f, "old": "port: 80", "new": "port: 81"})
	if err != nil || !strings.Contains(pv, "- port: 80\n+ port: 81") {
		t.Errorf("edit: %v %q", err, pv)
	}
	if _, _, err := call("files_edit", M{"path": f, "old": "nope", "new": "E"}); err == nil {
		t.Error("edited text that isn't there")
	}
	if s, _, err := call("files_read", M{"path": f}); err != nil || s != "port: 81\nname: x\n" {
		t.Errorf("read: %q %v", s, err)
	}
	big := filepath.Join(tmp, "big.log")
	os.WriteFile(big, []byte(strings.Repeat("é", toolReadMax)+"END"), 0o644)
	if s, _, err := call("files_read", M{"path": big, "tail": true}); err != nil || !strings.HasSuffix(s, "END") || strings.Contains(s, "\uFFFD") {
		t.Errorf("tail read: %v", err)
	}
	if s, _, err := call("files_list", M{"path": tmp, "match": "BIG"}); err != nil || !strings.Contains(s, "big.log") || strings.Contains(s, "app/") {
		t.Errorf("list: %q %v", s, err)
	}

	// Procyon's own secrets stay out of reach: directly, through a link, by
	// copying them or a folder around them.
	link := filepath.Join(tmp, "link")
	os.Symlink(data, link)
	for _, p := range []string{filepath.Join(data, "ai.json"), filepath.Join(link, "ai.json")} {
		if _, _, err := call("files_read", M{"path": p}); err == nil {
			t.Errorf("read %s", p)
		}
		if _, _, err := call("files_copy", M{"from": p, "to": filepath.Join(tmp, "copied")}); err == nil {
			t.Errorf("copied %s", p)
		}
	}
	if err := m.checkCopyFrom(tmp); err == nil {
		t.Error("a folder holding Procyon's data may be copied")
	}
	if err := m.checkRead("/etc/shadow"); err == nil {
		t.Error("password file may be read")
	}
	if _, _, err := call("files_write", M{"path": filepath.Join(data, "x"), "content": ""}); err == nil {
		t.Error("wrote into the data folder")
	}

	dir := filepath.Join(tmp, "new")
	if _, _, err := call("files_mkdir", M{"path": dir}); err != nil {
		t.Error(err)
	}
	if _, _, err := call("files_copy", M{"from": f, "to": filepath.Join(dir, "c.yml")}); err != nil {
		t.Error(err)
	}
	if _, _, err := call("files_move", M{"from": filepath.Join(dir, "c.yml"), "to": filepath.Join(dir, "d.yml")}); err != nil {
		t.Error(err)
	}
	if _, pv, err := call("files_set_permissions", M{"paths": []string{filepath.Join(dir, "d.yml")}, "mode": "600"}); err != nil || !strings.Contains(pv, "mode 600") {
		t.Errorf("perms: %v %q", err, pv)
	}
	if fi, err := os.Stat(filepath.Join(dir, "d.yml")); err != nil || fi.Mode().Perm() != 0o600 {
		t.Error("mode not set")
	}
	// One protected path refuses the whole batch.
	if _, _, err := call("files_delete", M{"paths": []string{dir, filepath.Join(data, "ai.json")}}); err == nil {
		t.Error("deleted from the data folder")
	}
	if _, pv, err := call("files_delete", M{"paths": []string{dir}}); err != nil || !strings.Contains(pv, "folder with 1 items") {
		t.Errorf("delete: %v %q", err, pv)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("still there")
	}
}
