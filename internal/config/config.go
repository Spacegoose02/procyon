// Package config holds Procyon's persistent settings and login handling.
package config

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/Spacegoose02/procyon/internal/store"
)

// Settings are saved to <data>/config.json.
type Settings struct {
	PasswordHash string `json:"passwordHash,omitempty"`
	// TOTPSecret (base32) turns on two-factor sign-in for the admin.
	TOTPSecret string `json:"totpSecret,omitempty"`
	// RecoveryCodes are bcrypt hashes of unused two-factor recovery codes.
	RecoveryCodes []string `json:"recoveryCodes,omitempty"`
	AppDataRoot   string   `json:"appDataRoot"` // default host folder for app data
	Timezone      string   `json:"timezone,omitempty"`
	// StoreSources are the app store catalogs. nil means the defaults.
	StoreSources []store.Source `json:"storeSources,omitempty"`
}

// Store loads and saves settings and tracks login sessions.
type Store struct {
	path string
	mu   sync.Mutex
	s    Settings
	// sessions maps the SHA-256 of each session token to its expiry. They
	// are saved to sessionsFile so a restart or upgrade doesn't sign anyone
	// out. Only hashes are stored: the file can't be used to sign in.
	sessions     map[string]time.Time
	sessionsPath string
	// Two-factor: the secret being set up, the last TOTP step used (so a
	// code works once), and a clock for tests.
	pendingTOTP string
	lastStep    int64
	// Wrong codes in a row, and when sign-in with a code opens again.
	codeFails     int
	codeLockUntil time.Time
	clock         func() time.Time
	// setupCode is needed to set the first password (see setupcode.go).
	setupCode string
}

// SessionTTL is how long a login lasts.
const SessionTTL = 7 * 24 * time.Hour

// SessionsFile holds the live sessions (token hashes and expiry) in the
// data folder. Configuration backups leave it out.
const SessionsFile = "sessions.json"

// Load reads settings from dataDir, creating defaults on first run.
func Load(dataDir, defaultAppData string) (*Store, error) {
	st := &Store{path: filepath.Join(dataDir, "config.json"), sessions: map[string]time.Time{},
		sessionsPath: filepath.Join(dataDir, SessionsFile)}
	st.loadSessions()
	b, err := os.ReadFile(st.path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		st.s = Settings{AppDataRoot: defaultAppData, Timezone: hostTZ()}
		if err := st.saveLocked(); err != nil {
			return nil, err
		}
		return st, st.initSetupCode()
	case err != nil:
		return nil, err
	}
	if err := json.Unmarshal(b, &st.s); err != nil {
		return nil, err
	}
	if st.s.AppDataRoot == "" {
		st.s.AppDataRoot = defaultAppData
	}
	return st, st.initSetupCode()
}

func hostTZ() string {
	if b, err := os.ReadFile("/etc/timezone"); err == nil && len(b) > 1 {
		return string(b[:len(b)-1])
	}
	if l, err := os.Readlink("/etc/localtime"); err == nil {
		const p = "/usr/share/zoneinfo/"
		if i := len(p); len(l) > i && l[:i] == p {
			return l[i:]
		}
	}
	return "Etc/UTC"
}

// Get returns a copy of the settings.
func (st *Store) Get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	s := st.s
	s.TOTPSecret, s.RecoveryCodes = "", nil // secrets stay in here
	if s.StoreSources == nil {
		s.StoreSources = append([]store.Source(nil), store.DefaultSources...)
	} else {
		s.StoreSources = append([]store.Source(nil), s.StoreSources...)
	}
	return s
}

// SetSources replaces the store sources.
func (st *Store) SetSources(src []store.Source) error {
	for _, s := range src {
		if s.Name == "" || !(strings.HasPrefix(s.URL, "https://") || strings.HasPrefix(s.URL, "http://")) {
			return errors.New("each source needs a name and an http(s) URL")
		}
		if !slices.Contains(store.Kinds, s.Kind) {
			return errors.New("source kind must be one of " + strings.Join(store.Kinds, ", "))
		}
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	st.s.StoreSources = append([]store.Source{}, src...)
	return st.saveLocked()
}

// Update applies non-secret settings.
func (st *Store) Update(appData, tz string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if appData != "" {
		if !filepath.IsAbs(appData) {
			return errors.New("app data folder must be an absolute path")
		}
		st.s.AppDataRoot = filepath.Clean(appData)
	}
	if tz != "" {
		st.s.Timezone = tz
	}
	return st.saveLocked()
}

func (st *Store) saveLocked() error {
	if err := os.MkdirAll(filepath.Dir(st.path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st.s, "", "  ")
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.path)
}

// NeedsSetup is true until the admin password has been set.
func (st *Store) NeedsSetup() bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.PasswordHash == ""
}

