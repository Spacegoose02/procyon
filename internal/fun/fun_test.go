package fun

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var t0 = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func newTest(t *testing.T) (*Module, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	m := New(dir)
	now := t0
	m.Now = func() time.Time { return now }
	m.UptimeFile = filepath.Join(dir, "uptime")
	return m, &now
}

func TestIncident(t *testing.T) {
	cases := []struct {
		e    Event
		want bool
	}{
		{Event{Kind: "container", Level: "warn", Subject: "web", Text: "web exited with code 1"}, true},
		{Event{Kind: "container", Level: "warn", Subject: "web", Text: "web exited with code 139"}, true},
		{Event{Kind: "container", Level: "warn", Subject: "web", Text: "web exited with code 143"}, false}, // docker stop
		{Event{Kind: "container", Level: "warn", Subject: "web", Text: "web exited with code 137"}, false},
		{Event{Kind: "container", Level: "info", Subject: "web", Text: "web stopped"}, false},
		{Event{Kind: "container", Level: "err", Subject: "web", Text: "web ran out of memory and was killed"}, true},
		{Event{Kind: "container", Level: "warn", Subject: "web", Text: "web is unhealthy"}, false},
		{Event{Kind: "doctor", Level: "err", Subject: "Internet", Text: "Doctor: offline"}, false},
		{Event{Kind: "alert", Level: "warn", Subject: "x", Text: "x exited with code 1"}, false},
	}
	for _, c := range cases {
		if _, got := incident(c.e); got != c.want {
			t.Errorf("incident(%q) = %v, want %v", c.e.Text, got, c.want)
		}
	}
}

func TestCelebration(t *testing.T) {
	cases := []struct {
		e    Event
		want string
	}{
		{Event{Kind: "backup", Level: "info", Text: "Backup nightly finished: 3 new and 1 changed files, 2 MB added"}, "backup"},
		{Event{Kind: "backup", Level: "warn", Text: "Backup nightly finished with warnings: x"}, ""},
		{Event{Kind: "backup", Level: "info", Text: "Restore nightly finished"}, ""},
		{Event{Kind: "backup", Level: "info", Text: "Backup nightly was canceled"}, ""},
		{Event{Kind: "storage", Subject: "parity", Level: "info", Text: "Parity check (scrub) finished: ok"}, "parity"},
		{Event{Kind: "storage", Subject: "parity", Level: "err", Text: "Parity sync failed: x"}, ""},
		{Event{Kind: "storage", Subject: "mover", Level: "info", Text: "Mover finished: 3 files"}, ""},
	}
	for _, c := range cases {
		got, _ := celebration(c.e)
		if got != c.want {
			t.Errorf("celebration(%q) = %q, want %q", c.e.Text, got, c.want)
		}
	}
}

func TestStreakAndBadges(t *testing.T) {
	m, now := newTest(t)
	m.Seed([]Event{{T: t0.Add(-10 * 24 * time.Hour), Kind: "system", Level: "info", Text: "Procyon started"}})
	s := m.Status()
	if s.Streak.Days != 10 {
		t.Fatalf("streak = %d, want 10 (seeded from the oldest event)", s.Streak.Days)
	}
	if !hasBadge(s, "streak-7", true) || !hasBadge(s, "streak-30", false) || hasBadge(s, "streak-100", false) {
		t.Fatalf("badges = %+v", s.Badges)
	}

	m.Observe(Event{T: t0, Kind: "container", Level: "warn", Subject: "web", Text: "web exited with code 1"})
	*now = t0.Add(3*24*time.Hour + time.Hour)
	s = m.Status()
	if s.Streak.Days != 3 || s.Streak.Best != 10 || s.Streak.LastIncident == nil || s.Streak.LastIncident.App != "web" {
		t.Fatalf("after a crash: %+v", s.Streak)
	}

	// Saved and loaded again; Seed does nothing once state exists.
	m2 := New(filepath.Dir(m.Dir))
	m2.Now = m.Now
	m2.Seed([]Event{{T: t0.Add(-100 * 24 * time.Hour)}})
	if got := m2.Status().Streak; got.Days != 3 || got.Best != 10 {
		t.Fatalf("reloaded streak = %+v", got)
	}
}

func TestSeedFindsLastCrash(t *testing.T) {
	m, _ := newTest(t)
	m.Seed([]Event{
		{T: t0.Add(-2 * 24 * time.Hour), Kind: "container", Subject: "a", Text: "a exited with code 2"},
		{T: t0.Add(-30 * 24 * time.Hour), Kind: "system", Text: "Procyon started"},
		{T: t0.Add(-20 * 24 * time.Hour), Kind: "container", Subject: "b", Text: "b exited with code 1"},
	})
	if s := m.Status(); s.Streak.Days != 2 || s.Streak.LastIncident.App != "a" {
		t.Fatalf("streak = %+v", s.Streak)
	}
}

