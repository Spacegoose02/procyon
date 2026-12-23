package mcp

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

// Access levels. A read-only token only gets tools that change nothing. A
// control token can also start, stop and restart apps and VMs (controlTools), and
// an update token can update apps as well (updateTool).
const (
	AccessRead    = "read"
	AccessControl = "control"
	AccessUpdate  = "update"
	AccessFull    = "full"
)

const (
	tokenPrefix = "procyon_" // makes a leaked token easy to recognize and search for
	maxTokens   = 50
	maxName     = 60
	maxDays     = 3650
	// usedEvery is how often "last used" is written to disk per token.
	usedEvery = time.Minute
)

// Token is an access token without its secret, which is only shown once.
type Token struct {
	ID       string     `json:"id"`
	Name     string     `json:"name"`
	Access   string     `json:"access"`
	Created  time.Time  `json:"created"`
	Expires  *time.Time `json:"expires,omitempty"` // nil = never
	LastUsed *time.Time `json:"lastUsed,omitempty"`
}

func (t Token) expired(now time.Time) bool { return t.Expires != nil && !now.Before(*t.Expires) }

type savedToken struct {
	Token
	Hash string `json:"hash"` // SHA-256 of the secret
}

// tokenStore keeps tokens in <data>/mcp.json (mode 0600). Only hashes are
// saved, and the secrets are 256 random bits, so a plain SHA-256 is enough.
type tokenStore struct {
	path string
	now  func() time.Time

	mu     sync.Mutex
	tokens []savedToken
}

func loadTokens(dataDir string) (*tokenStore, error) {
	st := &tokenStore{path: filepath.Join(dataDir, "mcp.json"), now: time.Now}
	b, err := os.ReadFile(st.path)
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return nil, err
	}
	var f struct {
		Tokens []savedToken `json:"tokens"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", st.path, err)
	}
	st.tokens = f.Tokens
	return st, nil
}

// saveLocked writes tokens and, once that worked, makes them current.
func (st *tokenStore) saveLocked(tokens []savedToken) error {
	b, err := json.MarshalIndent(map[string]any{"tokens": tokens}, "", "  ")
	if err != nil {
		return err
	}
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
	st.tokens = tokens
	return nil
}

func (st *tokenStore) list() []Token {
	st.mu.Lock()
	defer st.mu.Unlock()
	res := make([]Token, 0, len(st.tokens))
	for _, t := range st.tokens {
		res = append(res, t.Token)
	}
	return res
}

// create makes a token and returns its secret. days 0 means no expiry.
func (st *tokenStore) create(name, access string, days int) (string, Token, error) {
	name = strings.TrimSpace(name)
	switch {
	case name == "":
		return "", Token{}, errors.New("give the token a name, such as the agent or computer that will use it")
	case !utf8.ValidString(name) || utf8.RuneCountInString(name) > maxName || strings.ContainsFunc(name, unicode.IsControl):
		return "", Token{}, fmt.Errorf("the name must be plain text of up to %d characters", maxName)
	case strings.EqualFold(name, "assistant"):
		return "", Token{}, errors.New("the action log uses that name for Procyon's own Assistant; pick another")
	case !slices.Contains([]string{AccessRead, AccessControl, AccessUpdate, AccessFull}, access):
		return "", Token{}, errors.New("access must be read, control, update or full")
	case days < 0 || days > maxDays:
		return "", Token{}, fmt.Errorf("expiry must be 0 (never) to %d days", maxDays)
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	if len(st.tokens) >= maxTokens {
		return "", Token{}, fmt.Errorf("there are already %d tokens; revoke one first", maxTokens)
	}
	for _, t := range st.tokens {
		if strings.EqualFold(t.Name, name) {
			return "", Token{}, fmt.Errorf("there is already a token named %q", t.Name)
		}
	}
	secret := make([]byte, 32)
	id := make([]byte, 6)
	if _, err := rand.Read(secret); err != nil {
		return "", Token{}, err
	}
	if _, err := rand.Read(id); err != nil {
		return "", Token{}, err
	}
	tok := tokenPrefix + hex.EncodeToString(secret)
	t := Token{ID: hex.EncodeToString(id), Name: name, Access: access, Created: st.now().UTC()}
	if days > 0 {
		exp := t.Created.AddDate(0, 0, days)
		t.Expires = &exp
	}
	if err := st.saveLocked(append(slices.Clone(st.tokens), savedToken{t, hash(tok)})); err != nil {
		return "", Token{}, err
	}
	return tok, t, nil
}

func (st *tokenStore) revoke(id string) (Token, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	i := slices.IndexFunc(st.tokens, func(t savedToken) bool { return t.ID == id })
	if i < 0 {
		return Token{}, errors.New("no such token")
	}
	t := st.tokens[i].Token
	return t, st.saveLocked(slices.Delete(slices.Clone(st.tokens), i, i+1))
}

// check returns the live token a secret belongs to, and notes that it was
// used. Comparing hashes of random secrets leaks nothing useful in timing.
func (st *tokenStore) check(secret string) (Token, bool) {
	if !strings.HasPrefix(secret, tokenPrefix) {
		return Token{}, false
	}
	h := hash(secret)
	st.mu.Lock()
	defer st.mu.Unlock()
	now := st.now().UTC()
	for i, t := range st.tokens {
		if t.Hash != h {
			continue
		}
		if t.expired(now) {
			return Token{}, false
		}
		if t.LastUsed == nil || now.Sub(*t.LastUsed) >= usedEvery {
			next := slices.Clone(st.tokens)
			next[i].LastUsed = &now
			_ = st.saveLocked(next) // only costs a stale "last used"
		}
		return t.Token, true
	}
	return Token{}, false
}

func hash(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}
