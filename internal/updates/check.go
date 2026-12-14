package updates

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// AppView is one app on the Updates page.
type AppView struct {
	Name        string    `json:"name"`
	Title       string    `json:"title,omitempty"`
	Icon        string    `json:"icon,omitempty"`
	State       string    `json:"state"`
	Images      []Image   `json:"images"`
	Available   bool      `json:"available"`         // a new version that hasn't failed before
	Skipped     bool      `json:"skipped,omitempty"` // the only new version failed its health check
	Checked     time.Time `json:"checked,omitempty"`
	Auto        bool      `json:"auto"`
	CanRollback bool      `json:"canRollback"`
	Busy        string    `json:"busy,omitempty"` // updating, rolling back
	Last        *Result   `json:"last,omitempty"`
}

// Overview is GET /api/updates.
type Overview struct {
	Settings  Settings  `json:"settings"`
	LastCheck time.Time `json:"lastCheck,omitempty"`
	NextAuto  time.Time `json:"nextAuto,omitempty"`
	// Cleanup is the last image cleanup; NextCleanup the next scheduled one.
	Cleanup     *Cleanup  `json:"cleanup,omitempty"`
	NextCleanup time.Time `json:"nextCleanup,omitempty"`
	Cleaning    bool      `json:"cleaning"`
	Checking    bool      `json:"checking"`
	Batch       bool      `json:"batch"`
	Apps        []AppView `json:"apps"`
}

// Overview lists every app with its last check result.
func (m *Module) Overview(ctx context.Context) (Overview, error) {
	list, err := m.Apps.List(ctx)
	if err != nil {
		return Overview{}, err
	}
	s := m.Settings()
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.load()
	o := Overview{Settings: s, LastCheck: st.LastCheck, Checking: m.checking, Batch: m.batch, Apps: []AppView{}}
	if c, err := parseSchedule(s.AutoSchedule); err == nil && c != nil {
		o.NextAuto = c.Next(m.now())
	}
	if c, err := parseSchedule(s.CleanupSchedule); err == nil && c != nil {
		o.NextCleanup = c.Next(m.now())
	}
	o.Cleanup, o.Cleaning = st.Cleanup, m.cleaning
	for _, a := range list {
		o.Apps = append(o.Apps, m.view(st, a, s))
	}
	return o, nil
}

// view builds an AppView; callers hold m.mu.
func (m *Module) view(st *state, a apps.Status, s Settings) AppView {
	v := AppView{Name: a.Name, Title: a.Title, Icon: a.Icon, State: a.State, Images: []Image{},
		Auto: s.AutoAll || slices.Contains(s.AutoApps, a.Name), Busy: m.busy[a.Name]}
	if as := st.Apps[a.Name]; as != nil {
		v.Images, v.Checked, v.Last = as.Images, as.Checked, as.Last
		v.CanRollback = len(as.Rollback) > 0
		v.Available, v.Skipped = summarize(as.Images)
	}
	if v.Images == nil {
		v.Images = []Image{}
	}
	return v
}

// summarize says whether any image has a usable update, and whether the
// only updates there are failed before.
func summarize(imgs []Image) (available, skipped bool) {
	for _, i := range imgs {
		switch i.Status {
		case "available":
			available = true
		case "skipped":
			skipped = true
		}
	}
	return available, skipped && !available
}

// CheckAll checks every app and returns the overview's apps.
func (m *Module) CheckAll(ctx context.Context) ([]AppView, error) {
	m.mu.Lock()
	if m.checking {
		m.mu.Unlock()
		return nil, errors.New("a check is already running")
	}
	m.checking = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.checking = false; m.mu.Unlock() }()

	list, err := m.Apps.List(ctx)
	if err != nil {
		return nil, err
	}
	digests := map[string]remote{} // the same image in several apps is asked once
	var res []AppView
	for _, a := range list {
		v, newly := m.check(ctx, a, digests)
		res = append(res, v)
		if newly {
			m.notify("info", a.Name, "An update is available for "+title(a.App)+".")
		}
	}
	m.mu.Lock()
	st := m.load()
	st.LastCheck = m.now()
	// Forget apps that were removed.
	known := map[string]bool{}
	for _, a := range list {
		known[a.Name] = true
	}
	for name := range st.Apps {
		if !known[name] {
			delete(st.Apps, name)
		}
	}
	_ = m.save()
	m.mu.Unlock()
	return res, nil
}

// CheckApp checks one app.
func (m *Module) CheckApp(ctx context.Context, name string) (AppView, error) {
	list, err := m.Apps.List(ctx)
	if err != nil {
		return AppView{}, err
	}
	for _, a := range list {
		if a.Name == name {
			v, _ := m.check(ctx, a, map[string]remote{})
			return v, nil
		}
	}
	return AppView{}, apps.ErrNotFound
}

type remote struct {
	digest  string
	err     error
	version *string // the registry image's version label, once looked up
}

