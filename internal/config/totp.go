package config

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base32"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// Two-factor sign-in for the admin account: time-based one-time codes
// (RFC 6238, the kind Google Authenticator, Aegis, 1Password and Bitwarden
// show) plus single-use recovery codes. Only the admin can sign in to the web
// UI, so only the admin has two-factor.

// AdminName is the admin account's name, as on Unraid.
const AdminName = "root"

// ValidAdminName reports whether n names the admin account. "admin" is
// accepted as an alias, and an empty name too, for older API clients.
func ValidAdminName(n string) bool {
	n = strings.ToLower(strings.TrimSpace(n))
	return n == "" || n == AdminName || n == "admin"
}

var (
	// ErrCodeRequired means the password was right but a two-factor code is needed.
	ErrCodeRequired = errors.New("enter the 6-digit code from your authenticator app")
	errBadCode      = errors.New("wrong or expired code")
	b32             = base32.StdEncoding.WithPadding(base32.NoPadding)
)

const (
	totpStep          = 30 // seconds
	totpDigits        = 6
	recoveryCodeCount = 8
	maxCodeFails      = 5
	codeLockout       = 5 * time.Minute
)

// totpCode returns the code for a secret at a time step.
func totpCode(secret []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, secret)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	v := binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff
	return fmt.Sprintf("%06d", v%1_000_000)
}

// matchTOTP checks code against the steps around now (one either side, for
// clock drift) and returns the matching step. Steps at or before last are
// refused so a code can't be used twice.
func matchTOTP(secretB32, code string, now time.Time, last int64) (int64, bool) {
	secret, err := b32.DecodeString(secretB32)
	if err != nil || len(code) != totpDigits {
		return 0, false
	}
	cur := now.Unix() / totpStep
	for _, s := range []int64{cur, cur - 1, cur + 1} {
		if s > last && hmac.Equal([]byte(totpCode(secret, s)), []byte(code)) {
			return s, true
		}
	}
	return 0, false
}

func newSecret() string {
	b := make([]byte, 20)
	_, _ = rand.Read(b)
	return b32.EncodeToString(b)
}

// newRecoveryCodes returns codes like "k7f2-9xqm" and their bcrypt hashes.
func newRecoveryCodes() (codes, hashes []string, err error) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789" // no 0/o, 1/l/i
	for range recoveryCodeCount {
		b := make([]byte, 8)
		_, _ = rand.Read(b)
		var sb strings.Builder
		for i, c := range b {
			if i == 4 {
				sb.WriteByte('-')
			}
			sb.WriteByte(alphabet[int(c)%len(alphabet)])
		}
		h, err := bcrypt.GenerateFromPassword([]byte(sb.String()), bcrypt.DefaultCost)
		if err != nil {
			return nil, nil, err
		}
		codes, hashes = append(codes, sb.String()), append(hashes, string(h))
	}
	return codes, hashes, nil
}

func normRecovery(c string) string {
	c = strings.ToLower(strings.ReplaceAll(strings.TrimSpace(c), " ", ""))
	if len(c) == 8 && !strings.Contains(c, "-") {
		c = c[:4] + "-" + c[4:]
	}
	return c
}

// checkSecondFactorLocked accepts a current TOTP code or an unused recovery
// code (which is then used up).
func (st *Store) checkSecondFactorLocked(code string) error {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if code == "" {
		return ErrCodeRequired
	}
	if st.now().Before(st.codeLockUntil) {
		return errors.New("too many wrong codes; wait a few minutes and try again")
	}
	if step, ok := matchTOTP(st.s.TOTPSecret, code, st.now(), st.lastStep); ok {
		st.lastStep, st.codeFails = step, 0
		return nil
	}
	rc := normRecovery(code)
	for i, h := range st.s.RecoveryCodes {
		if bcrypt.CompareHashAndPassword([]byte(h), []byte(rc)) == nil {
			st.s.RecoveryCodes = append(st.s.RecoveryCodes[:i:i], st.s.RecoveryCodes[i+1:]...)
			st.codeFails = 0
			return st.saveLocked()
		}
	}
	// Six digits can be guessed, so pause sign-in after a few misses.
	if st.codeFails++; st.codeFails >= maxCodeFails {
		st.codeFails, st.codeLockUntil = 0, st.now().Add(codeLockout)
	}
	return errBadCode
}

