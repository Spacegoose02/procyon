package proxy

import (
	"bytes"
	"context"
	"crypto/tls"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

// TestPebble gets real certificates from Pebble, Let's Encrypt's test ACME
// server, over all three challenges. It runs only when Pebble is up:
//
//	pebble-challtestsrv -defaultIPv4 127.0.0.1 -dnsserver :8053 -http01 "" -https01 "" -tlsalpn01 "" -doh "" &
//	PEBBLE_VA_NOSLEEP=1 pebble -config pebble-config.json -dnsserver 127.0.0.1:8053 &
//	PROCYON_TEST_ACME=https://127.0.0.1:14000/dir PROCYON_TEST_CHALLTESTSRV=http://127.0.0.1:8055 go test ./internal/proxy -run Pebble
//
// Pebble's default config validates HTTP-01 on port 5002 and TLS-ALPN-01 on
// port 5001, so those are the proxy's ports here. See docs/PROXY.md.
func TestPebble(t *testing.T) {
	dir, chall := os.Getenv("PROCYON_TEST_ACME"), os.Getenv("PROCYON_TEST_CHALLTESTSRV")
	if dir == "" || chall == "" {
		t.Skip("set PROCYON_TEST_ACME and PROCYON_TEST_CHALLTESTSRV to run against Pebble")
	}
	m := newTest(t, fakeApps{})
	m.Wrap(http.NotFoundHandler())
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	m.Start(ctx)
	// Pebble's own HTTPS certificate comes from its test CA.
	m.iss.httpClient = &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{InsecureSkipVerify: true}}}

	// A fake Cloudflare that publishes the record on the challenge DNS server.
	cf := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == "GET":
			_, _ = io.WriteString(w, `{"success":true,"result":[{"id":"z"}]}`)
		case r.Method == "POST":
			var rec struct{ Name, Content string }
			_ = json.NewDecoder(r.Body).Decode(&rec)
			b, _ := json.Marshal(map[string]string{"host": rec.Name + ".", "value": rec.Content})
			res, err := http.Post(chall+"/set-txt", "application/json", bytes.NewReader(b))
			if err == nil {
				res.Body.Close()
			}
			_, _ = io.WriteString(w, `{"success":true,"result":{"id":"r"}}`)
		default:
			_, _ = io.WriteString(w, `{"success":true,"result":{}}`)
		}
	}))
	defer cf.Close()
	m.iss.cfBase = cf.URL
	m.iss.dnsWait = func(context.Context, string, string) error { return nil }

	for _, c := range []struct{ challenge, host string }{
		{ChallengeHTTP, "web-http.example.com"},
		{ChallengeTLS, "web-tls.example.com"},
		{ChallengeCloudflare, "web-dns.example.com"},
	} {
		t.Run(c.challenge, func(t *testing.T) {
			s := Settings{HTTPS: true, HTTPPort: 5002, HTTPSPort: 5001, Challenge: c.challenge, Directory: dir,
				Email: "admin@example.com", CloudflareToken: "tok"}
			if err := m.SetSettings(s); err != nil {
				t.Fatal(err)
			}
			if _, err := m.PutRoute("", Route{Hostname: c.host, URL: "http://127.0.0.1:1"}); err != nil {
				t.Fatal(err)
			}
			rctx, rcancel := context.WithTimeout(ctx, 2*time.Minute)
			defer rcancel()
			if err := m.Renew(rctx, c.host); err != nil {
				t.Fatal(err)
			}
			crt := m.certs.ACME(c.host)
			if crt == nil || crt.Leaf.DNSNames[0] != c.host || !strings.Contains(crt.Leaf.Issuer.CommonName, "Pebble") {
				t.Fatalf("certificate: %+v", crt)
			}
			// The HTTPS listener now serves it.
			got, err := m.getCertificate(&tls.ClientHelloInfo{ServerName: c.host})
			if err != nil || got.Leaf.SerialNumber.Cmp(crt.Leaf.SerialNumber) != 0 {
				t.Fatalf("served certificate: %v", err)
			}
		})
	}
}
