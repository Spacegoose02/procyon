package store

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Source kinds.
const (
	KindProcyon = "procyon" // index.json in Procyon format
	KindCasaOS  = "casaos"  // zip of a CasaOS app store (Apps/<name>/docker-compose.yml)
	KindUnraid  = "unraid"  // a single Unraid XML template
	// KindUnraidRepo is a zip of a template repository full of Unraid XML
	// templates, such as GitHub's archive of linuxserver/templates. Procyon
	// reads open-source template repos directly; it does not use the Unraid
	// Community Applications feed, which has no license for reuse.
	KindUnraidRepo = "unraid-repo"
)

// Kinds lists the valid source kinds.
var Kinds = []string{KindProcyon, KindCasaOS, KindUnraid, KindUnraidRepo}

// Source is a remote catalog of templates.
type Source struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Kind    string `json:"kind"`
	Enabled bool   `json:"enabled"`
	License string `json:"license,omitempty"` // shown on each app, e.g. "GPL-3.0"
}

// DefaultSources ship enabled on new installs.
var DefaultSources = []Source{
	{Name: "Procyon Community", Kind: KindProcyon, Enabled: true,
		URL: "https://raw.githubusercontent.com/Spacegoose02/procyon/main/store/index.json"},
	{Name: "CasaOS App Store", Kind: KindCasaOS, Enabled: true, License: "Apache-2.0",
		URL: "https://github.com/IceWhaleTech/_appstore/archive/refs/heads/main.zip"},
	{Name: "linuxserver.io", Kind: KindUnraidRepo, Enabled: true, License: "GPL-3.0",
		URL: "https://github.com/linuxserver/templates/archive/refs/heads/main.zip"},
	{Name: "binhex", Kind: KindUnraidRepo, Enabled: true, License: "GPL-3.0",
		URL: "https://github.com/binhex/docker-templates/archive/refs/heads/master.zip"},
}

// Index is the Procyon community store format (store/index.json).
type Index struct {
	Version int        `json:"version"`
	Apps    []Template `json:"apps"`
	// Bundles are community app bundles (see docs/BUNDLES.md). They are
	// kept as JSON here and read and validated by the bundles module.
	Bundles []json.RawMessage `json:"bundles,omitempty"`
	// Themes are community color themes (see docs/THEMES.md), read and
	// validated by the themes module.
	Themes []json.RawMessage `json:"themes,omitempty"`
}

// Bundle is a community bundle definition and the source it came from.
type Bundle struct {
	Source string
	Data   json.RawMessage
}

// Theme is a community theme and the source it came from.
type Theme = Bundle

// extras are the lists of a Procyon index.json besides its apps.
type extras struct {
	bundles []json.RawMessage
	themes  []json.RawMessage
}

// SourceStatus reports how a source loaded.
type SourceStatus struct {
	Source
	Count   int       `json:"count"`
	Error   string    `json:"error,omitempty"`
	Updated time.Time `json:"updated,omitempty"`
}

// Catalog loads and caches templates from all sources.
type Catalog struct {
	CacheDir string        // e.g. /var/lib/procyon/store-cache
	TTL      time.Duration // how long a download is reused (default 6h)
	Client   *http.Client

	mu     sync.Mutex
	loaded map[string]cached // by source URL
}

type cached struct {
	at    time.Time
	list  []Template
	extra extras
	err   error
}

// Load returns built-in templates plus every enabled source's templates.
// refresh forces downloads.
func (c *Catalog) Load(ctx context.Context, sources []Source, refresh bool) ([]Template, []SourceStatus) {
	all, _ := List()
	for i := range all {
		all[i].Source = "Built-in"
		all[i].ID = "builtin/" + all[i].Name
	}
	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		statuses = make([]SourceStatus, len(sources))
	)
	for i, s := range sources {
		statuses[i] = SourceStatus{Source: s}
		if !s.Enabled {
			continue
		}
		wg.Add(1)
		go func(i int, s Source) {
			defer wg.Done()
			list, _, at, err := c.get(ctx, s, refresh)
			mu.Lock()
			defer mu.Unlock()
			statuses[i].Count, statuses[i].Updated = len(list), at
			if err != nil {
				statuses[i].Error = err.Error()
			}
			slug := SafeName(s.Name)
			for _, t := range list {
				// The list is cached and callers fill in placeholders, so
				// hand out copies of what Fill writes to.
				t.Volumes = append([]apps.Volume(nil), t.Volumes...)
				t.Env = append([]apps.Env(nil), t.Env...)
				t.Source = s.Name
				t.ID = slug + "/" + t.Name
				t.Project = SafeLink(t.Project)
				t.Featured = s.Kind == KindProcyon || s.Kind == ""
				if t.License == "" {
					t.License = s.License
				}
				all = append(all, t)
			}
		}(i, s)
	}
	wg.Wait()
	// Procyon catalogs (the Spacegoose02 apps) come first, then A to Z.
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Featured != all[j].Featured {
			return all[i].Featured
		}
		return strings.ToLower(all[i].Title) < strings.ToLower(all[j].Title)
	})
	return all, statuses
}