// SetPassword sets the admin password. When a password exists, current must match.
func (st *Store) SetPassword(current, next string) error {
	if len(next) < 8 {
		return errors.New("password must be at least 8 characters")
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.s.PasswordHash != "" && st.checkPasswordLocked(current) != nil {
		return errors.New("current password is wrong")
	}
	h, err := bcrypt.GenerateFromPassword([]byte(next), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	st.s.PasswordHash = string(h)
	st.sessions = map[string]time.Time{} // log out everywhere
	if err := st.saveSessionsLocked(); err != nil {
		return err
	}
	if err := st.saveLocked(); err != nil {
		return err
	}
	return st.initSetupCode() // a password is set now: the code is spent
}

// Login checks the admin name, password and, when two-factor is on, the
// code (a TOTP code or a recovery code), and returns a new session token.
// ErrCodeRequired means only the code is missing.
func (st *Store) Login(user, password, code string) (string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if !ValidAdminName(user) || st.checkPasswordLocked(password) != nil {
		return "", errors.New("wrong user name or password")
	}
	if st.s.TOTPSecret != "" {
		if err := st.checkSecondFactorLocked(code); err != nil {
			return "", err
		}
	}
	return st.newSessionLocked(), nil
}

func (st *Store) checkPasswordLocked(password string) error {
	if st.s.PasswordHash == "" || bcrypt.CompareHashAndPassword([]byte(st.s.PasswordHash), []byte(password)) != nil {
		return errors.New("wrong password")
	}
	return nil
}

// NewSession creates a session (used right after first-run setup).
func (st *Store) NewSession() string {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.newSessionLocked()
}

func (st *Store) newSessionLocked() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	tok := hex.EncodeToString(b)
	st.sessions[hashToken(tok)] = time.Now().Add(SessionTTL)
	_ = st.saveSessionsLocked() // a failed write only costs a sign-in after a restart
	return tok
}

func hashToken(tok string) string {
	sum := sha256.Sum256([]byte(tok))
	return hex.EncodeToString(sum[:])
}

// loadSessions reads the saved sessions, dropping expired ones. A missing
// or unreadable file just means nobody is signed in.
func (st *Store) loadSessions() {
	b, err := os.ReadFile(st.sessionsPath)
	if err != nil {
		return
	}
	var saved map[string]time.Time
	if json.Unmarshal(b, &saved) != nil {
		return
	}
	now := time.Now()
	for h, exp := range saved {
		if len(h) == sha256.Size*2 && now.Before(exp) && exp.Before(now.Add(SessionTTL+time.Minute)) {
			st.sessions[h] = exp
		}
	}
}

func (st *Store) saveSessionsLocked() error {
	if st.sessionsPath == "" {
		return nil
	}
	now := time.Now()
	for h, exp := range st.sessions {
		if now.After(exp) {
			delete(st.sessions, h)
		}
	}
	if err := os.MkdirAll(filepath.Dir(st.sessionsPath), 0o700); err != nil {
		return err
	}
	b, _ := json.Marshal(st.sessions)
	tmp := st.sessionsPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, st.sessionsPath)
}

// Valid reports whether a session token is live.
func (st *Store) Valid(tok string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	h := hashToken(tok)
	exp, ok := st.sessions[h]
	if !ok {
		return false
	}
	if time.Now().After(exp) {
		delete(st.sessions, h)
		_ = st.saveSessionsLocked()
		return false
	}
	return true
}

// Logout ends a session.
func (st *Store) Logout(tok string) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if _, ok := st.sessions[hashToken(tok)]; ok {
		delete(st.sessions, hashToken(tok))
		_ = st.saveSessionsLocked()
	}
}
