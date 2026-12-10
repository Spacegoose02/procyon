package notify

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func ntfyChan() Channel {
	return Channel{ID: "phone", Name: "Phone", Type: TypeNtfy, Enabled: true, Topic: "procyon-abc", Token: "tk_secret"}
}

func TestValidate(t *testing.T) {
	good := []Channel{
		ntfyChan(),
		{ID: "d", Name: "Discord", Type: TypeDiscord, Enabled: true, URL: "https://discord.com/api/webhooks/1/abc"},
		{ID: "w", Name: "Hook", Type: TypeWebhook, URL: "http://10.0.0.5:8080/hook"},
		{ID: "e", Name: "Mail", Type: TypeEmail, Host: "smtp.example.com", Username: "u", Password: "p", From: "Procyon <nas@example.com>", To: []string{"me@example.com"}},
		{ID: "e2", Name: "Local relay", Type: TypeEmail, Host: "127.0.0.1", Security: "none", Username: "u", From: "nas@example.com", To: []string{"me@example.com"}},
	}
	for _, c := range good {
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", c.Name, err)
		}
	}
	e := good[3]
	_ = e.Validate()
	if e.Port != 587 || e.Security != "starttls" || e.MinLevel != "warn" {
		t.Errorf("email defaults: %+v", e)
	}
	n := ntfyChan()
	_ = n.Validate()
	if n.URL != "https://ntfy.sh" {
		t.Errorf("ntfy default server = %q", n.URL)
	}

	bad := []struct {
		mod  func(*Channel)
		want string
	}{
		{func(c *Channel) { c.ID = "../x" }, "bad channel id"},
		{func(c *Channel) { c.Name = "" }, "name"},
		{func(c *Channel) { c.Name = "a\nb" }, "name"},
		{func(c *Channel) { c.Topic = "a/b" }, "topic"},
		{func(c *Channel) { c.URL = "file:///etc/passwd" }, "http"},
		{func(c *Channel) { c.URL = "https://user:pw@ntfy.sh" }, "user name"},
		{func(c *Channel) { c.Token = "x\r\nX-Evil: 1" }, "line break"},
		{func(c *Channel) { c.MinLevel = "debug" }, "level"},
		{func(c *Channel) { c.Kinds = []string{"Bad Kind"} }, "kind"},
		{func(c *Channel) { c.Type = "sms" }, "unknown type"},
		{func(c *Channel) { c.Type, c.URL = TypeDiscord, "https://evil.example/api/webhooks/1/x" }, "discord.com"},
		{func(c *Channel) { c.Type, c.URL = TypeDiscord, "http://discord.com/api/webhooks/1/x" }, "discord.com"},
		{func(c *Channel) {
			*c = Channel{ID: "e", Name: "M", Type: TypeEmail, Host: "smtp.example.com", From: "a@b.c", To: []string{"x@y.z\r\nBcc: evil@x.y"}}
		}, "recipient"},
		{func(c *Channel) {
			*c = Channel{ID: "e", Name: "M", Type: TypeEmail, Host: "smtp.example.com", Security: "none", Username: "u", From: "a@b.c", To: []string{"x@y.z"}}
		}, "without encryption"},
		{func(c *Channel) {
			*c = Channel{ID: "e", Name: "M", Type: TypeEmail, Host: "smtp.example.com;rm", From: "a@b.c", To: []string{"x@y.z"}}
		}, "host name"},
	}
	for _, b := range bad {
		c := ntfyChan()
		b.mod(&c)
		if err := c.Validate(); err == nil || !strings.Contains(err.Error(), b.want) {
			t.Errorf("%+v: err = %v, want %q", c, err, b.want)
		}
	}
}

func TestAccepts(t *testing.T) {
	c := ntfyChan()
	_ = c.Validate() // MinLevel warn
	if c.Accepts(Message{Level: "info", Kind: "backup"}) {
		t.Error("info accepted at warn")
	}
	if !c.Accepts(Message{Level: "err", Kind: "something-new"}) {
		t.Error("no kinds should mean every kind")
	}
	c.Kinds = []string{"backup"}
	if c.Accepts(Message{Level: "err", Kind: "ups"}) || !c.Accepts(Message{Level: "warn", Kind: "backup"}) {
		t.Error("kind filter")
	}
	if !c.Accepts(Message{Level: "info", Kind: "test"}) {
		t.Error("tests always go through")
	}
	c.Enabled = false
	if c.Accepts(Message{Level: "err", Kind: "backup"}) {
		t.Error("disabled channel accepted")
	}
}

