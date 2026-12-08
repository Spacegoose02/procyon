package proxy

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/acme"
)

// CertStatus is the state of a Let's Encrypt certificate.
type CertStatus struct {
	State     string    `json:"state"` // ok, pending, error
	Error     string    `json:"error,omitempty"`
	LastTry   time.Time `json:"lastTry,omitempty"`
	NextTry   time.Time `json:"nextTry,omitempty"`
	failures  int
	inFlight  bool
	done      chan struct{} // closed when the in-flight attempt ends
	lastError error
}

// issuer gets and renews certificates over ACME.
type issuer struct {
	certs *certStore
	// dnsWait waits until a TXT record is visible; tests replace it.
	dnsWait func(ctx context.Context, name, value string) error
	// httpClient talks to the ACME server and cfBase is the Cloudflare
	// API; both are replaced in tests.
	httpClient *http.Client
	cfBase     string

	mu     sync.Mutex
	client *acme.Client
	dir    string // directory the client was made for
	email  string
	tokens map[string]string           // HTTP-01 token → key authorization
	alpn   map[string]*tls.Certificate // host → TLS-ALPN-01 challenge certificate
	status map[string]*CertStatus
}

func newIssuer(certs *certStore) *issuer {
	return &issuer{
		certs: certs, dnsWait: waitTXT, cfBase: cloudflareAPI,
		tokens: map[string]string{}, alpn: map[string]*tls.Certificate{}, status: map[string]*CertStatus{},
	}
}

func (is *issuer) acmeClient(ctx context.Context, s Settings) (*acme.Client, error) {
	is.mu.Lock()
	if is.client != nil && is.dir == s.DirectoryURL() && is.email == s.Email {
		c := is.client
		is.mu.Unlock()
		return c, nil
	}
	is.mu.Unlock()
	key, err := is.certs.AccountKey()
	if err != nil {
		return nil, err
	}
	c := &acme.Client{Key: key, DirectoryURL: s.DirectoryURL(), UserAgent: "sgiu-procyon", HTTPClient: is.httpClient}
	acct := &acme.Account{}
	if s.Email != "" {
		acct.Contact = []string{"mailto:" + s.Email}
	}
	if _, err := c.Register(ctx, acct, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, fmt.Errorf("registering with %s: %w", s.DirectoryURL(), err)
	}
	is.mu.Lock()
	is.client, is.dir, is.email = c, s.DirectoryURL(), s.Email
	is.mu.Unlock()
	return c, nil
}

// HTTPToken answers an HTTP-01 challenge.
func (is *issuer) HTTPToken(token string) (string, bool) {
	is.mu.Lock()
	defer is.mu.Unlock()
	v, ok := is.tokens[token]
	return v, ok
}

// ALPNCert returns the TLS-ALPN-01 challenge certificate for host.
func (is *issuer) ALPNCert(host string) *tls.Certificate {
	is.mu.Lock()
	defer is.mu.Unlock()
	return is.alpn[host]
}

// Status returns a copy of host's status, or nil.
func (is *issuer) Status(host string) *CertStatus {
	is.mu.Lock()
	defer is.mu.Unlock()
	if st := is.status[host]; st != nil {
		c := *st
		return &c
	}
	return nil
}

// begin starts an attempt for host. It returns false while one is already
// running (with a channel that closes when it ends) or while a failed host
// is backing off.
func (is *issuer) begin(host string, force bool) (bool, chan struct{}) {
	is.mu.Lock()
	defer is.mu.Unlock()
	st := is.status[host]
	if st == nil {
		st = &CertStatus{}
		is.status[host] = st
	}
	if st.inFlight {
		return false, st.done
	}
	if !force && time.Now().Before(st.NextTry) {
		return false, nil
	}
	st.inFlight, st.State, st.Error, st.LastTry, st.done = true, "pending", "", time.Now(), make(chan struct{})
	return true, nil
}

func (is *issuer) finish(host string, err error) {
	is.mu.Lock()
	defer is.mu.Unlock()
	st := is.status[host]
	st.inFlight = false
	close(st.done)
	if err == nil {
		st.State, st.Error, st.failures, st.NextTry, st.lastError = "ok", "", 0, time.Time{}, nil
		return
	}
	st.failures++
	backoff := time.Hour << min(st.failures-1, 4) // 1h, 2h, 4h, 8h, 16h
	st.State, st.Error, st.NextTry, st.lastError = "error", err.Error(), time.Now().Add(backoff), err
}

// setError records a problem found before contacting the CA.
func (is *issuer) setError(host string, err error) {
	is.mu.Lock()
	defer is.mu.Unlock()
	st := is.status[host]
	if st == nil {
		st = &CertStatus{}
		is.status[host] = st
	}
	if !st.inFlight {
		st.State, st.Error, st.lastError = "error", err.Error(), err
	}
}

