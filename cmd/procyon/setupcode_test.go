package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestShowCodeOnConsole(t *testing.T) {
	t.Setenv("PATH", "") // don't redraw this machine's login prompts
	p := filepath.Join(t.TempDir(), "issue.d", "procyon-setup.issue")
	showCodeOnConsole(p, "") // nothing to remove
	showCodeOnConsole(p, "ABCD-EFGH")
	b, err := os.ReadFile(p)
	if err != nil || !strings.Contains(string(b), "ABCD-EFGH") {
		t.Fatalf("%q, %v", b, err)
	}
	if fi, _ := os.Stat(p); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
	showCodeOnConsole(p, "")
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Fatalf("still there: %v", err)
	}
}
