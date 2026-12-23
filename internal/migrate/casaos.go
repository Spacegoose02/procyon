// Package migrate adopts apps from other home-server managers into Procyon.
// Today that is CasaOS: each installed CasaOS app is a compose project in
// /var/lib/casaos/apps/<name>/docker-compose.yml. Migrating one stops the
// CasaOS copy and starts a Procyon app that uses exactly the same data
// folders and named volumes, so nothing is copied or deleted.
package migrate

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/store"
)

// DefaultCasaOSDir is where CasaOS keeps installed apps.
const DefaultCasaOSDir = "/var/lib/casaos/apps"

// composeFileName is the file CasaOS writes for each installed app.
const composeFileName = "docker-compose.yml"

// Modes for a converted app.
const (
	ModeApp   = "app"   // single container, editable in the Procyon form
	ModeStack = "stack" // raw compose YAML (multi-container or uses extra keys)
)

// projectRe matches compose project names (docker compose's own rule).
var projectRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// parseCompose converts single-service compose into a form-mode template.
// It returns a stack whenever the form can't express the service, so
// nothing is dropped.
var parseCompose = store.ParseCompose

// Converted is a CasaOS app turned into a Procyon app, ready to save.
type Converted struct {
	App      apps.App
	Project  string   // CasaOS compose project name
	Services []string // service names in the CasaOS compose file
	Mode     string
	Warnings []string
}

// volumeExists reports whether a docker volume exists. Injected for tests.
type volumeExists func(name string) bool

// Convert reads an installed CasaOS compose file and returns the Procyon app
// that reproduces it. Paths, ports, env and volumes are kept exactly: CasaOS
// stores the file with variables already filled in.
func Convert(composePath string, hasVolume volumeExists) (*Converted, error) {
	src, err := os.ReadFile(composePath)
	if err != nil {
		return nil, err
	}
	doc, err := readDoc(src, composePath)
	if err != nil {
		return nil, err
	}
	if p, err := filepath.Abs(composePath); err == nil {
		composePath = p
	}
	dir := filepath.Dir(composePath)

	project, _ := doc["name"].(string)
	if project == "" {
		project = filepath.Base(dir)
	}
	project = strings.ToLower(project)
	if !projectRe.MatchString(project) {
		return nil, fmt.Errorf("compose project name %q is not valid", project)
	}

	// CasaOS keeps $AppID, $PUID, $PGID and $TZ in the saved file and sets
	// them when it runs compose. Procyon doesn't, so fill them in now:
	// otherwise /DATA/AppData/$AppID/x becomes /DATA/AppData/x.
	if casaVarRe.Match(src) {
		meta, _ := doc["x-casaos"].(map[string]any)
		storeID, _ := meta["store_app_id"].(string)
		appID := pickAppID(src, project, storeID, filepath.Base(dir))
		if doc, err = readDoc(fillCasaVars(src, appID), composePath); err != nil {
			return nil, err
		}
	}

	svcs, _ := doc["services"].(map[string]any)
	if len(svcs) == 0 {
		return nil, errors.New("no services in the compose file")
	}
	names := make([]string, 0, len(svcs))
	for n := range svcs {
		names = append(names, n)
	}
	sort.Strings(names)

	meta, _ := doc["x-casaos"].(map[string]any)
	c := &Converted{Project: project, Services: names}
	a := &c.App
	a.Title = localized(meta["title"])
	a.Name = nameFor(a.Title, project)
	a.Icon, _ = meta["icon"].(string)
	a.Description = firstLine(localized(meta["tagline"]))
	if a.Description == "" {
		a.Description = firstLine(localized(meta["description"]))
	}
	a.WebUIPort = atoi(meta["port_map"])
	if idx, _ := meta["index"].(string); idx != "" && idx != "/" {
		a.WebUIPath = idx
	}

	main, _ := meta["main"].(string)
	if _, ok := svcs[main]; !ok {
		main = names[0]
	}

	// Clean the document so it runs the same way under a new project name.
	delete(doc, "name")
	delete(doc, "x-casaos")
	for _, n := range names {
		svc, ok := svcs[n].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("service %q is not a mapping", n)
		}
		delete(svc, "x-casaos")
		absolutize(svc, dir)
		if _, ok := svc["image"].(string); !ok {
			return nil, fmt.Errorf("service %q has no image (CasaOS apps built from source can't be migrated)", n)
		}
	}
	named := pinVolumes(doc, project, hasVolume)
	unpinNetworks(doc, project)
	if s, ok := svcs[main].(map[string]any); ok {
		a.Image, _ = s["image"].(string)
	}

	if len(names) == 1 && len(named) == 0 {
		if app, ok := asFormApp(doc, names[0], project, a); ok {
			c.App, c.Mode = *app, ModeApp
			return c, nil
		}
	}

	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	a.Compose = string(out)
	a.Restart = "unless-stopped"
	c.Mode = ModeStack
	if len(named) > 0 {
		c.Warnings = append(c.Warnings, "Keeps using the existing Docker volumes: "+strings.Join(named, ", "))
	}
	return c, nil
}

