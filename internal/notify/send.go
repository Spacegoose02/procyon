package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"net/http"
	"net/mail"
	"net/smtp"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Timeout bounds one delivery attempt.
const Timeout = 20 * time.Second

// Sender delivers one message to one channel. host is the server's name.
type Sender struct {
	HTTP    *http.Client
	Version string
	// DialSMTP opens the SMTP connection; tests replace it.
	DialSMTP func(ctx context.Context, c Channel) (net.Conn, error)
}

func defaultHTTP() *http.Client {
	return &http.Client{Timeout: Timeout, CheckRedirect: func(req *http.Request, via []*http.Request) error {
		if len(via) >= 3 {
			return errors.New("too many redirects")
		}
		return nil
	}}
}

// Deliver sends m to c.
func (s *Sender) Deliver(ctx context.Context, c Channel, host string, m Message) error {
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	if m.Time.IsZero() {
		m.Time = time.Now()
	}
	switch c.Type {
	case TypeNtfy:
		return s.ntfy(ctx, c, host, m)
	case TypeDiscord:
		return s.discord(ctx, c, host, m)
	case TypeWebhook:
		return s.webhook(ctx, c, host, m)
	case TypeEmail:
		return s.email(ctx, c, host, m)
	}
	return fmt.Errorf("unknown channel type %q", c.Type)
}

func (s *Sender) client() *http.Client {
	if s.HTTP != nil {
		return s.HTTP
	}
	return defaultHTTP()
}

// post sends a JSON body and turns a non-2xx answer into an error. Errors
// never include the URL, which can hold a secret (Discord webhook tokens).
func (s *Sender) post(ctx context.Context, rawURL string, body []byte, hdr map[string]string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(body))
	if err != nil {
		return errors.New("bad URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "SGIU-Procyon/"+s.Version)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := s.client().Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf("couldn't reach %s: %w", req.URL.Host, err)
	}
	defer res.Body.Close()
	if res.StatusCode/100 == 2 {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
		return nil
	}
	b, _ := io.ReadAll(io.LimitReader(res.Body, 2048))
	msg := oneLine(string(b), 300)
	var j struct {
		Error   string `json:"error"`
		Message string `json:"message"`
	}
	if json.Unmarshal(b, &j) == nil && (j.Error != "" || j.Message != "") {
		msg = oneLine(j.Error+" "+j.Message, 300)
	}
	return fmt.Errorf("%s answered %s: %s", req.URL.Host, res.Status, msg)
}

var ntfyPriority = map[string]int{"info": 3, "warn": 4, "err": 5}
var ntfyTag = map[string]string{"info": "information_source", "warn": "warning", "err": "rotating_light"}

// ntfy publishes as JSON to the server root, so titles can hold any text
// (headers can't).
func (s *Sender) ntfy(ctx context.Context, c Channel, host string, m Message) error {
	body, _ := json.Marshal(map[string]any{
		"topic":    c.Topic,
		"title":    truncate(host+": "+m.title(), 250),
		"message":  truncate(m.Text, 4000),
		"priority": ntfyPriority[m.Level],
		"tags":     []string{ntfyTag[m.Level]},
	})
	hdr := map[string]string{}
	if c.Token != "" {
		hdr["Authorization"] = "Bearer " + c.Token
	}
	return s.post(ctx, strings.TrimRight(c.URL, "/")+"/", body, hdr)
}

var discordColor = map[string]int{"info": 0x3b82f6, "warn": 0xf59e0b, "err": 0xef4444}

func (s *Sender) discord(ctx context.Context, c Channel, host string, m Message) error {
	body, _ := json.Marshal(map[string]any{
		"username": "Procyon",
		// Event text comes from apps and disks: never let it ping anyone.
		"allowed_mentions": map[string]any{"parse": []string{}},
		"embeds": []map[string]any{{
			"title":       truncate(m.title(), 250),
			"description": truncate(m.Text, 4000),
			"color":       discordColor[m.Level],
			"timestamp":   m.Time.UTC().Format(time.RFC3339),
			"footer":      map[string]string{"text": truncate(host, 100)},
		}},
	})
	return s.post(ctx, c.URL, body, nil)
}

// WebhookBody is what a generic webhook receives.
type WebhookBody struct {
	Server  string    `json:"server"`
	Level   string    `json:"level"`
	Kind    string    `json:"kind"`
	Subject string    `json:"subject,omitempty"`
	Title   string    `json:"title"`
	Text    string    `json:"text"`
	Time    time.Time `json:"time"`
}

// Sign returns the X-Procyon-Signature value for body.
func Sign(secret string, body []byte) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}

func (s *Sender) webhook(ctx context.Context, c Channel, host string, m Message) error {
	body, _ := json.Marshal(WebhookBody{Server: host, Level: m.Level, Kind: m.Kind, Subject: m.Subject,
		Title: m.title(), Text: m.Text, Time: m.Time.UTC()})
	hdr := map[string]string{"X-Procyon-Event": m.Kind}
	if c.Secret != "" {
		hdr["X-Procyon-Signature"] = Sign(c.Secret, body)
	}
	return s.post(ctx, c.URL, body, hdr)
}

