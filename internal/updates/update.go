package updates

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/backups"
)

// rollbackRepo holds the images kept for a rollback, tagged
// procyon-rollback:<app>.<n>. App names can't contain a dot, so one app's
// tags never match another's prefix.
const rollbackRepo = "procyon-rollback"

func parseSchedule(expr string) (*backups.Schedule, error) {
	if strings.TrimSpace(expr) == "" {
		return nil, nil
	}
	return backups.ParseSchedule(expr)
}

// claim marks an app busy; it fails if the app is busy already.
func (m *Module) claim(name, what string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if b := m.busy[name]; b != "" {
		return fmt.Errorf("%s is already %s", name, b)
	}
	m.busy[name] = what
	return nil
}

func (m *Module) release(name string) {
	m.mu.Lock()
	delete(m.busy, name)
	m.mu.Unlock()
}

// UpdateApp is the "update" action for apps.Manager.Updater: an update by
// hand, with the health check and automatic rollback.
func (m *Module) UpdateApp(ctx context.Context, name string) (string, error) {
	r, err := m.Update(ctx, name, "manual")
	out := r.Text
	if r.Output != "" {
		out += "\n\n" + r.Output
	}
	return out, err
}

// Update pulls new images for an app and recreates its containers. If the
// app was running, it then waits for the containers to be healthy; when they
// aren't, it puts the previous images back and recreates the containers
// again. The returned error is set when the app did not end up on a new
// version (failed or rolled back). GetProgress follows it while it runs.
// After a successful update, and so after the health check that could roll
// it back, it removes unused images when the settings ask for it; the images
// kept for a rollback by hand stay.
func (m *Module) Update(ctx context.Context, name, trigger string) (Result, error) {
	r, err := m.updateNamed(ctx, name, trigger)
	if r.Outcome == "updated" {
		m.cleanupAfterUpdate(ctx)
	}
	return r, err
}

// updateNamed is Update without the cleanup, for runs that update several apps.
func (m *Module) updateNamed(ctx context.Context, name, trigger string) (Result, error) {
	a, err := m.begin(name, trigger)
	if err != nil {
		return Result{}, err
	}
	defer m.release(name)
	return m.update(ctx, *a, trigger)
}

// Start begins an update in the background and returns once it has
// started; GetProgress follows it. It fails right away when the app is
// unknown or busy.
func (m *Module) Start(name, trigger string) error {
	a, err := m.begin(name, trigger)
	if err != nil {
		return err
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Minute)
		defer cancel()
		r, _ := m.update(ctx, *a, trigger)
		m.release(name)
		if r.Outcome == "updated" {
			m.cleanupAfterUpdate(ctx)
		}
	}()
	return nil
}

// begin claims the app for an update and starts its progress.
func (m *Module) begin(name, trigger string) (*apps.App, error) {
	a, err := m.Apps.Get(name)
	if err != nil {
		return nil, err
	}
	if err := m.claim(name, "updating"); err != nil {
		return nil, err
	}
	m.startProgress(name, trigger)
	return a, nil
}

