package widgets

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Kinds of custom widget.
const (
	KindJSON   = "json"   // a URL serving the widget format, proxied by Procyon
	KindIframe = "iframe" // any web page, embedded as-is by the browser
)

// Custom is a widget added from the dashboard rather than by an app.
type Custom struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Kind    string `json:"kind"`
	URL     string `json:"url"`
	Refresh int    `json:"refresh,omitempty"`
	Height  int    `json:"height,omitempty"` // iframe only, pixels
}

// Validate normalizes and checks a custom widget.
func (c *Custom) Validate() error {
	c.Title = strings.TrimSpace(c.Title)
	c.URL = strings.TrimSpace(c.URL)
	if c.Kind == "" {
		c.Kind = KindJSON
	}
	var errs []string
	if c.Title == "" || len([]rune(c.Title)) > 80 {
		errs = append(errs, "title is required (max 80 characters)")
	}
	if c.Kind != KindJSON && c.Kind != KindIframe {
		errs = append(errs, "kind must be json or iframe")
	}
	if err := ValidateURL(c.URL); err != nil {
		errs = append(errs, err.Error())
	}
	if c.Refresh < 0 {
		errs = append(errs, "refresh must be zero or more seconds")
	}
	if c.Kind == KindIframe {
		if c.Height == 0 {
			c.Height = 300
		}
		if c.Height < 100 || c.Height > 1200 {
			errs = append(errs, "height must be between 100 and 1200 pixels")
		}
	} else {
		c.Height = 0
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// Tile is one entry of GET /api/widgets.
type Tile struct {
	ID      string `json:"id"`
	Source  string `json:"source"` // app or custom
	Kind    string `json:"kind"`   // json or iframe
	Title   string `json:"title"`
	Icon    string `json:"icon,omitempty"`
	App     string `json:"app,omitempty"`
	State   string `json:"state,omitempty"` // app container state
	Refresh int    `json:"refresh"`
	URL     string `json:"url,omitempty"`    // custom widgets only
	Height  int    `json:"height,omitempty"` // iframe only
}

// Module serves /api/widgets/*. It implements server.Module.
type Module struct {
	Dir     string // Procyon state folder; custom widgets go in Dir/widgets.json
	Apps    *apps.Manager
	Fetcher Fetcher
	mu      sync.Mutex
}

const appPrefix = "app."

func (m *Module) file() string { return filepath.Join(m.Dir, "widgets.json") }

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/widgets", authed(m.list))
	mux.Handle("GET /api/widgets/{id}", authed(m.data))
	mux.Handle("POST /api/widgets/preview", authed(m.preview))
	mux.Handle("POST /api/widgets/custom", authed(m.create))
	mux.Handle("PUT /api/widgets/custom/{id}", authed(m.update))
	mux.Handle("DELETE /api/widgets/custom/{id}", authed(m.remove))
}

func (m *Module) loadCustom() ([]Custom, error) {
	b, err := os.ReadFile(m.file())
	if errors.Is(err, os.ErrNotExist) {
		return []Custom{}, nil
	}
	if err != nil {
		return nil, err
	}
	var list []Custom
	if err := json.Unmarshal(b, &list); err != nil {
		return nil, fmt.Errorf("reading %s: %w", m.file(), err)
	}
	return list, nil
}

func (m *Module) saveCustom(list []Custom) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(list, "", "  ")
	tmp := m.file() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.file())
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	tiles := []Tile{}
	if m.Apps != nil {
		list, err := m.Apps.List(r.Context())
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		for _, a := range list {
			if a.Widget == nil || a.Widget.Validate() != nil {
				continue
			}
			tiles = append(tiles, Tile{ID: appPrefix + a.Name, Source: "app", Kind: KindJSON, Title: firstNonEmpty(a.Title, a.Name),
				Icon: a.Icon, App: a.Name, State: a.State, Refresh: refreshOr(a.Widget.Refresh)})
		}
	}
	m.mu.Lock()
	custom, err := m.loadCustom()
	m.mu.Unlock()
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	for _, c := range custom {
		tiles = append(tiles, Tile{ID: c.ID, Source: "custom", Kind: c.Kind, Title: c.Title, Refresh: refreshOr(c.Refresh), URL: c.URL, Height: c.Height})
	}
	writeJSON(w, 200, tiles)
}

