package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestSessionsSurviveRestart(t *testing.T) {
	dir := t.TempDir()
	st, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SetPassword("", "correct horse"); err != nil {
		t.Fatal(err)
	}
	tok, err := st.Login("root", "correct horse", "")
	if err != nil {
		t.Fatal(err)
	}
	gone := st.NewSession()
	st.Logout(gone)

	// The file holds hashes only, never the token itself.
	b, err := os.ReadFile(filepath.Join(dir, SessionsFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), tok) {
		t.Fatal("sessions file contains a raw token")
	}
	if fi, _ := os.Stat(filepath.Join(dir, SessionsFile)); fi.Mode().Perm() != 0o600 {
		t.Fatalf("sessions file mode %v", fi.Mode().Perm())
	}

	again, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if !again.Valid(tok) {
		t.Fatal("session lost across restart")
	}
	if again.Valid(gone) {
		t.Fatal("logged-out session came back")
	}
	if again.Valid(hashToken(tok)) {
		t.Fatal("the stored hash must not work as a token")
	}

	// Changing the password signs out everywhere, also after a restart.
	if err := again.SetPassword("correct horse", "battery staple"); err != nil {
		t.Fatal(err)
	}
	third, _ := Load(dir, "/srv/appdata")
	if third.Valid(tok) {
		t.Fatal("session survived a password change")
	}
}

func TestSessionsFileIgnoresBadEntries(t *testing.T) {
	dir := t.TempDir()
	good := hashToken("good")
	past := time.Now().Add(-time.Hour).Format(time.RFC3339)
	future := time.Now().Add(time.Hour).Format(time.RFC3339)
	far := time.Now().Add(365 * 24 * time.Hour).Format(time.RFC3339)
	body := `{"` + good + `":"` + future + `","` + hashToken("old") + `":"` + past + `","` +
		hashToken("forever") + `":"` + far + `","short":"` + future + `"}`
	if err := os.WriteFile(filepath.Join(dir, SessionsFile), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	st, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if !st.Valid("good") || st.Valid("old") || st.Valid("forever") || st.Valid("short") {
		t.Fatalf("unexpected sessions: %v", st.sessions)
	}

	// A corrupt file means nobody is signed in, not a failed start.
	_ = os.WriteFile(filepath.Join(dir, SessionsFile), []byte("{nope"), 0o600)
	if _, err := Load(dir, "/srv/appdata"); err != nil {
		t.Fatal(err)
	}
}
