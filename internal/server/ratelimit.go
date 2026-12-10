package server

import (
	"net"
	"net/http"
	"sync"
	"time"
)

// Login throttling: after loginFreeTries wrong passwords from one address,
// that address waits loginBaseWait before the next try, doubling with each
// further failure up to loginMaxWait. A correct login clears the count.
// Counting per address means a stranger on the network can't lock the owner
// out, and the 1-second delay alone no longer allows unlimited parallel
// guessing.
const (
	loginFreeTries = 5
	loginBaseWait  = 30 * time.Second
	loginMaxWait   = 15 * time.Minute
	loginForget    = time.Hour // failures older than this are forgotten
	loginMaxAddrs  = 10000     // memory bound for the table
)

type loginEntry struct {
	fails int
	until time.Time // blocked until
	last  time.Time
}

type loginLimiter struct {
	mu  sync.Mutex
	m   map[string]*loginEntry
	now func() time.Time
}

func newLoginLimiter() *loginLimiter {
	return &loginLimiter{m: map[string]*loginEntry{}, now: time.Now}
}

func (s *Server) limiter() *loginLimiter {
	s.loginOnce.Do(func() {
		if s.logins == nil {
			s.logins = newLoginLimiter()
		}
	})
	return s.logins
}

// blocked returns how long ip must still wait, or 0.
func (l *loginLimiter) blocked(ip string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()
	e := l.m[ip]
	if e == nil {
		return 0
	}
	if d := e.until.Sub(l.now()); d > 0 {
		return d
	}
	return 0
}

func (l *loginLimiter) fail(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	e := l.m[ip]
	if e == nil || now.Sub(e.last) > loginForget {
		if len(l.m) >= loginMaxAddrs {
			l.pruneLocked(now)
		}
		e = &loginEntry{}
		l.m[ip] = e
	}
	e.fails++
	e.last = now
	if over := e.fails - loginFreeTries; over >= 0 {
		wait := loginBaseWait
		for i := 0; i < over && wait < loginMaxWait; i++ {
			wait *= 2
		}
		e.until = now.Add(min(wait, loginMaxWait))
	}
}

func (l *loginLimiter) reset(ip string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.m, ip)
}

func (l *loginLimiter) pruneLocked(now time.Time) {
	for k, e := range l.m {
		if now.Sub(e.last) > loginForget && !now.Before(e.until) {
			delete(l.m, k)
		}
	}
	if len(l.m) >= loginMaxAddrs { // still full: start over rather than grow
		l.m = map[string]*loginEntry{}
	}
}

// clientIP is the TCP peer address, with IPv6 addresses cut to their /64
// (one host can use a whole /64). Procyon serves browsers directly (its own
// reverse proxy routes app hostnames only), so forwarding headers are not
// trusted.
func clientIP(r *http.Request) string {
	h, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		h = r.RemoteAddr
	}
	if ip := net.ParseIP(h); ip != nil && ip.To4() == nil {
		return ip.Mask(net.CIDRMask(64, 128)).String() + "/64"
	}
	return h
}
