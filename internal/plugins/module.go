package plugins

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// Errors that map to HTTP status codes.
var (
	ErrNotFound = errors.New("plugin not found")
	ErrChanged  = errors.New("the plugin changed since you reviewed it; review it again")
)

// DefaultSources is the plugin source list of a new server.
var DefaultSources = []Source{{
	Name: "Procyon Plugins", URL: "https://raw.githubusercontent.com/Spacegoose02/procyon/main/plugins/index.json", Enabled: true,
}}

// Source is a plugin index.
type Source struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

// Installed is a plugin on this server.
type Installed struct {
	ID          string            `json:"id"`
	Version     string            `json:"version"`
	ManifestURL string            `json:"manifestUrl"`
	Source      string            `json:"source,omitempty"` // source name, empty for a URL install
	Enabled     bool              `json:"enabled"`
	Installed   time.Time         `json:"installed"`
	Updated     time.Time         `json:"updated,omitzero"`
	Settings    map[string]string `json:"settings,omitempty"`
	HostPort    int               `json:"hostPort,omitempty"` // where the service listens on 127.0.0.1
	Token       string            `json:"token,omitempty"`    // sent to the service as X-Procyon-Plugin-Token
}

// State is plugins.json.
type State struct {
	Sources []Source    `json:"sources"`
	Plugins []Installed `json:"plugins"`
}

// Runner starts and stops plugin services. The default uses docker compose.
type Runner interface {
	Up(ctx context.Context, id string, compose []byte) error
	Down(ctx context.Context, id string) error
	Status(ctx context.Context, id string) string // running, exited, missing...
}

// Module serves /api/plugins/* and keeps plugin services running. It
// implements server.Module and ai.ToolProvider, and gives the assistant the
// tools of installed plugins (ai.DynamicToolProvider).
type Module struct {
	Dir     string        // Procyon state folder: plugins.json and plugins/<id>/
	AppData func() string // app data root; plugin data goes in <appdata>/plugins/<id>
	Runner  Runner
	// Fetch downloads a URL (at most max bytes). Swapped in tests.
	Fetch func(ctx context.Context, url string, max int64) ([]byte, error)
	// ServiceHost is where services are reached. Default 127.0.0.1.
	ServiceHost string
	Now         func() time.Time

	mu      sync.Mutex // guards plugins.json and plugin folders
	cacheMu sync.Mutex
	cache   map[string]cachedIndex
}

type cachedIndex struct {
	at    time.Time
	index Index
	err   error
}

// New creates the module. Call go m.StartServices(ctx) at startup.
func New(dir string, appdata func() string) *Module {
	return &Module{Dir: dir, AppData: appdata, Runner: &composeRunner{dir: filepath.Join(dir, "plugins")}}
}

func (m *Module) now() time.Time {
	if m.Now != nil {
		return m.Now()
	}
	return time.Now()
}

func (m *Module) file() string               { return filepath.Join(m.Dir, "plugins.json") }
func (m *Module) pluginDir(id string) string { return filepath.Join(m.Dir, "plugins", id) }
func (m *Module) manifestFile(id string) string {
	return filepath.Join(m.pluginDir(id), "plugin.json")
}
func (m *Module) filesDir(id string) string { return filepath.Join(m.pluginDir(id), "files") }

func (m *Module) load() (State, error) {
	st := State{Sources: slices.Clone(DefaultSources), Plugins: []Installed{}}
	b, err := os.ReadFile(m.file())
	if errors.Is(err, os.ErrNotExist) {
		return st, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("reading %s: %w", m.file(), err)
	}
	if st.Sources == nil {
		st.Sources = []Source{}
	}
	if st.Plugins == nil {
		st.Plugins = []Installed{}
	}
	return st, nil
}

// save writes plugins.json with mode 0600: settings may hold secrets.
func (m *Module) save(st State) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	tmp := m.file() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file())
}

func find(st State, id string) int {
	return slices.IndexFunc(st.Plugins, func(p Installed) bool { return p.ID == id })
}

