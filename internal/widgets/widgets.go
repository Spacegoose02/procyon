// Package widgets fetches and cleans up dashboard widget data. A widget is a
// small JSON document that an app (or any server on the network) serves, and
// that Procyon shows as a live tile on the dashboard. See docs/WIDGETS.md.
//
// Procyon always fetches widgets server-side and re-encodes them into the
// fixed shape below, so the browser never talks to the app directly and an
// app can't inject markup or odd link schemes into the dashboard.
package widgets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

// Limits keep one slow or chatty app from hurting the dashboard.
const (
	MaxItems       = 50
	MaxBody        = 256 << 10
	MaxText        = 200
	MinRefresh     = 15
	DefaultRefresh = 60
	MaxRefresh     = 86400
	FetchTimeout   = 8 * time.Second
)

// Types the dashboard knows how to draw.
const (
	TypeList       = "list"       // rows: icon, label and sub on the left, value on the right
	TypeStat       = "stat"       // big numbers in a grid (counters, current weather)
	TypeScoreboard = "scoreboard" // games: away vs home with scores and a status line
	TypeForecast   = "forecast"   // columns: day, icon, high (value) and low or summary (sub)
	TypeMedia      = "media"      // poster or thumbnail grid (movies, shows, games)
)

var typeAlias = map[string]string{
	TypeList: TypeList, TypeStat: TypeStat, "stats": TypeStat, TypeScoreboard: TypeScoreboard,
	"scores": TypeScoreboard, TypeForecast: TypeForecast, TypeMedia: TypeMedia, "posters": TypeMedia,
}

// Statuses color an item's value or badge.
var validStatus = map[string]bool{"": true, "ok": true, "warn": true, "error": true, "live": true, "info": true}

// Team is one side of a scoreboard item.
type Team struct {
	Name  string `json:"name"`
	Score string `json:"score,omitempty"`
	Logo  string `json:"logo,omitempty"`
}

// Item is one row, stat, game, day or poster.
type Item struct {
	Label  string `json:"label,omitempty"`
	Value  string `json:"value,omitempty"`
	Sub    string `json:"sub,omitempty"`
	Link   string `json:"link,omitempty"`
	Icon   string `json:"icon,omitempty"`
	Image  string `json:"image,omitempty"`
	Status string `json:"status,omitempty"`
	Home   *Team  `json:"home,omitempty"`
	Away   *Team  `json:"away,omitempty"`
}

// Data is the widget document (format version 1).
type Data struct {
	Version int    `json:"version"`
	Type    string `json:"type"`
	Title   string `json:"title,omitempty"`
	Link    string `json:"link,omitempty"`
	Refresh int    `json:"refresh"`
	Updated string `json:"updated,omitempty"`
	Items   []Item `json:"items"`
}

// raw accepts numbers or strings for value fields, since "72" and 72 are
// both natural things for an app to send.
type rawTeam struct {
	Name  any    `json:"name"`
	Score any    `json:"score"`
	Logo  string `json:"logo"`
}

type rawItem struct {
	Label  any      `json:"label"`
	Value  any      `json:"value"`
	Sub    any      `json:"sub"`
	Link   string   `json:"link"`
	Icon   string   `json:"icon"`
	Image  string   `json:"image"`
	Status string   `json:"status"`
	Home   *rawTeam `json:"home"`
	Away   *rawTeam `json:"away"`
}

type rawData struct {
	Version int       `json:"version"`
	Type    string    `json:"type"`
	Title   any       `json:"title"`
	Link    string    `json:"link"`
	Refresh float64   `json:"refresh"`
	Items   []rawItem `json:"items"`
	Updated any       `json:"updated"`
}

// Parse decodes and cleans a widget document. Relative links and images
// are resolved against base, which should be the URL the browser can reach
// the app at. Anything that isn't http(s) is dropped.
func Parse(b []byte, base *url.URL) (*Data, error) {
	var r rawData
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("widget is not valid JSON: %w", err)
	}
	if r.Version > 1 {
		return nil, fmt.Errorf("widget format version %d is newer than this Procyon supports (1)", r.Version)
	}
	d := &Data{
		Version: 1,
		Title:   text(r.Title),
		Type:    typeAlias[strings.ToLower(strings.TrimSpace(r.Type))],
		Link:    cleanURL(r.Link, base),
		Refresh: ClampRefresh(int(r.Refresh)),
		Updated: text(r.Updated),
		Items:   []Item{},
	}
	if d.Type == "" {
		d.Type = TypeList
	}
	for _, it := range r.Items {
		if len(d.Items) == MaxItems {
			break
		}
		st := strings.ToLower(strings.TrimSpace(it.Status))
		if !validStatus[st] {
			st = ""
		}
		item := Item{Label: text(it.Label), Value: text(it.Value), Sub: text(it.Sub),
			Link: cleanURL(it.Link, base), Icon: cleanURL(it.Icon, base), Image: cleanURL(it.Image, base), Status: st,
			Home: team(it.Home, base), Away: team(it.Away, base)}
		if item.Label == "" && item.Value == "" && item.Image == "" && item.Home == nil && item.Away == nil {
			continue
		}
		d.Items = append(d.Items, item)
	}
	return d, nil
}

