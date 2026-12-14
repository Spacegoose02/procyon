package appdata

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Problem is an app data folder owned by root while the container that
// writes to it runs as another user, so the app can't save anything
// (PermissionError, "permission denied", "read-only file system").
type Problem struct {
	App   string `json:"app"`
	Path  string `json:"path"`
	Owner string `json:"owner"` // e.g. 0:0
	// Want is the user and group the container runs as, e.g. 1000:1000.
	Want string `json:"want"`
	uid  int
	gid  int
}

// container is the part of docker inspect this file reads.
type container struct {
	Name   string `json:"Name"`
	Config struct {
		User  string   `json:"User"`
		Env   []string `json:"Env"`
		Image string   `json:"Image"`
	} `json:"Config"`
	State struct {
		Running bool `json:"Running"`
	} `json:"State"`
	Mounts []struct {
		Type   string `json:"Type"`
		Source string `json:"Source"`
		RW     bool   `json:"RW"`
	} `json:"Mounts"`
}

// containers inspects an app's containers.
func (m *Module) containers(ctx context.Context, app string) ([]container, error) {
	ids, err := m.docker(ctx, "ps", "-a", "-q", "--filter", "label="+apps.LabelApp+"="+app)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(ids) == "" {
		return nil, nil
	}
	out, err := m.docker(ctx, append([]string{"inspect", "--type", "container"}, strings.Fields(ids)...)...)
	if err != nil {
		return nil, err
	}
	var cs []container
	if err := json.Unmarshal([]byte(out), &cs); err != nil {
		return nil, fmt.Errorf("reading docker inspect: %w", err)
	}
	return cs, nil
}

// envID reads a numeric PUID/PGID style variable.
func envID(env []string, key string) (int, bool) {
	for _, e := range env {
		if k, v, ok := strings.Cut(e, "="); ok && k == key {
			n, err := strconv.Atoi(strings.TrimSpace(v))
			return n, err == nil && n >= 0
		}
	}
	return 0, false
}

// puid returns the PUID and PGID an image is told to run as (linuxserver
// and many others), with PGID defaulting to PUID.
func puid(env []string) (int, int, bool) {
	u, ok := envID(env, "PUID")
	if !ok {
		return 0, 0, false
	}
	g, ok := envID(env, "PGID")
	if !ok {
		g = u
	}
	return u, g, true
}

// runAs works out the user and group a container writes files as. ok is
// false when it can't tell. For a user name it asks the running container,
// or with allowRun a throwaway container from the same image.
func (m *Module) runAs(ctx context.Context, c container, allowRun bool) (uid, gid int, ok bool) {
	user := strings.TrimSpace(c.Config.User)
	u, g, hasGroup := strings.Cut(user, ":")
	if user == "" || u == "root" || u == "0" {
		if pu, pg, ok := puid(c.Config.Env); ok {
			return pu, pg, true
		}
		return 0, 0, true
	}
	uid, err := strconv.Atoi(u)
	if err != nil {
		// A user name: ask the running container, or a throwaway one
		// from the same image (the app may be failing to start).
		name := strings.TrimPrefix(c.Name, "/")
		id := func(flag string) (int, error) {
			var out string
			var err error
			switch {
			case c.State.Running:
				out, err = m.docker(ctx, "exec", name, "id", flag)
			case !allowRun:
				return 0, errors.New("not running")
			default:
				out, err = m.docker(ctx, "run", "--rm", "--network", "none", "--user", user, "--entrypoint", "id", c.Config.Image, flag)
			}
			if err != nil {
				return 0, err
			}
			return strconv.Atoi(strings.TrimSpace(out))
		}
		if uid, err = id("-u"); err != nil {
			return 0, 0, false
		}
		if gid, err = id("-g"); err != nil {
			gid = uid
		}
		return uid, gid, true
	}
	gid = uid
	if hasGroup {
		if n, err := strconv.Atoi(g); err == nil {
			gid = n
		}
	}
	return uid, gid, true
}

