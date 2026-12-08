package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestTOTPCodeRFC6238(t *testing.T) {
	secret := []byte("12345678901234567890")
	// RFC 6238 appendix B (SHA-1), last six digits.
	for _, c := range []struct {
		t    int64
		want string
	}{{59, "287082"}, {1111111109, "081804"}, {1234567890, "005924"}, {2000000000, "279037"}} {
		if got := totpCode(secret, c.t/30); got != c.want {
			t.Errorf("t=%d: got %s want %s", c.t, got, c.want)
		}
	}
}

func newTestStore(t *testing.T) (*Store, *time.Time) {
	t.Helper()
	dir := t.TempDir()
	st, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_700_000_000, 0)
	st.clock = func() time.Time { return now }
	if err := st.SetPassword("", "correct horse"); err != nil {
		t.Fatal(err)
	}
	return st, &now
}

func codeAt(t *testing.T, secretB32 string, at time.Time) string {
	t.Helper()
	b, err := b32.DecodeString(secretB32)
	if err != nil {
		t.Fatal(err)
	}
	return totpCode(b, at.Unix()/30)
}

func TestLoginAdminName(t *testing.T) {
	st, _ := newTestStore(t)
	for _, u := range []string{"", "root", "ROOT", "admin"} {
		if _, err := st.Login(u, "correct horse", ""); err != nil {
			t.Errorf("user %q: %v", u, err)
		}
	}
	if _, err := st.Login("alice", "correct horse", ""); err == nil {
		t.Error("share users must not sign in to the web UI")
	}
	if _, err := st.Login("root", "wrong", ""); err == nil {
		t.Error("wrong password accepted")
	}
}

func TestTwoFactorFlow(t *testing.T) {
	st, now := newTestStore(t)
	if _, err := st.EnableTOTP("123456"); err == nil {
		t.Fatal("enable without setup")
	}
	setup, err := st.BeginTOTP("tower")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(setup.URI, "otpauth://totp/Procyon%20%28tower%29:root?") || !strings.Contains(setup.URI, "secret="+setup.Secret) ||
		!strings.Contains(setup.URI, "issuer=Procyon%20%28tower%29") {
		t.Fatalf("uri %s", setup.URI)
	}
	if st.TwoFactorStatus().Enabled {
		t.Fatal("enabled before confirming a code")
	}
	if _, err := st.EnableTOTP("000000"); err == nil {
		t.Fatal("wrong code accepted")
	}
	codes, err := st.EnableTOTP(codeAt(t, setup.Secret, *now))
	if err != nil || len(codes) != recoveryCodeCount {
		t.Fatalf("enable: %v %v", codes, err)
	}
	if s := st.TwoFactorStatus(); !s.Enabled || s.RecoveryLeft != recoveryCodeCount {
		t.Fatalf("status %+v", s)
	}
	if g := st.Get(); g.TOTPSecret != "" || g.RecoveryCodes != nil {
		t.Fatal("Get leaks two-factor secrets")
	}

	// Password alone now asks for a code.
	if _, err := st.Login("root", "correct horse", ""); !errors.Is(err, ErrCodeRequired) {
		t.Fatalf("want ErrCodeRequired, got %v", err)
	}
	// The code used to enable can't be replayed; the next one works once.
	if _, err := st.Login("root", "correct horse", codeAt(t, setup.Secret, *now)); err == nil {
		t.Fatal("replayed code accepted")
	}
	*now = now.Add(30 * time.Second)
	next := codeAt(t, setup.Secret, *now)
	if _, err := st.Login("root", "correct horse", next); err != nil {
		t.Fatalf("login with code: %v", err)
	}
	if _, err := st.Login("root", "correct horse", next); err == nil {
		t.Fatal("same code accepted twice")
	}
	// A code from 30 s ago still works (clock drift), 90 s does not.
	*now = now.Add(60 * time.Second)
	if _, err := st.Login("root", "correct horse", codeAt(t, setup.Secret, now.Add(-30*time.Second))); err != nil {
		t.Fatalf("drift: %v", err)
	}
	if _, err := st.Login("root", "correct horse", codeAt(t, setup.Secret, now.Add(-90*time.Second))); err == nil {
		t.Fatal("old code accepted")
	}

	// Recovery codes work once, with or without the dash, any case.
	rc := strings.ToUpper(strings.ReplaceAll(codes[0], "-", ""))
	if _, err := st.Login("root", "correct horse", rc); err != nil {
		t.Fatalf("recovery: %v", err)
	}
	if _, err := st.Login("root", "correct horse", codes[0]); err == nil {
		t.Fatal("recovery code reused")
	}
	if st.TwoFactorStatus().RecoveryLeft != recoveryCodeCount-1 {
		t.Fatal("recovery code not used up")
	}

	// Disabling needs the password.
	if err := st.DisableTOTP("nope"); err == nil {
		t.Fatal("disabled without password")
	}
	if _, err := st.NewRecoveryCodes("correct horse"); err != nil {
		t.Fatal(err)
	}
	if err := st.DisableTOTP("correct horse"); err != nil {
		t.Fatal(err)
	}
	if _, err := st.Login("root", "correct horse", ""); err != nil {
		t.Fatalf("after disable: %v", err)
	}
}

func TestTwoFactorLockout(t *testing.T) {
	st, now := newTestStore(t)
	setup, _ := st.BeginTOTP("")
	if _, err := st.EnableTOTP(codeAt(t, setup.Secret, *now)); err != nil {
		t.Fatal(err)
	}
	for range maxCodeFails {
		if _, err := st.Login("root", "correct horse", "999999"); err == nil {
			t.Fatal("bad code accepted")
		}
	}
	*now = now.Add(30 * time.Second)
	good := codeAt(t, setup.Secret, *now)
	if _, err := st.Login("root", "correct horse", good); err == nil || !strings.Contains(err.Error(), "too many") {
		t.Fatalf("want lockout, got %v", err)
	}
	*now = now.Add(codeLockout)
	if _, err := st.Login("root", "correct horse", codeAt(t, setup.Secret, *now)); err != nil {
		t.Fatalf("after lockout: %v", err)
	}
}

func TestResetTwoFactor(t *testing.T) {
	st, now := newTestStore(t)
	setup, _ := st.BeginTOTP("")
	if _, err := st.EnableTOTP(codeAt(t, setup.Secret, *now)); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Dir(st.path)
	if err := ResetTwoFactor(dir); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(st.path)
	if strings.Contains(string(b), "totpSecret") || !strings.Contains(string(b), "passwordHash") {
		t.Fatalf("config after reset: %s", b)
	}
	st2, err := Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := st2.Login("root", "correct horse", ""); err != nil {
		t.Fatal(err)
	}
}