func team(t *rawTeam, base *url.URL) *Team {
	if t == nil {
		return nil
	}
	out := &Team{Name: text(t.Name), Score: text(t.Score), Logo: cleanURL(t.Logo, base)}
	if out.Name == "" && out.Score == "" && out.Logo == "" {
		return nil
	}
	return out
}

// ClampRefresh keeps a refresh interval (seconds) in a sane range.
func ClampRefresh(n int) int {
	switch {
	case n <= 0:
		return DefaultRefresh
	case n < MinRefresh:
		return MinRefresh
	case n > MaxRefresh:
		return MaxRefresh
	}
	return n
}

func text(v any) string {
	var s string
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		s = x
	case float64:
		s = strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", x), "0"), ".")
	case bool:
		s = fmt.Sprint(x)
	default:
		return ""
	}
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > MaxText {
		s = string(r[:MaxText-1]) + "…"
	}
	return s
}

func cleanURL(s string, base *url.URL) string {
	s = strings.TrimSpace(s)
	if s == "" || len(s) > 2048 {
		return ""
	}
	u, err := url.Parse(s)
	if err != nil {
		return ""
	}
	if base != nil {
		u = base.ResolveReference(u)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return ""
	}
	return u.String()
}

// ValidateURL checks a widget source URL set by the admin.
func ValidateURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return fmt.Errorf("widget URL %q must be an http:// or https:// address", s)
	}
	return nil
}

// Source says where to fetch a widget and how links should be rewritten.
type Source struct {
	URL string // fetched by Procyon
	// Public, when set, replaces the scheme and host of URL when resolving
	// relative links, e.g. http://127.0.0.1:8080 → http://myserver:8080, so
	// links work from the browser.
	Public string
}

// Fetcher downloads widgets with a short cache so many open dashboards
// don't multiply the load on the apps.
type Fetcher struct {
	Client *http.Client
	mu     sync.Mutex
	cache  map[string]cached
}

type cached struct {
	at   time.Time
	data *Data
	err  error
}

// Get returns the widget, from cache if it is fresher than its refresh
// interval (errors are cached for MinRefresh seconds).
func (f *Fetcher) Get(ctx context.Context, src Source) (*Data, error) {
	key := src.URL + "\x00" + src.Public
	f.mu.Lock()
	if f.cache == nil {
		f.cache = map[string]cached{}
	}
	c, ok := f.cache[key]
	f.mu.Unlock()
	if ok {
		ttl := MinRefresh * time.Second
		if c.err == nil {
			ttl = time.Duration(c.data.Refresh) * time.Second / 2
		}
		if time.Since(c.at) < ttl {
			return c.data, c.err
		}
	}
	d, err := f.fetch(ctx, src)
	f.mu.Lock()
	f.cache[key] = cached{at: time.Now(), data: d, err: err}
	f.mu.Unlock()
	return d, err
}

func (f *Fetcher) fetch(ctx context.Context, src Source) (*Data, error) {
	if err := ValidateURL(src.URL); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, FetchTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "procyon-widgets/1")
	client := f.Client
	if client == nil {
		client = http.DefaultClient
	}
	res, err := client.Do(req)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, errors.New("the app didn't answer in time")
		}
		return nil, fmt.Errorf("couldn't reach the app: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the app answered %s", res.Status)
	}
	b, err := io.ReadAll(io.LimitReader(res.Body, MaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBody {
		return nil, fmt.Errorf("widget is larger than %d KB", MaxBody>>10)
	}
	base, _ := url.Parse(src.URL)
	if src.Public != "" {
		if p, err := url.Parse(src.Public); err == nil {
			base.Scheme, base.Host = p.Scheme, p.Host
		}
	}
	return Parse(b, base)
}
