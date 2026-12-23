package ups

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Docker doesn't start an "unless-stopped" container at boot when it was
// stopped with docker stop, which is how the shutdown stops them. So the
// shutdown saves which containers it stopped, and Resume starts them again.

// stoppedFile is <data>/ups/stopped.json.
type stoppedFile struct {
	Containers []string `json:"containers"` // IDs that ran and have a restart policy
	// Done is when they had all stopped; zero if power was lost before that.
	Done time.Time `json:"done,omitzero"`
}

// How long Resume waits for Docker. Variables so tests can shorten them.
var (
	resumeRetry   = 5 * time.Second
	resumeTimeout = 5 * time.Minute
)

func (m *Module) stoppedPath() string { return filepath.Join(m.Dir, "stopped.json") }

// container is what Resume needs to know about one container.
type container struct {
	id       string
	running  bool
	finished time.Time
	policy   string
}

const inspectFormat = "{{.Id}}|{{.State.Running}}|{{.State.FinishedAt}}|{{.HostConfig.RestartPolicy.Name}}"

// inspect looks containers up. Ones that no longer exist are left out.
func (m *Module) inspect(ctx context.Context, ids []string) []container {
	// docker inspect fails when one is missing, but still prints the others.
	out, _ := m.Run(ctx, "docker", append([]string{"inspect", "--type", "container", "-f", inspectFormat}, ids...)...)
	var res []container
	for _, l := range lines(string(out)) {
		f := strings.Split(l, "|")
		if len(f) != 4 {
			continue
		}
		t, _ := time.Parse(time.RFC3339Nano, f[2])
		res = append(res, container{f[0], f[1] == "true", t, f[3]})
	}
	return res
}

func (m *Module) saveStopped(s stoppedFile) {
	b, _ := json.Marshal(s)
	err := os.MkdirAll(m.Dir, 0o700)
	if err == nil {
		tmp := m.stoppedPath() + ".tmp"
		if err = os.WriteFile(tmp, b, 0o600); err == nil {
			err = os.Rename(tmp, m.stoppedPath())
		}
	}
	if err != nil {
		m.notify("warn", "Power: couldn't save which apps were running, so some may stay off after the next start: "+err.Error())
	}
}

// stopContainers stops every running container and remembers the ones to
// start again. A container that is already stopped is never remembered, so
// apps the user stopped stay stopped.
func (m *Module) stopContainers(ctx context.Context, timeout int) {
	out, err := m.Run(ctx, "docker", "ps", "-q", "--no-trunc")
	if err != nil {
		return
	}
	ids := strings.Fields(string(out))
	if len(ids) == 0 {
		return // a list from the last shutdown stays as it is
	}
	m.stopMu.Lock()
	defer m.stopMu.Unlock()
	// Still on battery after the last boot, the server can go down again
	// before Resume got to the apps of the last shutdown. Keep those.
	var s stoppedFile
	if b, err := os.ReadFile(m.stoppedPath()); err == nil {
		_ = json.Unmarshal(b, &s)
		s.Done = time.Time{}
	}
	for _, c := range m.inspect(ctx, ids) {
		if c.policy != "" && c.policy != "no" && !slices.Contains(s.Containers, c.id) { // without a policy it wouldn't start at boot anyway
			s.Containers = append(s.Containers, c.id)
		}
	}
	if len(s.Containers) > 0 {
		m.saveStopped(s) // before stopping, in case the battery gives out
	}
	sctx, cancel := context.WithTimeout(ctx, time.Duration(timeout+60)*time.Second)
	defer cancel()
	if _, err := m.Run(sctx, "docker", append([]string{"stop", "-t", fmt.Sprint(timeout)}, ids...)...); err != nil {
		m.notify("warn", "Power: some containers didn't stop cleanly: "+err.Error())
	}
	if len(s.Containers) > 0 {
		s.Done = m.Now()
		m.saveStopped(s)
	}
}

// Resume starts the containers that the last UPS shutdown stopped. Ones
// that were started and stopped again since then are left alone. Run it once
// when Procyon starts.
func (m *Module) Resume(ctx context.Context) {
	b, err := os.ReadFile(m.stoppedPath())
	if err != nil {
		return
	}
	var s stoppedFile
	if json.Unmarshal(b, &s) != nil || len(s.Containers) == 0 {
		_ = os.Remove(m.stoppedPath())
		return
	}
	ctx, cancel := context.WithTimeout(ctx, resumeTimeout)
	defer cancel()
	for {
		if _, err = m.Run(ctx, "docker", "version", "--format", "{{.Server.Version}}"); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			// The file stays, so the next start of Procyon tries again.
			m.notify("err", "Power: Docker isn't running, so the apps stopped by the UPS shutdown weren't started again")
			return
		case <-time.After(resumeRetry):
		}
	}
	m.stopMu.Lock()
	defer m.stopMu.Unlock()
	m.mu.Lock()
	down := m.shutdown != nil
	m.mu.Unlock()
	if down {
		return // going down again; the next start brings them back
	}
	var ids []string
	for _, c := range m.inspect(ctx, s.Containers) {
		if !c.running && (s.Done.IsZero() || !c.finished.After(s.Done)) {
			ids = append(ids, c.id)
		}
	}
	_ = os.Remove(m.stoppedPath())
	if len(ids) == 0 {
		return
	}
	if out, err := m.Run(ctx, "docker", append([]string{"start"}, ids...)...); err != nil {
		m.notify("err", "Power: some apps didn't start again after the UPS shutdown: "+firstLine(string(out), err))
		return
	}
	m.notify("info", fmt.Sprintf("Power: started %d container(s) again after the UPS shutdown", len(ids)))
}

// firstLine is the first error line of a command's output, or the error.
func firstLine(out string, err error) string {
	for _, l := range lines(out) {
		if strings.Contains(strings.ToLower(l), "error") {
			return l
		}
	}
	return err.Error()
}