// Bundles returns the community bundles of every enabled Procyon source, from
// the same cache as Load.
func (c *Catalog) Bundles(ctx context.Context, sources []Source) []Bundle {
	return c.community(ctx, sources, func(e extras) []json.RawMessage { return e.bundles })
}

// Themes returns the community themes of every enabled Procyon source, from
// the same cache as Load.
func (c *Catalog) Themes(ctx context.Context, sources []Source) []Theme {
	return c.community(ctx, sources, func(e extras) []json.RawMessage { return e.themes })
}

func (c *Catalog) community(ctx context.Context, sources []Source, pick func(extras) []json.RawMessage) []Bundle {
	var (
		wg  sync.WaitGroup
		mu  sync.Mutex
		res = make([][]Bundle, len(sources))
	)
	for i, s := range sources {
		if !s.Enabled || (s.Kind != KindProcyon && s.Kind != "") {
			continue
		}
		wg.Add(1)
		go func(i int, s Source) {
			defer wg.Done()
			_, extra, _, _ := c.get(ctx, s, false)
			mu.Lock()
			defer mu.Unlock()
			for _, b := range pick(extra) {
				res[i] = append(res[i], Bundle{Source: s.Name, Data: b})
			}
		}(i, s)
	}
	wg.Wait()
	var all []Bundle
	for _, r := range res {
		all = append(all, r...)
	}
	return all
}

func (c *Catalog) get(ctx context.Context, s Source, refresh bool) ([]Template, extras, time.Time, error) {
	ttl := c.TTL
	if ttl == 0 {
		ttl = 6 * time.Hour
	}
	c.mu.Lock()
	if c.loaded == nil {
		c.loaded = map[string]cached{}
	}
	if e, ok := c.loaded[s.URL]; ok && !refresh && time.Since(e.at) < ttl && e.err == nil {
		c.mu.Unlock()
		return e.list, e.extra, e.at, nil
	}
	c.mu.Unlock()

	data, at, err := c.fetch(ctx, s.URL, ttl, refresh)
	var (
		list  []Template
		extra extras
	)
	if err == nil {
		list, extra, err = parseSource(s.Kind, data)
	}
	c.mu.Lock()
	c.loaded[s.URL] = cached{at: at, list: list, extra: extra, err: err}
	c.mu.Unlock()
	return list, extra, at, err
}

// fetch downloads a URL, using an on-disk cache so the store still works
// offline and across restarts.
func (c *Catalog) fetch(ctx context.Context, url string, ttl time.Duration, refresh bool) ([]byte, time.Time, error) {
	file := ""
	if c.CacheDir != "" {
		file = filepath.Join(c.CacheDir, SafeName(strings.TrimPrefix(strings.TrimPrefix(url, "https://"), "http://")))
		if st, err := os.Stat(file); err == nil && !refresh && time.Since(st.ModTime()) < ttl {
			if b, err := os.ReadFile(file); err == nil {
				return b, st.ModTime(), nil
			}
		}
	}
	b, err := Download(ctx, c.Client, url, 64<<20)
	if err != nil {
		// Fall back to a stale cache rather than an empty store.
		if file != "" {
			if old, rerr := os.ReadFile(file); rerr == nil {
				st, _ := os.Stat(file)
				return old, st.ModTime(), nil
			}
		}
		return nil, time.Time{}, err
	}
	if file != "" {
		_ = os.MkdirAll(c.CacheDir, 0o755)
		_ = os.WriteFile(file, b, 0o644)
	}
	return b, time.Now(), nil
}

// Download GETs url with a size limit.
func Download(ctx context.Context, client *http.Client, url string, limit int64) ([]byte, error) {
	if client == nil {
		client = &http.Client{Timeout: 60 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "procyon-store")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s is larger than %d MB", url, limit>>20)
	}
	return b, nil
}

// maxBundles and maxThemes cap the community bundles and themes one source
// may publish.
const (
	maxBundles = 100
	maxThemes  = 200
)

