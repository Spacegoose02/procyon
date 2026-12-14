package updates

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"
)

// DefaultCleanupSchedule removes unused images every Sunday at 03:30.
const DefaultCleanupSchedule = "30 3 * * 0"

// Cleanup is the outcome of one run of the image cleanup.
type Cleanup struct {
	Time    time.Time `json:"time"`
	Trigger string    `json:"trigger"` // schedule, update, manual, assistant
	// Removed are the images removed (names, or short IDs for untagged
	// ones), at most maxCleanupNames of them; Count is the full number.
	Removed []string `json:"removed,omitempty"`
	Count   int      `json:"count"`
	// Freed is the disk space Docker's disk gained, in bytes; -1 when it
	// couldn't be measured.
	Freed int64 `json:"freed"`
	// Kept is how many unused images were kept for a rollback.
	Kept int `json:"kept,omitempty"`
	// Failed are images Docker refused to remove (a container was created
	// with them in the meantime, or another image builds on them).
	Failed []string `json:"failed,omitempty"`
	Error  string   `json:"error,omitempty"`
	Text   string   `json:"text"`
}

const maxCleanupNames = 50

// errCleaning is returned when a cleanup is already running.
var errCleaning = errors.New("an image cleanup is already running")

// localImage is one image on the server with every name it has.
type localImage struct {
	ID    string
	Names []string // repo:tag; empty for an untagged image
}

// Cleanup removes every image that no container uses, like
// docker image prune -a, except the images kept for a rollback. It never
// touches volumes, containers or app files. It waits for a running update
// to finish, so it never removes an image an update is about to use.
func (m *Module) Cleanup(ctx context.Context, trigger string) (Cleanup, error) {
	m.mu.Lock()
	if m.cleaning {
		m.mu.Unlock()
		return Cleanup{}, errCleaning
	}
	m.cleaning = true
	m.mu.Unlock()
	defer func() { m.mu.Lock(); m.cleaning = false; m.mu.Unlock() }()
	m.updateMu.Lock()
	defer m.updateMu.Unlock()

	c := Cleanup{Time: m.now(), Trigger: trigger, Freed: -1}
	fail := func(err error) (Cleanup, error) {
		c.Error = err.Error()
		c.Text = "Removing unused images failed: " + c.Error
		m.recordCleanup(c)
		m.notify("warn", "images", c.Text)
		return c, errors.New(c.Text)
	}
	used, err := m.usedImages(ctx)
	if err != nil {
		return fail(fmt.Errorf("could not list containers: %w", err))
	}
	all, err := m.localImages(ctx)
	if err != nil {
		return fail(fmt.Errorf("could not list images: %w", err))
	}
	var remove []localImage
	for _, img := range all {
		if used[img.ID] {
			continue
		}
		if keptForRollback(img) {
			c.Kept++
			continue
		}
		remove = append(remove, img)
	}

	before, berr := m.freeSpace(ctx)
	for _, img := range remove {
		if err := m.removeImage(ctx, img); err != nil {
			c.Failed = append(c.Failed, imageLabel(img))
			continue
		}
		c.Count++
		if len(c.Removed) < maxCleanupNames {
			c.Removed = append(c.Removed, imageLabel(img))
		}
	}
	if c.Count > 0 && berr == nil {
		if after, err := m.freeSpace(ctx); err == nil {
			c.Freed = max(0, after-before)
		}
	} else if c.Count == 0 {
		c.Freed = 0
	}
	c.Text = cleanupText(c)
	m.recordCleanup(c)
	if len(c.Failed) > 0 {
		m.notify("warn", "images", c.Text)
	} else if c.Count > 0 {
		m.notify("info", "images", c.Text)
	}
	return c, nil
}

// cleanupAfterUpdate runs the cleanup when the settings ask for one after
// an update. Callers have released the update lock.
func (m *Module) cleanupAfterUpdate(ctx context.Context) {
	if m.Settings().CleanupAfterUpdate {
		_, _ = m.Cleanup(ctx, "update")
	}
}

