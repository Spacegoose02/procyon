// Package plugins lets people extend Procyon without changing its code. A
// plugin is a plugin.json manifest plus the files it lists. It can add UI
// (JavaScript that registers pages, dashboard sections and settings through
// window.Procyon), settings the user fills in, a backend that runs as a
// Docker container, and AI tools that call that backend.
//
// Plugins come from plugin sources (index.json files listing plugins) or a
// manifest URL. Every file is checked against the SHA-256 in the manifest,
// and the manifest against the one in the source index. See docs/PLUGINS.md.
package plugins

import (
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strconv"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// Limits on what a plugin can contain.
const (
	MaxManifestBytes = 256 << 10
	MaxFileBytes     = 5 << 20
	MaxTotalBytes    = 20 << 20
	MaxFiles         = 64
	MaxTools         = 32
	MaxSettings      = 32
)

// Manifest is plugin.json.
type Manifest struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Description string `json:"description,omitempty"`
	Author      string `json:"author,omitempty"`
	Homepage    string `json:"homepage,omitempty"`
	// Files maps each file's path (relative to plugin.json) to its SHA-256
	// in hex. Only listed files are downloaded and served.
	Files map[string]string `json:"files,omitempty"`
	// Web lists the JavaScript files (from Files) the UI loads after login.
	Web      []string  `json:"web,omitempty"`
	Settings []Setting `json:"settings,omitempty"`
	Service  *Service  `json:"service,omitempty"`
	Tools    []Tool    `json:"tools,omitempty"`
}

// Setting is one value the user sets on the Plugins page. The backend gets
// it as the environment variable PROCYON_SETTING_<KEY>.
type Setting struct {
	Key         string   `json:"key"`
	Label       string   `json:"label"`
	Type        string   `json:"type,omitempty"` // text (default), number, bool, secret, select
	Default     string   `json:"default,omitempty"`
	Options     []string `json:"options,omitempty"` // for select
	Description string   `json:"description,omitempty"`
	Required    bool     `json:"required,omitempty"`
}

// Service is the plugin's backend: one container. Procyon reaches it on
// Port (published on 127.0.0.1 only) and proxies /api/plugins/<id>/api/* to it.
type Service struct {
	Image string `json:"image"`
	Port  int    `json:"port"` // the HTTP port inside the container
	// Env are fixed variables. Settings are added as PROCYON_SETTING_*.
	Env map[string]string `json:"env,omitempty"`
	// Volumes may use {{DATA}}, the plugin's data folder
	// (<appdata>/plugins/<id>), which is kept when the plugin is removed.
	Volumes    []apps.Volume `json:"volumes,omitempty"`
	Devices    []string      `json:"devices,omitempty"`
	Privileged bool          `json:"privileged,omitempty"`
	Network    string        `json:"network,omitempty"` // "" (own bridge) or host
}

// Tool is an AI tool the plugin's backend implements: the assistant's input
// is POSTed as JSON to Path, and the response body is the result.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Schema      map[string]any `json:"schema,omitempty"`
	Confirm     bool           `json:"confirm,omitempty"`
	Path        string         `json:"path"`
}

var (
	idRe      = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	keyRe     = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)
	fileRe    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,127}$`)
	hashRe    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	versionRe = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z.+-]{0,31}$`)
	toolPath  = regexp.MustCompile(`^/[A-Za-z0-9_./-]{0,127}$`)
)

// fileTypes are the file extensions a plugin may ship, with the content
// type they are served with.
var fileTypes = map[string]string{
	".js": "text/javascript; charset=utf-8", ".css": "text/css; charset=utf-8", ".json": "application/json",
	".png": "image/png", ".svg": "image/svg+xml", ".webp": "image/webp", ".txt": "text/plain; charset=utf-8", ".md": "text/plain; charset=utf-8",
}

