// Package apps manages Procyon apps. Each app is stored as app.json (the
// source of truth, edited through the UI) and a generated compose.yaml that
// docker compose runs. Users can always drop to the CLI with plain compose.
package apps

import (
	"errors"
	"fmt"
	"net"
	"path"
	"regexp"
	"strings"
)

// GPU vendor choices for an app.
const (
	GPUNone   = ""
	GPUNvidia = "nvidia"
	GPUIntel  = "intel"
	GPUAMD    = "amd"
)

// Port maps a host port to a container port.
type Port struct {
	Host      int    `json:"host"`
	Container int    `json:"container"`
	Protocol  string `json:"protocol,omitempty"` // tcp (default) or udp
	Label     string `json:"label,omitempty"`
	Desc      string `json:"desc,omitempty"`
}

// Volume maps a host path to a container path.
type Volume struct {
	Host      string `json:"host"`
	Container string `json:"container"`
	ReadOnly  bool   `json:"readOnly,omitempty"`
	Label     string `json:"label,omitempty"`
	Desc      string `json:"desc,omitempty"`
}

// Env is one environment variable.
type Env struct {
	Key   string `json:"key"`
	Value string `json:"value"`
	Label string `json:"label,omitempty"`
	Desc  string `json:"desc,omitempty"`
	// Secret hides the value in the form (passwords, API keys).
	Secret bool `json:"secret,omitempty"`
}

// App is everything needed to run one container, Unraid-template style.
type App struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Image       string `json:"image"`
	Icon        string `json:"icon,omitempty"`
	Description string `json:"description,omitempty"`
	WebUIPort   int    `json:"webuiPort,omitempty"` // host port the "Open" button uses
	WebUIPath   string `json:"webuiPath,omitempty"`
	Network     string `json:"network,omitempty"` // "" (bridge), "host", "none", or a named network
	// IPv4 is a static address on Network. Only for named (custom) networks.
	IPv4 string `json:"ipv4,omitempty"`
	// MAC pins the container's MAC address (useful on macvlan so the router
	// keeps the same lease/reservation). Not for host or none.
	MAC string `json:"mac,omitempty"`
	// ExtraNetworks are more named networks to join, e.g. a shared "proxy"
	// network for a reverse proxy. Not for host or none.
	ExtraNetworks []string `json:"extraNetworks,omitempty"`
	Ports         []Port   `json:"ports,omitempty"`
	Volumes       []Volume `json:"volumes,omitempty"`
	Env           []Env    `json:"env,omitempty"`
	Devices       []string `json:"devices,omitempty"`
	GPU           string   `json:"gpu,omitempty"`
	Privileged    bool     `json:"privileged,omitempty"`
	Restart       string   `json:"restart,omitempty"` // default unless-stopped

	// Compose, when set, makes this a "stack": a multi-container app defined
	// by raw compose YAML. The single-container fields above (image, ports,
	// volumes, env, devices, gpu, network, privileged) are then ignored.
	Compose string `json:"compose,omitempty"`

	// Limits caps the container's CPU and memory (single-container apps).
	Limits *Limits `json:"limits,omitempty"`
	// ServiceLimits caps the services of a stack, by service name. They
	// override limits written in the compose YAML.
	ServiceLimits map[string]Limits `json:"serviceLimits,omitempty"`

	// Widget, when set, shows a live tile for this app on the dashboard.
	Widget *Widget `json:"widget,omitempty"`
}

// IsStack reports whether the app is defined by raw compose YAML.
func (a *App) IsStack() bool { return strings.TrimSpace(a.Compose) != "" }

var (
	nameRe  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	imageRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/:@-]*$`)
	envRe   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.]*$`)
	netRe   = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	macRe   = regexp.MustCompile(`^[0-9a-f]{2}(:[0-9a-f]{2}){5}$`)
)

// IsCustomNetwork reports whether name is a user-created Docker network
// rather than one of the built-in modes ("", bridge, host, none).
func IsCustomNetwork(name string) bool {
	switch name {
	case "", "bridge", "host", "none", "default":
		return false
	}
	return true
}

func contains(list []string, v string) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}

var validRestart = map[string]bool{"": true, "no": true, "always": true, "unless-stopped": true, "on-failure": true}

// Normalize fills defaults and trims whitespace.
func (a *App) Normalize() {
	a.Name = strings.ToLower(strings.TrimSpace(a.Name))
	a.Image = strings.TrimSpace(a.Image)
	a.Network = strings.TrimSpace(a.Network)
	if strings.EqualFold(a.Network, "bridge") {
		a.Network = "" // the per-app bridge network; same thing
	}
	a.IPv4 = strings.TrimSpace(a.IPv4)
	a.MAC = strings.ToLower(strings.TrimSpace(a.MAC))
	var extra []string
	for _, n := range a.ExtraNetworks {
		if n = strings.TrimSpace(n); n != "" && n != a.Network && !contains(extra, n) {
			extra = append(extra, n)
		}
	}
	a.ExtraNetworks = extra
	if a.Restart == "" {
		a.Restart = "unless-stopped"
	}
	for i := range a.Ports {
		a.Ports[i].Protocol = strings.ToLower(strings.TrimSpace(a.Ports[i].Protocol))
		if a.Ports[i].Protocol == "" {
			a.Ports[i].Protocol = "tcp"
		}
	}
	for i := range a.Volumes {
		a.Volumes[i].Host = strings.TrimSpace(a.Volumes[i].Host)
		a.Volumes[i].Container = strings.TrimSpace(a.Volumes[i].Container)
	}
	for i := range a.Env {
		a.Env[i].Key = strings.TrimSpace(a.Env[i].Key)
	}
	a.normalizeLimits()
}

