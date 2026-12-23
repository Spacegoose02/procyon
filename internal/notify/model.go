// Package notify sends Procyon's events to places outside Procyon: ntfy,
// email (SMTP), Discord and generic webhooks.
//
// Other modules don't call this package directly. They log an event to
// Monitoring (monitor.Module.Notify(level, kind, subject, text)), and every
// event in that log is offered to Send. Each channel picks the levels and
// kinds it wants. See docs/NOTIFICATIONS.md.
package notify

import (
	"errors"
	"fmt"
	"net"
	"net/mail"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Message is one notification.
type Message struct {
	Level   string    `json:"level"`             // info, warn, err
	Kind    string    `json:"kind"`              // alert, container, ups, backup, storage, update, system, script, test, ...
	Subject string    `json:"subject,omitempty"` // what it is about: an app, a disk, a backup job
	Title   string    `json:"title,omitempty"`   // optional; derived from Kind and Subject when empty
	Text    string    `json:"text"`
	Time    time.Time `json:"time"`
}

// Kinds are the event kinds Procyon logs today, with the label the UI
// shows. A channel with no kinds selected gets every kind, including ones
// added later by other modules.
var Kinds = []struct{ ID, Label string }{
	{"alert", "Threshold alerts (CPU, memory, disk space, GPU)"},
	{"container", "App crashes, out of memory, unhealthy"},
	{"backup", "Backups"},
	{"storage", "Disks (S.M.A.R.T.), parity and the mover"},
	{"ups", "UPS and power"},
	{"update", "Updates"},
	{"system", "Procyon started"},
	{"script", "User Scripts (procyon notify)"},
	{"assistant", "Messages from the assistant"},
	{"agent", "AI agents: access tokens and what they changed"},
}

var kindLabel = map[string]string{
	"alert": "Alert", "container": "App", "backup": "Backup", "storage": "Storage", "ups": "UPS",
	"update": "Update", "system": "System", "script": "Script", "test": "Test", "assistant": "Assistant",
	"agent": "AI agent",
}

// Levels, lowest first.
var levelRank = map[string]int{"info": 0, "warn": 1, "err": 2}

// Channel types.
const (
	TypeNtfy    = "ntfy"
	TypeEmail   = "email"
	TypeDiscord = "discord"
	TypeWebhook = "webhook"
)

// Channel is one place notifications go. Only the fields of its Type are
// used. Token, Password, Secret and (for Discord) URL are secrets: the API
// returns them masked and a masked value sent back keeps the saved one.
type Channel struct {
	ID       string   `json:"id"`
	Name     string   `json:"name"`
	Type     string   `json:"type"`
	Enabled  bool     `json:"enabled"`
	MinLevel string   `json:"minLevel"`        // info, warn, err
	Kinds    []string `json:"kinds,omitempty"` // empty = every kind

	// ntfy: URL is the server (default https://ntfy.sh), Topic the topic and
	// Token an optional access token. Discord and webhook: URL is the
	// webhook address.
	URL   string `json:"url,omitempty"`
	Topic string `json:"topic,omitempty"`
	Token string `json:"token,omitempty"`

	// Email.
	Host     string   `json:"host,omitempty"`
	Port     int      `json:"port,omitempty"`
	Security string   `json:"security,omitempty"` // starttls, tls, none
	Username string   `json:"username,omitempty"`
	Password string   `json:"password,omitempty"`
	From     string   `json:"from,omitempty"`
	To       []string `json:"to,omitempty"`

	// Webhook: Secret signs the body (X-Procyon-Signature: sha256=<hmac>).
	Secret string `json:"secret,omitempty"`
}

// Settings is everything saved in <data>/notify/settings.json.
type Settings struct {
	Channels []Channel `json:"channels"`
}

// Mask stands in for a saved secret in API responses.
const Mask = "••••••••"

var (
	reID     = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	reTopic  = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	reHost   = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9.-]{0,251}[A-Za-z0-9])?$`)
	reDsHost = regexp.MustCompile(`^(discord\.com|discordapp\.com|canary\.discord\.com|ptb\.discord\.com)$`)
)

// Accepts reports whether the channel wants the message.
func (c Channel) Accepts(m Message) bool {
	if !c.Enabled {
		return false
	}
	if m.Kind == "test" {
		return true
	}
	if levelRank[m.Level] < levelRank[c.MinLevel] {
		return false
	}
	return len(c.Kinds) == 0 || slices.Contains(c.Kinds, m.Kind)
}

func clean(s string) bool { return !strings.ContainsAny(s, "\x00\r\n") }

// Validate checks one channel. Secrets must already be unmasked.
func (c *Channel) Validate() error {
	if !reID.MatchString(c.ID) {
		return fmt.Errorf("bad channel id %q", c.ID)
	}
	c.Name = strings.TrimSpace(c.Name)
	if c.Name == "" || len(c.Name) > 60 || !clean(c.Name) {
		return errors.New("give the channel a name (up to 60 characters)")
	}
	if c.MinLevel == "" {
		c.MinLevel = "warn"
	}
	if _, ok := levelRank[c.MinLevel]; !ok {
		return fmt.Errorf("%s: level must be info, warn or err", c.Name)
	}
	if len(c.Kinds) > 30 {
		return fmt.Errorf("%s: too many kinds", c.Name)
	}
	for _, k := range c.Kinds {
		if !reID.MatchString(k) {
			return fmt.Errorf("%s: bad kind %q", c.Name, k)
		}
	}
	for _, s := range []string{c.URL, c.Topic, c.Token, c.Host, c.Security, c.Username, c.Password, c.From, c.Secret} {
		if len(s) > 2048 || !clean(s) {
			return fmt.Errorf("%s: a field is too long or has a line break", c.Name)
		}
	}
	switch c.Type {
	case TypeNtfy:
		if c.URL == "" {
			c.URL = "https://ntfy.sh"
		}
		if err := httpURL(c.URL); err != nil {
			return fmt.Errorf("%s: server %w", c.Name, err)
		}
		if !reTopic.MatchString(c.Topic) {
			return fmt.Errorf("%s: the topic can only have letters, digits, - and _ (up to 64)", c.Name)
		}
	case TypeDiscord:
		u, err := url.Parse(c.URL)
		if err != nil || u.Scheme != "https" || !reDsHost.MatchString(u.Hostname()) || !strings.HasPrefix(u.Path, "/api/webhooks/") || u.User != nil {
			return fmt.Errorf("%s: paste the webhook URL from Discord (Server Settings, Integrations, Webhooks). It starts with https://discord.com/api/webhooks/", c.Name)
		}
	case TypeWebhook:
		if err := httpURL(c.URL); err != nil {
			return fmt.Errorf("%s: URL %w", c.Name, err)
		}
	case TypeEmail:
		if !reHost.MatchString(c.Host) {
			return fmt.Errorf("%s: enter the SMTP server's host name", c.Name)
		}
		if c.Security == "" {
			c.Security = "starttls"
		}
		if c.Security != "starttls" && c.Security != "tls" && c.Security != "none" {
			return fmt.Errorf("%s: security must be starttls, tls or none", c.Name)
		}
		if c.Port == 0 {
			c.Port = map[string]int{"starttls": 587, "tls": 465, "none": 25}[c.Security]
		}
		if c.Port < 1 || c.Port > 65535 {
			return fmt.Errorf("%s: bad port %d", c.Name, c.Port)
		}
		if c.Security == "none" && c.Username != "" && !loopback(c.Host) {
			return fmt.Errorf("%s: sending a password without encryption is only allowed to this server itself. Choose STARTTLS or TLS", c.Name)
		}
		if _, err := mail.ParseAddress(c.From); err != nil {
			return fmt.Errorf("%s: bad From address", c.Name)
		}
		if len(c.To) == 0 || len(c.To) > 20 {
			return fmt.Errorf("%s: add 1 to 20 recipients", c.Name)
		}
		for _, to := range c.To {
			if a, err := mail.ParseAddress(to); err != nil || !clean(to) || a.Address == "" {
				return fmt.Errorf("%s: bad recipient %q", c.Name, to)
			}
		}
	default:
		return fmt.Errorf("%s: unknown type %q", c.Name, c.Type)
	}
	return nil
}

func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func httpURL(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("must be an http:// or https:// address")
	}
	if u.User != nil {
		return errors.New("must not hold a user name or password (use the token field)")
	}
	return nil
}

// Validate checks the whole settings.
func (s *Settings) Validate() error {
	if len(s.Channels) > 20 {
		return errors.New("at most 20 notification channels")
	}
	seen := map[string]bool{}
	for i := range s.Channels {
		if err := s.Channels[i].Validate(); err != nil {
			return err
		}
		if seen[s.Channels[i].ID] {
			return fmt.Errorf("duplicate channel id %q", s.Channels[i].ID)
		}
		seen[s.Channels[i].ID] = true
	}
	return nil
}

// Masked returns a copy with secrets replaced by Mask.
func (c Channel) Masked() Channel {
	m := func(s string) string {
		if s == "" {
			return ""
		}
		return Mask
	}
	c.Token, c.Password, c.Secret = m(c.Token), m(c.Password), m(c.Secret)
	if c.Type == TypeDiscord {
		c.URL = m(c.URL)
	}
	c.To = slices.Clone(c.To)
	c.Kinds = slices.Clone(c.Kinds)
	return c
}

// Unmask puts saved secrets back where the client sent Mask. Secrets are
// only taken from the saved channel with the same ID and type, and a token
// or password only while it still goes to the same server: otherwise
// anyone with a session could point a channel at their own server and
// receive the saved password. The user has to type it again then.
func (c *Channel) Unmask(saved []Channel) error {
	var old Channel
	for _, o := range saved {
		if o.ID == c.ID && o.Type == c.Type {
			old = o
		}
	}
	ntfyServer := func(u string) string {
		if u == "" {
			u = "https://ntfy.sh"
		}
		return strings.TrimRight(u, "/")
	}
	if c.Token == Mask && ntfyServer(c.URL) != ntfyServer(old.URL) {
		return fmt.Errorf("%s: the server changed, so enter the access token again", c.Name)
	}
	if c.Password == Mask && (!strings.EqualFold(c.Host, old.Host) || c.Username != old.Username) {
		return fmt.Errorf("%s: the SMTP server or user name changed, so enter the password again", c.Name)
	}
	keep := func(v *string, o string) {
		if *v == Mask {
			*v = o
		}
	}
	keep(&c.Token, old.Token)
	keep(&c.Password, old.Password)
	keep(&c.Secret, old.Secret)
	keep(&c.URL, old.URL)
	return nil
}

// title is the message's headline without the server name.
func (m Message) title() string {
	if m.Title != "" {
		return oneLine(m.Title, 250)
	}
	t := kindLabel[m.Kind]
	if t == "" {
		t = strings.ToUpper(m.Kind[:min(1, len(m.Kind))]) + m.Kind[min(1, len(m.Kind)):]
	}
	if m.Subject != "" {
		t += ": " + m.Subject
	}
	return oneLine(t, 250)
}

// oneLine trims s to n bytes on a rune boundary and removes line breaks.
func oneLine(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	return truncate(s, n)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && n < len(s) && (s[n]&0xC0) == 0x80 {
		n--
	}
	return s[:n] + "…"
}
