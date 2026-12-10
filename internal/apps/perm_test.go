//go:build !windows

package apps

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAppFilesAreRootOnly(t *testing.T) {
	m := &Manager{Dir: t.TempDir()}
	dir := m.appDir("demo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// An older version left these world-readable.
	for _, f := range []string{m.appFile("demo"), m.composeFile("demo")} {
		if err := os.WriteFile(f, []byte("PASSWORD=x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	m.TightenPermissions()
	for _, f := range []string{m.appFile("demo"), m.composeFile("demo")} {
		if fi, _ := os.Stat(f); fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: mode %v after TightenPermissions", filepath.Base(f), fi.Mode().Perm())
		}
	}
	if err := os.Chmod(m.appFile("demo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := writeAtomic(m.appFile("demo"), []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(m.appFile("demo")); fi.Mode().Perm() != 0o600 {
		t.Errorf("writeAtomic left mode %v", fi.Mode().Perm())
	}
}
