// Package proxy is Procyon's built-in reverse proxy. It gives apps their own
// hostnames (jellyfin.example.com, jellyfin.lan), gets certificates for them
// automatically (Let's Encrypt over HTTP, TLS or DNS validation, or a local
// certificate authority for LAN-only names) and serves Procyon itself over
// HTTPS.
//
// The proxy runs inside the Procyon process: the port 80 listener Procyon
// already has routes requests by Host, and the module adds a port 443
// listener when HTTPS is on. There is no separate proxy container.
package proxy

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Certificate modes for a hostname.
const (
	TLSAuto  = ""      // Let's Encrypt for public names, local CA for LAN names
	TLSACME  = "acme"  // Let's Encrypt (or the configured ACME directory)
	TLSLocal = "local" // Procyon's own local certificate authority
	TLSOff   = "off"   // plain HTTP only
)

// ACME challenge types.
const (
	ChallengeHTTP       = "http"       // HTTP-01: port 80 must be reachable from the internet
	ChallengeTLS        = "tls"        // TLS-ALPN-01: port 443 must be reachable from the internet
	ChallengeCloudflare = "cloudflare" // DNS-01 through the Cloudflare API: nothing needs to be reachable
)

// LetsEncrypt and LetsEncryptStaging are the ACME directories.
const (
	LetsEncrypt        = "https://acme-v02.api.letsencrypt.org/directory"
	LetsEncryptStaging = "https://acme-staging-v02.api.letsencrypt.org/directory"
)

// Settings are saved to <data>/proxy/settings.json.
type Settings struct {
	// HTTPS turns on the HTTPS listener and certificates.
	HTTPS bool `json:"https"`
	// HTTPPort is where plain HTTP and the ACME HTTP challenge are served.
	// When Procyon itself listens on another port (8080 because something
	// else had port 80 at install time), the proxy opens this port too once
	// it is free.
	HTTPPort  int `json:"httpPort"`
	HTTPSPort int `json:"httpsPort"`
	// RedirectHTTP sends plain HTTP requests for hostnames that have a
	// certificate to HTTPS.
	RedirectHTTP bool `json:"redirectHttp"`
	// Hostname is Procyon's own name, e.g. procyon.example.com.
	Hostname string `json:"hostname,omitempty"`
	// HostnameTLS is the certificate mode for Hostname.
	HostnameTLS string `json:"hostnameTls,omitempty"`

	Email     string `json:"email,omitempty"`
	Challenge string `json:"challenge,omitempty"`
	// Staging uses Let's Encrypt's test directory (untrusted certificates,
	// generous rate limits).
	Staging bool `json:"staging,omitempty"`
	// Directory overrides the ACME directory URL (for other CAs and tests).
	Directory       string `json:"directory,omitempty"`
	CloudflareToken string `json:"cloudflareToken,omitempty"`
}

// Route sends one hostname to an app or a URL.
type Route struct {
	Hostname string `json:"hostname"`
	// App and Port point at a Procyon app. Port is the app's published host
	// port, or a container port for apps that publish none.
	App  string `json:"app,omitempty"`
	Port int    `json:"port,omitempty"`
	// URL points anywhere else, e.g. http://192.168.1.20:8123.
	URL string `json:"url,omitempty"`
	TLS string `json:"tls,omitempty"`
	// UpstreamTLS is for apps that only serve HTTPS themselves (their
	// certificate is not checked).
	UpstreamTLS bool `json:"upstreamTls,omitempty"`
}

var (
	labelRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	appRe   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
)

// lanSuffixes are names no public CA will sign.
var lanSuffixes = []string{".local", ".lan", ".home", ".internal", ".home.arpa", ".localdomain", ".test", ".localhost", ".intranet", ".corp", ".private"}

// ValidHostname checks a DNS name (lowercase, no port, no wildcard).
func ValidHostname(h string) error {
	if h == "" || len(h) > 253 {
		return fmt.Errorf("hostname %q is not valid", h)
	}
	if net.ParseIP(h) != nil {
		return fmt.Errorf("%q is an IP address; use a hostname (Procyon already serves HTTPS on its IP addresses)", h)
	}
	for _, l := range strings.Split(h, ".") {
		if !labelRe.MatchString(l) {
			return fmt.Errorf("hostname %q is not valid: use letters, numbers and hyphens, like jellyfin.example.com", h)
		}
	}
	return nil
}

// IsLAN reports whether a public CA can't issue for h: single-label names
// and private suffixes like .lan or .local.
func IsLAN(h string) bool {
	if !strings.Contains(h, ".") {
		return true
	}
	for _, s := range lanSuffixes {
		if strings.HasSuffix(h, s) {
			return true
		}
	}
	return false
}