func checkFile(p string) error {
	if !fileRe.MatchString(p) || strings.Contains(p, "..") || strings.Contains(p, "//") || path.Clean(p) != p {
		return fmt.Errorf("file %q: use a plain relative path", p)
	}
	if _, ok := fileTypes[path.Ext(p)]; !ok {
		return fmt.Errorf("file %q: only .js, .css, .json, .png, .svg, .webp, .txt and .md files are allowed", p)
	}
	return nil
}

// ParseManifest decodes and validates plugin.json.
func ParseManifest(b []byte) (*Manifest, error) {
	if len(b) > MaxManifestBytes {
		return nil, fmt.Errorf("plugin.json is larger than %d KB", MaxManifestBytes>>10)
	}
	var m Manifest
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return nil, fmt.Errorf("plugin.json: %v", err)
	}
	return &m, m.Validate()
}

// Validate checks every field. Anything that reaches docker is checked with
// the same rules as an app (apps.App.Validate).
func (m *Manifest) Validate() error {
	if !idRe.MatchString(m.ID) {
		return fmt.Errorf("id %q: use 1-40 lowercase letters, digits and dashes", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > 64 {
		return fmt.Errorf("name must be 1-64 characters")
	}
	if !versionRe.MatchString(m.Version) {
		return fmt.Errorf("version %q is not valid (example: 1.2.0)", m.Version)
	}
	if len(m.Description) > 1000 || len(m.Author) > 100 {
		return fmt.Errorf("description or author is too long")
	}
	if m.Homepage != "" && !strings.HasPrefix(m.Homepage, "https://") && !strings.HasPrefix(m.Homepage, "http://") {
		return fmt.Errorf("homepage must be an http(s) URL")
	}
	if len(m.Files) > MaxFiles {
		return fmt.Errorf("more than %d files", MaxFiles)
	}
	for p, h := range m.Files {
		if err := checkFile(p); err != nil {
			return err
		}
		if !hashRe.MatchString(h) {
			return fmt.Errorf("file %q: sha256 must be 64 lowercase hex characters", p)
		}
	}
	for _, w := range m.Web {
		if _, ok := m.Files[w]; !ok || path.Ext(w) != ".js" {
			return fmt.Errorf("web %q must be a .js file listed in files", w)
		}
	}
	if len(m.Settings) > MaxSettings {
		return fmt.Errorf("more than %d settings", MaxSettings)
	}
	seen := map[string]bool{}
	for i := range m.Settings {
		s := &m.Settings[i]
		if !keyRe.MatchString(s.Key) || seen[s.Key] {
			return fmt.Errorf("setting %q: keys are unique, lowercase letters, digits and _", s.Key)
		}
		seen[s.Key] = true
		if s.Label == "" || len(s.Label) > 80 || len(s.Description) > 500 || len(s.Default) > 1000 {
			return fmt.Errorf("setting %q: needs a label (up to 80 characters)", s.Key)
		}
		switch s.Type {
		case "", "text", "secret":
		case "number":
			if s.Default != "" {
				if _, err := strconv.ParseFloat(s.Default, 64); err != nil {
					return fmt.Errorf("setting %q: default is not a number", s.Key)
				}
			}
		case "bool":
			if s.Default != "" && s.Default != "true" && s.Default != "false" {
				return fmt.Errorf("setting %q: default must be true or false", s.Key)
			}
		case "select":
			if len(s.Options) == 0 || (s.Default != "" && !contains(s.Options, s.Default)) {
				return fmt.Errorf("setting %q: a select needs options, and the default must be one", s.Key)
			}
		default:
			return fmt.Errorf("setting %q: unknown type %q", s.Key, s.Type)
		}
	}
	if m.Service != nil {
		if err := m.Service.validate(m.ID); err != nil {
			return fmt.Errorf("service: %v", err)
		}
	}
	if len(m.Tools) > MaxTools {
		return fmt.Errorf("more than %d tools", MaxTools)
	}
	names := map[string]bool{}
	for _, t := range m.Tools {
		if m.Service == nil {
			return fmt.Errorf("tool %q: tools need a service to call", t.Name)
		}
		if !keyRe.MatchString(t.Name) || names[t.Name] {
			return fmt.Errorf("tool %q: names are unique, lowercase letters, digits and _", t.Name)
		}
		names[t.Name] = true
		if t.Description == "" || len(t.Description) > 1000 {
			return fmt.Errorf("tool %q: needs a description (up to 1000 characters)", t.Name)
		}
		if !toolPath.MatchString(t.Path) || strings.Contains(t.Path, "..") {
			return fmt.Errorf("tool %q: path must start with / (example: /tools/%s)", t.Name, t.Name)
		}
		if t.Schema != nil && t.Schema["type"] != "object" {
			return fmt.Errorf("tool %q: schema must be a JSON Schema object", t.Name)
		}
	}
	return nil
}

func (s *Service) validate(id string) error {
	if s.Port < 1 || s.Port > 65535 {
		return fmt.Errorf("port must be 1-65535")
	}
	if s.Network != "" && s.Network != "host" {
		return fmt.Errorf("network must be empty (its own bridge) or host")
	}
	a := s.app(id, "/srv/appdata")
	return a.Validate()
}

// app expresses the service as an app so the same validation applies.
func (s *Service) app(id, appdata string) apps.App {
	a := apps.App{Name: containerName(id), Image: s.Image, Devices: s.Devices, Privileged: s.Privileged, Network: s.Network}
	for k, v := range s.Env {
		a.Env = append(a.Env, apps.Env{Key: k, Value: v})
	}
	for _, v := range s.Volumes {
		v.Host = strings.ReplaceAll(v.Host, "{{DATA}}", path.Join(appdata, "plugins", id))
		a.Volumes = append(a.Volumes, v)
	}
	return a
}

func containerName(id string) string { return "procyon-plugin-" + id }

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

// Permissions lists, in plain words, what installing the plugin allows. The
// UI shows it before install and update.
func (m *Manifest) Permissions() []string {
	var p []string
	if len(m.Web) > 0 {
		p = append(p, "Runs its own JavaScript in the Procyon web UI, with the same access you have when logged in")
	}
	if s := m.Service; s != nil {
		net := "its own network"
		if s.Network == "host" {
			net = "the host network"
		}
		p = append(p, fmt.Sprintf("Runs the container image %s on %s", s.Image, net))
		if s.Privileged {
			p = append(p, "The container is privileged: it has full access to the server")
		}
		for _, v := range s.Volumes {
			mode := "read and write"
			if v.ReadOnly {
				mode = "read"
			}
			p = append(p, fmt.Sprintf("The container can %s %s", mode, v.Host))
		}
		for _, d := range s.Devices {
			p = append(p, "The container can use the device "+d)
		}
	}
	for _, t := range m.Tools {
		ask := "runs without asking"
		if t.Confirm {
			ask = "asks you first"
		}
		p = append(p, fmt.Sprintf("Adds the assistant tool %s (%s)", toolName(m.ID, t.Name), ask))
	}
	if len(p) == 0 {
		p = append(p, "Adds settings only")
	}
	return p
}

func toolName(id, name string) string {
	return "plugin_" + strings.ReplaceAll(id, "-", "_") + "_" + name
}

// CompareVersions compares dotted versions numerically where it can
// (1.10.0 > 1.9.2), and as text otherwise. It returns -1, 0 or 1.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(strings.TrimPrefix(a, "v"), "."), strings.Split(strings.TrimPrefix(b, "v"), ".")
	for i := 0; i < len(pa) || i < len(pb); i++ {
		x, y := "0", "0"
		if i < len(pa) {
			x = pa[i]
		}
		if i < len(pb) {
			y = pb[i]
		}
		nx, ex := strconv.Atoi(x)
		ny, ey := strconv.Atoi(y)
		switch {
		case ex == nil && ey == nil && nx != ny:
			if nx < ny {
				return -1
			}
			return 1
		case (ex != nil || ey != nil) && x != y:
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}
