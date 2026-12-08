package proxy

import (
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// certStore keeps certificates on disk and in memory.
//
//	<dir>/ca.crt, ca.key          the local certificate authority
//	<dir>/local/<name>.crt/.key   certificates signed by the local CA
//	<dir>/acme/<name>.crt/.key    certificates from Let's Encrypt
//	<dir>/account.key             the ACME account key
type certStore struct {
	dir string
	// ServerName and IPs go into the default local certificate, used for
	// requests by IP address or an unknown name.
	serverName func() string
	ips        func() []net.IP

	mu      sync.Mutex
	ca      *x509.Certificate
	caKey   crypto.Signer
	caPEM   []byte
	cache   map[string]*tls.Certificate // "local/name" or "acme/name"
	defSANs string
}

const (
	localValidity = 397 * 24 * time.Hour
	renewBefore   = 30 * 24 * time.Hour
)

func newCertStore(dir string, serverName func() string, ips func() []net.IP) *certStore {
	return &certStore{dir: dir, serverName: serverName, ips: ips, cache: map[string]*tls.Certificate{}}
}

func newKey() (*ecdsa.PrivateKey, error) { return ecdsa.GenerateKey(elliptic.P256(), rand.Reader) }

func keyPEM(k crypto.Signer) ([]byte, error) {
	der, err := x509.MarshalPKCS8PrivateKey(k)
	if err != nil {
		return nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), nil
}

func parseKeyPEM(b []byte) (crypto.Signer, error) {
	blk, _ := pem.Decode(b)
	if blk == nil {
		return nil, errors.New("no PEM key")
	}
	k, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	if err != nil {
		return nil, err
	}
	s, ok := k.(crypto.Signer)
	if !ok {
		return nil, errors.New("unsupported key type")
	}
	return s, nil
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func serial() *big.Int {
	n, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 127))
	return n
}

// loadCA loads or creates the local CA.
func (c *certStore) loadCA() error {
	if c.ca != nil {
		return nil
	}
	crtPath, keyPath := filepath.Join(c.dir, "ca.crt"), filepath.Join(c.dir, "ca.key")
	crtPEM, err1 := os.ReadFile(crtPath)
	kPEM, err2 := os.ReadFile(keyPath)
	if err1 == nil && err2 == nil {
		blk, _ := pem.Decode(crtPEM)
		if blk == nil {
			return errors.New("ca.crt is not PEM")
		}
		crt, err := x509.ParseCertificate(blk.Bytes)
		if err != nil {
			return err
		}
		k, err := parseKeyPEM(kPEM)
		if err != nil {
			return err
		}
		c.ca, c.caKey, c.caPEM = crt, k, crtPEM
		return nil
	}
	k, err := newKey()
	if err != nil {
		return err
	}
	name := "Procyon Local CA"
	if h := c.serverName(); h != "" {
		name += " (" + h + ")"
	}
	tpl := &x509.Certificate{
		SerialNumber:          serial(),
		Subject:               pkix.Name{CommonName: name, Organization: []string{"SGIU Procyon"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(20, 0, 0),
		KeyUsage:              x509.KeyUsageCertSign | x509.KeyUsageCRLSign,
		BasicConstraintsValid: true,
		IsCA:                  true,
		MaxPathLenZero:        true,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, k.Public(), k)
	if err != nil {
		return err
	}
	crt, _ := x509.ParseCertificate(der)
	crtPEM = pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kPEM, err = keyPEM(k)
	if err != nil {
		return err
	}
	if err := writeFile(keyPath, kPEM, 0o600); err != nil {
		return err
	}
	if err := writeFile(crtPath, crtPEM, 0o644); err != nil {
		return err
	}
	c.ca, c.caKey, c.caPEM = crt, k, crtPEM
	return nil
}

// CA returns the local CA certificate (PEM) and its SHA-256 fingerprint.
func (c *certStore) CA() ([]byte, string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err := c.loadCA(); err != nil {
		return nil, "", err
	}
	sum := sha256.Sum256(c.ca.Raw)
	fp := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(fp); i += 2 {
		parts = append(parts, fp[i:i+2])
	}
	return c.caPEM, strings.Join(parts, ":"), nil
}

func fileName(name string) string {
	if name == "" {
		return "_default"
	}
	return name
}

// fresh reports whether a certificate is good for more than renewBefore
// (or, for local ones, covers want).
func fresh(crt *tls.Certificate) bool {
	return crt != nil && crt.Leaf != nil && time.Until(crt.Leaf.NotAfter) > renewBefore
}

func loadPair(crtPath, keyPath string) (*tls.Certificate, error) {
	crt, err := tls.LoadX509KeyPair(crtPath, keyPath)
	if err != nil {
		return nil, err
	}
	return &crt, nil // Go 1.23+ fills Leaf
}

// Local returns a certificate signed by the local CA for host, creating or
// renewing it as needed. An empty host is the default certificate, which
// covers the server's name and IP addresses.
func (c *certStore) Local(host string) (*tls.Certificate, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := "local/" + fileName(host)
	var dns []string
	var ips []net.IP
	if host == "" {
		dns, ips = c.defaultNames()
	} else {
		dns = []string{host}
	}
	want := sanKey(dns, ips)
	if crt := c.cache[key]; fresh(crt) && (host != "" || want == c.defSANs) {
		return crt, nil
	}
	crtPath := filepath.Join(c.dir, "local", fileName(host)+".crt")
	keyPath := filepath.Join(c.dir, "local", fileName(host)+".key")
	if crt, err := loadPair(crtPath, keyPath); err == nil && fresh(crt) && sanKey(crt.Leaf.DNSNames, crt.Leaf.IPAddresses) == want {
		if err := crt.Leaf.CheckSignatureFrom(c.caOrNil()); err == nil {
			c.cache[key] = crt
			if host == "" {
				c.defSANs = want
			}
			return crt, nil
		}
	}
	if err := c.loadCA(); err != nil {
		return nil, err
	}
	k, err := newKey()
	if err != nil {
		return nil, err
	}
	cn := host
	if cn == "" && len(dns) > 0 {
		cn = dns[0]
	}
	tpl := &x509.Certificate{
		SerialNumber: serial(),
		Subject:      pkix.Name{CommonName: cn, Organization: []string{"SGIU Procyon"}},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(localValidity),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		DNSNames:     dns,
		IPAddresses:  ips,
	}
	der, err := x509.CreateCertificate(rand.Reader, tpl, c.ca, k.Public(), c.caKey)
	if err != nil {
		return nil, err
	}
	crtPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	kPEM, err := keyPEM(k)
	if err != nil {
		return nil, err
	}
	if err := writeFile(keyPath, kPEM, 0o600); err != nil {
		return nil, err
	}
	if err := writeFile(crtPath, crtPEM, 0o644); err != nil {
		return nil, err
	}
	crt, err := tls.X509KeyPair(crtPEM, kPEM)
	if err != nil {
		return nil, err
	}
	c.cache[key] = &crt
	if host == "" {
		c.defSANs = want
	}
	return &crt, nil
}

func (c *certStore) caOrNil() *x509.Certificate {
	if err := c.loadCA(); err != nil {
		return &x509.Certificate{}
	}
	return c.ca
}

func (c *certStore) defaultNames() ([]string, []net.IP) {
	dns := []string{"localhost"}
	if h := c.serverName(); h != "" {
		h = strings.ToLower(h)
		dns = append(dns, h)
		if !strings.Contains(h, ".") {
			dns = append(dns, h+".local")
		}
	}
	ips := []net.IP{net.IPv4(127, 0, 0, 1), net.IPv6loopback}
	ips = append(ips, c.ips()...)
	return dns, ips
}

func sanKey(dns []string, ips []net.IP) string {
	var b strings.Builder
	for _, d := range dns {
		b.WriteString(d + ",")
	}
	for _, ip := range ips {
		b.WriteString(ip.String() + ",")
	}
	return b.String()
}

// ACME returns the stored Let's Encrypt certificate for host, if any.
func (c *certStore) ACME(host string) *tls.Certificate {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := "acme/" + host
	if crt := c.cache[key]; crt != nil {
		return crt
	}
	crt, err := loadPair(filepath.Join(c.dir, "acme", host+".crt"), filepath.Join(c.dir, "acme", host+".key"))
	if err != nil {
		return nil
	}
	c.cache[key] = crt
	return crt
}

// PutACME stores a certificate chain (DER, leaf first) and its key.
func (c *certStore) PutACME(host string, chain [][]byte, k crypto.Signer) error {
	var crtPEM []byte
	for _, der := range chain {
		crtPEM = append(crtPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})...)
	}
	kPEM, err := keyPEM(k)
	if err != nil {
		return err
	}
	crt, err := tls.X509KeyPair(crtPEM, kPEM)
	if err != nil {
		return err
	}
	if err := writeFile(filepath.Join(c.dir, "acme", host+".key"), kPEM, 0o600); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(c.dir, "acme", host+".crt"), crtPEM, 0o644); err != nil {
		return err
	}
	c.mu.Lock()
	c.cache["acme/"+host] = &crt
	c.mu.Unlock()
	return nil
}