// EffectiveTLS resolves TLSAuto for a hostname.
func EffectiveTLS(mode, host string) string {
	if mode != TLSAuto {
		return mode
	}
	if IsLAN(host) {
		return TLSLocal
	}
	return TLSACME
}

func validTLS(mode string) bool {
	switch mode {
	case TLSAuto, TLSACME, TLSLocal, TLSOff:
		return true
	}
	return false
}

func normHost(h string) string { return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(h)), ".") }

// Normalize trims and lowercases a route.
func (r *Route) Normalize() {
	r.Hostname = normHost(r.Hostname)
	r.App = strings.ToLower(strings.TrimSpace(r.App))
	r.URL = strings.TrimSpace(r.URL)
	r.TLS = strings.TrimSpace(r.TLS)
}

// Validate checks a route.
func (r *Route) Validate() error {
	var errs []string
	if err := ValidHostname(r.Hostname); err != nil {
		errs = append(errs, err.Error())
	}
	switch {
	case r.App != "" && r.URL != "":
		errs = append(errs, "set an app or a URL, not both")
	case r.App != "":
		if !appRe.MatchString(r.App) {
			errs = append(errs, fmt.Sprintf("app %q is not valid", r.App))
		}
		if r.Port < 1 || r.Port > 65535 {
			errs = append(errs, "port must be between 1 and 65535")
		}
	case r.URL != "":
		u, err := url.Parse(r.URL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
			errs = append(errs, fmt.Sprintf("URL %q must look like http://192.168.1.20:8123", r.URL))
		}
		r.Port = 0
	default:
		errs = append(errs, "choose an app or enter a URL")
	}
	if !validTLS(r.TLS) {
		errs = append(errs, fmt.Sprintf("certificate mode %q is not valid (auto, acme, local or off)", r.TLS))
	} else if r.Hostname != "" && r.TLS == TLSACME && IsLAN(r.Hostname) {
		errs = append(errs, fmt.Sprintf("Let's Encrypt can't issue for %s (not a public domain); use the local certificate", r.Hostname))
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// Normalize fills defaults and trims fields.
func (s *Settings) Normalize() {
	if s.HTTPPort == 0 {
		s.HTTPPort = 80
	}
	if s.HTTPSPort == 0 {
		s.HTTPSPort = 443
	}
	if s.Challenge == "" {
		s.Challenge = ChallengeHTTP
	}
	s.Hostname = normHost(s.Hostname)
	s.Email = strings.TrimSpace(s.Email)
	s.Directory = strings.TrimSpace(s.Directory)
	s.CloudflareToken = strings.TrimSpace(s.CloudflareToken)
}

var emailRe = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

// Validate checks the settings.
func (s *Settings) Validate() error {
	var errs []string
	for _, p := range []int{s.HTTPPort, s.HTTPSPort} {
		if p < 1 || p > 65535 {
			errs = append(errs, fmt.Sprintf("port %d is not valid", p))
		}
	}
	if s.HTTPPort == s.HTTPSPort {
		errs = append(errs, "the HTTP and HTTPS ports must differ")
	}
	if s.Hostname != "" {
		if err := ValidHostname(s.Hostname); err != nil {
			errs = append(errs, err.Error())
		}
	}
	if !validTLS(s.HostnameTLS) {
		errs = append(errs, fmt.Sprintf("certificate mode %q is not valid", s.HostnameTLS))
	} else if s.Hostname != "" && s.HostnameTLS == TLSACME && IsLAN(s.Hostname) {
		errs = append(errs, fmt.Sprintf("Let's Encrypt can't issue for %s (not a public domain)", s.Hostname))
	}
	if s.Email != "" && !emailRe.MatchString(s.Email) {
		errs = append(errs, fmt.Sprintf("email %q is not valid", s.Email))
	}
	switch s.Challenge {
	case ChallengeHTTP, ChallengeTLS:
	case ChallengeCloudflare:
		if s.CloudflareToken == "" {
			errs = append(errs, "the Cloudflare DNS challenge needs an API token")
		}
	default:
		errs = append(errs, fmt.Sprintf("challenge %q is not valid (http, tls or cloudflare)", s.Challenge))
	}
	if s.Directory != "" {
		if u, err := url.Parse(s.Directory); err != nil || u.Scheme != "https" || u.Host == "" {
			errs = append(errs, "the ACME directory must be an https URL")
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// DirectoryURL is the ACME directory to use.
func (s *Settings) DirectoryURL() string {
	switch {
	case s.Directory != "":
		return s.Directory
	case s.Staging:
		return LetsEncryptStaging
	}
	return LetsEncrypt
}
