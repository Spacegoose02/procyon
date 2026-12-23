package apps

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/Spacegoose02/procyon/internal/docker"
	"github.com/Spacegoose02/procyon/internal/gpu"
)

// ErrNotFound is returned for unknown apps.
var ErrNotFound = errors.New("app not found")

// Manager stores apps on disk under Dir/<name>/ and drives docker compose.
type Manager struct {
	Dir string // e.g. /var/lib/procyon/apps
	// Updater, when set, runs the "update" action instead of a plain pull
	// and up (internal/updates sets it: health check and rollback).
	Updater func(ctx context.Context, name string) (string, error)
	// NewFolders, when set, runs after an install or edit that created host
	// folders and started the app. It gives the folders a sensible owner
	// (the user the container runs as) and the app data access list
	// (internal/appdata sets it). It returns true when the app should be
	// restarted to pick up the change.
	NewFolders func(ctx context.Context, a *App, created []string) bool
	locks      sync.Map // app name -> *sync.Mutex
}

// lock serializes changes to one app. Other apps aren't held up, so a slow
// image download doesn't block installing or editing something else.
func (m *Manager) lock(name string) (unlock func()) {
	v, _ := m.locks.LoadOrStore(name, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// Status combines an app definition with its live container state.
type Status struct {
	App
	State      string   `json:"state"`  // running, exited, partial, restarting, missing, ...
	Status     string   `json:"status"` // human text from docker ps
	Containers []string `json:"containers,omitempty"`
	// Restarting names the containers Docker keeps restarting (crash looping).
	Restarting []string `json:"restarting,omitempty"`
}

// summarize folds the containers of one app into a single state. An app
// with several containers is "running" only when all of them run, and
// "partial" when some run (or crash loop) and others don't, so the UI still
// offers Stop. When none runs but one is restarting, the app is "restarting".
func summarize(cs []docker.Container, state, status string) (string, string, []string, []string) {
	if len(cs) == 0 {
		return state, status, nil, nil
	}
	sort.Slice(cs, func(i, j int) bool { return cs[i].Name < cs[j].Name })
	names := make([]string, len(cs))
	var restarting []string
	running, paused := 0, 0
	for i, c := range cs {
		names[i] = c.Name
		switch c.State {
		case "running":
			running++
		case "paused":
			paused++
		case "restarting":
			restarting = append(restarting, c.Name)
		}
	}
	if len(cs) == 1 {
		return cs[0].State, cs[0].Status, names, restarting
	}
	loop := ""
	if len(restarting) > 0 {
		loop = ", crash looping: " + strings.Join(restarting, ", ")
	}
	switch {
	case running == len(cs):
		return "running", fmt.Sprintf("%d containers running", running), names, nil
	case paused == len(cs):
		return "paused", fmt.Sprintf("%d containers paused", len(cs)), names, nil
	case running == 0 && paused == 0 && len(restarting) == len(cs):
		return "restarting", fmt.Sprintf("%d containers restarting", len(cs)), names, restarting
	case running == 0 && paused == 0 && len(restarting) == 0:
		return cs[0].State, fmt.Sprintf("%d containers stopped", len(cs)), names, nil
	}
	return "partial", fmt.Sprintf("%d of %d containers running%s", running, len(cs), loop), names, restarting
}

func (m *Manager) appDir(name string) string  { return filepath.Join(m.Dir, name) }
func (m *Manager) appFile(name string) string { return filepath.Join(m.appDir(name), "app.json") }
func (m *Manager) composeFile(name string) string {
	return filepath.Join(m.appDir(name), "compose.yaml")
}

// Get loads one app definition.
func (m *Manager) Get(name string) (*App, error) {
	if !nameRe.MatchString(name) {
		return nil, ErrNotFound
	}
	b, err := os.ReadFile(m.appFile(name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	var a App
	if err := json.Unmarshal(b, &a); err != nil {
		return nil, fmt.Errorf("reading %s: %w", m.appFile(name), err)
	}
	return &a, nil
}

// List returns every app with live state.
func (m *Manager) List(ctx context.Context) ([]Status, error) {
	entries, err := os.ReadDir(m.Dir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	live := map[string][]docker.Container{}
	if cs, err := docker.ListByLabel(ctx, LabelApp); err == nil {
		for _, c := range cs {
			live[c.App] = append(live[c.App], c)
		}
	}
	res := []Status{}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		a, err := m.Get(e.Name())
		if err != nil {
			continue
		}
		s := Status{App: *a, State: "missing", Status: "not created"}
		s.State, s.Status, s.Containers, s.Restarting = summarize(live[a.Name], s.State, s.Status)
		res = append(res, s)
	}
	sort.Slice(res, func(i, j int) bool { return res[i].Name < res[j].Name })
	return res, nil
}

// Save validates, writes app.json + compose.yaml and (re)creates the
// container. If create is true the app must not exist yet.
func (m *Manager) Save(ctx context.Context, a *App, create bool) (string, error) {
	a.Normalize()
	if err := a.Validate(); err != nil {
		return "", err
	}
	defer m.lock(a.Name)()

	if _, err := os.Stat(m.appFile(a.Name)); err == nil && create {
		return "", fmt.Errorf("an app named %q already exists", a.Name)
	} else if err != nil && !create {
		return "", ErrNotFound
	}
	if !a.IsStack() && a.GPU == GPUNvidia && !gpu.Detect().NvidiaRuntime {
		return "", errors.New("NVIDIA GPU selected but nvidia-container-toolkit is not installed; re-run the installer with NVIDIA drivers present")
	}
	compose, err := a.RenderCompose(gpu.Detect().AMDCompute)
	if err != nil {
		return "", err
	}
	// Make sure host folders exist so Docker doesn't create them as root-owned
	// surprises, and so missing parent paths don't fail the start.
	var created []string
	for _, v := range a.volumesToCreate() {
		if _, err := os.Stat(v.Host); errors.Is(err, os.ErrNotExist) {
			if err := os.MkdirAll(v.Host, 0o755); err != nil {
				return "", fmt.Errorf("creating %s: %w", v.Host, err)
			}
			created = append(created, v.Host)
		}
	}
	if err := os.MkdirAll(m.appDir(a.Name), 0o755); err != nil {
		return "", err
	}
	// Keep the previous definition so a failed edit (say, an IP already in
	// use on the network) puts the working app back instead of leaving it down.
	prevApp, _ := os.ReadFile(m.appFile(a.Name))
	prevCompose, _ := os.ReadFile(m.composeFile(a.Name))
	js, _ := json.MarshalIndent(a, "", "  ")
	if err := writeAtomic(m.appFile(a.Name), js); err != nil {
		return "", err
	}
	if err := writeAtomic(m.composeFile(a.Name), compose); err != nil {
		return "", err
	}
	out, err := docker.Compose(ctx, ProjectName(a.Name), m.composeFile(a.Name), "up", "-d", "--pull", "missing", "--remove-orphans")
	if err == nil && len(created) > 0 && m.NewFolders != nil && m.NewFolders(ctx, a, created) {
		_, _ = docker.Compose(ctx, ProjectName(a.Name), m.composeFile(a.Name), "restart")
	}
	if err != nil && create {
		// Roll back a failed first install so the user can just fix and retry.
		_, _ = docker.Compose(ctx, ProjectName(a.Name), m.composeFile(a.Name), "down")
		_ = os.RemoveAll(m.appDir(a.Name))
	}
	if err != nil && !create && prevApp != nil && prevCompose != nil {
		_ = writeAtomic(m.appFile(a.Name), prevApp)
		_ = writeAtomic(m.composeFile(a.Name), prevCompose)
		if _, rerr := docker.Compose(ctx, ProjectName(a.Name), m.composeFile(a.Name), "up", "-d", "--remove-orphans"); rerr == nil {
			out += "\n\nThe change was not applied; the previous settings were restored and the app restarted."
		} else {
			out += "\n\nThe change was not applied and restoring the previous settings also failed: " + rerr.Error()
		}
	}
	return out, err
}

// SaveDefinition validates and writes app.json and compose.yaml without
// touching the containers. The caller recreates them (App data tidy-up
// moves folders while the app is stopped, then starts it).
func (m *Manager) SaveDefinition(a *App) error {
	a.Normalize()
	if err := a.Validate(); err != nil {
		return err
	}
	compose, err := a.RenderCompose(gpu.Detect().AMDCompute)
	if err != nil {
		return err
	}
	defer m.lock(a.Name)()
	if _, err := os.Stat(m.appFile(a.Name)); err != nil {
		return ErrNotFound
	}
	js, _ := json.MarshalIndent(a, "", "  ")
	if err := writeAtomic(m.appFile(a.Name), js); err != nil {
		return err
	}
	return writeAtomic(m.composeFile(a.Name), compose)
}

// Action runs start, stop, restart or update on an app.
func (m *Manager) Action(ctx context.Context, name, action string) (string, error) {
	if _, err := m.Get(name); err != nil {
		return "", err
	}
	p, f := ProjectName(name), m.composeFile(name)
	switch action {
	case "start":
		return docker.Compose(ctx, p, f, "up", "-d")
	case "stop":
		return docker.Compose(ctx, p, f, "stop")
	case "restart":
		return docker.Compose(ctx, p, f, "restart")
	case "update":
		if m.Updater != nil {
			return m.Updater(ctx, name)
		}
		out, err := docker.Compose(ctx, p, f, "pull")
		if err != nil {
			return out, err
		}
		out2, err := docker.Compose(ctx, p, f, "up", "-d")
		return out + "\n" + out2, err
	}
	return "", fmt.Errorf("unknown action %q", action)
}

// Compose runs a docker compose command on an existing app's project.
func (m *Manager) Compose(ctx context.Context, name string, args ...string) (string, error) {
	if _, err := m.Get(name); err != nil {
		return "", err
	}
	return docker.Compose(ctx, ProjectName(name), m.composeFile(name), args...)
}

// ComposeLines is Compose that hands each line of output to line as it
// arrives (the update dialog shows compose's progress live).
func (m *Manager) ComposeLines(ctx context.Context, name string, line func(string), args ...string) (string, error) {
	if _, err := m.Get(name); err != nil {
		return "", err
	}
	return docker.ComposeLines(ctx, line, ProjectName(name), m.composeFile(name), args...)
}

// Logs returns the last lines of the container log.
func (m *Manager) Logs(ctx context.Context, name string) (string, error) {
	if _, err := m.Get(name); err != nil {
		return "", err
	}
	return docker.Compose(ctx, ProjectName(name), m.composeFile(name), "logs", "--no-color", "--tail", "300")
}

// Remove stops and deletes the container and its definition. App data in
// host folders is never deleted.
func (m *Manager) Remove(ctx context.Context, name string) (string, error) {
	if _, err := m.Get(name); err != nil {
		return "", err
	}
	defer m.lock(name)()
	out, err := docker.Compose(ctx, ProjectName(name), m.composeFile(name), "down")
	if err != nil {
		return out, err
	}
	return out, os.RemoveAll(m.appDir(name))
}

// volumesToCreate lists host folders to create before starting. Stacks
// manage their own paths.
func (a *App) volumesToCreate() []Volume {
	if a.IsStack() {
		return nil
	}
	return a.Volumes
}

// TightenPermissions makes every app's app.json and compose.yaml readable by
// root only. Older versions wrote them world-readable; this runs at startup.
func (m *Manager) TightenPermissions() {
	entries, err := os.ReadDir(m.Dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		for _, f := range []string{m.appFile(e.Name()), m.composeFile(e.Name())} {
			if fi, err := os.Lstat(f); err == nil && fi.Mode().IsRegular() && fi.Mode().Perm()&0o077 != 0 {
				_ = os.Chmod(f, 0o600)
			}
		}
	}
}

// writeAtomic writes app.json and compose.yaml. They hold the app's
// environment (database passwords, API keys), so only root may read them.
func writeAtomic(path string, data []byte) error {
	tmp := path + ".tmp"
	_ = os.Remove(tmp) // WriteFile keeps an existing file's mode
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
