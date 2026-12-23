package store

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Spacegoose02/procyon/internal/apps"
)

// ParseCompose converts a docker compose file into a Procyon template.
// It understands CasaOS app-store metadata (x-casaos) and CasaOS variables
// ($AppID, $TZ, $PUID, $PGID). name is used when the file has no name.
//
// A single service with an image becomes a normal app with form fields.
// Anything more complex (several services, build:, extends:, configs)
// becomes a stack app holding the compose YAML.
func ParseCompose(data []byte, name string) (*Template, error) {
	var doc map[string]any
	data = []byte(defaultVarRe.ReplaceAllStringFunc(string(data), func(m string) string {
		sub := defaultVarRe.FindStringSubmatch(m)
		if casaosVarRe.MatchString(m) {
			return m // handled later
		}
		return sub[3]
	}))
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("compose YAML: %v", err)
	}
	svcs, _ := doc["services"].(map[string]any)
	if len(svcs) == 0 {
		return nil, errors.New("compose file has no services")
	}
	if n, ok := doc["name"].(string); ok && n != "" && !strings.Contains(n, "$") {
		name = n
	}
	meta, _ := doc["x-casaos"].(map[string]any)
	main := str(meta["main"])
	if _, ok := svcs[main]; !ok {
		main = ""
		for n := range svcs {
			if main == "" || n < main {
				main = n
			}
		}
		if len(svcs) > 1 { // prefer the service named like the app
			if _, ok := svcs[name]; ok {
				main = name
			}
		}
	}
	if name == "" || strings.HasPrefix(name, "docker-compose") || name == "compose" {
		name = main
	}
	name = SafeName(name)

	t := &Template{}
	t.Name = name
	t.Title = localized(meta["title"])
	if t.Title == "" {
		t.Title = name
	}
	t.Description = strings.TrimSpace(firstNonEmpty(localized(meta["description"]), localized(meta["tagline"])))
	t.Icon = str(meta["icon"])
	t.Category = str(meta["category"])
	t.Project = firstNonEmpty(str(meta["project_url"]), str(meta["website"]))
	t.WebUIPath = str(meta["index"])
	if t.WebUIPath == "/" {
		t.WebUIPath = ""
	}
	portMap := casaosVars(str(meta["port_map"]), name)

	// Prefer prebuilt images: a store install has no source to build from.
	for _, sv := range svcs {
		if m, _ := sv.(map[string]any); m != nil && str(m["image"]) != "" {
			delete(m, "build")
		}
	}
	svc, _ := svcs[main].(map[string]any)
	if len(svcs) > 1 || !simpleService(svc) {
		// Stack: keep the compose, with CasaOS variables substituted and
		// container_name values that would clash removed.
		// Relative bind mounts would land inside Procyon's app folder, which
		// is deleted on remove; move them under appdata instead.
		for _, sv := range svcs {
			m, _ := sv.(map[string]any)
			if m == nil {
				continue
			}
			for i, v := range list(m["volumes"]) {
				switch vv := v.(type) {
				case string:
					if strings.HasPrefix(vv, "./") || strings.HasPrefix(vv, "../") {
						m["volumes"].([]any)[i] = "{{APPDATA}}/" + name + "/" + strings.TrimLeft(vv, "./")
					}
				case map[string]any:
					if src := str(vv["source"]); strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") {
						vv["source"] = "{{APPDATA}}/" + name + "/" + strings.TrimLeft(src, "./")
					}
				}
			}
		}
		out := map[string]any{}
		for k, v := range doc {
			if !strings.HasPrefix(k, "x-") && k != "name" {
				out[k] = v
			}
		}
		b, err := yaml.Marshal(out)
		if err != nil {
			return nil, err
		}
		t.Compose = casaosVars(string(b), name)
		if p, err := strconv.Atoi(portMap); err == nil {
			t.WebUIPort = p
		} else {
			t.WebUIPort = firstPublished(svc)
		}
		return t, nil
	}

	t.Image = casaosVars(str(svc["image"]), name)
	t.Privileged, _ = svc["privileged"].(bool)
	t.Restart = str(svc["restart"])
	if l, _ := apps.LimitsFromService(svc); !l.IsZero() {
		t.Limits = &l
	}
	if nm := str(svc["network_mode"]); nm == "host" || nm == "none" {
		t.Network = nm
	} else if nm == "bridge" {
		t.Network = ""
	}
	descs := serviceDescs(svc)

	for _, p := range list(svc["ports"]) {
		for _, port := range parsePort(p) {
			port.Desc = descs["port:"+strconv.Itoa(port.Container)]
			t.Ports = append(t.Ports, port)
		}
	}
	for _, v := range list(svc["volumes"]) {
		vol, ok := parseVolume(v, name)
		if !ok {
			continue
		}
		vol.Desc = descs["vol:"+vol.Container]
		t.Volumes = append(t.Volumes, vol)
	}
	for _, e := range envList(svc["environment"]) {
		e.Value = casaosVars(e.Value, name)
		if e.Key == "TZ" {
			e.Value = "{{TZ}}"
		}
		e.Desc = descs["env:"+e.Key]
		t.Env = append(t.Env, e)
	}
	for _, d := range list(svc["devices"]) {
		ds := str(d)
		if strings.HasPrefix(ds, "/dev/dri") {
			t.GPU = apps.GPUIntel
			continue
		}
		t.Devices = append(t.Devices, ds)
	}
	if usesNvidia(svc) {
		t.GPU = apps.GPUNvidia
	}
	if p, err := strconv.Atoi(portMap); err == nil {
		t.WebUIPort = p
	} else {
		t.WebUIPort = firstPublished(svc)
	}
	return t, nil
}