// update does the work of Update; the caller has claimed the app.
func (m *Module) update(ctx context.Context, a apps.App, trigger string) (r Result, err error) {
	name := a.Name
	defer func() { m.finishProgress(r) }()
	m.step(name, "pull", "active", "Waiting for another update to finish")
	m.updateMu.Lock()
	defer m.updateMu.Unlock()

	r = Result{App: name, Time: m.now(), Trigger: trigger}
	var out strings.Builder
	fail := func(text string, err error) (Result, error) {
		r.Outcome, r.Text, r.Output = "failed", text, out.String()
		if err != nil {
			r.Text += ": " + err.Error()
		}
		m.record(r)
		m.notify("warn", name, "Updating "+title(a)+" failed. "+r.Text)
		return r, errors.New(r.Text)
	}

	m.step(name, "pull", "active", "Reading the app's state")
	running, err := m.isRunning(ctx, name)
	if err != nil {
		return fail("Could not read the app's state", err)
	}
	images := a.Images()
	// What the containers run now. Another app sharing an image may have
	// pulled the tag forward already, so the tag alone can't say.
	old := m.runningIDs(ctx, name, images)
	from := m.versions(ctx, old)
	m.setVersions(name, versionPairs(old, from, nil, nil))

	m.step(name, "pull", "active", "Downloading images")
	o, err := m.compose(ctx, name, "pull")
	out.WriteString(o)
	if err != nil {
		m.step(name, "pull", "failed", lastLine(o))
		return fail("Downloading the new images failed; the app was not changed", nil)
	}
	now := m.imageIDs(ctx, images)
	changed := []Saved{}
	for _, s := range old {
		if i := slices.IndexFunc(now, func(n Saved) bool { return n.Image == s.Image }); i >= 0 && now[i].ID != s.ID {
			changed = append(changed, s)
		}
	}
	m.setVersions(name, versionPairs(old, from, now, m.versions(ctx, now)))
	if len(changed) == 0 {
		m.step(name, "pull", "done", "Already the latest version")
		// Still make sure the containers run the images we have.
		if running {
			m.step(name, "recreate", "active", "Making sure the containers run the latest images")
			if o, err := m.compose(ctx, name, "up", "-d", "--remove-orphans"); err != nil {
				out.WriteString("\n" + o)
				m.step(name, "recreate", "failed", lastLine(o))
				return fail("Recreating the containers failed", nil)
			}
			m.step(name, "recreate", "done", "")
		}
		m.step(name, "health", "skipped", "Nothing changed")
		r.Outcome, r.Text, r.Output = "current", title(a)+" is already on the latest version.", out.String()
		m.markCurrent(name, images)
		m.record(r)
		return r, nil
	}
	m.step(name, "pull", "done", plural(len(changed), "new image", "new images"))
	m.keep(ctx, name, changed)

	if !running {
		m.step(name, "recreate", "active", "Recreating the stopped containers")
		o, err := m.compose(ctx, name, "up", "--no-start", "--remove-orphans")
		out.WriteString("\n" + o)
		if err != nil {
			m.step(name, "recreate", "failed", lastLine(o))
			return m.rollback(ctx, r, a, changed, false, "Recreating the stopped containers failed", &out)
		}
		m.step(name, "recreate", "done", "")
		m.step(name, "health", "skipped", "The app was stopped, so it stays stopped")
		r.Outcome, r.Text, r.Output = "updated", "Updated "+title(a)+". It stays stopped, as it was; start it to use the new version.", out.String()
		m.markCurrent(name, images)
		m.record(r)
		m.notify("info", name, r.Text)
		return r, nil
	}

	m.step(name, "recreate", "active", "Recreating the containers")
	o, err = m.compose(ctx, name, "up", "-d", "--remove-orphans")
	out.WriteString("\n" + o)
	if err != nil {
		m.step(name, "recreate", "failed", lastLine(o))
		return m.rollback(ctx, r, a, changed, true, "The new version did not start", &out)
	}
	m.step(name, "recreate", "done", "")
	m.step(name, "health", "active", "Waiting for the containers")
	wait := time.Duration(m.Settings().HealthSeconds) * time.Second
	if ok, why := m.waitHealthy(ctx, name, wait); !ok {
		m.step(name, "health", "failed", why)
		return m.rollback(ctx, r, a, changed, true, "The new version failed its health check ("+why+")", &out)
	}
	m.step(name, "health", "done", "Running and healthy")
	r.Outcome, r.Text, r.Output = "updated", "Updated "+title(a)+" and it is running and healthy.", out.String()
	m.markCurrent(name, images)
	m.record(r)
	m.notify("info", name, r.Text)
	return r, nil
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

// versions names the version of each image: the image's
// org.opencontainers.image.version label, or its short ID.
func (m *Module) versions(ctx context.Context, imgs []Saved) []string {
	res := make([]string, len(imgs))
	for i, s := range imgs {
		res[i] = short(s.ID)
		if v := m.localVersion(ctx, s.ID); v != "" {
			res[i] = v
		}
	}
	return res
}

// localVersion is the org.opencontainers.image.version label of a local
// image (a tag or an ID), or "".
func (m *Module) localVersion(ctx context.Context, img string) string {
	o, err := m.docker(ctx, "image", "inspect", "--format", `{{index .Config.Labels "org.opencontainers.image.version"}}`, "--", img)
	if err != nil {
		return ""
	}
	return cleanVersion(lastLine(o))
}

// versionPairs matches the versions before and after by image. When a
// version label didn't change but the image did (a rebuilt tag), the short
// IDs are added so the two differ.
func versionPairs(old []Saved, from []string, now []Saved, to []string) []Version {
	var res []Version
	for i, s := range old {
		v := Version{Image: s.Image, From: from[i], To: from[i]}
		if j := slices.IndexFunc(now, func(n Saved) bool { return n.Image == s.Image }); j >= 0 {
			v.To = to[j]
			if now[j].ID != s.ID && v.To == v.From && v.From != short(s.ID) {
				v.From += " (" + short(s.ID) + ")"
				v.To += " (" + short(now[j].ID) + ")"
			}
		}
		res = append(res, v)
	}
	return res
}

// Rollback puts back the images an app had before its last update.
func (m *Module) Rollback(ctx context.Context, name, trigger string) (Result, error) {
	a, err := m.Apps.Get(name)
	if err != nil {
		return Result{}, err
	}
	m.mu.Lock()
	var saved []Saved
	if as := m.load().Apps[name]; as != nil {
		saved = append(saved, as.Rollback...)
	}
	m.mu.Unlock()
	if len(saved) == 0 {
		return Result{}, fmt.Errorf("%s has no earlier version to go back to", name)
	}
	if err := m.claim(name, "rolling back"); err != nil {
		return Result{}, err
	}
	defer m.release(name)
	m.updateMu.Lock()
	defer m.updateMu.Unlock()
	running, _ := m.isRunning(ctx, name)
	var out strings.Builder
	r := Result{App: name, Time: m.now(), Trigger: trigger}
	r, err = m.rollback(ctx, r, *a, saved, running, "", &out)
	return r, err
}

// rollback retags the saved image IDs and recreates the containers. why is
// empty for a rollback by hand. The versions rolled back from are marked bad
// so automatic updates skip them.
func (m *Module) rollback(ctx context.Context, r Result, a apps.App, saved []Saved, start bool, why string, out *strings.Builder) (Result, error) {
	m.step(a.Name, "rollback", "active", "Putting the previous images back")
	m.markBad(ctx, a.Name, saved)
	var errs []string
	for _, s := range saved {
		if o, err := m.docker(ctx, "tag", "--", s.ID, s.Image); err != nil {
			errs = append(errs, fmt.Sprintf("restoring %s: %s", s.Image, o))
		}
	}
	args := []string{"up", "-d", "--remove-orphans"}
	if !start {
		args = []string{"up", "--no-start", "--remove-orphans"}
	}
	if len(errs) == 0 {
		m.detail(a.Name, "Recreating the containers")
		o, err := m.compose(ctx, a.Name, args...)
		out.WriteString("\n--- rollback ---\n" + o)
		if err != nil {
			errs = append(errs, "recreating the containers failed")
		}
	}
	healthy := true
	if len(errs) == 0 && start {
		m.detail(a.Name, "Checking the previous version is healthy")
		var reason string
		if healthy, reason = m.waitHealthy(ctx, a.Name, time.Duration(m.Settings().HealthSeconds)*time.Second); !healthy {
			out.WriteString("\nThe previous version is not healthy either: " + reason)
		}
	}
	r.Output = out.String()
	switch {
	case len(errs) > 0:
		m.step(a.Name, "rollback", "failed", strings.Join(errs, "; "))
		r.Outcome = "failed"
		r.Text = "Going back to the previous version of " + title(a) + " failed: " + strings.Join(errs, "; ")
		if why != "" {
			r.Text = why + ". " + r.Text
		}
		m.record(r)
		m.notify("err", a.Name, r.Text)
		return r, errors.New(r.Text)
	case why == "":
		r.Outcome = "rollback"
		r.Text = "Went back to the previous version of " + title(a) + "."
	default:
		r.Outcome = "rolled-back"
		r.Text = why + ". Procyon went back to the previous version; automatic updates skip this version."
	}
	if healthy {
		m.step(a.Name, "rollback", "done", "Back on the previous version")
	} else {
		m.step(a.Name, "rollback", "failed", "Back on the previous version, but it is not healthy either")
		r.Text += " The previous version is not healthy either; check the app's logs."
	}
	m.mu.Lock()
	as := m.appState(m.load(), a.Name)
	as.Rollback = nil
	for i := range as.Images {
		if slices.Contains(as.Bad, as.Images[i].Remote) && as.Images[i].Status == "available" {
			as.Images[i].Status = "skipped"
		}
	}
	_ = m.save()
	m.mu.Unlock()
	m.dropKept(ctx, a.Name)
	m.record(r)
	m.notify("warn", a.Name, r.Text)
	if why != "" {
		return r, errors.New(r.Text)
	}
	return r, nil
}

// isRunning reports whether any of the app's containers is running.
func (m *Module) isRunning(ctx context.Context, name string) (bool, error) {
	list, err := m.Apps.List(ctx)
	if err != nil {
		return false, err
	}
	for _, s := range list {
		if s.Name == name {
			return s.State == "running" || s.State == "partial" || s.State == "restarting", nil
		}
	}
	return false, apps.ErrNotFound
}

// runningIDs returns, for each image, the image ID the app's containers run.
// Images without a container fall back to the ID the tag points at.
func (m *Module) runningIDs(ctx context.Context, name string, images []string) []Saved {
	running := map[string]string{}
	if ids, err := m.docker(ctx, "ps", "-a", "-q", "--filter", "label="+apps.LabelApp+"="+name); err == nil && strings.TrimSpace(ids) != "" {
		args := append([]string{"inspect", "--type", "container", "--format", "{{.Config.Image}}|{{.Image}}"}, strings.Fields(ids)...)
		if out, err := m.docker(ctx, args...); err == nil {
			for _, line := range strings.Split(out, "\n") {
				if img, id, ok := strings.Cut(strings.TrimSpace(line), "|"); ok && digestRe.MatchString(id) {
					running[img] = id
				}
			}
		}
	}
	res := m.imageIDs(ctx, images)
	for i := range res {
		if id := running[res[i].Image]; id != "" {
			res[i].ID = id
		}
	}
	return res
}

// imageIDs returns the local image ID of each image. Images not on the
// server are left out.
func (m *Module) imageIDs(ctx context.Context, images []string) []Saved {
	var res []Saved
	for _, img := range images {
		if _, err := ParseRef(img); err != nil {
			continue
		}
		out, err := m.docker(ctx, "image", "inspect", "--format", "{{.Id}}", "--", img)
		if id := lastLine(out); err == nil && digestRe.MatchString(id) {
			res = append(res, Saved{Image: img, ID: id})
		}
	}
	return res
}

// keep tags the images being replaced so docker keeps them for a rollback,
// and drops the ones kept from an earlier update.
func (m *Module) keep(ctx context.Context, name string, saved []Saved) {
	m.dropKept(ctx, name)
	for i, s := range saved {
		_, _ = m.docker(ctx, "tag", "--", s.ID, rollbackRepo+":"+name+"."+strconv.Itoa(i))
	}
	m.mu.Lock()
	m.appState(m.load(), name).Rollback = saved
	_ = m.save()
	m.mu.Unlock()
}

// dropKept removes this app's rollback tags (the images stay if anything
// else uses them).
func (m *Module) dropKept(ctx context.Context, name string) {
	out, err := m.docker(ctx, "image", "ls", rollbackRepo, "--format", "{{.Tag}}")
	if err != nil {
		return
	}
	for _, tag := range strings.Fields(out) {
		if strings.HasPrefix(tag, name+".") {
			_, _ = m.docker(ctx, "image", "rm", rollbackRepo+":"+tag)
		}
	}
}

// markCurrent records that the app now runs the newest images.
func (m *Module) markCurrent(name string, images []string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	as := m.appState(m.load(), name)
	for i := range as.Images {
		if as.Images[i].Status == "available" || as.Images[i].Status == "skipped" {
			as.Images[i].Status, as.Images[i].Local = "current", as.Images[i].Remote
		}
	}
	as.Checked = m.now()
	_ = m.save()
}

// markBad remembers the digests of the images being rolled back from.
func (m *Module) markBad(ctx context.Context, name string, saved []Saved) {
	var bad []string
	for _, s := range saved {
		if d, err := m.localDigests(ctx, s.Image); err == nil {
			bad = append(bad, d...)
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	as := m.appState(m.load(), name)
	for _, d := range bad {
		if !slices.Contains(as.Bad, d) {
			as.Bad = append(as.Bad, d)
		}
	}
	if len(as.Bad) > 20 {
		as.Bad = as.Bad[len(as.Bad)-20:]
	}
	_ = m.save()
}

// container is one sample of a container's state.
type container struct {
	Name     string
	Status   string // running, exited, restarting, created, dead, ...
	Health   string // "", starting, healthy, unhealthy
	Restarts int
	Exit     int
}

// verdict judges one sample: failed with a reason, or settled (every
// container is up, healthy or finished cleanly).
func verdict(cs []container, base map[string]int) (failed bool, settled bool, why string) {
	if len(cs) == 0 {
		return true, false, "no containers are running"
	}
	settled = true
	for _, c := range cs {
		switch {
		case c.Health == "unhealthy":
			return true, false, c.Name + " is unhealthy"
		case c.Status == "restarting" || c.Restarts > base[c.Name]:
			return true, false, c.Name + " keeps restarting"
		case c.Status == "exited" || c.Status == "dead":
			if c.Exit != 0 {
				return true, false, fmt.Sprintf("%s stopped with exit code %d", c.Name, c.Exit)
			}
		case c.Status != "running" || c.Health == "starting":
			settled = false
		}
	}
	return false, settled, ""
}

// waitHealthy watches the app's containers for up to wait. They pass when,
// after a settle time, every container is running (and healthy, if it has a
// health check) or has finished with exit code 0, and none has restarted.
func (m *Module) waitHealthy(ctx context.Context, name string, wait time.Duration) (bool, string) {
	settle := min(30*time.Second, wait/2)
	start := m.now()
	var base map[string]int
	why := "it did not become healthy in time"
	for {
		cs, err := m.containers(ctx, name)
		if err != nil {
			why = err.Error()
		} else {
			if base == nil {
				base = map[string]int{}
				for _, c := range cs {
					base[c.Name] = c.Restarts
				}
			}
			failed, settled, reason := verdict(cs, base)
			if failed {
				return false, reason
			}
			if settled && m.now().Sub(start) >= settle {
				return true, ""
			}
			if !settled {
				why = fmt.Sprintf("it did not become healthy within %s", wait)
			}
			m.detail(name, healthText(cs, settled, m.now().Sub(start), settle, wait))
		}
		if m.now().Sub(start) >= wait {
			return false, why
		}
		if m.sleep(ctx, 2*time.Second) != nil {
			return false, "canceled"
		}
	}
}

// healthText says what the health check is waiting for, for the dialog.
func healthText(cs []container, settled bool, gone, settle, wait time.Duration) string {
	up := 0
	for _, c := range cs {
		if c.Status == "running" && c.Health != "starting" || c.Status == "exited" && c.Exit == 0 {
			up++
		}
	}
	secs := func(d time.Duration) int { return int(d.Round(time.Second) / time.Second) }
	if settled {
		what := fmt.Sprintf("All %d containers are up", len(cs))
		if len(cs) == 1 {
			what = "The container is up"
		}
		return fmt.Sprintf("%s; making sure it stays up for %s more", what, plural(max(1, secs(settle-gone)), "second", "seconds"))
	}
	return fmt.Sprintf("%d of %d containers are up (%d of %d seconds)", up, len(cs), secs(gone), secs(wait))
}

// containers samples the app's containers.
func (m *Module) containers(ctx context.Context, name string) ([]container, error) {
	ids, err := m.docker(ctx, "ps", "-a", "-q", "--filter", "label="+apps.LabelApp+"="+name)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ids) == "" {
		return nil, nil
	}
	args := append([]string{"inspect", "--type", "container", "--format",
		"{{.Name}}|{{.State.Status}}|{{if .State.Health}}{{.State.Health.Status}}{{end}}|{{.RestartCount}}|{{.State.ExitCode}}"},
		strings.Fields(ids)...)
	out, err := m.docker(ctx, args...)
	if err != nil {
		return nil, err
	}
	var res []container
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 5 {
			continue
		}
		rc, _ := strconv.Atoi(f[3])
		ex, _ := strconv.Atoi(f[4])
		res = append(res, container{Name: strings.TrimPrefix(f[0], "/"), Status: f[1], Health: f[2], Restarts: rc, Exit: ex})
	}
	return res, nil
}

// WaitHealthy watches an app's containers like the check after an update:
// after a settle time every container must be running (and healthy, if it
// has a health check) or have finished cleanly, with no restarts. App data
// tidy-up uses it after moving an app's folders.
func (m *Module) WaitHealthy(ctx context.Context, name string, wait time.Duration) (bool, string) {
	return m.waitHealthy(ctx, name, wait)
}
