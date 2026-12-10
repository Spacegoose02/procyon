package bundles

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/Spacegoose02/procyon/internal/apps"
	"github.com/Spacegoose02/procyon/internal/shares"
)

// Plan is exactly what an install will do. The form shows it before the
// user confirms, and Install carries it out.
type Plan struct {
	Bundle string `json:"bundle"`
	Title  string `json:"title"`
	// Apps are the filled-in apps to install, in bundle order.
	Apps []apps.App `json:"apps"`
	// Skipped are selected apps that this bundle already installed earlier
	// (a second run finishes an install that stopped half way).
	Skipped []string `json:"skipped,omitempty"`
	Folders []Folder `json:"folders"`
	Network string   `json:"network,omitempty"`
	// NetworkExists is true when the network is already there.
	NetworkExists bool           `json:"networkExists,omitempty"`
	Shares        []shares.Share `json:"shares,omitempty"`
	// SharesExisting are bundle shares that already exist and are left alone.
	SharesExisting []string          `json:"sharesExisting,omitempty"`
	Paths          map[string]string `json:"paths"`
	PUID           int               `json:"puid"`
	PGID           int               `json:"pgid"`
	Notes          []string          `json:"notes,omitempty"`
	Warnings       []string          `json:"warnings,omitempty"`
	// Source is the store source of a community bundle.
	Source string `json:"source,omitempty"`

	// secrets are the passwords generated for this install. They are in
	// the apps' compose and env, and Redacted hides them.
	secrets []string
}

// Redacted returns a copy of the plan with the generated secrets hidden, for
// showing it. An install makes new ones.
func (p *Plan) Redacted() *Plan {
	c := *p
	if len(p.secrets) == 0 {
		return &c
	}
	pairs := []string{}
	for _, s := range p.secrets {
		pairs = append(pairs, s, "(generated)")
	}
	r := strings.NewReplacer(pairs...)
	c.Apps = slices.Clone(p.Apps)
	for i := range c.Apps {
		c.Apps[i].Compose = r.Replace(c.Apps[i].Compose)
		c.Apps[i].Env = slices.Clone(c.Apps[i].Env)
		for j := range c.Apps[i].Env {
			c.Apps[i].Env[j].Value = r.Replace(c.Apps[i].Env[j].Value)
		}
	}
	return &c
}

// Folder is one folder the install needs.
type Folder struct {
	Path   string `json:"path"`
	Exists bool   `json:"exists,omitempty"`
}

// resolveDefaults fills the request's blanks with the bundle's defaults.
func (m *Module) resolveDefaults(b *Bundle, req *Request) {
	if len(req.Apps) == 0 {
		for _, a := range b.Apps {
			if a.Default {
				req.Apps = append(req.Apps, a.Name)
			}
		}
	}
	if req.Paths == nil {
		req.Paths = map[string]string{}
	}
	for _, p := range b.Paths {
		if strings.TrimSpace(req.Paths[p.Key]) == "" {
			req.Paths[p.Key] = m.defaultPath(p.Default)
		} else {
			req.Paths[p.Key] = strings.TrimSpace(req.Paths[p.Key])
		}
	}
	if req.PUID == 0 {
		req.PUID = DefaultPUID
	}
	if req.PGID == 0 {
		req.PGID = DefaultPGID
	}
}

// defaultPath fills {{POOL}} in a path default.
func (m *Module) defaultPath(def string) string {
	pool := "/srv"
	if m.PoolPath != nil {
		if p := m.PoolPath(); p != "" {
			pool = strings.TrimRight(p, "/")
		}
	}
	return strings.ReplaceAll(def, "{{POOL}}", pool)
}