func TestSaveMasksSecrets(t *testing.T) {
	dir := t.TempDir()
	m := New(dir, "v1")
	d := Channel{ID: "d", Name: "Discord", Type: TypeDiscord, Enabled: true, URL: "https://discord.com/api/webhooks/1/tok"}
	if err := m.Save(Settings{Channels: []Channel{ntfyChan(), d}}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(filepath.Join(dir, "notify", "settings.json"))
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("settings file: %v %v", fi, err)
	}
	v := m.view()
	b, _ := json.Marshal(v)
	if strings.Contains(string(b), "tk_secret") || strings.Contains(string(b), "webhooks/1/tok") {
		t.Fatalf("view leaks secrets: %s", b)
	}
	// The UI sends the masked values back: secrets are kept.
	v.Channels[0].Name = "Phone 2"
	if err := m.Save(Settings{Channels: v.Channels}); err != nil {
		t.Fatal(err)
	}
	got := m.Settings().Channels
	if got[0].Token != "tk_secret" || got[1].URL != d.URL || got[0].Name != "Phone 2" {
		t.Fatalf("secrets lost: %+v", got)
	}
	// A mask can't pull a secret from another channel.
	steal := Channel{ID: "other", Name: "x", Type: TypeWebhook, URL: Mask}
	if err := m.Save(Settings{Channels: []Channel{steal}}); err == nil {
		t.Fatal("masked URL on a new channel was accepted")
	}
	// Reloads from disk.
	if st, err := Load(dir); err != nil || len(st.Channels) != 2 {
		t.Fatalf("Load: %+v %v", st, err)
	}
}

type fakeDeliver struct {
	mu   sync.Mutex
	got  []string // channel id: title
	fail error
}

func (f *fakeDeliver) deliver(_ context.Context, c Channel, host string, m Message) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, c.ID+": "+host+": "+m.title()+": "+m.Text)
	return f.fail
}

func (f *fakeDeliver) list() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.got...)
}