// asFormApp tries to express a single-service app as a normal Procyon app
// through store.ParseCompose. It returns false when that would lose anything.
func asFormApp(doc map[string]any, svcName, project string, meta *apps.App) (*apps.App, bool) {
	svc := doc["services"].(map[string]any)[svcName].(map[string]any)
	// Drop keys CasaOS adds that change nothing for the user.
	delete(svc, "cpu_shares")
	if l, ok := svc["labels"].(map[string]any); ok {
		delete(l, "icon")
		if len(l) == 0 {
			delete(svc, "labels")
		}
	}
	for _, k := range []string{"command", "entrypoint", "networks"} {
		if isEmpty(svc[k]) {
			delete(svc, k)
		}
	}
	if hn, _ := svc["hostname"].(string); hn == "" || hn == svcName || hn == meta.Name || hn == project {
		delete(svc, "hostname")
	}
	if nets, ok := doc["networks"].(map[string]any); ok && len(nets) <= 1 {
		if _, onlyDefault := nets["default"]; onlyDefault || len(nets) == 0 {
			delete(doc, "networks")
		}
	}
	b, err := yaml.Marshal(doc)
	if err != nil {
		return nil, false
	}
	t, err := parseCompose(b, meta.Name)
	if err != nil || t == nil || t.App.IsStack() {
		return nil, false
	}
	app := t.App
	// Migration keeps CasaOS's real values. The store parser turns them
	// into template placeholders ({{APPDATA}}, {{TZ}}), so put them back.
	app.Name = meta.Name
	for i := range app.Volumes {
		app.Volumes[i].Host = strings.ReplaceAll(app.Volumes[i].Host, "{{APPDATA}}", "/DATA/AppData")
	}
	orig := map[string]string{}
	switch env := svc["environment"].(type) {
	case map[string]any:
		for k, v := range env {
			if v != nil {
				orig[k] = fmt.Sprint(v)
			}
		}
	case []any:
		for _, e := range env {
			if k, v, ok := strings.Cut(fmt.Sprint(e), "="); ok {
				orig[k] = v
			}
		}
	}
	for i, e := range app.Env {
		if v, ok := orig[e.Key]; ok {
			app.Env[i].Value = v
		}
	}
	if strings.Contains(fmt.Sprint(app.Volumes, app.Env, app.Devices, app.Image), "{{") {
		return nil, false // a placeholder we can't resolve to the real value
	}
	for _, kv := range [][2]*string{{&app.Title, &meta.Title}, {&app.Icon, &meta.Icon},
		{&app.Description, &meta.Description}, {&app.WebUIPath, &meta.WebUIPath}} {
		if *kv[1] != "" {
			*kv[0] = *kv[1]
		}
	}
	dropHostSizedLimit(&app, hostMemoryMiB())
	if meta.WebUIPort != 0 {
		app.WebUIPort = meta.WebUIPort
	}
	return &app, true
}