// Plan checks a request and works out everything an install would do,
// without changing anything. All problems are returned together.
func (m *Module) Plan(ctx context.Context, id string, req Request) (*Plan, error) {
	b, err := m.find(ctx, id)
	if err != nil {
		return nil, err
	}
	m.resolveDefaults(b, &req)
	var errs []string
	add := func(f string, a ...any) { errs = append(errs, fmt.Sprintf(f, a...)) }

	p := &Plan{Bundle: b.ID, Title: b.Title, Source: b.Source, Paths: req.Paths, PUID: req.PUID, PGID: req.PGID, Folders: []Folder{}, Apps: []apps.App{}}

	// Which apps.
	selected := map[string]bool{}
	for _, n := range req.Apps {
		if !slices.ContainsFunc(b.Apps, func(mb Member) bool { return mb.Name == n }) {
			add("%q is not part of %s", n, b.Title)
		}
		selected[n] = true
	}
	if len(selected) == 0 {
		add("choose at least one app")
	}
	for n := range req.Ports {
		if !selected[n] {
			add("a port is set for %q, which isn't being installed", n)
		}
	}

	// Paths, IDs and GPU.
	keys := map[string]bool{}
	for _, pv := range b.Paths {
		keys[pv.Key] = true
		if err := validPath(req.Paths[pv.Key]); err != nil {
			add("%s: %v", pv.Label, err)
		}
	}
	for k := range req.Paths {
		if !keys[k] {
			add("unknown folder %q", k)
		}
	}
	if req.PUID < 1 || req.PUID > 65534 || req.PGID < 1 || req.PGID > 65534 {
		add("user and group IDs must be between 1 and 65534")
	}
	switch req.GPU {
	case apps.GPUNone, apps.GPUNvidia, apps.GPUIntel, apps.GPUAMD:
	default:
		add("gpu must be nvidia, intel, amd or empty")
	}
	if len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}

	st, _ := m.loadState()
	earlier := st.Installs[b.ID]
	existing, err := m.Apps.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("listing apps: %w", err)
	}
	usedPorts := map[string]string{} // "8080/tcp" → app name
	installed := map[string]bool{}
	for _, a := range existing {
		installed[a.Name] = true
		if a.IsStack() || a.Network == "host" {
			continue
		}
		for _, pt := range a.Ports {
			if pt.Host != 0 {
				usedPorts[fmt.Sprintf("%d/%s", pt.Host, pt.Protocol)] = a.Name
			}
		}
	}

	secrets := map[string]string{}
	for _, mb := range b.Apps {
		for _, s := range secretRe.FindAllString(mb.Compose+fmt.Sprint(mb.Env), -1) {
			if _, ok := secrets[s]; !ok {
				secrets[s] = randomSecret()
				p.secrets = append(p.secrets, secrets[s])
			}
		}
	}
	repl := m.replacer(req, secrets)
	var memberFolders []string
	for _, mb := range b.Apps {
		if !selected[mb.Name] {
			continue
		}
		if installed[mb.Name] {
			if earlier != nil && slices.Contains(earlier.Apps, mb.Name) {
				p.Skipped = append(p.Skipped, mb.Name)
				continue
			}
			add("an app named %s is already installed; untick it, or remove or rename the existing one", mb.Name)
			continue
		}
		a := fill(mb, repl)
		memberFolders = append(memberFolders, mb.Folders...)
		if b.Network != "" && a.Network == "" && !a.IsStack() {
			a.Network = b.Network
		}
		if mb.HWAccel && !a.IsStack() {
			a.GPU = req.GPU
		}
		if port, ok := req.Ports[mb.Name]; ok {
			if err := movePort(&a, port); err != nil {
				add("%s: %v", mb.Name, err)
			}
		}
		if left := placeholderRe.FindString(a.Compose + fmt.Sprint(a.Volumes, a.Env)); left != "" {
			add("%s: placeholder %s was not filled", mb.Name, left)
		}
		a.Normalize()
		if err := a.Validate(); err != nil {
			add("%s: %v", mb.Name, err)
		}
		for _, pt := range a.Ports {
			if pt.Host == 0 {
				continue
			}
			k := fmt.Sprintf("%d/%s", pt.Host, pt.Protocol)
			if other, ok := usedPorts[k]; ok {
				add("%s: host port %s is already used by %s; change the port or untick an app", mb.Name, k, other)
				continue
			}
			usedPorts[k] = a.Name
			if m.PortFree != nil && !m.PortFree(pt.Host, pt.Protocol) {
				p.Warnings = append(p.Warnings, fmt.Sprintf("%s: port %s seems to be in use on this server by something outside Procyon", a.Name, k))
			}
		}
		if a.GPU == apps.GPUNvidia && m.NvidiaReady != nil && !m.NvidiaReady() {
			add("%s: NVIDIA needs nvidia-container-toolkit, which isn't installed", a.Name)
		}
		p.Apps = append(p.Apps, a)
	}
	if len(p.Apps) == 0 && len(p.Skipped) > 0 && len(errs) == 0 {
		add("every app you chose is already installed")
	}

	// Folders: the chosen roots first, then the bundle's subfolders.
	seen := map[string]bool{}
	addFolder := func(f string) {
		if seen[f] {
			return
		}
		seen[f] = true
		if err := checkResolved(f); err != nil {
			add("%v", err)
			return
		}
		_, err := os.Stat(f)
		p.Folders = append(p.Folders, Folder{Path: f, Exists: err == nil})
		if err == nil {
			if uid, gid, ok := owner(f); ok && uid != req.PUID {
				p.Warnings = append(p.Warnings, fmt.Sprintf("%s already exists and belongs to %d:%d, not %d:%d. Procyon doesn't change existing folders; the apps may not be able to write there (fix it with chown, or pick the owner's IDs).", f, uid, gid, req.PUID, req.PGID))
			}
		}
	}
	for _, pv := range b.Paths {
		addFolder(req.Paths[pv.Key])
	}
	for _, f := range append(slices.Clone(b.Folders), memberFolders...) {
		f = repl.Replace(f)
		if err := validPath(f); err != nil {
			add("folder %s: %v", f, err)
			continue
		}
		addFolder(f)
	}

	// Network.
	if b.Network != "" && len(p.Apps) > 0 {
		p.Network = b.Network
		if m.NetworkExists != nil {
			p.NetworkExists = m.NetworkExists(ctx, b.Network)
		}
	}

	// Shares.
	if !req.NoShares && len(b.Shares) > 0 && m.Shares != nil {
		ov, err := m.Shares.List(ctx)
		if err != nil {
			p.Warnings = append(p.Warnings, "SMB shares will be skipped: "+err.Error())
		} else {
			for _, s := range b.Shares {
				sh := shares.Share{Name: s.Name, Path: repl.Replace(s.Path), Comment: s.Comment, Security: shares.Private}
				if slices.ContainsFunc(ov.Shares, func(x shares.Share) bool { return strings.EqualFold(x.Name, sh.Name) }) {
					p.SharesExisting = append(p.SharesExisting, sh.Name)
					continue
				}
				if err := validPath(sh.Path); err != nil {
					add("share %s: %v", sh.Name, err)
					continue
				}
				p.Shares = append(p.Shares, sh)
			}
		}
	}

	// Finishing steps for the apps in this install (new or earlier).
	all := map[string]bool{}
	for _, a := range p.Apps {
		all[a.Name] = true
	}
	for _, n := range p.Skipped {
		all[n] = true
	}
	p.Notes = notesFor(b, all)

	if len(errs) > 0 {
		return nil, errors.New(strings.Join(errs, "; "))
	}
	return p, nil
}