func dialSMTP(ctx context.Context, c Channel) (net.Conn, error) {
	addr := net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	d := &net.Dialer{Timeout: 10 * time.Second}
	if c.Security == "tls" {
		td := &tls.Dialer{NetDialer: d, Config: &tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}}
		return td.DialContext(ctx, "tcp", addr)
	}
	return d.DialContext(ctx, "tcp", addr)
}

// email sends a plain-text mail. TLS certificates are always verified, and
// net/smtp refuses to send a password over an unencrypted connection
// (except to localhost).
func (s *Sender) email(ctx context.Context, c Channel, host string, m Message) error {
	dial := s.DialSMTP
	if dial == nil {
		dial = dialSMTP
	}
	conn, err := dial(ctx, c)
	if err != nil {
		return fmt.Errorf("couldn't connect to %s:%d: %w", c.Host, c.Port, err)
	}
	defer conn.Close()
	if dl, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	cl, err := smtp.NewClient(conn, c.Host)
	if err != nil {
		return fmt.Errorf("SMTP: %w", err)
	}
	defer cl.Close()
	if err := cl.Hello(heloName(host)); err != nil {
		return fmt.Errorf("SMTP: %w", err)
	}
	if c.Security == "starttls" {
		if ok, _ := cl.Extension("STARTTLS"); !ok {
			return errors.New("the SMTP server doesn't offer STARTTLS. Choose TLS (port 465) or check the port")
		}
		if err := cl.StartTLS(&tls.Config{ServerName: c.Host, MinVersion: tls.VersionTLS12}); err != nil {
			return fmt.Errorf("STARTTLS: %w", err)
		}
	}
	if c.Username != "" {
		if ok, _ := cl.Extension("AUTH"); !ok {
			return errors.New("the SMTP server doesn't accept a sign-in here. Leave the user name blank or use another port")
		}
		if err := cl.Auth(smtp.PlainAuth("", c.Username, c.Password, c.Host)); err != nil {
			return fmt.Errorf("sign-in failed: %w", err)
		}
	}
	from, _ := mail.ParseAddress(c.From)
	if err := cl.Mail(from.Address); err != nil {
		return fmt.Errorf("SMTP MAIL FROM: %w", err)
	}
	var to []string
	for _, t := range c.To {
		a, err := mail.ParseAddress(t)
		if err != nil {
			return fmt.Errorf("bad recipient %q", t)
		}
		if err := cl.Rcpt(a.Address); err != nil {
			return fmt.Errorf("SMTP RCPT TO %s: %w", a.Address, err)
		}
		to = append(to, a.String())
	}
	w, err := cl.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA: %w", err)
	}
	if _, err := w.Write(buildMail(from.String(), to, host, m)); err != nil {
		return fmt.Errorf("SMTP: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("SMTP: %w", err)
	}
	return cl.Quit()
}

var heloRe = strings.NewReplacer(" ", "-", "_", "-")

func heloName(host string) string {
	h := heloRe.Replace(host)
	if h == "" || !reHost.MatchString(h) {
		return "localhost"
	}
	return h
}

// buildMail renders the message. Every header value is a single line: the
// subject is Q-encoded from text with line breaks removed, and addresses
// were parsed by net/mail.
func buildMail(from string, to []string, host string, m Message) []byte {
	var id [12]byte
	_, _ = rand.Read(id[:])
	subject := oneLine("["+host+"] "+m.title(), 200)
	var b bytes.Buffer
	hdr := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	hdr("From", from)
	hdr("To", strings.Join(to, ", "))
	hdr("Subject", mime.QEncoding.Encode("utf-8", subject))
	hdr("Date", m.Time.Format(time.RFC1123Z))
	hdr("Message-ID", "<"+hex.EncodeToString(id[:])+"@"+heloName(host)+">")
	hdr("MIME-Version", "1.0")
	hdr("Content-Type", "text/plain; charset=utf-8")
	hdr("Content-Transfer-Encoding", "quoted-printable")
	hdr("Auto-Submitted", "auto-generated")
	b.WriteString("\r\n")
	qp := quotedprintable.NewWriter(&b)
	level := map[string]string{"info": "Info", "warn": "Warning", "err": "Error"}[m.Level]
	fmt.Fprintf(qp, "%s\r\n\r\n%s: %s\r\nServer: %s\r\nTime: %s\r\n\r\n-- \r\nSent by SGIU Procyon. Change notifications in Settings, Notifications.\r\n",
		strings.ReplaceAll(strings.ReplaceAll(m.Text, "\r", ""), "\n", "\r\n"), level, m.title(), host, m.Time.Format("2006-01-02 15:04:05 MST"))
	_ = qp.Close()
	return b.Bytes()
}
