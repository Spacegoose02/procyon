package ai

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
)

// Settings choose the model. They live in <data>/ai.json (mode 0600, since
// it may hold an API key).
type Settings struct {
	Provider    string `json:"provider"` // "" (off), "ollama" or "anthropic"
	OllamaURL   string `json:"ollamaUrl,omitempty"`
	OllamaModel string `json:"ollamaModel,omitempty"`
	// OllamaContext is the context size in tokens; 0 means the default.
	OllamaContext  int    `json:"ollamaContext,omitempty"`
	AnthropicModel string `json:"anthropicModel,omitempty"`
	AnthropicKey   string `json:"anthropicKey,omitempty"`
}

// Public is what the UI sees: the key is never sent back.
type Public struct {
	Settings
	HasKey bool `json:"hasKey"`
}

type settingsStore struct {
	path string
	mu   sync.Mutex
	s    Settings
}

func loadSettings(dataDir string) (*settingsStore, error) {
	st := &settingsStore{path: filepath.Join(dataDir, "ai.json")}
	b, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	return st, json.Unmarshal(b, &st.s)
}

func (st *settingsStore) get() Settings {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s
}

func (st *settingsStore) public() Public {
	s := st.get()
	p := Public{Settings: s, HasKey: s.AnthropicKey != ""}
	p.AnthropicKey = ""
	return p
}

// update saves new settings. An empty key keeps the stored one unless
// clearKey is set.
func (st *settingsStore) update(n Settings, clearKey bool) error {
	switch n.Provider {
	case "", "ollama", "anthropic":
	default:
		return fmt.Errorf("provider must be ollama, anthropic or empty")
	}
	if n.OllamaURL != "" {
		if err := st.validateURL(n.OllamaURL); err != nil {
			return err
		}
	}
	if err := n.validateContext(); err != nil {
		return err
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if n.AnthropicKey == "" && !clearKey {
		n.AnthropicKey = st.s.AnthropicKey
	}
	b, _ := json.MarshalIndent(n, "", "  ")
	if err := os.MkdirAll(filepath.Dir(st.path), 0o755); err != nil {
		return err
	}
	tmp := st.path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, st.path); err != nil {
		return err
	}
	st.s = n
	return nil
}

func (s Settings) validateContext() error {
	if s.OllamaContext != 0 && (s.OllamaContext < minContext || s.OllamaContext > maxContext) {
		return fmt.Errorf("the context size must be between %d and %d tokens", minContext, maxContext)
	}
	return nil
}

// provider builds the configured provider, or nil when the assistant is off.
func (s Settings) provider() Provider {
	switch s.Provider {
	case "ollama":
		return &Ollama{URL: s.OllamaURL, Model: s.OllamaModel, Context: s.OllamaContext}
	case "anthropic":
		return &Anthropic{Key: s.AnthropicKey, Model: s.AnthropicModel}
	}
	return nil
}

func (st *settingsStore) validateURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("Ollama URL must look like http://127.0.0.1:11434")
	}
	return nil
}