// simpleService reports whether a service maps cleanly onto the form.
func simpleService(svc map[string]any) bool {
	if svc == nil || str(svc["image"]) == "" {
		return false
	}
	allowed := map[string]bool{"image": true, "container_name": true, "restart": true, "ports": true,
		"volumes": true, "environment": true, "devices": true, "privileged": true, "network_mode": true,
		"deploy": true, "cpus": true, "mem_limit": true, "x-casaos": true}
	// Anything else (command, entrypoint, user, cap_add, healthcheck, labels,
	// hostname, ...) can't be expressed by the form, so keep it as a stack
	// rather than silently dropping it.
	for k := range svc {
		if !allowed[k] {
			return false
		}
	}
	if _, ok := apps.LimitsFromService(svc); !ok {
		return false // a limit the form can't show
	}
	if nm := str(svc["network_mode"]); nm != "" && nm != "host" && nm != "bridge" && nm != "none" {
		return false
	}
	return true
}

// defaultVarRe matches ${VAR}, ${VAR:-default} and ${VAR-default}.
var defaultVarRe = regexp.MustCompile(`\$\{([A-Za-z_][A-Za-z0-9_]*)(:?-([^}]*))?\}`)

var casaosVarRe = regexp.MustCompile(`\$\{?(AppID|TZ|PUID|PGID)\}?`)

// casaosVars substitutes the variables CasaOS injects into store apps.
func casaosVars(s, appID string) string {
	s = strings.ReplaceAll(s, "/DATA/AppData", "{{APPDATA}}")
	return casaosVarRe.ReplaceAllStringFunc(s, func(m string) string {
		switch strings.Trim(m, "${}") {
		case "AppID":
			return appID
		case "TZ":
			return "{{TZ}}"
		case "PUID", "PGID":
			return "1000"
		}
		return m
	})
}

func parsePort(v any) []apps.Port {
	switch p := v.(type) {
	case map[string]any: // long syntax
		c, _ := strconv.Atoi(str(p["target"]))
		h, _ := strconv.Atoi(str(p["published"]))
		proto := firstNonEmpty(str(p["protocol"]), "tcp")
		if c == 0 {
			return nil
		}
		return []apps.Port{{Host: h, Container: c, Protocol: proto}}
	default:
		s := str(v)
		proto := "tcp"
		if i := strings.LastIndex(s, "/"); i >= 0 {
			proto, s = s[i+1:], s[:i]
		}
		parts := strings.Split(s, ":")
		cont := parts[len(parts)-1]
		host := ""
		if len(parts) >= 2 {
			host = parts[len(parts)-2] // ignore an IP prefix
		}
		// Ranges like 8000-8010 aren't supported by the form; take the first.
		c, _ := strconv.Atoi(strings.SplitN(cont, "-", 2)[0])
		h, _ := strconv.Atoi(strings.SplitN(host, "-", 2)[0])
		if c == 0 {
			return nil
		}
		return []apps.Port{{Host: h, Container: c, Protocol: proto}}
	}
}