// AccountKey loads or creates the ACME account key.
func (c *certStore) AccountKey() (crypto.Signer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p := filepath.Join(c.dir, "account.key")
	if b, err := os.ReadFile(p); err == nil {
		return parseKeyPEM(b)
	}
	k, err := newKey()
	if err != nil {
		return nil, err
	}
	b, err := keyPEM(k)
	if err != nil {
		return nil, err
	}
	return k, writeFile(p, b, 0o600)
}

// CertInfo describes a certificate for the UI.
type CertInfo struct {
	Issuer   string    `json:"issuer"`
	NotAfter time.Time `json:"notAfter"`
}

func info(crt *tls.Certificate) *CertInfo {
	if crt == nil || crt.Leaf == nil {
		return nil
	}
	iss := crt.Leaf.Issuer.CommonName
	if len(crt.Leaf.Issuer.Organization) > 0 && !strings.HasPrefix(iss, "Procyon") {
		iss = crt.Leaf.Issuer.Organization[0] + " " + iss
	}
	return &CertInfo{Issuer: iss, NotAfter: crt.Leaf.NotAfter}
}

// hostIPs lists the server's LAN addresses: non-loopback unicast addresses
// of real interfaces, skipping Docker bridges and virtual links.
func hostIPs() []net.IP {
	ifs, err := net.Interfaces()
	if err != nil {
		return nil
	}
	var res []net.IP
	for _, ifc := range ifs {
		if ifc.Flags&net.FlagUp == 0 || ifc.Flags&net.FlagLoopback != 0 || virtualIf(ifc.Name) {
			continue
		}
		addrs, _ := ifc.Addrs()
		for _, a := range addrs {
			if ipn, ok := a.(*net.IPNet); ok && !ipn.IP.IsLinkLocalUnicast() && !ipn.IP.IsLoopback() {
				res = append(res, ipn.IP)
			}
		}
	}
	return res
}

func virtualIf(name string) bool {
	for _, p := range []string{"docker", "br-", "veth", "virbr", "vnet", "tap", "cni", "flannel", "pcy-"} {
		if strings.HasPrefix(name, p) {
			return true
		}
	}
	return false
}