func TestCelebrationsAndUptime(t *testing.T) {
	m, now := newTest(t)
	m.Seed(nil)
	os.WriteFile(m.UptimeFile, []byte("2678400.55 100.0\n"), 0o644) // 31 days
	m.Observe(Event{T: t0, Kind: "backup", Level: "info", Subject: "nightly", Text: "Backup nightly finished: 1 new and 0 changed files, 1 KB added"})
	m.Observe(Event{T: t0, Kind: "storage", Level: "info", Subject: "parity", Text: "Parity sync finished: ok"})
	s := m.Status()
	if s.UptimeDays != 31 || s.Backups != 1 || s.Parity != 1 || len(s.Celebrations) != 2 || s.Celebrations[1].ID != 2 {
		t.Fatalf("status = %+v", s)
	}
	if !hasBadge(s, "uptime-30", true) || !hasBadge(s, "backups-1", true) || !hasBadge(s, "parity-1", true) {
		t.Fatalf("badges = %+v", s.Badges)
	}
	*now = t0.Add(25 * time.Hour)
	if s := m.Status(); len(s.Celebrations) != 0 {
		t.Fatalf("old celebrations still listed: %+v", s.Celebrations)
	}
	for i := 0; i < 30; i++ {
		m.Observe(Event{T: *now, Kind: "backup", Level: "info", Text: "Backup x finished"})
	}
	if s := m.Status(); len(s.Celebrations) != maxCelebrations || s.Backups != 31 {
		t.Fatalf("got %d celebrations, %d backups", len(s.Celebrations), s.Backups)
	}
}

func TestMood(t *testing.T) {
	m, _ := newTest(t)
	for _, c := range []struct {
		fail, warn int
		ok         bool
		want       string
	}{{0, 0, false, "sleepy"}, {0, 0, true, "happy"}, {0, 2, true, "worried"}, {1, 2, true, "alarmed"}} {
		m.Health = func() (int, int, bool) { return c.fail, c.warn, c.ok }
		if got := m.Status().Mood; got != c.want {
			t.Errorf("mood(%d,%d,%v) = %s, want %s", c.fail, c.warn, c.ok, got, c.want)
		}
	}
}

func TestSettingsAPIAndTools(t *testing.T) {
	m, _ := newTest(t)
	mux := http.NewServeMux()
	m.Routes(mux, func(h http.HandlerFunc) http.Handler { return h })

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/fun", nil))
	var s Status
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil || s.Settings != DefaultSettings() {
		t.Fatalf("GET: %d %s", rec.Code, rec.Body)
	}

	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/fun/settings", strings.NewReader(`{"mascot":true,"celebrations":false,"badges":true}`)))
	if rec.Code != 200 || New(filepath.Dir(m.Dir)).Settings().Celebrations {
		t.Fatalf("PUT: %d %s", rec.Code, rec.Body)
	}
	rec = httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("PUT", "/api/fun/settings", strings.NewReader(`nope`)))
	if rec.Code != 400 {
		t.Fatalf("bad PUT: %d", rec.Code)
	}

	tools := m.AITools()
	if len(tools) != 2 || tools[0].Confirm || !tools[1].Confirm {
		t.Fatalf("tools: %+v", tools)
	}
	out, err := tools[1].Run(context.Background(), json.RawMessage(`{"badges":false}`))
	if err != nil || out.(Settings) != (Settings{Mascot: true, Celebrations: false, Badges: false, Name: DefaultName}) {
		t.Fatalf("fun_settings: %v %v", out, err)
	}
	out, err = tools[1].Run(context.Background(), json.RawMessage(`{"name":"  Rocket\n  Raccoon  "}`))
	if err != nil || out.(Settings).Name != "Rocket Raccoon" || New(filepath.Dir(m.Dir)).Settings().Name != "Rocket Raccoon" {
		t.Fatalf("rename: %v %v", out, err)
	}
	if _, err := tools[1].Run(context.Background(), json.RawMessage(`[`)); err == nil {
		t.Fatal("bad input accepted")
	}
}

func hasBadge(s Status, id string, earned bool) bool {
	for _, b := range s.Badges {
		if b.ID == id {
			return b.Earned == earned
		}
	}
	return false
}

func TestCleanName(t *testing.T) {
	for in, want := range map[string]string{
		"":                               DefaultName,
		"   ":                            DefaultName,
		"Pip":                            "Pip",
		" Sir \t Baxter\x00 ":            "Sir Baxter",
		"ÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆ": "ÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆÆ",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOldSettingsGetDefaultName(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "fun"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "fun", "settings.json"), []byte(`{"mascot":true,"celebrations":false,"badges":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := New(dir).Settings(); s.Name != DefaultName || s.Celebrations {
		t.Fatalf("settings: %+v", s)
	}
}