func (m *Module) data(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var (
		src     Source
		refresh int
	)
	if name, ok := strings.CutPrefix(id, appPrefix); ok {
		if m.Apps == nil {
			writeErr(w, 404, apps.ErrNotFound)
			return
		}
		a, err := m.Apps.Get(name)
		if err != nil {
			writeErr(w, 404, err)
			return
		}
		if err := a.Widget.Validate(); err != nil || a.Widget == nil {
			writeErr(w, 404, errors.New("this app has no widget"))
			return
		}
		port := a.WidgetPort()
		if port == 0 {
			writeErr(w, 400, errors.New("set the app's Web UI port (or widget port) so Procyon can reach the widget"))
			return
		}
		p := strconv.Itoa(port)
		src = Source{URL: "http://" + net.JoinHostPort("127.0.0.1", p) + a.Widget.Path,
			Public: "http://" + net.JoinHostPort(requestHost(r), p)}
		refresh = a.Widget.Refresh
	} else {
		m.mu.Lock()
		custom, err := m.loadCustom()
		m.mu.Unlock()
		if err != nil {
			writeErr(w, 500, err)
			return
		}
		c := findCustom(custom, id)
		if c == nil {
			writeErr(w, 404, errors.New("widget not found"))
			return
		}
		if c.Kind != KindJSON {
			writeErr(w, 400, errors.New("iframe widgets are loaded by the browser"))
			return
		}
		src, refresh = Source{URL: c.URL, Public: publicFor(c.URL, r)}, c.Refresh
	}
	d, err := m.Fetcher.Get(r.Context(), src)
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	out := *d
	if refresh > 0 {
		out.Refresh = ClampRefresh(refresh)
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, 200, out)
}

// preview fetches any URL once, uncached, so the add-widget form can show
// what a widget will look like (and why it fails) before saving it.
func (m *Module) preview(w http.ResponseWriter, r *http.Request) {
	var body struct{ URL string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	var f Fetcher
	f.Client = m.Fetcher.Client
	d, err := f.fetch(r.Context(), Source{URL: strings.TrimSpace(body.URL)})
	if err != nil {
		writeErr(w, 502, err)
		return
	}
	writeJSON(w, 200, d)
}

func (m *Module) create(w http.ResponseWriter, r *http.Request) {
	var c Custom
	if err := readJSON(r, &c); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := c.Validate(); err != nil {
		writeErr(w, 400, err)
		return
	}
	c.ID = newID()
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.loadCustom()
	if err == nil {
		err = m.saveCustom(append(list, c))
	}
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, c)
}

func (m *Module) update(w http.ResponseWriter, r *http.Request) {
	var c Custom
	if err := readJSON(r, &c); err != nil {
		writeErr(w, 400, err)
		return
	}
	if err := c.Validate(); err != nil {
		writeErr(w, 400, err)
		return
	}
	c.ID = r.PathValue("id")
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.loadCustom()
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	old := findCustom(list, c.ID)
	if old == nil {
		writeErr(w, 404, errors.New("widget not found"))
		return
	}
	*old = c
	if err := m.saveCustom(list); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, c)
}

func (m *Module) remove(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	m.mu.Lock()
	defer m.mu.Unlock()
	list, err := m.loadCustom()
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	out := list[:0]
	for _, c := range list {
		if c.ID != id {
			out = append(out, c)
		}
	}
	if len(out) == len(list) {
		writeErr(w, 404, errors.New("widget not found"))
		return
	}
	if err := m.saveCustom(out); err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func findCustom(list []Custom, id string) *Custom {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func newID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return "w" + hex.EncodeToString(b)
}

// requestHost is the hostname the browser used to reach Procyon, so links
// to apps on this server work from the browser.
func requestHost(r *http.Request) string {
	h := r.Host
	if host, _, err := net.SplitHostPort(h); err == nil {
		h = host
	}
	h = strings.Trim(h, "[]")
	if h == "" || strings.ContainsAny(h, "/@?#") {
		return "localhost"
	}
	return h
}

// publicFor returns the base the browser should use for relative links when
// a widget URL points at this server's loopback address ("" otherwise).
func publicFor(raw string, r *http.Request) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	host := u.Hostname()
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return ""
	}
	h := requestHost(r)
	if p := u.Port(); p != "" {
		h = net.JoinHostPort(h, p)
	} else if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	return u.Scheme + "://" + h
}

func refreshOr(n int) int { return ClampRefresh(n) }

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(v)
}