// dropHostSizedLimit removes a memory limit of (nearly) all the server's
// memory, which CasaOS writes for apps the user never limited.
func dropHostSizedLimit(a *apps.App, hostMiB int) {
	if a.Limits != nil && hostMiB > 0 && a.Limits.MemoryMiB >= hostMiB*9/10 {
		a.Limits.MemoryMiB = 0
	}
	if a.Limits != nil && a.Limits.IsZero() {
		a.Limits = nil
	}
}

func hostMemoryMiB() int {
	b, _ := os.ReadFile("/proc/meminfo")
	var kb int
	if _, err := fmt.Sscanf(string(b), "MemTotal: %d kB", &kb); err != nil {
		return 0
	}
	return kb / 1024
}

// absolutize makes relative bind sources and env files absolute against the
// CasaOS app folder, because the Procyon copy lives in a different folder.
func absolutize(svc map[string]any, dir string) {
	abs := func(p string) string {
		if strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") || p == "." {
			return filepath.Join(dir, p)
		}
		return p
	}
	if vols, ok := svc["volumes"].([]any); ok {
		for i, v := range vols {
			switch v := v.(type) {
			case string:
				parts := strings.SplitN(v, ":", 2)
				if len(parts) == 2 {
					vols[i] = abs(parts[0]) + ":" + parts[1]
				}
			case map[string]any:
				if s, ok := v["source"].(string); ok {
					v["source"] = abs(s)
				}
			}
		}
	}
	switch ef := svc["env_file"].(type) {
	case string:
		svc["env_file"] = abs(ef)
	case []any:
		for i, e := range ef {
			switch e := e.(type) {
			case string:
				ef[i] = abs(e)
			case map[string]any:
				if p, ok := e["path"].(string); ok {
					e["path"] = abs(p)
				}
			}
		}
	}
}

// pinVolumes points every named volume at the volume CasaOS created
// (<project>_<key> unless it set a name), so data carries over. It returns
// the docker volume names in use.
func pinVolumes(doc map[string]any, project string, hasVolume volumeExists) []string {
	vols, _ := doc["volumes"].(map[string]any)
	var names []string
	for _, key := range sortedKeys(vols) {
		v, _ := vols[key].(map[string]any)
		if v == nil {
			v = map[string]any{}
		}
		name, _ := v["name"].(string)
		if name == "" {
			name = project + "_" + key
		}
		if ext, _ := v["external"].(bool); !ext && hasVolume != nil && hasVolume(name) {
			// The volume exists and belongs to the old project: use it as is.
			v = map[string]any{"name": name, "external": true}
		} else {
			v["name"] = name
		}
		vols[key] = v
		names = append(names, name)
	}
	return names
}

// unpinNetworks lets the new project create its own networks: names like
// <project>_default that CasaOS wrote into the file belong to the old one.
func unpinNetworks(doc map[string]any, project string) {
	nets, _ := doc["networks"].(map[string]any)
	for key, v := range nets {
		n, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if ext, _ := n["external"].(bool); ext {
			continue
		}
		if name, _ := n["name"].(string); name == project+"_"+key {
			delete(n, "name")
		}
		delete(n, "external") // compose-go writes external: false
		if ipam, ok := n["ipam"].(map[string]any); ok && len(ipam) == 0 {
			delete(n, "ipam")
		}
		if len(n) == 0 {
			nets[key] = nil
		}
	}
}

