package storage

import (
	"context"
	"strconv"
	"strings"
	"time"
)

type cachedBreakdown struct {
	docker, app, pool int64
	key               string
	at                time.Time
}

// du returns the bytes used under path on its own filesystem, or -1.
func (m *Module) du(ctx context.Context, path string) int64 {
	if path == "" {
		return -1
	}
	out, _ := m.run(ctx, "", "du", "-sxb", path)
	f := strings.Fields(string(out))
	if len(f) == 0 {
		return -1
	}
	n, err := strconv.ParseInt(f[0], 10, 64)
	if err != nil {
		return -1
	}
	return n
}

// systemBreakdown measures Docker, app data and pool files on the system
// disk. du is slow on big trees, so results are kept for ten minutes and
// each measurement gets at most 20 seconds.
func (m *Module) systemBreakdown(ctx context.Context, appData string, inPool bool) (docker, app, pool int64) {
	key := appData + "|" + strconv.FormatBool(inPool)
	m.smu.Lock()
	defer m.smu.Unlock()
	if c := m.breakdown; c != nil && c.key == key && time.Since(c.at) < 10*time.Minute {
		return c.docker, c.app, c.pool
	}
	measure := func(p string) int64 {
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		return m.du(cctx, p)
	}
	dockerRoot := m.DockerRoot
	if dockerRoot == "" {
		dockerRoot = "/var/lib/docker"
	}
	docker, app, pool = measure(dockerRoot), measure(appData), int64(0)
	if inPool {
		pool = measure(m.systemPath())
	}
	m.breakdown = &cachedBreakdown{docker, app, pool, key, time.Now()}
	return docker, app, pool
}