// Issue gets a certificate for host. Unless force is set it does nothing
// while a failed host is backing off (Let's Encrypt rate-limits failures).
func (is *issuer) Issue(ctx context.Context, s Settings, host string, force bool) error {
	if ok, running := is.begin(host, force); !ok {
		if running != nil {
			select { // another attempt is under way: report its result
			case <-running:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		if st := is.Status(host); st != nil && st.State == "error" {
			return st.lastError
		}
		return nil
	}
	err := is.issue(ctx, s, host)
	is.finish(host, err)
	return err
}

func (is *issuer) issue(ctx context.Context, s Settings, host string) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	c, err := is.acmeClient(ctx, s)
	if err != nil {
		return err
	}
	order, err := c.AuthorizeOrder(ctx, acme.DomainIDs(host))
	if err != nil {
		return fmt.Errorf("starting the order: %w", err)
	}
	for _, zurl := range order.AuthzURLs {
		if err := is.authorize(ctx, c, s, host, zurl); err != nil {
			return err
		}
	}
	order, err = c.WaitOrder(ctx, order.URI)
	if err != nil {
		return fmt.Errorf("waiting for the order: %w", err)
	}
	key, err := newKey()
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{host}}, key)
	if err != nil {
		return err
	}
	// CreateCertFromOrder polls the order URL we already have; servers such
	// as Pebble send no Location header on the finalize response.
	chain, _, err := c.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return fmt.Errorf("finalizing the certificate: %w", err)
	}
	return is.certs.PutACME(host, chain, key)
}

func challengeType(s Settings) string {
	switch s.Challenge {
	case ChallengeTLS:
		return "tls-alpn-01"
	case ChallengeCloudflare:
		return "dns-01"
	}
	return "http-01"
}

func (is *issuer) authorize(ctx context.Context, c *acme.Client, s Settings, host, zurl string) error {
	z, err := c.GetAuthorization(ctx, zurl)
	if err != nil {
		return err
	}
	if z.Status == acme.StatusValid {
		return nil
	}
	want := challengeType(s)
	var ch *acme.Challenge
	for _, x := range z.Challenges {
		if x.Type == want {
			ch = x
		}
	}
	if ch == nil {
		return fmt.Errorf("the certificate authority doesn't offer the %s challenge for %s", want, host)
	}
	switch want {
	case "http-01":
		v, err := c.HTTP01ChallengeResponse(ch.Token)
		if err != nil {
			return err
		}
		is.mu.Lock()
		is.tokens[ch.Token] = v
		is.mu.Unlock()
		defer func() { is.mu.Lock(); delete(is.tokens, ch.Token); is.mu.Unlock() }()
	case "tls-alpn-01":
		crt, err := c.TLSALPN01ChallengeCert(ch.Token, host)
		if err != nil {
			return err
		}
		is.mu.Lock()
		is.alpn[host] = &crt
		is.mu.Unlock()
		defer func() { is.mu.Lock(); delete(is.alpn, host); is.mu.Unlock() }()
	case "dns-01":
		v, err := c.DNS01ChallengeRecord(ch.Token)
		if err != nil {
			return err
		}
		name := "_acme-challenge." + host
		cf := newCloudflare(s.CloudflareToken)
		cf.base = is.cfBase
		cleanup, err := cf.AddTXT(ctx, name, v)
		if err != nil {
			return err
		}
		defer cleanup()
		if err := is.dnsWait(ctx, name, v); err != nil {
			return err
		}
	}
	if _, err := c.Accept(ctx, ch); err != nil {
		return fmt.Errorf("accepting the challenge: %w", err)
	}
	if _, err := c.WaitAuthorization(ctx, z.URI); err != nil {
		return explain(err, want, s)
	}
	return nil
}

// explain adds a hint to a failed validation.
func explain(err error, typ string, s Settings) error {
	hint := ""
	switch typ {
	case "http-01":
		hint = fmt.Sprintf("Let's Encrypt must reach this server on port 80 at that name: point the name's DNS at your public IP and forward port 80 on your router to this server's port %d", s.HTTPPort)
	case "tls-alpn-01":
		hint = fmt.Sprintf("Let's Encrypt must reach this server on port 443 at that name: point the name's DNS at your public IP and forward port 443 on your router to this server's port %d", s.HTTPSPort)
	case "dns-01":
		hint = "check that the Cloudflare token can edit DNS for this zone"
	}
	return fmt.Errorf("validation failed: %v (%s)", err, hint)
}

// waitTXT polls public resolvers until the record is visible, so Let's
// Encrypt doesn't look before Cloudflare has published it.
func waitTXT(ctx context.Context, name, value string) error {
	res := &net.Resolver{PreferGo: true, Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, network, "1.1.1.1:53")
	}}
	deadline := time.Now().Add(3 * time.Minute)
	for time.Now().Before(deadline) {
		lctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		vals, _ := res.LookupTXT(lctx, name)
		cancel()
		if slices.Contains(vals, value) {
			time.Sleep(5 * time.Second)
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(5 * time.Second):
		}
	}
	return fmt.Errorf("the DNS record %s did not appear within 3 minutes", strings.TrimSuffix(name, "."))
}