func (m *Module) manifest(id string) (*Manifest, error) {
	b, err := os.ReadFile(m.manifestFile(id))
	if err != nil {
		return nil, err
	}
	var mf Manifest
	if err := json.Unmarshal(b, &mf); err != nil {
		return nil, err
	}
	return &mf, nil
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// ---------- downloads and sources ----------

var httpClient = &http.Client{Timeout: 30 * time.Second}

func (m *Module) fetch(ctx context.Context, u string, max int64) ([]byte, error) {
	if m.Fetch != nil {
		return m.Fetch(ctx, u, max)
	}
	req, err := http.NewRequestWithContext(ctx, "GET", u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "SGIU-Procyon")
	res, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return nil, fmt.Errorf("%s: %s", u, res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max {
		return nil, fmt.Errorf("%s is larger than %d KB", u, max>>10)
	}
	return b, nil
}

func checkURL(u string) (*url.URL, error) {
	p, err := url.Parse(u)
	if err != nil || (p.Scheme != "https" && p.Scheme != "http") || p.Host == "" {
		return nil, fmt.Errorf("%q is not an http(s) URL", u)
	}
	return p, nil
}

func resolve(base, ref string) (string, error) {
	b, err := checkURL(base)
	if err != nil {
		return "", err
	}
	r, err := url.Parse(ref)
	if err != nil {
		return "", err
	}
	out := b.ResolveReference(r).String()
	_, err = checkURL(out)
	return out, err
}

// Index is a plugin source's index.json.
type Index struct {
	Name    string       `json:"name,omitempty"`
	Plugins []IndexEntry `json:"plugins"`
}

// IndexEntry is one plugin in an index. Manifest may be relative to the
// index URL. SHA256 is the manifest's hash.
type IndexEntry struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Manifest    string `json:"manifest"`
	SHA256      string `json:"sha256"`
}

func (m *Module) index(ctx context.Context, src Source, refresh bool) (Index, error) {
	m.cacheMu.Lock()
	c, ok := m.cache[src.URL]
	m.cacheMu.Unlock()
	ttl := time.Hour
	if c.err != nil {
		ttl = time.Minute // retry a failed source soon
	}
	if ok && !refresh && time.Since(c.at) < ttl {
		return c.index, c.err
	}
	var idx Index
	b, err := m.fetch(ctx, src.URL, 1<<20)
	if err == nil {
		if err = json.Unmarshal(b, &idx); err != nil {
			err = fmt.Errorf("%s: %v", src.Name, err)
		}
	}
	if err == nil {
		for i, e := range idx.Plugins {
			if !idRe.MatchString(e.ID) || !hashRe.MatchString(e.SHA256) {
				err = fmt.Errorf("%s: entry %d has a bad id or sha256", src.Name, i)
				break
			}
			if idx.Plugins[i].Manifest, err = resolve(src.URL, e.Manifest); err != nil {
				break
			}
		}
	}
	m.cacheMu.Lock()
	if m.cache == nil {
		m.cache = map[string]cachedIndex{}
	}
	m.cache[src.URL] = cachedIndex{at: time.Now(), index: idx, err: err}
	m.cacheMu.Unlock()
	return idx, err
}

// Available is a plugin offered by a source.
type Available struct {
	IndexEntry
	Source    string `json:"source"`
	Installed string `json:"installed,omitempty"` // installed version
	Update    bool   `json:"update,omitempty"`
}

// SourceStatus is a source with its load error, if any.
type SourceStatus struct {
	Source
	Count int    `json:"count"`
	Error string `json:"error,omitempty"`
}

// Catalog lists the plugins every enabled source offers.
func (m *Module) Catalog(ctx context.Context, refresh bool) ([]Available, []SourceStatus, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil, nil, err
	}
	res, stats := []Available{}, []SourceStatus{}
	for _, s := range st.Sources {
		ss := SourceStatus{Source: s}
		if s.Enabled {
			idx, err := m.index(ctx, s, refresh)
			if err != nil {
				ss.Error = err.Error()
			}
			ss.Count = len(idx.Plugins)
			for _, e := range idx.Plugins {
				a := Available{IndexEntry: e, Source: s.Name}
				if i := find(st, e.ID); i >= 0 {
					a.Installed = st.Plugins[i].Version
					a.Update = CompareVersions(e.Version, a.Installed) > 0
				}
				res = append(res, a)
			}
		}
		stats = append(stats, ss)
	}
	sort.SliceStable(res, func(i, j int) bool { return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name) })
	return res, stats, nil
}