// addVersions names the version running and, when there is a newer one, the
// version the registry has. The registry's label is looked up once per
// digest (the last check's answer is reused), because Docker Hub counts
// manifest downloads against its pull limit.
func (m *Module) addVersions(ctx context.Context, res *Image, id string, before []Image, cache map[string]remote) {
	if res.Local == "" {
		return
	}
	what := res.Image
	if id != "" {
		what = id
	}
	res.Version = m.localVersion(ctx, what)
	if res.Remote == "" || res.Remote == res.Local {
		if res.Version == "" {
			res.Version = short(res.Local)
		}
		return
	}
	for _, b := range before {
		if b.Image == res.Image && b.Remote == res.Remote && b.RemoteLabel != nil {
			res.RemoteLabel = b.RemoteLabel
		}
	}
	label := ""
	if res.RemoteLabel != nil {
		label = *res.RemoteLabel
	} else if r := cache[res.Image]; r.version != nil {
		label, res.RemoteLabel = *r.version, r.version
	} else if ref, err := ParseRef(res.Image); err == nil && m.Reg != nil {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		l, err := m.Reg.Version(cctx, ref, res.Remote)
		cancel()
		if err == nil { // a failed lookup is tried again at the next check
			label, res.RemoteLabel = l, &l
			r.version = &l
			cache[res.Image] = r
		}
	}
	res.Version, res.Latest = versionChange(res.Version, label, res.Local, res.Remote)
}

// versionChange names the two sides of an update: the version labels, with
// short digests added when a label is missing or the same on both sides.
func versionChange(from, to, local, remote string) (string, string) {
	if from != "" && to != "" && from != to {
		return from, to
	}
	from, to = withDigest(from, local), withDigest(to, remote)
	return from, to
}

func withDigest(label, digest string) string {
	if label == "" {
		return short(digest)
	}
	return label + " (" + short(digest) + ")"
}

// check compares each image of an app with its registry. newly is true when
// the app has an update it didn't have at the last check.
func (m *Module) check(ctx context.Context, a apps.Status, cache map[string]remote) (v AppView, newly bool) {
	m.mu.Lock()
	prev := m.load().Apps[a.Name]
	var bad []string
	var before []Image
	wasAvailable := false
	if prev != nil {
		bad = prev.Bad
		before = prev.Images
		wasAvailable, _ = summarize(prev.Images)
	}
	m.mu.Unlock()

	imgs := []Image{}
	images := a.App.Images()
	running := map[string]string{}
	for _, s := range m.runningIDs(ctx, a.Name, images) {
		running[s.Image] = s.ID
	}
	for _, img := range images {
		res := m.checkImage(ctx, img, running[img], bad, cache)
		m.addVersions(ctx, &res, running[img], before, cache)
		imgs = append(imgs, res)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.load()
	as := m.appState(st, a.Name)
	as.Images, as.Checked = imgs, m.now()
	_ = m.save()
	v = m.view(st, a, m.Settings())
	return v, v.Available && !wasAvailable
}

// checkImage compares one image with its registry. id is the image the
// app's container runs, which can be older than the tag (another app using
// the same image updated it); "" uses the tag.
func (m *Module) checkImage(ctx context.Context, img, id string, bad []string, cache map[string]remote) Image {
	res := Image{Image: img}
	ref, err := ParseRef(img)
	if err != nil {
		res.Status, res.Error = "error", err.Error()
		return res
	}
	if ref.Digest != "" {
		res.Status, res.Local = "pinned", ref.Digest
		return res
	}
	what := img
	if id != "" {
		what = id
	}
	local, err := m.localDigests(ctx, what)
	if err != nil {
		res.Status, res.Error = "missing", "not downloaded yet"
		return res
	}
	if id != "" {
		// With Docker's containerd image store the ID is the digest
		// pulled, and an image whose tag moved on keeps no RepoDigests.
		// (With the classic store it is the config digest, which never
		// equals a manifest digest, so this is harmless there.)
		local = append(local, id)
	}
	if len(local) > 0 {
		res.Local = local[0]
	}
	r, ok := cache[img]
	if !ok {
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		r.digest, r.err = m.Reg.Digest(cctx, ref)
		cancel()
		cache[img] = r
	}
	switch {
	case r.err != nil:
		res.Status, res.Error = "error", r.err.Error()
	case slices.Contains(local, r.digest):
		res.Status, res.Local, res.Remote = "current", r.digest, r.digest
	case slices.Contains(bad, r.digest):
		res.Status, res.Remote = "skipped", r.digest
	default:
		res.Status, res.Remote = "available", r.digest
	}
	return res
}

// localDigests returns the registry digests docker recorded when it pulled
// img. An image built or loaded locally has none.
func (m *Module) localDigests(ctx context.Context, img string) ([]string, error) {
	out, err := m.docker(ctx, "image", "inspect", "--format", "{{json .RepoDigests}}", "--", img)
	if err != nil {
		return nil, err
	}
	var repoDigests []string
	if err := json.Unmarshal([]byte(lastLine(out)), &repoDigests); err != nil {
		return nil, err
	}
	var res []string
	for _, rd := range repoDigests {
		if _, d, ok := strings.Cut(rd, "@"); ok && digestRe.MatchString(d) {
			res = append(res, d)
		}
	}
	return res, nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return s[i+1:]
	}
	return s
}

func title(a apps.App) string {
	if a.Title != "" {
		return a.Title
	}
	return a.Name
}
