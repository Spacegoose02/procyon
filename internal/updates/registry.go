package updates

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"strings"
	"time"
)

// Ref is a parsed image reference such as ghcr.io/owner/app:1.2.
type Ref struct {
	Registry string // host[:port] the API is on, e.g. registry-1.docker.io
	Repo     string // e.g. library/nginx
	Tag      string // e.g. latest
	Digest   string // set when the reference pins a digest (repo@sha256:...)
}

var (
	repoPartRe = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)
	tagRe      = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,127}$`)
	digestRe   = regexp.MustCompile(`^sha256:[a-f0-9]{64}$`)
	hostRe     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]*(?::[0-9]{1,5})?$`)
)

// ParseRef parses an image reference the way Docker does: no registry means
// Docker Hub, one path part on Docker Hub means library/, no tag means latest.
func ParseRef(s string) (Ref, error) {
	var r Ref
	s = strings.TrimSpace(s)
	if s == "" {
		return r, errors.New("empty image")
	}
	if name, dg, ok := strings.Cut(s, "@"); ok {
		if !digestRe.MatchString(dg) {
			return r, fmt.Errorf("bad digest in %q", s)
		}
		r.Digest, s = dg, name
	}
	// A tag is after the last colon, if that colon is after the last slash
	// (otherwise it is a registry port).
	if i := strings.LastIndex(s, ":"); i > strings.LastIndex(s, "/") {
		r.Tag, s = s[i+1:], s[:i]
		if !tagRe.MatchString(r.Tag) {
			return r, fmt.Errorf("bad tag in image %q", s)
		}
	}
	parts := strings.Split(s, "/")
	if len(parts) > 1 && (strings.ContainsAny(parts[0], ".:") || parts[0] == "localhost") {
		r.Registry, parts = parts[0], parts[1:]
		if !hostRe.MatchString(r.Registry) {
			return r, fmt.Errorf("bad registry in image %q", s)
		}
	}
	for _, p := range parts {
		if !repoPartRe.MatchString(p) {
			return r, fmt.Errorf("bad repository name in image %q", s)
		}
	}
	if r.Registry == "" || r.Registry == "docker.io" || r.Registry == "index.docker.io" {
		r.Registry = "registry-1.docker.io"
		if len(parts) == 1 {
			parts = append([]string{"library"}, parts...)
		}
	}
	r.Repo = strings.Join(parts, "/")
	if r.Tag == "" && r.Digest == "" {
		r.Tag = "latest"
	}
	return r, nil
}

// Accept lists every manifest type, multi-arch indexes first, so the digest
// the registry returns is the same one `docker pull` records.
var acceptManifests = strings.Join([]string{
	"application/vnd.oci.image.index.v1+json",
	"application/vnd.docker.distribution.manifest.list.v2+json",
	"application/vnd.docker.distribution.manifest.v2+json",
	"application/vnd.oci.image.manifest.v1+json",
}, ", ")

// ErrAuth means the registry wants a sign-in: a private image.
var ErrAuth = errors.New("the registry requires a sign-in (private image)")

// Registry looks up the current digest of a tag with the Docker Registry
// HTTP API v2. It is anonymous: Procyon never sends registry credentials.
type Registry struct {
	Client *http.Client // nil uses a client with a 20 s timeout
}

const maxBody = 4 << 20 // manifests and token responses are small

func (g *Registry) client() *http.Client {
	if g.Client != nil {
		return g.Client
	}
	return &http.Client{Timeout: 20 * time.Second, CheckRedirect: httpsOnly}
}

// httpsOnly stops a registry from redirecting Procyon to plain http (an
// address on the local network, say). Registries redirect blobs to https CDNs.
func httpsOnly(req *http.Request, via []*http.Request) error {
	if req.URL.Scheme != "https" {
		return errors.New("registry redirected to a non-https address")
	}
	if len(via) >= 5 {
		return errors.New("too many redirects")
	}
	return nil
}