func cleanupText(c Cleanup) string {
	var b strings.Builder
	switch c.Count {
	case 0:
		b.WriteString("No unused images to remove.")
	case 1:
		b.WriteString("Removed 1 unused image")
	default:
		fmt.Fprintf(&b, "Removed %d unused images", c.Count)
	}
	if c.Count > 0 {
		if c.Freed >= 0 {
			b.WriteString(" and freed " + humanBytes(c.Freed))
		}
		b.WriteString(".")
	}
	if c.Kept > 0 {
		fmt.Fprintf(&b, " Kept %d for rolling back an update.", c.Kept)
	}
	if len(c.Failed) > 0 {
		fmt.Fprintf(&b, " Docker would not remove %d (in use or needed by another image): %s.", len(c.Failed), strings.Join(c.Failed, ", "))
	}
	return b.String()
}

// usedImages returns the IDs of the images every container uses, running
// or not.
func (m *Module) usedImages(ctx context.Context) (map[string]bool, error) {
	out, err := m.docker(ctx, "ps", "-a", "-q", "--no-trunc")
	if err != nil {
		return nil, err
	}
	used := map[string]bool{}
	ids := strings.Fields(out)
	if len(ids) == 0 {
		return used, nil
	}
	out, err = m.docker(ctx, append([]string{"inspect", "--type", "container", "--format", "{{.Image}}"}, ids...)...)
	if err != nil {
		return nil, err
	}
	for _, id := range strings.Fields(out) {
		if !digestRe.MatchString(id) {
			return nil, fmt.Errorf("unexpected image ID %q", id)
		}
		used[id] = true
	}
	return used, nil
}

// localImages lists the images on the server (not the intermediate layers
// of built images) with their names.
func (m *Module) localImages(ctx context.Context) ([]localImage, error) {
	out, err := m.docker(ctx, "image", "ls", "--no-trunc", "--format", "{{.ID}}|{{.Repository}}|{{.Tag}}")
	if err != nil {
		return nil, err
	}
	byID := map[string]*localImage{}
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) != 3 {
			continue
		}
		id, repo, tag := f[0], f[1], f[2]
		if !digestRe.MatchString(id) {
			continue
		}
		img := byID[id]
		if img == nil {
			img = &localImage{ID: id}
			byID[id] = img
		}
		if repo != "<none>" && tag != "<none>" {
			img.Names = append(img.Names, repo+":"+tag)
		}
	}
	res := make([]localImage, 0, len(byID))
	for _, img := range byID {
		sort.Strings(img.Names)
		res = append(res, *img)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].ID < res[j].ID })
	return res, nil
}

func keptForRollback(img localImage) bool {
	for _, n := range img.Names {
		if strings.HasPrefix(n, rollbackRepo+":") {
			return true
		}
	}
	return false
}

// removeImage removes an image by each of its names, so Docker removes it
// once the last name is gone. Without --force, Docker refuses when a
// container uses it, which covers a container created since the listing.
func (m *Module) removeImage(ctx context.Context, img localImage) error {
	refs := img.Names
	if len(refs) == 0 {
		refs = []string{img.ID}
	}
	for _, r := range refs {
		if _, err := m.docker(ctx, "image", "rm", "--", r); err != nil {
			return err
		}
	}
	return nil
}

func imageLabel(img localImage) string {
	if len(img.Names) > 0 {
		return strings.Join(img.Names, ", ")
	}
	return "untagged " + short(img.ID)
}

// freeSpace is the free space on the filesystem with Docker's data root.
func (m *Module) freeSpace(ctx context.Context) (int64, error) {
	if m.FreeSpace != nil {
		return m.FreeSpace(ctx)
	}
	out, err := m.docker(ctx, "info", "--format", "{{.DockerRootDir}}")
	root := lastLine(out)
	if err != nil || !strings.HasPrefix(root, "/") {
		return 0, errors.New("docker data root unknown")
	}
	return freeBytes(root)
}

func (m *Module) recordCleanup(c Cleanup) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.load().Cleanup = &c
	_ = m.save()
}

// humanBytes formats a size the way the UI does (1024-based).
func humanBytes(n int64) string {
	f := float64(n)
	u := []string{"B", "KB", "MB", "GB", "TB"}
	i := 0
	for f >= 1024 && i < len(u)-1 {
		f /= 1024
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", f)
	}
	return fmt.Sprintf("%.1f %s", f, u[i])
}