// SetSources replaces the source list.
func (m *Module) SetSources(list []Source) error {
	seen := map[string]bool{}
	for i := range list {
		s := &list[i]
		s.Name, s.URL = strings.TrimSpace(s.Name), strings.TrimSpace(s.URL)
		if s.Name == "" || len(s.Name) > 64 {
			return fmt.Errorf("each source needs a name (up to 64 characters)")
		}
		if _, err := checkURL(s.URL); err != nil {
			return err
		}
		if seen[s.URL] {
			return fmt.Errorf("%s is listed twice", s.URL)
		}
		seen[s.URL] = true
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	st.Sources = list
	return m.save(st)
}

// ---------- review, install, update ----------

// Ref names a plugin to install: from a source (Source + ID) or a manifest URL.
type Ref struct {
	Source string `json:"source,omitempty"`
	ID     string `json:"id,omitempty"`
	URL    string `json:"url,omitempty"`
	// SHA256 is the manifest hash the user reviewed. Install refuses a
	// different manifest.
	SHA256 string `json:"sha256,omitempty"`
}

// Review is what the user sees before installing or updating.
type Review struct {
	Manifest    *Manifest `json:"manifest"`
	ManifestURL string    `json:"manifestUrl"`
	Source      string    `json:"source,omitempty"`
	SHA256      string    `json:"sha256"`
	Permissions []string  `json:"permissions"`
	Installed   string    `json:"installed,omitempty"`
	// NewPermissions are the permissions the installed version doesn't have.
	NewPermissions []string `json:"newPermissions,omitempty"`
}

// Review downloads and checks a plugin's manifest without installing it.
func (m *Module) Review(ctx context.Context, ref Ref) (*Review, error) {
	murl, want, source, err := m.locate(ctx, ref, false)
	if err != nil {
		return nil, err
	}
	b, err := m.fetch(ctx, murl, MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	h := sum(b)
	if want != "" && h != want && ref.URL == "" {
		// The cached index may be older than the plugin: read it again.
		if murl, want, source, err = m.locate(ctx, ref, true); err != nil {
			return nil, err
		}
		if b, err = m.fetch(ctx, murl, MaxManifestBytes); err != nil {
			return nil, err
		}
		h = sum(b)
	}
	if want != "" && h != want {
		return nil, fmt.Errorf("plugin.json does not match the sha256 in the source index")
	}
	mf, err := ParseManifest(b)
	if err != nil {
		return nil, err
	}
	if ref.ID != "" && mf.ID != ref.ID {
		return nil, fmt.Errorf("the source lists %q but its plugin.json says %q", ref.ID, mf.ID)
	}
	r := &Review{Manifest: mf, ManifestURL: murl, Source: source, SHA256: h, Permissions: mf.Permissions()}
	m.mu.Lock()
	st, _ := m.load()
	m.mu.Unlock()
	if i := find(st, mf.ID); i >= 0 {
		r.Installed = st.Plugins[i].Version
		if old, err := m.manifest(mf.ID); err == nil {
			had := old.Permissions()
			for _, p := range r.Permissions {
				if !contains(had, p) {
					r.NewPermissions = append(r.NewPermissions, p)
				}
			}
		}
	}
	return r, nil
}

// locate finds a plugin's manifest URL and expected hash.
func (m *Module) locate(ctx context.Context, ref Ref, refresh bool) (murl, sha, source string, err error) {
	if ref.URL != "" {
		u := strings.TrimSpace(ref.URL)
		if !strings.HasSuffix(u, ".json") {
			u = strings.TrimSuffix(u, "/") + "/plugin.json"
		}
		_, err = checkURL(u)
		return u, "", "", err
	}
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return "", "", "", err
	}
	for _, s := range st.Sources {
		if ref.Source != "" && s.Name != ref.Source {
			continue
		}
		if !s.Enabled && ref.Source == "" {
			continue
		}
		idx, err := m.index(ctx, s, refresh)
		if err != nil {
			if ref.Source != "" {
				return "", "", "", err
			}
			continue
		}
		for _, e := range idx.Plugins {
			if e.ID == ref.ID {
				return e.Manifest, e.SHA256, s.Name, nil
			}
		}
	}
	return "", "", "", fmt.Errorf("no plugin source offers %q: %w", ref.ID, ErrNotFound)
}

// Install installs or updates a plugin. ref.SHA256 must be the hash from
// Review, so what gets installed is what the user reviewed.
func (m *Module) Install(ctx context.Context, ref Ref) (*Installed, error) {
	if !hashRe.MatchString(ref.SHA256) {
		return nil, errors.New("review the plugin first (sha256 is missing)")
	}
	r, err := m.Review(ctx, ref)
	if err != nil {
		return nil, err
	}
	if r.SHA256 != ref.SHA256 {
		return nil, ErrChanged
	}
	mf := r.Manifest
	files := map[string][]byte{}
	var total int64
	for p, want := range mf.Files {
		u, err := resolve(r.ManifestURL, p)
		if err != nil {
			return nil, err
		}
		b, err := m.fetch(ctx, u, MaxFileBytes)
		if err != nil {
			return nil, err
		}
		if sum(b) != want {
			return nil, fmt.Errorf("%s does not match its sha256 in plugin.json", p)
		}
		if total += int64(len(b)); total > MaxTotalBytes {
			return nil, fmt.Errorf("the plugin is larger than %d MB", MaxTotalBytes>>20)
		}
		files[p] = b
	}
	raw, _ := json.MarshalIndent(mf, "", "  ")

	m.mu.Lock()
	unlocked := false
	unlock := func() {
		if !unlocked {
			unlocked = true
			m.mu.Unlock()
		}
	}
	defer unlock()
	st, err := m.load()
	if err != nil {
		return nil, err
	}
	// Write into a new folder, then swap it in.
	stage := m.pluginDir(mf.ID) + ".new"
	_ = os.RemoveAll(stage)
	if err := writeTree(stage, raw, files); err != nil {
		_ = os.RemoveAll(stage)
		return nil, err
	}
	i := find(st, mf.ID)
	if i < 0 {
		st.Plugins = append(st.Plugins, Installed{ID: mf.ID, Enabled: true, Installed: m.now().UTC(), Settings: map[string]string{}})
		i = len(st.Plugins) - 1
	} else {
		st.Plugins[i].Updated = m.now().UTC()
	}
	p := &st.Plugins[i]
	p.Version, p.ManifestURL, p.Source = mf.Version, r.ManifestURL, r.Source
	if p.Token == "" {
		p.Token = randomToken()
	}
	if mf.Service != nil && p.HostPort == 0 && mf.Service.Network != "host" {
		if p.HostPort, err = freePort(); err != nil {
			_ = os.RemoveAll(stage)
			return nil, err
		}
	}
	old := m.pluginDir(mf.ID) + ".old"
	_ = os.RemoveAll(old)
	_ = os.Rename(m.pluginDir(mf.ID), old)
	if err := os.Rename(stage, m.pluginDir(mf.ID)); err != nil {
		_ = os.Rename(old, m.pluginDir(mf.ID))
		return nil, err
	}
	_ = os.RemoveAll(old)
	if err := m.save(st); err != nil {
		return nil, err
	}
	res := *p
	unlock() // pulling an image can take minutes
	if res.Enabled {
		if err := m.applyService(ctx, res, mf); err != nil {
			return &res, fmt.Errorf("installed, but the service didn't start: %w", err)
		}
	}
	return &res, nil
}

func writeTree(dir string, manifest []byte, files map[string][]byte) error {
	if err := os.MkdirAll(filepath.Join(dir, "files"), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "plugin.json"), manifest, 0o600); err != nil {
		return err
	}
	for p, b := range files {
		dst := filepath.Join(dir, "files", filepath.FromSlash(p))
		if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
			return err
		}
		if err := os.WriteFile(dst, b, 0o600); err != nil {
			return err
		}
	}
	return nil
}

