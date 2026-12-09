package doctor

import (
	"bufio"
	"context"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

// ListenPorts reads the TCP ports in LISTEN state from /proc/net/tcp and
// /proc/net/tcp6 under procRoot ("/proc").
func ListenPorts(procRoot string) (map[int]bool, error) {
	res := map[int]bool{}
	var firstErr error
	read := 0
	for _, f := range []string{"tcp", "tcp6"} {
		b, err := os.ReadFile(procRoot + "/net/" + f)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		read++
		for _, port := range parseProcNet(string(b)) {
			res[port] = true
		}
	}
	if read == 0 {
		return nil, firstErr
	}
	return res, nil
}

// parseProcNet returns the local ports of LISTEN (state 0A) sockets.
func parseProcNet(s string) []int {
	var res []int
	for i, line := range strings.Split(s, "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 4 || f[3] != "0A" {
			continue
		}
		_, port, ok := strings.Cut(f[1], ":")
		if !ok {
			continue
		}
		if p, err := strconv.ParseUint(port, 16, 16); err == nil {
			res = append(res, int(p))
		}
	}
	return res
}

// Nameservers lists the nameserver lines of a resolv.conf.
func Nameservers(path string) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	var res []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fs := strings.Fields(sc.Text())
		if len(fs) >= 2 && fs[0] == "nameserver" {
			res = append(res, fs[1])
		}
	}
	return res
}

// Resolve looks a host name up with the system resolver.
func Resolve(ctx context.Context, host string) error {
	_, err := net.DefaultResolver.LookupHost(ctx, host)
	return err
}

var reachClient = &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Reach reports whether an HTTPS URL answers at all (any status code).
func Reach(ctx context.Context, url string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	resp, err := reachClient.Do(req)
	if err != nil {
		return err
	}
	resp.Body.Close()
	return nil
}

// TimeSyncedFromTimedatectl asks timedatectl whether the clock is synchronized. known is
// false where timedatectl is missing (no systemd).
func (m *Module) TimeSyncedFromTimedatectl(ctx context.Context) (synced, known bool) {
	if m.Exec == nil {
		return false, false
	}
	out, err := m.Exec(ctx, "timedatectl", "show", "--property=NTPSynchronized", "--value")
	if err != nil {
		return false, false
	}
	switch strings.TrimSpace(string(out)) {
	case "yes":
		return true, true
	case "no":
		return false, true
	}
	return false, false
}
