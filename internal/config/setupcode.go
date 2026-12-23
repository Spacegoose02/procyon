package config

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// SetupCodeFile holds the one-time setup code in the data folder until the
// admin password is set. Only root can read it, so knowing the code proves
// access to the server itself (its installer output, console or shell) and
// not just to the network. Configuration backups leave it out.
const SetupCodeFile = "setup-code"

const (
	// No 0/O, 1/I/L: the code is read off a screen and typed by hand.
	setupCodeChars = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"
	setupCodeLen   = 8 // about 40 bits; wrong tries are throttled too
)

// Errors from ReadSetupCode.
var (
	ErrAlreadySetUp = errors.New("the admin password is already set, so there is no setup code")
	ErrNoSetupCode  = errors.New("no setup code yet: start Procyon first")
)

func newSetupCode() (string, error) {
	out := make([]byte, 0, setupCodeLen)
	b := make([]byte, 1)
	// Drop the bytes past the last full multiple, so every character is
	// equally likely.
	limit := 256 - 256%len(setupCodeChars)
	for len(out) < setupCodeLen {
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		if int(b[0]) < limit {
			out = append(out, setupCodeChars[int(b[0])%len(setupCodeChars)])
		}
	}
	return string(out), nil
}

// normalizeSetupCode accepts any case, with or without the dash and spaces.
func normalizeSetupCode(s string) string {
	return strings.NewReplacer("-", "", " ", "", "\t", "", "\r", "", "\n", "").Replace(strings.ToUpper(s))
}

func validSetupCode(s string) bool {
	return len(s) == setupCodeLen && strings.Trim(s, setupCodeChars) == ""
}

// formatSetupCode shows a code as ABCD-EFGH.
func formatSetupCode(s string) string { return s[:setupCodeLen/2] + "-" + s[setupCodeLen/2:] }

// initSetupCode makes sure a server without a password has a setup code, and
// that one with a password has none. The code survives restarts, so the one
// the installer printed keeps working.
func (st *Store) initSetupCode() error {
	p := filepath.Join(filepath.Dir(st.path), SetupCodeFile)
	if st.s.PasswordHash != "" {
		st.setupCode = ""
		_ = os.Remove(p) // useless once a password is set
		return nil
	}
	if b, err := os.ReadFile(p); err == nil {
		if c := normalizeSetupCode(string(b)); validSetupCode(c) {
			st.setupCode = c
			return os.Chmod(p, 0o600)
		}
	}
	c, err := newSetupCode()
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(formatSetupCode(c)+"\n"), 0o600); err != nil {
		return fmt.Errorf("saving the setup code: %w", err)
	}
	if err := os.Rename(tmp, p); err != nil {
		return fmt.Errorf("saving the setup code: %w", err)
	}
	st.setupCode = c
	return nil
}

// SetupCode returns the code to show on the server, or "" once a password
// is set. Never send it to a browser.
func (st *Store) SetupCode() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.setupCode == "" {
		return ""
	}
	return formatSetupCode(st.setupCode)
}

// CheckSetupCode reports whether code is this server's setup code. It is
// always false once a password is set.
func (st *Store) CheckSetupCode(code string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.PasswordHash == "" && st.setupCode != "" &&
		subtle.ConstantTimeCompare([]byte(normalizeSetupCode(code)), []byte(st.setupCode)) == 1
}

// ReadSetupCode reads the code of the server that uses dataDir, for the
// setup-code command.
func ReadSetupCode(dataDir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dataDir, "config.json"))
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNoSetupCode
	}
	if err != nil {
		return "", err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil {
		return "", err
	}
	if s.PasswordHash != "" {
		return "", ErrAlreadySetUp
	}
	b, err = os.ReadFile(filepath.Join(dataDir, SetupCodeFile))
	if errors.Is(err, os.ErrNotExist) {
		return "", ErrNoSetupCode
	}
	if err != nil {
		return "", err
	}
	c := normalizeSetupCode(string(b))
	if !validSetupCode(c) {
		return "", ErrNoSetupCode
	}
	return formatSetupCode(c), nil
}