func parseVolume(v any, appID string) (apps.Volume, bool) {
	var host, cont, mode string
	switch m := v.(type) {
	case map[string]any:
		if t := str(m["type"]); t != "" && t != "bind" {
			return apps.Volume{}, false
		}
		host, cont = str(m["source"]), str(m["target"])
		if ro, _ := m["read_only"].(bool); ro {
			mode = "ro"
		}
	default:
		parts := strings.Split(str(v), ":")
		if len(parts) < 2 {
			return apps.Volume{}, false // anonymous volume
		}
		host, cont = parts[0], parts[1]
		if len(parts) > 2 {
			mode = parts[2]
		}
	}
	host = mapHostPath(casaosVars(host, appID))
	if strings.HasPrefix(host, "./") {
		host = "{{APPDATA}}/" + appID + "/" + strings.TrimPrefix(host, "./")
	}
	if !strings.HasPrefix(host, "/") && !strings.HasPrefix(host, "{{APPDATA}}") {
		// Named volume: keep data under appdata instead.
		host = "{{APPDATA}}/" + appID + "/" + host
	}
	return apps.Volume{Host: host, Container: cont, ReadOnly: strings.Contains(mode, "ro")}, true
}

func envList(v any) []apps.Env {
	var res []apps.Env
	switch e := v.(type) {
	case map[string]any:
		for k, val := range e {
			res = append(res, apps.Env{Key: k, Value: str(val)})
		}
	case []any:
		for _, item := range e {
			k, val, _ := strings.Cut(str(item), "=")
			res = append(res, apps.Env{Key: k, Value: val})
		}
	}
	sortEnv(res)
	return res
}

func sortEnv(e []apps.Env) {
	for i := 1; i < len(e); i++ {
		for j := i; j > 0 && e[j].Key < e[j-1].Key; j-- {
			e[j], e[j-1] = e[j-1], e[j]
		}
	}
}

// serviceDescs reads CasaOS per-field descriptions from a service's x-casaos.
func serviceDescs(svc map[string]any) map[string]string {
	res := map[string]string{}
	meta, _ := svc["x-casaos"].(map[string]any)
	for _, kind := range []struct{ key, prefix, field string }{
		{"ports", "port:", "container"}, {"volumes", "vol:", "container"}, {"envs", "env:", "container"},
	} {
		for _, it := range list(meta[kind.key]) {
			m, _ := it.(map[string]any)
			if m == nil {
				continue
			}
			res[kind.prefix+str(m[kind.field])] = localized(m["description"])
		}
	}
	return res
}

func usesNvidia(svc map[string]any) bool {
	b, _ := yaml.Marshal(svc["deploy"])
	return strings.Contains(string(b), "nvidia") || strings.Contains(str(svc["runtime"]), "nvidia")
}

func firstPublished(svc map[string]any) int {
	for _, p := range list(svc["ports"]) {
		for _, port := range parsePort(p) {
			if port.Host != 0 {
				return port.Host
			}
		}
	}
	return 0
}

// localized picks English from CasaOS {en_us: "..."} maps.
func localized(v any) string {
	switch m := v.(type) {
	case map[string]any:
		for _, k := range []string{"en_us", "en_US", "en"} {
			if s := str(m[k]); s != "" {
				return s
			}
		}
		for _, val := range m {
			return str(val)
		}
	}
	return str(v)
}

func str(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(x)
	default:
		return strings.TrimSpace(fmt.Sprint(x))
	}
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

func firstNonEmpty(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// ParseComposeFile reads a compose file from disk; the folder name is the
// fallback app name (CasaOS stores apps as /var/lib/casaos/apps/<name>/).
func ParseComposeFile(path string) (*Template, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	dir := path[:strings.LastIndex(path, "/")]
	return ParseCompose(b, dir[strings.LastIndex(dir, "/")+1:])
}