// Validate checks the app for anything that would produce a broken or unsafe
// compose file. It returns all problems at once so the UI can show them.
func (a *App) Validate() error {
	var errs []string
	add := func(f string, args ...any) { errs = append(errs, fmt.Sprintf(f, args...)) }

	if !nameRe.MatchString(a.Name) {
		add("name must be lowercase letters, numbers, - or _ (max 63 chars)")
	}
	if a.Widget != nil {
		if err := a.Widget.Validate(); err != nil {
			add("widget: %v", err)
		}
	}
	if a.IsStack() {
		if err := validateStack(a.Compose); err != nil {
			add("%v", err)
		}
		for name, l := range a.ServiceLimits {
			if err := l.Validate(); err != nil {
				add("%s: %v", name, err)
			}
		}
		if !validRestart[a.Restart] {
			add("restart policy %q is not valid", a.Restart)
		}
		if len(errs) > 0 {
			return errors.New(strings.Join(errs, "; "))
		}
		return nil
	}
	if a.Limits != nil {
		if err := a.Limits.Validate(); err != nil {
			add("%v", err)
		}
	}
	if !imageRe.MatchString(a.Image) {
		add("image %q is not a valid image reference", a.Image)
	}
	if a.Network != "" && !netRe.MatchString(a.Network) {
		add("network %q is not valid", a.Network)
	}
	shared := a.Network == "host" || a.Network == "none"
	if a.IPv4 != "" {
		if ip := net.ParseIP(a.IPv4); ip == nil || ip.To4() == nil || strings.Contains(a.IPv4, ":") {
			add("IP address %q is not a valid IPv4 address", a.IPv4)
		} else if !IsCustomNetwork(a.Network) {
			add("a static IP needs a custom network (bridge, macvlan or ipvlan created on the Networks page)")
		}
	}
	if a.MAC != "" {
		if hw, err := net.ParseMAC(a.MAC); err != nil || len(hw) != 6 || !macRe.MatchString(a.MAC) {
			add("MAC address %q must look like 02:42:ac:11:00:02", a.MAC)
		} else if hw[0]&1 == 1 {
			add("MAC address %q is a multicast address", a.MAC)
		} else if shared {
			add("a MAC address can't be set with %s networking", a.Network)
		}
	}
	for _, n := range a.ExtraNetworks {
		switch {
		case !netRe.MatchString(n):
			add("network %q is not valid", n)
		case !IsCustomNetwork(n):
			add("extra network %q must be a custom network", n)
		case shared:
			add("extra networks can't be used with %s networking", a.Network)
		}
	}
	if !validRestart[a.Restart] {
		add("restart policy %q is not valid", a.Restart)
	}
	switch a.GPU {
	case GPUNone, GPUNvidia, GPUIntel, GPUAMD:
	default:
		add("gpu must be one of nvidia, intel, amd or empty")
	}
	seenHost := map[string]bool{}
	for _, p := range a.Ports {
		if p.Container < 1 || p.Container > 65535 {
			add("container port %d out of range", p.Container)
		}
		if p.Host < 0 || p.Host > 65535 {
			add("host port %d out of range", p.Host)
		}
		if p.Protocol != "tcp" && p.Protocol != "udp" {
			add("port protocol %q must be tcp or udp", p.Protocol)
		}
		k := fmt.Sprintf("%d/%s", p.Host, p.Protocol)
		if p.Host != 0 && seenHost[k] {
			add("host port %s is used twice", k)
		}
		seenHost[k] = true
	}
	for _, v := range a.Volumes {
		if !isAbsClean(v.Host) {
			add("host path %q must be an absolute path", v.Host)
		}
		if !isAbsClean(v.Container) {
			add("container path %q must be an absolute path", v.Container)
		}
	}
	for _, e := range a.Env {
		if !envRe.MatchString(e.Key) {
			add("environment variable name %q is not valid", e.Key)
		}
	}
	for _, d := range a.Devices {
		if !strings.HasPrefix(d, "/dev/") || strings.ContainsAny(d, " \n\t") {
			add("device %q must start with /dev/", d)
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

func isAbsClean(p string) bool {
	if !strings.HasPrefix(p, "/") || strings.ContainsAny(p, ":\n\t") {
		return false
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return false
		}
	}
	return path.Clean(p) != ""
}