// notesFor lists the finishing steps of the given apps whose needs are met.
func notesFor(b *Bundle, have map[string]bool) []string {
	var res []string
	for _, mb := range b.Apps {
		if !have[mb.Name] {
			continue
		}
	note:
		for _, n := range mb.Notes {
			for _, need := range n.Needs {
				if !have[need] {
					continue note
				}
			}
			res = append(res, (mb.Title)+": "+n.Text)
		}
	}
	return res
}

func (m *Module) replacer(req Request, secrets map[string]string) *strings.Replacer {
	tz, appData := "", "/srv/appdata"
	if m.Timezone != nil {
		tz = m.Timezone()
	}
	if m.AppData != nil && m.AppData() != "" {
		appData = m.AppData()
	}
	pairs := []string{
		"{{APPDATA}}", strings.TrimRight(appData, "/"), "{{TZ}}", tz,
		"{{PUID}}", strconv.Itoa(req.PUID), "{{PGID}}", strconv.Itoa(req.PGID),
	}
	for k, v := range req.Paths {
		if keyRe.MatchString(k) && !reservedKeys[k] {
			pairs = append(pairs, "{{"+k+"}}", strings.TrimRight(v, "/"))
		}
	}
	return replacerWith(pairs, secrets)
}

func replacerWith(pairs []string, secrets map[string]string) *strings.Replacer {
	pairs = slices.Clone(pairs)
	for k, v := range secrets {
		pairs = append(pairs, k, v)
	}
	return strings.NewReplacer(pairs...)
}

// randomSecret is a random password of 26 letters and digits (128 bits),
// safe in compose files, env values and database URLs.
func randomSecret() string { return rand.Text() }

// fill copies a member's app with the placeholders filled in.
func fill(mb Member, repl *strings.Replacer) apps.App {
	a := mb.App
	a.Ports = slices.Clone(a.Ports)
	a.Volumes = slices.Clone(a.Volumes)
	a.Env = slices.Clone(a.Env)
	a.Devices = slices.Clone(a.Devices)
	a.ExtraNetworks = slices.Clone(a.ExtraNetworks)
	for i := range a.Volumes {
		a.Volumes[i].Host = repl.Replace(a.Volumes[i].Host)
	}
	for i := range a.Env {
		a.Env[i].Value = repl.Replace(a.Env[i].Value)
	}
	a.Compose = repl.Replace(a.Compose)
	return a
}

// movePort publishes the app's web UI on another host port.
func movePort(a *apps.App, port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port %d is out of range", port)
	}
	if a.IsStack() || a.WebUIPort == 0 {
		return errors.New("this app's web UI port can't be changed here")
	}
	moved := false
	for i := range a.Ports {
		if a.Ports[i].Host == a.WebUIPort {
			a.Ports[i].Host = port
			moved = true
		}
	}
	if !moved {
		return errors.New("this app's web UI port can't be changed here")
	}
	a.WebUIPort = port
	return nil
}