// Problems lists app data folders that their container can't write to
// because root owns them.
func (m *Module) Problems(ctx context.Context) ([]Problem, error) {
	list, err := m.Apps.List(ctx)
	if err != nil {
		return nil, err
	}
	roots := m.Roots()
	seen := map[string]bool{}
	res := []Problem{}
	for _, s := range list {
		cs, err := m.containers(ctx, s.Name)
		if err != nil {
			continue
		}
		for _, c := range cs {
			uid, gid, ok := m.runAs(ctx, c, false)
			if !ok || uid == 0 {
				continue
			}
			for _, mt := range c.Mounts {
				if mt.Type != "bind" || !mt.RW || seen[mt.Source] || !underAny(mt.Source, roots) {
					continue
				}
				fi, err := os.Stat(mt.Source)
				if err != nil || !fi.IsDir() {
					continue
				}
				ou, og, ok := owner(fi)
				if !ok || ou != 0 {
					continue
				}
				seen[mt.Source] = true
				res = append(res, Problem{App: s.Name, Path: mt.Source, Owner: fmt.Sprintf("%d:%d", ou, og),
					Want: fmt.Sprintf("%d:%d", uid, gid), uid: uid, gid: gid})
			}
		}
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Path < res[j].Path })
	return res, nil
}

// underAny reports whether p is inside (not equal to) one of the roots.
func underAny(p string, roots []string) bool {
	p = filepath.Clean(p)
	for _, r := range roots {
		if p != r && apps.Under(p, r) {
			return true
		}
	}
	return false
}

// FixOwner gives a folder from Problems to the user its container runs as
// (chown -R) and restarts the app. Only folders the latest scan reports
// can be fixed.
func (m *Module) FixOwner(ctx context.Context, path string) (string, error) {
	path = filepath.Clean(path)
	ps, err := m.Problems(ctx)
	if err != nil {
		return "", err
	}
	for _, p := range ps {
		if p.Path != path {
			continue
		}
		if out, err := m.exec(ctx, "chown", "-R", fmt.Sprintf("%d:%d", p.uid, p.gid), "--", p.Path); err != nil {
			return out, fmt.Errorf("changing the owner of %s: %w", p.Path, err)
		}
		msg := fmt.Sprintf("%s now belongs to %s.", p.Path, p.Want)
		if _, err := m.Apps.Action(ctx, p.App, "restart"); err == nil {
			msg += " Restarted " + p.App + "."
		}
		return msg, nil
	}
	return "", errors.New("no ownership problem is reported for " + path)
}

// NewFolders runs after an install or edit created host folders (it is
// apps.Manager's NewFolders hook). Folders still owned by root go to the
// user the container runs as: PUID/PGID when the app sets them, otherwise
// the image's user. The access list is applied too. It returns true when
// the owner changed, so the app restarts and can write.
func (m *Module) NewFolders(ctx context.Context, a *apps.App, created []string) bool {
	uid, gid, ok := 0, 0, false
	var env []string
	for _, e := range a.Env {
		env = append(env, e.Key+"="+e.Value)
	}
	if u, g, has := puid(env); has {
		uid, gid, ok = u, g, true
	} else if cs, err := m.containers(ctx, a.Name); err == nil && len(cs) == 1 {
		uid, gid, ok = m.runAs(ctx, cs[0], true)
	}
	changed := false
	if ok && uid != 0 {
		for _, dir := range created {
			fi, err := os.Stat(dir)
			if err != nil || !fi.IsDir() {
				continue
			}
			if ou, _, ok := owner(fi); ok && ou == 0 {
				if _, err := m.exec(ctx, "chown", "-R", fmt.Sprintf("%d:%d", uid, gid), "--", dir); err == nil {
					changed = true
				}
			}
		}
	}
	m.applyAccessTo(ctx, created, true)
	return changed
}
