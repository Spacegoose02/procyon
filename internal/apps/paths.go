package apps

import (
	"path"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// HostPaths lists the absolute host paths an app bind-mounts: its volumes,
// or for a stack the bind sources in its compose file. Named volumes and
// relative paths are left out. Sorted, without duplicates.
func (a *App) HostPaths() []string {
	seen := map[string]bool{}
	add := func(p string) {
		p = strings.TrimSpace(p)
		if strings.HasPrefix(p, "/") && !strings.Contains(p, "$") {
			seen[path.Clean(p)] = true
		}
	}
	if !a.IsStack() {
		for _, v := range a.Volumes {
			add(v.Host)
		}
	} else {
		var doc struct {
			Services map[string]struct {
				Volumes []any `yaml:"volumes"`
			} `yaml:"services"`
		}
		_ = yaml.Unmarshal([]byte(a.Compose), &doc)
		for _, s := range doc.Services {
			for _, v := range s.Volumes {
				switch v := v.(type) {
				case string:
					src, _, _ := strings.Cut(v, ":")
					add(src)
				case map[string]any:
					if src, ok := v["source"].(string); ok && (v["type"] == nil || v["type"] == "bind") {
						add(src)
					}
				}
			}
		}
	}
	res := make([]string, 0, len(seen))
	for p := range seen {
		res = append(res, p)
	}
	sort.Strings(res)
	return res
}

// Under reports whether p is dir or inside it.
func Under(p, dir string) bool {
	p, dir = path.Clean(p), path.Clean(dir)
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// Repoint returns a copy of the app with every host path at or under from
// moved to the same place under to. In a stack, every occurrence of the
// folder in the compose file is changed (bind sources, and environment
// values that name the folder), but not longer names that only start the
// same way (/srv/appdata/plex2 when moving /srv/appdata/plex).
func (a App) Repoint(from, to string) App {
	from, to = path.Clean(from), path.Clean(to)
	b := a
	if !a.IsStack() {
		b.Volumes = append([]Volume(nil), a.Volumes...)
		for i, v := range b.Volumes {
			if Under(v.Host, from) {
				b.Volumes[i].Host = to + strings.TrimPrefix(path.Clean(v.Host), from)
			}
		}
		return b
	}
	re := regexp.MustCompile(`(^|[^A-Za-z0-9_.\-/~])` + regexp.QuoteMeta(from) + `([/:"'\s,\]}]|$)`)
	// Matches can share a boundary character, so repeat until nothing changes.
	s := a.Compose
	for i := 0; i < 8; i++ {
		n := re.ReplaceAllString(s, "${1}"+strings.ReplaceAll(to, "$", "$$")+"${2}")
		if n == s {
			break
		}
		s = n
	}
	b.Compose = s
	return b
}