// Digest returns the registry's digest for r's tag.
func (g *Registry) Digest(ctx context.Context, r Ref) (string, error) {
	if r.Tag == "" {
		return "", errors.New("no tag to check")
	}
	u := "https://" + r.Registry + "/v2/" + r.Repo + "/manifests/" + r.Tag
	token := ""
	for attempt := 0; attempt < 2; attempt++ {
		for _, method := range []string{http.MethodHead, http.MethodGet} {
			req, err := http.NewRequestWithContext(ctx, method, u, nil)
			if err != nil {
				return "", err
			}
			req.Header.Set("Accept", acceptManifests)
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}
			resp, err := g.client().Do(req)
			if err != nil {
				return "", fmt.Errorf("contacting %s: %w", r.Registry, err)
			}
			body, _ := io.ReadAll(io.LimitReader(resp.Body, maxBody))
			resp.Body.Close()
			switch {
			case resp.StatusCode == http.StatusUnauthorized && token == "" && attempt == 0:
				token, err = g.token(ctx, r, resp.Header.Get("Www-Authenticate"))
				if err != nil {
					return "", err
				}
			case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
				return "", ErrAuth
			case resp.StatusCode == http.StatusNotFound:
				return "", fmt.Errorf("%s:%s was not found on %s", r.Repo, r.Tag, r.Registry)
			case resp.StatusCode/100 != 2:
				return "", fmt.Errorf("%s answered %s", r.Registry, resp.Status)
			default:
				if d := resp.Header.Get("Docker-Content-Digest"); digestRe.MatchString(d) {
					return d, nil
				}
				if method == http.MethodGet && len(body) > 0 {
					sum := sha256.Sum256(body)
					return "sha256:" + hex.EncodeToString(sum[:]), nil
				}
				continue // HEAD without a digest header: try GET
			}
			break // got a token: retry from HEAD
		}
	}
	return "", fmt.Errorf("%s did not return a digest", r.Registry)
}

// token gets an anonymous pull token from the realm named in a Bearer
// challenge. The realm must be https, so a registry can't point Procyon at a
// plain-http address on the local network.
func (g *Registry) token(ctx context.Context, r Ref, challenge string) (string, error) {
	scheme, params, _ := strings.Cut(challenge, " ")
	if !strings.EqualFold(scheme, "Bearer") {
		return "", ErrAuth
	}
	p := parseChallenge(params)
	realm, err := url.Parse(p["realm"])
	if err != nil || realm.Scheme != "https" || realm.Host == "" || realm.User != nil {
		return "", fmt.Errorf("%s sent an unusable sign-in address", r.Registry)
	}
	q := realm.Query()
	if p["service"] != "" {
		q.Set("service", p["service"])
	}
	q.Set("scope", "repository:"+r.Repo+":pull")
	realm.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm.String(), nil)
	if err != nil {
		return "", err
	}
	resp, err := g.client().Do(req)
	if err != nil {
		return "", fmt.Errorf("getting a token for %s: %w", r.Registry, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", ErrAuth
	}
	if resp.StatusCode/100 != 2 {
		return "", fmt.Errorf("token server for %s answered %s", r.Registry, resp.Status)
	}
	var t struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBody)).Decode(&t); err != nil {
		return "", fmt.Errorf("token server for %s: %v", r.Registry, err)
	}
	if t.Token == "" {
		t.Token = t.AccessToken
	}
	if t.Token == "" {
		return "", ErrAuth
	}
	return t.Token, nil
}

// parseChallenge reads key="value" pairs from a WWW-Authenticate header.
func parseChallenge(s string) map[string]string {
	res := map[string]string{}
	for s = strings.TrimSpace(s); s != ""; s = strings.TrimSpace(s) {
		k, rest, ok := strings.Cut(s, "=")
		if !ok {
			break
		}
		k = strings.ToLower(strings.TrimSpace(k))
		var v string
		if strings.HasPrefix(rest, `"`) {
			end := strings.Index(rest[1:], `"`)
			if end < 0 {
				break
			}
			v, rest = rest[1:1+end], rest[2+end:]
		} else {
			v, rest, _ = strings.Cut(rest, ",")
		}
		res[k] = v
		rest = strings.TrimSpace(rest)
		s = strings.TrimPrefix(rest, ",")
	}
	return res
}