func parseSource(kind string, data []byte) ([]Template, extras, error) {
	var (
		list []Template
		err  error
	)
	switch kind {
	case KindProcyon, "":
		var idx Index
		if err := json.Unmarshal(data, &idx); err != nil {
			return nil, extras{}, fmt.Errorf("index.json: %v", err)
		}
		if len(idx.Bundles) > maxBundles {
			idx.Bundles = idx.Bundles[:maxBundles]
		}
		if len(idx.Themes) > maxThemes {
			idx.Themes = idx.Themes[:maxThemes]
		}
		return idx.Apps, extras{bundles: idx.Bundles, themes: idx.Themes}, nil
	case KindUnraid:
		var t *Template
		if t, err = ParseUnraid(data); err == nil {
			list = []Template{*t}
		}
	case KindCasaOS:
		list, err = parseCasaOSZip(data)
	case KindUnraidRepo:
		list, err = parseUnraidRepoZip(data)
	default:
		err = fmt.Errorf("unknown source kind %q", kind)
	}
	return list, extras{}, err
}

var casaosAppRe = regexp.MustCompile(`(?i)/Apps/([^/]+)/docker-compose\.ya?ml$`)

func parseCasaOSZip(data []byte) ([]Template, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("CasaOS store zip: %v", err)
	}
	var res []Template
	for _, f := range zr.File {
		m := casaosAppRe.FindStringSubmatch("/" + f.Name)
		if m == nil || f.UncompressedSize64 > 1<<20 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		rc.Close()
		t, err := ParseCompose(b, m[1])
		if err != nil {
			continue // skip apps we can't read rather than failing the store
		}
		if t.Icon == "" {
			t.Icon = "https://cdn.jsdelivr.net/gh/IceWhaleTech/CasaOS-AppStore@main/Apps/" + m[1] + "/icon.png"
		}
		res = append(res, *t)
	}
	if len(res) == 0 {
		return nil, errors.New("no apps found in CasaOS store zip")
	}
	return res, nil
}

// parseUnraidRepoZip reads every usable Unraid XML template in a repo
// archive. Deprecated, blacklisted and placeholder templates are skipped, as
// are templates that would not pass validation.
func parseUnraidRepoZip(data []byte) ([]Template, error) {
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("template repo zip: %v", err)
	}
	var res []Template
	seen := map[string]bool{}
	for _, f := range zr.File {
		name := "/" + strings.ToLower(f.Name)
		base := path.Base(name)
		if !strings.HasSuffix(name, ".xml") || strings.HasPrefix(base, "_") || base == "ca_profile.xml" ||
			strings.Contains(name, "/deprecated/") || f.UncompressedSize64 > 1<<20 {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			continue
		}
		b, _ := io.ReadAll(io.LimitReader(rc, 1<<20))
		rc.Close()
		if unraidRetired(b) {
			continue
		}
		t, err := ParseUnraid(b)
		if err != nil || t.Name == "" || seen[t.Name] || CheckTemplate(*t) != nil {
			continue
		}
		seen[t.Name] = true
		res = append(res, *t)
	}
	if len(res) == 0 {
		return nil, errors.New("no Unraid templates found in the repo zip")
	}
	return res, nil
}

// ParseAny detects an Unraid XML template, a Procyon JSON template or a
// compose file and converts it.
func ParseAny(data []byte, name string) (*Template, error) {
	t, err := parseAny(data, name)
	if t != nil {
		t.Project = SafeLink(t.Project)
	}
	return t, err
}

func parseAny(data []byte, name string) (*Template, error) {
	s := strings.TrimSpace(string(data))
	switch {
	case strings.HasPrefix(s, "<"):
		return ParseUnraid(data)
	case strings.HasPrefix(s, "{"):
		var t Template
		if err := json.Unmarshal(data, &t); err != nil {
			return nil, err
		}
		return &t, nil
	default:
		return ParseCompose(data, name)
	}
}

var ghBlob = regexp.MustCompile(`^https://github\.com/([^/]+)/([^/]+)/blob/(.+)$`)

// RawURL turns a GitHub "blob" page URL into its raw file URL.
func RawURL(u string) string {
	if m := ghBlob.FindStringSubmatch(u); m != nil {
		return "https://raw.githubusercontent.com/" + m[1] + "/" + m[2] + "/" + m[3]
	}
	return u
}

// CheckTemplate validates a template the way an install would, with the
// placeholders filled in.
func CheckTemplate(t Template) error {
	a := t.App
	a.Volumes = append([]apps.Volume(nil), t.Volumes...)
	a.Env = append([]apps.Env(nil), t.Env...)
	Fill(&a, "/srv/appdata", "Etc/UTC")
	// Optional paths may be left empty in templates.
	vols := a.Volumes[:0]
	for _, v := range a.Volumes {
		if v.Host != "" {
			vols = append(vols, v)
		}
	}
	a.Volumes = vols
	a.Normalize()
	if t.Title == "" {
		return errors.New("title is required")
	}
	return a.Validate()
}

// NameFromURL guesses an app name from a template URL.
func NameFromURL(u string) string {
	b := path.Base(u)
	b = strings.TrimSuffix(b, path.Ext(b))
	if b == "docker-compose" || b == "compose" {
		b = path.Base(path.Dir(u))
	}
	return SafeName(b)
}
