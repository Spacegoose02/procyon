package proxy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// cloudflare creates the TXT records for the ACME DNS challenge. The token
// needs Zone → DNS → Edit permission on the domain's zone.
type cloudflare struct {
	token string
	base  string // API base URL, overridden in tests
	http  *http.Client
}

const cloudflareAPI = "https://api.cloudflare.com/client/v4"

func newCloudflare(token string) *cloudflare {
	return &cloudflare{token: token, base: cloudflareAPI, http: &http.Client{Timeout: 30 * time.Second}}
}

type cfResponse struct {
	Success bool `json:"success"`
	Errors  []struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"errors"`
	Result json.RawMessage `json:"result"`
}

func (c *cloudflare) do(ctx context.Context, method, path string, body any, out any) error {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cloudflare: %w", err)
	}
	defer res.Body.Close()
	var r cfResponse
	if err := json.NewDecoder(res.Body).Decode(&r); err != nil {
		return fmt.Errorf("cloudflare: HTTP %d", res.StatusCode)
	}
	if !r.Success {
		var msgs []string
		for _, e := range r.Errors {
			msgs = append(msgs, e.Message)
		}
		if len(msgs) == 0 {
			msgs = append(msgs, fmt.Sprintf("HTTP %d", res.StatusCode))
		}
		return fmt.Errorf("cloudflare: %s", strings.Join(msgs, "; "))
	}
	if out != nil {
		return json.Unmarshal(r.Result, out)
	}
	return nil
}

// zone finds the zone that holds host, trying host and then each parent.
func (c *cloudflare) zone(ctx context.Context, host string) (string, error) {
	labels := strings.Split(host, ".")
	for i := 0; i < len(labels)-1; i++ {
		name := strings.Join(labels[i:], ".")
		var zs []struct {
			ID string `json:"id"`
		}
		if err := c.do(ctx, "GET", "/zones?name="+url.QueryEscape(name), nil, &zs); err != nil {
			return "", err
		}
		if len(zs) > 0 {
			return zs[0].ID, nil
		}
	}
	return "", fmt.Errorf("cloudflare: no zone for %s in this account (check the token's zone permissions)", host)
}

// AddTXT creates a TXT record and returns a function that deletes it.
func (c *cloudflare) AddTXT(ctx context.Context, name, value string) (func(), error) {
	zone, err := c.zone(ctx, strings.TrimPrefix(name, "_acme-challenge."))
	if err != nil {
		return nil, err
	}
	var rec struct {
		ID string `json:"id"`
	}
	body := map[string]any{"type": "TXT", "name": name, "content": value, "ttl": 60}
	if err := c.do(ctx, "POST", "/zones/"+zone+"/dns_records", body, &rec); err != nil {
		return nil, err
	}
	if rec.ID == "" {
		return nil, errors.New("cloudflare: no record id returned")
	}
	return func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		_ = c.do(ctx, "DELETE", "/zones/"+zone+"/dns_records/"+rec.ID, nil, nil)
	}, nil
}