func readDoc(src []byte, path string) (map[string]any, error) {
	var doc map[string]any
	if err := yaml.Unmarshal(src, &doc); err != nil {
		return nil, fmt.Errorf("reading %s: %v", path, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("%s is empty", path)
	}
	return doc, nil
}

// casaVarRe matches the variables CasaOS sets when it runs an app's compose
// file: $AppID or ${AppID}, and the same for PUID, PGID and TZ.
var casaVarRe = regexp.MustCompile(`\$(?:\{(AppID|PUID|PGID|TZ)\}|(AppID|PUID|PGID|TZ)\b)`)

// appIDPathRe finds host paths that use $AppID, such as /DATA/AppData/$AppID/config.
var appIDPathRe = regexp.MustCompile(`/[^\s"':,\]}]*\$\{?AppID\}?[^\s"':,\]}]*`)

// pathExists and hostTimezone look at this machine. Replaced in tests.
var (
	pathExists = func(p string) bool {
		_, err := os.Stat(p)
		return err == nil
	}
	hostTimezone = func() string {
		if b, err := os.ReadFile("/etc/timezone"); err == nil && strings.TrimSpace(string(b)) != "" {
			return strings.TrimSpace(string(b))
		}
		if l, err := os.Readlink("/etc/localtime"); err == nil {
			if _, tz, ok := strings.Cut(l, "/zoneinfo/"); ok && tz != "" {
				return tz
			}
		}
		return "Etc/UTC"
	}
)

// pickAppID works out what CasaOS set $AppID to. That is normally the
// compose project, but the data folders decide: the candidate whose
// $AppID paths exist on this machine wins, and the project wins a tie.
func pickAppID(src []byte, candidates ...string) string {
	paths := appIDPathRe.FindAllString(string(src), -1)
	best, bestN := "", -1
	seen := map[string]bool{}
	for _, c := range candidates {
		if c == "" || seen[c] {
			continue
		}
		seen[c] = true
		n := 0
		for _, p := range paths {
			if pathExists(string(fillCasaVars([]byte(p), c))) {
				n++
			}
		}
		if n > bestN {
			best, bestN = c, n
		}
	}
	return best
}

// fillCasaVars puts CasaOS's values in place of its variables. PUID and
// PGID are CasaOS's defaults; TZ is this machine's time zone.
func fillCasaVars(src []byte, appID string) []byte {
	return casaVarRe.ReplaceAllFunc(src, func(m []byte) []byte {
		switch strings.Trim(string(m), "${}") {
		case "AppID":
			return []byte(appID)
		case "PUID", "PGID":
			return []byte("1000")
		case "TZ":
			return []byte(hostTimezone())
		}
		return m
	})
}

// nameFor picks the Procyon app name: the name the app had in the CasaOS
// dashboard (its title), because CasaOS gives custom apps generated project
// names such as excellent_tanthep. The project is the fallback when the
// title has no usable letters.
func nameFor(title, project string) string {
	if n := appName(title); n != "app" && title != "" {
		return n
	}
	return appName(project)
}

// appName turns a compose project name into a valid Procyon app name.
func appName(project string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(project) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	s := strings.Trim(b.String(), "-_")
	if len(s) > 63 {
		s = s[:63]
	}
	if s == "" {
		s = "app"
	}
	return s
}

// localized picks English text from CasaOS's {en_US: ..., zh_CN: ...} maps.
func localized(v any) string {
	switch v := v.(type) {
	case string:
		return strings.TrimSpace(v)
	case map[string]any:
		for _, k := range []string{"en_us", "en_US", "en_GB", "en"} {
			if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
		for _, k := range sortedKeys(v) {
			if s, ok := v[k].(string); ok && strings.TrimSpace(s) != "" {
				return strings.TrimSpace(s)
			}
		}
	}
	return ""
}

func firstLine(s string) string {
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return strings.TrimSpace(s)
}

func atoi(v any) int {
	switch v := v.(type) {
	case int:
		return v
	case string:
		n, _ := strconv.Atoi(strings.TrimSpace(v))
		return n
	}
	return 0
}

func isEmpty(v any) bool {
	switch v := v.(type) {
	case nil:
		return true
	case []any:
		return len(v) == 0
	case map[string]any:
		return len(v) == 0
	case string:
		return v == ""
	}
	return false
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