func freePort() (int, error) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port, nil
}

// Update reinstalls a plugin from where it came from. The caller passes the
// sha256 of the reviewed manifest (see Review with the plugin's ref).
func (m *Module) UpdateRef(id string) (Ref, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Ref{}, err
	}
	i := find(st, id)
	if i < 0 {
		return Ref{}, ErrNotFound
	}
	if p := st.Plugins[i]; p.Source != "" {
		return Ref{Source: p.Source, ID: p.ID}, nil
	}
	return Ref{URL: st.Plugins[i].ManifestURL}, nil
}

// Remove stops a plugin's service and deletes the plugin. Its data folder
// (<appdata>/plugins/<id>) is kept.
func (m *Module) Remove(ctx context.Context, id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := find(st, id)
	if i < 0 {
		return ErrNotFound
	}
	if mf, err := m.manifest(id); err == nil && mf.Service != nil {
		if err := m.Runner.Down(ctx, id); err != nil {
			return fmt.Errorf("stopping the plugin's service: %w", err)
		}
	}
	st.Plugins = slices.Delete(st.Plugins, i, i+1)
	if err := m.save(st); err != nil {
		return err
	}
	return os.RemoveAll(m.pluginDir(id))
}

// SetEnabled turns a plugin on or off. A disabled plugin's UI isn't loaded,
// its tools are gone and its service is stopped.
func (m *Module) SetEnabled(ctx context.Context, id string, on bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := find(st, id)
	if i < 0 {
		return ErrNotFound
	}
	st.Plugins[i].Enabled = on
	if err := m.save(st); err != nil {
		return err
	}
	mf, err := m.manifest(id)
	if err != nil || mf.Service == nil {
		return err
	}
	if !on {
		return m.Runner.Down(ctx, id)
	}
	return m.applyService(ctx, st.Plugins[i], mf)
}

