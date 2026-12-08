package scripts

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/backups"
)

// Start runs the @boot scripts (once per server boot), then fires cron
// schedules every minute and @pool scripts whenever the pool gets mounted.
// It returns when ctx is done.
func (m *Module) Start(ctx context.Context) {
	m.boot()
	poolWas := m.PoolPath != "" && m.poolMounted()
	if poolWas && m.markPoolStart() {
		m.fire(AtPoolStart, "pool")
	}
	for {
		next := time.Now().Truncate(time.Minute).Add(time.Minute)
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Until(next)):
		}
		m.Tick(next)
		if m.PoolPath != "" {
			now := m.poolMounted()
			if now && !poolWas {
				m.markPoolStart()
				m.fire(AtPoolStart, "pool")
			}
			poolWas = now
		}
	}
}

// Tick starts every unpaused cron script that is due at t.
func (m *Module) Tick(t time.Time) []string {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil
	}
	var started []string
	for _, s := range st.Scripts {
		if s.Paused || s.Schedule == "" || s.Schedule == AtBoot || s.Schedule == AtPoolStart {
			continue
		}
		c, err := backups.ParseSchedule(s.Schedule)
		if err != nil || !c.Match(t) {
			continue
		}
		if _, err := m.RunNow(s.ID, "schedule"); err == nil {
			started = append(started, s.ID)
		}
	}
	return started
}

// fire starts every unpaused script with the given special schedule.
func (m *Module) fire(schedule, trigger string) []string {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return nil
	}
	var started []string
	for _, s := range st.Scripts {
		if !s.Paused && s.Schedule == schedule {
			if _, err := m.RunNow(s.ID, trigger); err == nil {
				started = append(started, s.ID)
			}
		}
	}
	return started
}

func (m *Module) bootID() string {
	f := m.BootIDFile
	if f == "" {
		f = "/proc/sys/kernel/random/boot_id"
	}
	b, _ := os.ReadFile(f)
	return strings.TrimSpace(string(b))
}

// boot runs @boot scripts unless they already ran in this boot (Procyon
// itself restarted, for example after an upgrade).
func (m *Module) boot() []string {
	id := m.bootID()
	m.mu.Lock()
	st, err := m.load()
	if err != nil || (id != "" && st.BootID == id) {
		m.mu.Unlock()
		return nil
	}
	st.BootID = id
	_ = m.save(st)
	m.mu.Unlock()
	return m.fire(AtBoot, "boot")
}

// markPoolStart records that the pool started in this boot. It returns
// false when that was already recorded, so restarting Procyon doesn't run
// the @pool scripts again.
func (m *Module) markPoolStart() bool {
	id := m.bootID()
	marker := filepath.Join(m.Dir, "scripts", "pool-boot")
	b, _ := os.ReadFile(marker)
	if id != "" && strings.TrimSpace(string(b)) == id {
		return false
	}
	_ = os.MkdirAll(filepath.Dir(marker), 0o700)
	_ = os.WriteFile(marker, []byte(id+"\n"), 0o600)
	return true
}

func (m *Module) poolMounted() bool {
	f := m.MountsFile
	if f == "" {
		f = "/proc/self/mounts"
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return false
	}
	for _, l := range strings.Split(string(b), "\n") {
		if fs := strings.Fields(l); len(fs) > 2 && unescapeMount(fs[1]) == m.PoolPath {
			return true
		}
	}
	return false
}

// unescapeMount decodes the octal escapes (\040 for a space) in mount paths.
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && s[i+1] >= '0' && s[i+1] <= '3' {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}