func (st *Store) now() time.Time {
	if st.clock != nil {
		return st.clock()
	}
	return time.Now()
}

// TwoFactor describes the admin's two-factor state.
type TwoFactor struct {
	Enabled      bool `json:"enabled"`
	RecoveryLeft int  `json:"recoveryLeft"`
}

// TwoFactorStatus reports whether two-factor sign-in is on.
func (st *Store) TwoFactorStatus() TwoFactor {
	st.mu.Lock()
	defer st.mu.Unlock()
	return TwoFactor{Enabled: st.s.TOTPSecret != "", RecoveryLeft: len(st.s.RecoveryCodes)}
}

// TOTPSetup is what an authenticator app needs: the secret and an otpauth://
// URI (shown as a QR code).
type TOTPSetup struct {
	Secret string `json:"secret"`
	URI    string `json:"uri"`
}

// BeginTOTP starts turning on two-factor. Nothing changes until EnableTOTP
// gets a code from the new secret.
func (st *Store) BeginTOTP(host string) (TOTPSetup, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.s.TOTPSecret != "" {
		return TOTPSetup{}, errors.New("two-factor sign-in is already on")
	}
	st.pendingTOTP = newSecret()
	label := "Procyon"
	if host != "" {
		label += " (" + host + ")"
	}
	q := url.Values{"secret": {st.pendingTOTP}, "issuer": {label}, "digits": {"6"}, "period": {"30"}}
	// Authenticator apps want %20 for spaces, not +.
	u := url.URL{Scheme: "otpauth", Host: "totp", Path: "/" + label + ":" + AdminName, RawQuery: strings.ReplaceAll(q.Encode(), "+", "%20")}
	return TOTPSetup{Secret: st.pendingTOTP, URI: u.String()}, nil
}

// EnableTOTP turns on two-factor once code matches the pending secret, and
// returns fresh recovery codes (shown once, stored only as hashes).
func (st *Store) EnableTOTP(code string) ([]string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.pendingTOTP == "" {
		return nil, errors.New("start two-factor setup first")
	}
	step, ok := matchTOTP(st.pendingTOTP, strings.TrimSpace(code), st.now(), 0)
	if !ok {
		return nil, errors.New("that code doesn't match; check the time on your phone and try the newest code")
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	st.s.TOTPSecret, st.s.RecoveryCodes, st.lastStep, st.pendingTOTP = st.pendingTOTP, hashes, step, ""
	return codes, st.saveLocked()
}

// DisableTOTP turns two-factor off. It needs the admin password.
func (st *Store) DisableTOTP(password string) error {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.checkPasswordLocked(password); err != nil {
		return err
	}
	st.s.TOTPSecret, st.s.RecoveryCodes = "", nil
	return st.saveLocked()
}

// NewRecoveryCodes replaces the recovery codes. It needs the admin password.
func (st *Store) NewRecoveryCodes(password string) ([]string, error) {
	st.mu.Lock()
	defer st.mu.Unlock()
	if err := st.checkPasswordLocked(password); err != nil {
		return nil, err
	}
	if st.s.TOTPSecret == "" {
		return nil, errors.New("two-factor sign-in is off")
	}
	codes, hashes, err := newRecoveryCodes()
	if err != nil {
		return nil, err
	}
	st.s.RecoveryCodes = hashes
	return codes, st.saveLocked()
}

// ResetTwoFactor turns two-factor off in dataDir/config.json. It is for
// `procyon reset-2fa`, run on the server when the phone is lost. Restart the
// service afterwards so the running server picks it up.
func ResetTwoFactor(dataDir string) error {
	p := filepath.Join(dataDir, "config.json")
	b, err := os.ReadFile(p)
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("reading %s: %w", p, err)
	}
	delete(raw, "totpSecret")
	delete(raw, "recoveryCodes")
	out, _ := json.MarshalIndent(raw, "", "  ")
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