// ---------- settings ----------

// SettingView is a setting with its current value. Secret values are never
// sent back: Set says whether one is stored.
type SettingView struct {
	Setting
	Value string `json:"value"`
	Set   bool   `json:"set,omitempty"`
}

func (m *Module) settingsView(p Installed, mf *Manifest) []SettingView {
	res := []SettingView{}
	for _, s := range mf.Settings {
		v, ok := p.Settings[s.Key]
		if !ok {
			v = s.Default
		}
		sv := SettingView{Setting: s, Value: v}
		if s.Type == "secret" {
			sv.Value, sv.Set = "", v != ""
		}
		res = append(res, sv)
	}
	return res
}

// Settings returns a plugin's settings.
func (m *Module) Settings(id string) ([]SettingView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return nil, err
	}
	i := find(st, id)
	if i < 0 {
		return nil, ErrNotFound
	}
	mf, err := m.manifest(id)
	if err != nil {
		return nil, err
	}
	return m.settingsView(st.Plugins[i], mf), nil
}

// SaveSettings validates and stores settings, then restarts the service so
// it sees them. A secret left empty keeps its stored value.
func (m *Module) SaveSettings(ctx context.Context, id string, values map[string]string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := find(st, id)
	if i < 0 {
		return ErrNotFound
	}
	mf, err := m.manifest(id)
	if err != nil {
		return err
	}
	p := &st.Plugins[i]
	next := map[string]string{}
	for _, s := range mf.Settings {
		v, given := values[s.Key]
		if s.Type == "secret" && v == "" {
			v, given = p.Settings[s.Key], true
		}
		if !given {
			v = s.Default
		}
		v = strings.TrimSpace(v)
		if err := checkValue(s, v); err != nil {
			return err
		}
		next[s.Key] = v
	}
	for k := range values {
		if !slices.ContainsFunc(mf.Settings, func(s Setting) bool { return s.Key == k }) {
			return fmt.Errorf("unknown setting %q", k)
		}
	}
	p.Settings = next
	if err := m.save(st); err != nil {
		return err
	}
	if p.Enabled && mf.Service != nil {
		return m.applyService(ctx, *p, mf)
	}
	return nil
}

func checkValue(s Setting, v string) error {
	if len(v) > 4000 || strings.ContainsAny(v, "\x00\n\r") {
		return fmt.Errorf("%s: value is too long or has line breaks", s.Label)
	}
	if v == "" {
		if s.Required {
			return fmt.Errorf("%s is required", s.Label)
		}
		return nil
	}
	switch s.Type {
	case "number":
		if _, err := fmt.Sscanf(v, "%g", new(float64)); err != nil {
			return fmt.Errorf("%s must be a number", s.Label)
		}
	case "bool":
		if v != "true" && v != "false" {
			return fmt.Errorf("%s must be true or false", s.Label)
		}
	case "select":
		if !contains(s.Options, v) {
			return fmt.Errorf("%s must be one of %s", s.Label, strings.Join(s.Options, ", "))
		}
	}
	return nil
}

// ---------- overview ----------

// View is an installed plugin as the Plugins page shows it.
type View struct {
	ID          string        `json:"id"`
	Name        string        `json:"name"`
	Version     string        `json:"version"`
	Description string        `json:"description,omitempty"`
	Author      string        `json:"author,omitempty"`
	Homepage    string        `json:"homepage,omitempty"`
	Source      string        `json:"source,omitempty"`
	ManifestURL string        `json:"manifestUrl"`
	Enabled     bool          `json:"enabled"`
	Installed   time.Time     `json:"installed"`
	Updated     time.Time     `json:"updated,omitzero"`
	Permissions []string      `json:"permissions"`
	Settings    []SettingView `json:"settings"`
	Web         []string      `json:"web,omitempty"`
	Tools       []string      `json:"tools,omitempty"`
	Service     string        `json:"service,omitempty"` // container state, when the plugin has one
	Image       string        `json:"image,omitempty"`
	Error       string        `json:"error,omitempty"`
}