func TestSendQueueDedupeLimit(t *testing.T) {
	m := New(t.TempDir(), "v1")
	f := &fakeDeliver{}
	m.Deliver = f.deliver
	m.Hostname = func() string { return "nas" }
	info := ntfyChan()
	info.ID, info.MinLevel = "all", "info"
	backupsOnly := ntfyChan()
	backupsOnly.ID, backupsOnly.Kinds = "bk", []string{"backup"}
	if err := m.Save(Settings{Channels: []Channel{info, backupsOnly}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)

	now := time.Now()
	m.Send(Message{Level: "err", Kind: "backup", Subject: "Photos", Text: "Backup Photos failed: boom", Time: now})
	m.Send(Message{Level: "err", Kind: "backup", Subject: "Photos", Text: "Backup Photos failed: boom", Time: now.Add(time.Minute)}) // repeat
	m.Send(Message{Level: "info", Kind: "update", Text: "v2 is out", Time: now})
	m.Drain(5 * time.Second)
	got := f.list()
	want := map[string]bool{
		"all: nas: Backup: Photos: Backup Photos failed: boom": true,
		"bk: nas: Backup: Photos: Backup Photos failed: boom":  true,
		"all: nas: Update: v2 is out":                          true,
	}
	if len(got) != len(want) {
		t.Fatalf("got %q", got)
	}
	for _, g := range got {
		if !want[g] {
			t.Errorf("unexpected delivery %q", g)
		}
	}
	// After the dedupe window the same message goes again.
	m.Send(Message{Level: "err", Kind: "backup", Subject: "Photos", Text: "Backup Photos failed: boom", Time: now.Add(DedupeWindow + time.Second)})
	m.Drain(5 * time.Second)
	if n := len(f.list()); n != 5 {
		t.Fatalf("after window: %d deliveries", n)
	}
	// Hourly limit per channel.
	for i := 0; i < HourlyLimit+5; i++ {
		m.Send(Message{Level: "warn", Kind: "alert", Text: "flood " + string(rune('a'+i)), Time: now})
	}
	m.Drain(5 * time.Second)
	v := m.view()
	if v.Status["all"].Dropped == 0 || v.Status["all"].Sent > HourlyLimit {
		t.Fatalf("limit not applied: %+v", v.Status["all"])
	}
	if len(v.Recent) == 0 || len(v.Recent) > historySize {
		t.Fatalf("recent: %d", len(v.Recent))
	}
}

func TestNoChannelsNoQueue(t *testing.T) {
	m := New(t.TempDir(), "v1")
	for i := 0; i < queueSize*2; i++ {
		m.Send(Message{Level: "err", Kind: "x", Text: string(rune(i))})
	}
	if m.pending.Load() != 0 || m.overflow != 0 {
		t.Fatal("queued with no channels")
	}
}

func TestFailedDeliveryRecorded(t *testing.T) {
	m := New(t.TempDir(), "v1")
	f := &fakeDeliver{fail: errors.New("connection refused")}
	m.Deliver = f.deliver
	old := retryAfter
	retryAfter = []time.Duration{time.Millisecond}
	defer func() { retryAfter = old }()
	if err := m.Save(Settings{Channels: []Channel{ntfyChan()}}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go m.Run(ctx)
	m.Send(Message{Level: "err", Kind: "ups", Text: "On battery"})
	m.Drain(5 * time.Second)
	deadline := time.Now().Add(5 * time.Second)
	for len(f.list()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if len(f.list()) != 2 {
		t.Fatalf("attempts: %q", f.list())
	}
	if s := m.view().Status["phone"]; s.LastError != "connection refused" || s.ErrorAt == nil {
		t.Fatalf("status: %+v", s)
	}
}

func TestHTTPChannels(t *testing.T) {
	type req struct {
		path string
		hdr  http.Header
		body []byte
	}
	reqs := make(chan req, 10)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		reqs <- req{r.URL.Path, r.Header.Clone(), b}
		if strings.Contains(r.URL.Path, "fail") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":40101,"error":"unauthorized"}`))
		}
	}))
	defer srv.Close()
	s := &Sender{Version: "v1", HTTP: srv.Client()}
	ctx := context.Background()
	msg := Message{Level: "err", Kind: "container", Subject: "jellyfin", Text: "jellyfin ran out of memory @everyone", Time: time.Unix(1700000000, 0)}

	// ntfy
	n := Channel{Type: TypeNtfy, URL: srv.URL + "/", Topic: "t1", Token: "tk"}
	if err := s.Deliver(ctx, n, "nas", msg); err != nil {
		t.Fatal(err)
	}
	r := <-reqs
	var nb map[string]any
	_ = json.Unmarshal(r.body, &nb)
	if r.path != "/" || r.hdr.Get("Authorization") != "Bearer tk" || nb["topic"] != "t1" || nb["priority"] != 5.0 || nb["title"] != "nas: App: jellyfin" {
		t.Fatalf("ntfy: %s %v %s", r.path, r.hdr, r.body)
	}

	// Discord: no pings, embed fields. (The URL host check is in Validate.)
	d := Channel{Type: TypeDiscord, URL: srv.URL + "/api/webhooks/1/secrettoken"}
	if err := s.Deliver(ctx, d, "nas", msg); err != nil {
		t.Fatal(err)
	}
	r = <-reqs
	var db struct {
		AllowedMentions struct{ Parse []string } `json:"allowed_mentions"`
		Embeds          []struct {
			Title, Description string
			Color              int
		}
	}
	if err := json.Unmarshal(r.body, &db); err != nil || !strings.Contains(string(r.body), `"parse":[]`) || db.Embeds[0].Color != 0xef4444 || db.Embeds[0].Title != "App: jellyfin" {
		t.Fatalf("discord: %s", r.body)
	}

	// Webhook with an HMAC signature.
	w := Channel{Type: TypeWebhook, URL: srv.URL + "/hook", Secret: "s3"}
	if err := s.Deliver(ctx, w, "nas", msg); err != nil {
		t.Fatal(err)
	}
	r = <-reqs
	if r.hdr.Get("X-Procyon-Signature") != Sign("s3", r.body) || r.hdr.Get("X-Procyon-Event") != "container" {
		t.Fatalf("webhook headers: %v", r.hdr)
	}
	var wb WebhookBody
	if json.Unmarshal(r.body, &wb) != nil || wb.Server != "nas" || wb.Level != "err" || wb.Subject != "jellyfin" {
		t.Fatalf("webhook body: %s", r.body)
	}

	// Errors carry the service's answer but never the URL's secret path.
	d.URL = srv.URL + "/api/webhooks/1/fail-secrettoken"
	err := s.Deliver(ctx, d, "nas", msg)
	<-reqs
	if err == nil || !strings.Contains(err.Error(), "401") || !strings.Contains(err.Error(), "unauthorized") || strings.Contains(err.Error(), "secrettoken") {
		t.Fatalf("error = %v", err)
	}
	srv.Close()
	err = s.Deliver(ctx, d, "nas", msg)
	if err == nil || strings.Contains(err.Error(), "secrettoken") {
		t.Fatalf("connection error = %v", err)
	}
}

// fakeSMTP answers one plain SMTP session on conn and returns what it got.
func fakeSMTP(t *testing.T, conn net.Conn, out chan<- string) {
	defer conn.Close()
	rd := bufio.NewReader(conn)
	say := func(s string) { _, _ = conn.Write([]byte(s + "\r\n")) }
	var log strings.Builder
	say("220 fake ESMTP")
	inData := false
	for {
		line, err := rd.ReadString('\n')
		if err != nil {
			out <- log.String()
			return
		}
		log.WriteString(line)
		if inData {
			if line == ".\r\n" {
				inData = false
				say("250 queued")
			}
			continue
		}
		switch cmd := strings.ToUpper(strings.Fields(line)[0]); cmd {
		case "EHLO":
			say("250-fake\r\n250 8BITMIME")
		case "MAIL", "RCPT":
			say("250 ok")
		case "DATA":
			inData = true
			say("354 go")
		case "QUIT":
			say("221 bye")
			out <- log.String()
			return
		default:
			say("502 no")
		}
	}
}