// get fetches a registry path (manifests/... or blobs/...) with an anonymous
// pull token when the registry asks for one. token carries it between calls.
func (g *Registry) get(ctx context.Context, r Ref, path, accept string, token *string) ([]byte, error) {
	u := "https://" + r.Registry + "/v2/" + r.Repo + "/" + path
	for attempt := 0; attempt < 2; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
		if err != nil {
			return nil, err
		}
		if accept != "" {
			req.Header.Set("Accept", accept)
		}
		if *token != "" {
			req.Header.Set("Authorization", "Bearer "+*token)
		}
		resp, err := g.client().Do(req)
		if err != nil {
			return nil, fmt.Errorf("contacting %s: %w", r.Registry, err)
		}
		body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
		resp.Body.Close()
		switch {
		case resp.StatusCode == http.StatusUnauthorized && *token == "" && attempt == 0:
			if *token, err = g.token(ctx, r, resp.Header.Get("Www-Authenticate")); err != nil {
				return nil, err
			}
			continue
		case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
			return nil, ErrAuth
		case resp.StatusCode/100 != 2:
			return nil, fmt.Errorf("%s answered %s", r.Registry, resp.Status)
		case err != nil:
			return nil, err
		}
		return body, nil
	}
	return nil, ErrAuth
}

// Version reads the org.opencontainers.image.version label of the image the
// registry has under digest, picking this server's platform from a
// multi-platform index. "" means the image has no such label.
func (g *Registry) Version(ctx context.Context, r Ref, digest string) (string, error) {
	if !digestRe.MatchString(digest) {
		return "", errors.New("not a digest")
	}
	token := ""
	var man struct {
		Manifests []struct {
			Digest   string `json:"digest"`
			Platform struct {
				OS           string `json:"os"`
				Architecture string `json:"architecture"`
			} `json:"platform"`
		} `json:"manifests"`
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
	}
	body, err := g.get(ctx, r, "manifests/"+digest, acceptManifests, &token)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(body, &man); err != nil {
		return "", fmt.Errorf("reading the manifest: %v", err)
	}
	if len(man.Manifests) > 0 {
		pick := ""
		for _, m := range man.Manifests {
			if m.Platform.OS == "linux" && m.Platform.Architecture == runtime.GOARCH {
				pick = m.Digest
				break
			}
		}
		if !digestRe.MatchString(pick) {
			return "", fmt.Errorf("no %s image under that tag", runtime.GOARCH)
		}
		if body, err = g.get(ctx, r, "manifests/"+pick, acceptManifests, &token); err != nil {
			return "", err
		}
		if err := json.Unmarshal(body, &man); err != nil {
			return "", fmt.Errorf("reading the manifest: %v", err)
		}
	}
	if !digestRe.MatchString(man.Config.Digest) {
		return "", errors.New("the manifest names no image config")
	}
	if body, err = g.get(ctx, r, "blobs/"+man.Config.Digest, "", &token); err != nil {
		return "", err
	}
	var cfg struct {
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"config"`
	}
	if err := json.Unmarshal(body, &cfg); err != nil {
		return "", fmt.Errorf("reading the image config: %v", err)
	}
	return cleanVersion(cfg.Config.Labels["org.opencontainers.image.version"]), nil
}

// cleanVersion keeps a version label short and plain, or drops it.
func cleanVersion(v string) string {
	v = strings.TrimSpace(v)
	if v == "<no value>" || len(v) > 64 || strings.ContainsAny(v, "{}[]\"\n\r") {
		return ""
	}
	return v
}
