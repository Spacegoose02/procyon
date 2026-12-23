package config

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestSetupCode(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadSetupCode(dir); !errors.Is(err, ErrNoSetupCode) {
		t.Fatalf("before the first start: %v", err)
	}
	st, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	code := st.SetupCode()
	if !regexp.MustCompile(`^[A-HJKMNP-Z2-9]{4}-[A-HJKMNP-Z2-9]{4}$`).MatchString(code) {
		t.Fatalf("code = %q", code)
	}
	p := filepath.Join(dir, SetupCodeFile)
	if fi, err := os.Stat(p); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("code file: %v %v", fi, err)
	}
	if got, err := ReadSetupCode(dir); err != nil || got != code {
		t.Fatalf("ReadSetupCode = %q, %v; want %q", got, err, code)
	}

	// Typed by hand: case, dash and spaces don't matter.
	for _, ok := range []string{code, strings.ToLower(code), strings.ReplaceAll(code, "-", ""), " " + strings.ReplaceAll(code, "-", " ") + "\n"} {
		if !st.CheckSetupCode(ok) {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "-", code[:8], code + "A", "0000-0000"} {
		if st.CheckSetupCode(bad) {
			t.Errorf("%q accepted", bad)
		}
	}

	// A restart keeps the code the installer printed.
	st, err = Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if st.SetupCode() != code {
		t.Fatalf("code changed on restart: %q, was %q", st.SetupCode(), code)
	}

	// Setting the password ends it.
	if err := st.SetPassword("", "owner-password"); err != nil {
		t.Fatal(err)
	}
	if st.SetupCode() != "" || st.CheckSetupCode(code) || st.CheckSetupCode("") {
		t.Fatal("code still works after the password is set")
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("code file still there: %v", err)
	}
	if _, err := ReadSetupCode(dir); !errors.Is(err, ErrAlreadySetUp) {
		t.Fatalf("after setup: %v", err)
	}
}

// A damaged code file is replaced, and a leftover one is removed when a
// restored configuration brings a password.
func TestSetupCodeFileRepaired(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, SetupCodeFile)
	if err := os.WriteFile(p, []byte("\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if st.SetupCode() == "" || st.CheckSetupCode("") {
		t.Fatal("an empty code file must not open setup")
	}
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(`{"passwordHash":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if st, err = Load(dir, "/srv/appdata"); err != nil || st.SetupCode() != "" {
		t.Fatalf("restored server still has a code: %v", err)
	}
	if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("leftover code file not removed")
	}
}
