package apps

import (
	"strings"
	"testing"
)

func TestRedactedStack(t *testing.T) {
	a := App{Name: "photos", Compose: `
# old password: comment-pass
services:
  db:
    image: postgres:16
    environment:
      POSTGRES_PASSWORD: map-secret-1
      POSTGRES_USER: photos
      POSTGRES_PASSWORD_FILE: /run/secrets/pg
    healthcheck:
      test: ["CMD-SHELL", "PGPASS=x psql -W map-secret-1"]
  cache:
    image: redis:7
    command: ["redis-server", "--requirepass", "seq-secret-2"]
  web:
    image: ghcr.io/x/web:1
    command: serve --admin-password flag-secret-3 --port 80
    environment:
      - "ADMIN_PASS=list secret 4"
      - DATABASE_URL=postgres://photos:url-secret-5@db:5432/photos
      - JWT_KEY=12345678
      - TZ=Etc/UTC
    ports: ["8080:80"]
configs:
  app:
    content: |
      anything: inline-secret-6
`}
	got := a.Redacted().Compose
	for _, s := range []string{"comment-pass", "map-secret-1", "seq-secret-2", "flag-secret-3", "list secret 4", "url-secret-5", "12345678", "inline-secret-6"} {
		if strings.Contains(got, s) {
			t.Errorf("%q leaked:\n%s", s, got)
		}
	}
	for _, s := range []string{"postgres:16", "POSTGRES_USER: photos", "/run/secrets/pg", "8080:80", "TZ=Etc/UTC", "@db:5432/photos", "--port 80"} {
		if !strings.Contains(got, s) {
			t.Errorf("%q is missing:\n%s", s, got)
		}
	}
	if !strings.Contains(a.Compose, "map-secret-1") {
		t.Error("the original app was changed")
	}
	if l := a.RedactText("auth failed for map-secret-1"); strings.Contains(l, "map-secret-1") {
		t.Errorf("log line leaked: %s", l)
	}
	if got := (&App{Compose: "a: [b\npassword: broken-secret"}).Redacted().Compose; strings.Contains(got, "broken-secret") {
		t.Errorf("unreadable compose leaked: %s", got)
	}
}

func TestRedactedEnv(t *testing.T) {
	a := App{Name: "x", Env: []Env{
		{Key: "PLAIN", Value: "marked", Secret: true},
		{Key: "DB_PASSWORD", Value: "unmarked"},
		{Key: "EMPTY_TOKEN"},
		{Key: "PUID", Value: "1000"},
	}}
	e := a.Redacted().Env
	if e[0].Value != Hidden || e[1].Value != Hidden || e[2].Value != "" || e[3].Value != "1000" {
		t.Fatalf("got %+v", e)
	}
	if a.Env[1].Value != "unmarked" {
		t.Fatal("the original app was changed")
	}
	for name, want := range map[string]bool{"API_KEY": true, "apiKey": true, "KEYBOARD": false, "COMPASS": false, "BYPASS": false,
		"MONKEY": false, "SECRET_KEY_BASE": true, "PASS": true, "KEY_FILE": false, "TZ": false} {
		if SensitiveName(name) != want {
			t.Errorf("SensitiveName(%s) = %v", name, !want)
		}
	}
}

func TestRedactJSON(t *testing.T) {
	got := string(RedactJSON([]byte(`{"name":"db","password":"s1secret","pin_token":1234,"app":{"env":[{"key":"DB_PASS","value":"s2secret"},{"key":"TZ","value":"UTC"},{"key":"X","value":"s3secret","secret":true}],
		"compose":"services:\n  a:\n    image: x\n    environment:\n      TOKEN: s4secret\n"},"url":"smb://me:s5secret@nas/x"}`)))
	for _, s := range []string{"s1secret", "1234", "s2secret", "s3secret", "s4secret", "s5secret"} {
		if strings.Contains(got, s) {
			t.Errorf("%s leaked: %s", s, got)
		}
	}
	for _, s := range []string{`"name":"db"`, `"DB_PASS"`, `"UTC"`, "image: x"} {
		if !strings.Contains(got, s) {
			t.Errorf("%s is missing: %s", s, got)
		}
	}
	if RedactJSON([]byte("{bad")) != nil {
		t.Error("unreadable JSON must not be passed on")
	}
}
