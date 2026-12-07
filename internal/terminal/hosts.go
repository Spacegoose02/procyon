package terminal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

// Host is a saved SSH destination. Passwords are never stored: sessions run
// the system ssh binary in a PTY, so password prompts happen in the terminal.
type Host struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Host string `json:"host"`
	Port int    `json:"port,omitempty"`
	User string `json:"user,omitempty"`
}

var (
	// Hostnames, IPv4 and IPv6 (with an optional %zone). Never starts with "-",
	// so it can't be read as an ssh option.
	reHost = regexp.MustCompile(`^[A-Za-z0-9_:\[][A-Za-z0-9_.:%\[\]-]*$`)
	reUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`)
)

// Validate checks and normalizes a host.
func (h *Host) Validate() error {
	h.Name = strings.TrimSpace(h.Name)
	h.Host = strings.TrimSpace(h.Host)
	h.User = strings.TrimSpace(h.User)
	if h.Host == "" || len(h.Host) > 253 || !reHost.MatchString(h.Host) {
		return fmt.Errorf("invalid host %q", h.Host)
	}
	if h.User != "" && (len(h.User) > 64 || !reUser.MatchString(h.User)) {
		return fmt.Errorf("invalid user %q", h.User)
	}
	if h.Port == 0 {
		h.Port = 22
	}
	if h.Port < 1 || h.Port > 65535 {
		return fmt.Errorf("invalid port %d", h.Port)
	}
	if h.Name == "" {
		h.Name = h.Dest()
	}
	if utf8.RuneCountInString(h.Name) > 64 {
		return errors.New("name is too long (64 characters max)")
	}
	return nil
}

// Dest is the user@host argument for ssh.
func (h *Host) Dest() string {
	host := strings.Trim(h.Host, "[]")
	if h.User == "" {
		return host
	}
	return h.User + "@" + host
}

// hostStore persists hosts to a JSON file.
type hostStore struct {
	path string
	mu   sync.Mutex
}

func (s *hostStore) list() ([]Host, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loadLocked()
}

func (s *hostStore) loadLocked() ([]Host, error) {
	b, err := os.ReadFile(s.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Host{}, nil
	}
	if err != nil {
		return nil, err
	}
	var hs []Host
	if err := json.Unmarshal(b, &hs); err != nil {
		return nil, fmt.Errorf("%s: %v", s.path, err)
	}
	if hs == nil {
		hs = []Host{}
	}
	return hs, nil
}

func (s *hostStore) saveLocked(hs []Host) error {
	if err := os.MkdirAll(filepath.Dir(s.path), 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(hs, "", "  ")
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path)
}

func (s *hostStore) get(id string) (Host, error) {
	hs, err := s.list()
	if err != nil {
		return Host{}, err
	}
	for _, h := range hs {
		if h.ID == id {
			return h, nil
		}
	}
	return Host{}, errNotFound
}

// put adds a host (empty ID) or replaces the host with the same ID.
func (s *hostStore) put(h Host) (Host, error) {
	if err := h.Validate(); err != nil {
		return h, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	hs, err := s.loadLocked()
	if err != nil {
		return h, err
	}
	if h.ID == "" {
		b := make([]byte, 6)
		_, _ = rand.Read(b)
		h.ID = hex.EncodeToString(b)
		hs = append(hs, h)
	} else {
		found := false
		for i := range hs {
			if hs[i].ID == h.ID {
				hs[i], found = h, true
			}
		}
		if !found {
			return h, errNotFound
		}
	}
	return h, s.saveLocked(hs)
}

func (s *hostStore) remove(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	hs, err := s.loadLocked()
	if err != nil {
		return err
	}
	out := hs[:0]
	for _, h := range hs {
		if h.ID != id {
			out = append(out, h)
		}
	}
	if len(out) == len(hs) {
		return errNotFound
	}
	return s.saveLocked(out)
}