// List returns the installed plugins.
func (m *Module) List(ctx context.Context) ([]View, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res := []View{}
	for _, p := range st.Plugins {
		v := View{ID: p.ID, Version: p.Version, Source: p.Source, ManifestURL: p.ManifestURL, Enabled: p.Enabled,
			Installed: p.Installed, Updated: p.Updated, Name: p.ID, Permissions: []string{}, Settings: []SettingView{}}
		mf, err := m.manifest(p.ID)
		if err != nil {
			v.Error = "plugin.json is missing or unreadable: reinstall the plugin"
			res = append(res, v)
			continue
		}
		v.Name, v.Description, v.Author, v.Homepage = mf.Name, mf.Description, mf.Author, mf.Homepage
		v.Permissions, v.Settings, v.Web = mf.Permissions(), m.settingsView(p, mf), mf.Web
		for _, t := range mf.Tools {
			v.Tools = append(v.Tools, toolName(p.ID, t.Name))
		}
		if mf.Service != nil {
			v.Image = mf.Service.Image
			v.Service = "stopped"
			if p.Enabled {
				v.Service = m.Runner.Status(ctx, p.ID)
			}
		}
		res = append(res, v)
	}
	sort.Slice(res, func(i, j int) bool { return strings.ToLower(res[i].Name) < strings.ToLower(res[j].Name) })
	return res, nil
}

// UIScript is a plugin script the web UI loads after login.
type UIScript struct {
	Plugin string `json:"plugin"`
	URL    string `json:"url"`
}

// UIScripts lists the web scripts of enabled plugins.
func (m *Module) UIScripts() ([]UIScript, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	res := []UIScript{}
	for _, p := range st.Plugins {
		if !p.Enabled {
			continue
		}
		mf, err := m.manifest(p.ID)
		if err != nil {
			continue
		}
		for _, w := range mf.Web {
			res = append(res, UIScript{Plugin: p.ID, URL: "/api/plugins/" + p.ID + "/files/" + w + "?v=" + url.QueryEscape(p.Version)})
		}
	}
	return res, nil
}

// File returns one of an installed plugin's files with its content type.
func (m *Module) File(id, p string) ([]byte, string, error) {
	if !idRe.MatchString(id) || checkFile(p) != nil {
		return nil, "", ErrNotFound
	}
	mf, err := m.manifest(id)
	if err != nil {
		return nil, "", ErrNotFound
	}
	if _, ok := mf.Files[p]; !ok {
		return nil, "", ErrNotFound
	}
	b, err := os.ReadFile(filepath.Join(m.filesDir(id), filepath.FromSlash(p)))
	if err != nil {
		return nil, "", ErrNotFound
	}
	return b, fileTypes[filepathExt(p)], nil
}

func filepathExt(p string) string { return filepath.Ext(p) }

// ---------- plugin data ----------

// MaxDataBytes caps a plugin's stored data.
const MaxDataBytes = 1 << 20

func (m *Module) dataFile(id string) string { return filepath.Join(m.Dir, "plugin-data", id+".json") }

// Data returns the JSON a plugin's UI stored (null when nothing is stored).
// It lets plugins without a service keep state. It is kept when the plugin
// is removed, so reinstalling brings it back.
func (m *Module) Data(id string) (json.RawMessage, error) {
	if err := m.installed(id); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(m.dataFile(id))
	if errors.Is(err, os.ErrNotExist) {
		return json.RawMessage("null"), nil
	}
	return b, err
}

// SetData stores a plugin's JSON data.
func (m *Module) SetData(id string, b []byte) error {
	if err := m.installed(id); err != nil {
		return err
	}
	if len(b) > MaxDataBytes {
		return fmt.Errorf("plugin data is larger than %d KB", MaxDataBytes>>10)
	}
	if !json.Valid(b) {
		return errors.New("plugin data must be JSON")
	}
	if err := os.MkdirAll(filepath.Dir(m.dataFile(id)), 0o700); err != nil {
		return err
	}
	tmp := m.dataFile(id) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.dataFile(id))
}

func (m *Module) installed(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	if find(st, id) < 0 {
		return ErrNotFound
	}
	return nil
}
