package plugins

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/Spacegoose02/procyon/internal/docker"
)

// LabelPlugin marks plugin containers. They are not apps, so they don't
// carry io.procyon.app and don't show on the dashboard.
const LabelPlugin = "io.procyon.plugin"

func projectName(id string) string { return "procyon-plugin-" + id }

type composeService struct {
	Image         string            `yaml:"image"`
	ContainerName string            `yaml:"container_name"`
	Restart       string            `yaml:"restart"`
	Labels        map[string]string `yaml:"labels"`
	Environment   map[string]string `yaml:"environment,omitempty"`
	Ports         []string          `yaml:"ports,omitempty"`
	Volumes       []string          `yaml:"volumes,omitempty"`
	Devices       []string          `yaml:"devices,omitempty"`
	Privileged    bool              `yaml:"privileged,omitempty"`
	NetworkMode   string            `yaml:"network_mode,omitempty"`
}

type composeFile struct {
	Name     string                    `yaml:"name"`
	Services map[string]composeService `yaml:"services"`
}

// SettingEnv is the environment variable name of a setting.
func SettingEnv(key string) string { return "PROCYON_SETTING_" + strings.ToUpper(key) }

// RenderCompose renders a plugin's service as a compose file. The service
// is published on 127.0.0.1 only; Procyon proxies to it.
func RenderCompose(p Installed, mf *Manifest, appdata string) ([]byte, error) {
	s := mf.Service
	a := s.app(mf.ID, appdata)
	if err := a.Validate(); err != nil {
		return nil, err
	}
	env := map[string]string{}
	for k, v := range s.Env {
		env[k] = v
	}
	for _, st := range mf.Settings {
		v, ok := p.Settings[st.Key]
		if !ok {
			v = st.Default
		}
		env[SettingEnv(st.Key)] = v
	}
	env["PROCYON_PLUGIN_ID"] = mf.ID
	env["PROCYON_PLUGIN_TOKEN"] = p.Token
	env["PROCYON_PLUGIN_PORT"] = strconv.Itoa(s.Port)
	if tz := os.Getenv("TZ"); tz != "" {
		env["TZ"] = tz
	}
	cs := composeService{
		Image: s.Image, ContainerName: containerName(mf.ID), Restart: "unless-stopped",
		Labels: map[string]string{LabelPlugin: mf.ID}, Environment: env, Devices: s.Devices, Privileged: s.Privileged,
	}
	for _, v := range a.Volumes {
		spec := v.Host + ":" + v.Container
		if v.ReadOnly {
			spec += ":ro"
		}
		cs.Volumes = append(cs.Volumes, spec)
	}
	sort.Strings(cs.Volumes)
	if s.Network == "host" {
		cs.NetworkMode = "host"
	} else {
		if p.HostPort == 0 {
			return nil, fmt.Errorf("no port assigned")
		}
		cs.Ports = []string{fmt.Sprintf("127.0.0.1:%d:%d", p.HostPort, s.Port)}
	}
	return yaml.Marshal(composeFile{Name: projectName(mf.ID), Services: map[string]composeService{"plugin": cs}})
}

func (m *Module) appdata() string {
	if m.AppData != nil {
		return m.AppData()
	}
	return "/srv/appdata"
}

// applyService (re)creates the plugin's container with its current settings.
func (m *Module) applyService(ctx context.Context, p Installed, mf *Manifest) error {
	if mf.Service == nil {
		return nil
	}
	b, err := RenderCompose(p, mf, m.appdata())
	if err != nil {
		return err
	}
	for _, v := range mf.Service.Volumes {
		if strings.HasPrefix(v.Host, "{{DATA}}") {
			_ = os.MkdirAll(filepath.Join(m.appdata(), "plugins", mf.ID), 0o755)
		}
	}
	return m.Runner.Up(ctx, p.ID, b)
}

// StartServices makes sure every enabled plugin's service is up, for
// example after a configuration restore. Run it once at startup.
func (m *Module) StartServices(ctx context.Context) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return
	}
	for _, p := range st.Plugins {
		if !p.Enabled {
			continue
		}
		if mf, err := m.manifest(p.ID); err == nil && mf.Service != nil {
			if m.Runner.Status(ctx, p.ID) != "running" {
				c, cancel := context.WithTimeout(ctx, 10*time.Minute)
				_ = m.applyService(c, p, mf)
				cancel()
			}
		}
	}
}

// serviceURL is the base URL of a plugin's service.
func (m *Module) serviceURL(p Installed, mf *Manifest) string {
	host := m.ServiceHost
	if host == "" {
		host = "127.0.0.1"
	}
	port := p.HostPort
	if mf.Service.Network == "host" {
		port = mf.Service.Port
	}
	return fmt.Sprintf("http://%s:%d", host, port)
}

// composeRunner runs services with docker compose. The compose file lives
// next to the plugin (plugins/<id>/compose.yaml).
type composeRunner struct{ dir string }

func (r *composeRunner) file(id string) string { return filepath.Join(r.dir, id, "compose.yaml") }

func (r *composeRunner) Up(ctx context.Context, id string, compose []byte) error {
	if err := os.WriteFile(r.file(id), compose, 0o600); err != nil {
		return err
	}
	_, err := docker.Compose(ctx, projectName(id), r.file(id), "up", "-d", "--remove-orphans", "--pull", "missing")
	return err
}

func (r *composeRunner) Down(ctx context.Context, id string) error {
	if _, err := os.Stat(r.file(id)); err != nil {
		return nil // never started
	}
	_, err := docker.Compose(ctx, projectName(id), r.file(id), "down", "--remove-orphans")
	return err
}

func (r *composeRunner) Status(ctx context.Context, id string) string {
	cs, err := docker.ListByLabel(ctx, LabelPlugin+"="+id)
	if err != nil {
		return "unknown"
	}
	if len(cs) == 0 {
		return "missing"
	}
	return cs[0].State
}