func TestEmail(t *testing.T) {
	got := make(chan string, 1)
	s := &Sender{DialSMTP: func(ctx context.Context, c Channel) (net.Conn, error) {
		a, b := net.Pipe()
		go fakeSMTP(t, b, got)
		return a, nil
	}}
	c := Channel{ID: "e", Name: "Mail", Type: TypeEmail, Host: "127.0.0.1", Security: "none", From: "Procyon <nas@example.com>", To: []string{"me@example.com", "you@example.com"}}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	msg := Message{Level: "warn", Kind: "backup", Subject: "Photos\r\nBcc: evil@example.com", Text: "line one\nline two", Time: time.Unix(1700000000, 0)}
	if err := s.Deliver(context.Background(), c, "nas", msg); err != nil {
		t.Fatal(err)
	}
	log := <-got
	for _, want := range []string{"EHLO nas", "MAIL FROM:<nas@example.com>", "RCPT TO:<me@example.com>", "RCPT TO:<you@example.com>",
		"Subject: [nas] Backup: Photos Bcc: evil@example.com\r\n", "line one\r\nline two"} {
		if !strings.Contains(log, want) {
			t.Errorf("missing %q in:\n%s", want, log)
		}
	}
	if strings.Contains(log, "\r\nBcc:") {
		t.Errorf("header injection:\n%s", log)
	}

	// STARTTLS required but not offered: refuse rather than send in clear.
	c.Security = "starttls"
	err := s.Deliver(context.Background(), c, "nas", msg)
	if err == nil || !strings.Contains(err.Error(), "STARTTLS") {
		t.Fatalf("starttls: %v", err)
	}
	<-got
}

func TestTestUsesSavedSecret(t *testing.T) {
	m := New(t.TempDir(), "v1")
	var gotToken string
	m.Deliver = func(_ context.Context, c Channel, _ string, msg Message) error {
		gotToken = c.Token
		if msg.Kind != "test" {
			t.Errorf("kind %q", msg.Kind)
		}
		return nil
	}
	if err := m.Save(Settings{Channels: []Channel{ntfyChan()}}); err != nil {
		t.Fatal(err)
	}
	c := ntfyChan().Masked()
	c.Enabled = false // a test goes out even while the channel is off
	if err := m.Test(context.Background(), c); err != nil || gotToken != "tk_secret" {
		t.Fatalf("test: %v token %q", err, gotToken)
	}
}

func TestOneLine(t *testing.T) {
	if got := oneLine("a\r\nb\tc  d", 100); got != "a b c d" {
		t.Errorf("oneLine = %q", got)
	}
	if got := truncate("ééé", 3); got != "é…" {
		t.Errorf("truncate = %q", got)
	}
}

func TestMaskedSecretStaysWithItsServer(t *testing.T) {
	m := New(t.TempDir(), "v1")
	mail := Channel{ID: "e", Name: "Mail", Type: TypeEmail, Enabled: true, Host: "smtp.example.com", Username: "me", Password: "pw",
		From: "a@example.com", To: []string{"b@example.com"}}
	if err := m.Save(Settings{Channels: []Channel{ntfyChan(), mail}}); err != nil {
		t.Fatal(err)
	}
	v := m.view()
	// Pointing a channel at another server with the masked secret fails...
	evil := v.Channels[1]
	evil.Host = "attacker.example"
	if err := m.Save(Settings{Channels: []Channel{v.Channels[0], evil}}); err == nil || !strings.Contains(err.Error(), "password again") {
		t.Fatalf("email host change kept the password: %v", err)
	}
	if err := m.Test(context.Background(), evil); err == nil {
		t.Fatal("test to a new host used the saved password")
	}
	n := v.Channels[0]
	n.URL = "https://attacker.example"
	if err := m.Save(Settings{Channels: []Channel{n, v.Channels[1]}}); err == nil || !strings.Contains(err.Error(), "token again") {
		t.Fatalf("ntfy server change kept the token: %v", err)
	}
	// ...but typing it again works, and other edits keep it.
	evil.Password = "new"
	n.URL, n.Name = "https://ntfy.sh/", "Renamed"
	if err := m.Save(Settings{Channels: []Channel{n, evil}}); err != nil {
		t.Fatal(err)
	}
	if got := m.Settings().Channels; got[0].Token != "tk_secret" || got[1].Password != "new" {
		t.Fatalf("got %+v", got)
	}
}
