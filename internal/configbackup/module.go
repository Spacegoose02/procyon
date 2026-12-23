package configbackup

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/Spacegoose02/procyon/internal/network"
)

// MaxUpload caps the compressed size of an uploaded backup.
const MaxUpload = 64 << 20

// AppStarter starts an app (docker compose up -d). *apps.Manager satisfies it.
type AppStarter interface {
	Action(ctx context.Context, name, action string) (string, error)
}

// NetworkStore lists and creates Docker networks. *network.Module satisfies it.
type NetworkStore interface {
	List(ctx context.Context) ([]network.Network, error)
	Create(ctx context.Context, s network.Spec) (*network.Network, error)
}

// ShareStore exports and imports share users' Samba passwords and rewrites
// the Samba config from shares.json. *shares.Module satisfies it.
type ShareStore interface {
	ExportPassdb(ctx context.Context) ([]byte, error)
	ImportPassdb(ctx context.Context, smbpasswd []byte) error
	Reapply(ctx context.Context) error
}

// Module serves /api/configbackup/*. It implements server.Module.
type Module struct {
	Dir      string // Procyon state folder
	EnvFile  string // /etc/procyon/procyon.env; included for reference
	Version  string
	Apps     AppStarter
	Networks NetworkStore // optional
	Shares   ShareStore   // optional
	// NeedsSetup reports whether no admin password is set yet. While it
	// is true, restore is allowed without a login, so a fresh install can
	// be restored from the first screen, but only with the setup code.
	NeedsSetup func() bool
	// SetupAllowed checks the one-time setup code sent with such a restore,
	// and answers the request itself when it is wrong. Without it, restore
	// always needs a login.
	SetupAllowed func(w http.ResponseWriter, r *http.Request, code string) bool
	// Restart is called after a restore so every module reloads the
	// restored state. Defaults to exiting; systemd starts Procyon again.
	Restart func()
	// DockerReady reports whether Docker is up (used at boot). Defaults to true.
	DockerReady func() error

	mu sync.Mutex
}

// Result records what happened when a restore was applied after the restart.
type Result struct {
	From     string    `json:"from"` // hostname the backup came from
	Created  time.Time `json:"created"`
	Restored time.Time `json:"restored"`
	Apps     []string  `json:"apps,omitempty"`     // started
	Networks []string  `json:"networks,omitempty"` // created
	Problems []string  `json:"problems,omitempty"`
	Pending  bool      `json:"pending,omitempty"` // waiting for the restart
}

// SetupCodeHeader carries the setup code of a restore before the first
// password is set (the body is the backup file).
const SetupCodeHeader = "X-Procyon-Setup-Code"

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/configbackup/info", authed(m.info))
	mux.Handle("GET /api/configbackup/download", authed(m.download))
	restore := authed(m.restore)
	mux.HandleFunc("POST /api/configbackup/restore", func(w http.ResponseWriter, r *http.Request) {
		if m.NeedsSetup != nil && m.SetupAllowed != nil && m.NeedsSetup() {
			if r.Header.Get("X-Procyon") != "1" {
				writeErr(w, http.StatusForbidden, errors.New("missing X-Procyon header"))
				return
			}
			if !m.SetupAllowed(w, r, r.Header.Get(SetupCodeHeader)) {
				return
			}
			m.restore(w, r)
			return
		}
		restore.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

// Info is shown in Settings.
type Info struct {
	Apps        []string `json:"apps"`
	ShareUsers  bool     `json:"shareUsers"`
	Networks    int      `json:"networks"`
	LastRestore *Result  `json:"lastRestore,omitempty"`
	Saved       []Saved  `json:"saved,omitempty"`
}

// Saved is a backup kept on this server (made by the assistant).
type Saved struct {
	Name    string    `json:"name"`
	Size    int64     `json:"size"`
	Created time.Time `json:"created"`
}

// Info describes what a backup would contain right now.
func (m *Module) Info(ctx context.Context) Info {
	in := Info{Apps: m.appNames(), LastRestore: m.lastResult()}
	if in.Apps == nil {
		in.Apps = []string{}
	}
	if specs, err := m.networkSpecs(ctx); err == nil {
		in.Networks = len(specs)
	}
	if m.Shares != nil {
		if b, err := m.Shares.ExportPassdb(ctx); err == nil && len(b) > 0 {
			in.ShareUsers = true
		}
	}
	in.Saved, _ = m.savedList()
	return in
}

func (m *Module) info(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, m.Info(r.Context()))
}

// FileName is the download name for a backup made now.
func FileName(host string, t time.Time) string {
	host = regexp.MustCompile(`[^A-Za-z0-9_.-]+`).ReplaceAllString(host, "-")
	if host == "" {
		host = "server"
	}
	return fmt.Sprintf("procyon-config-%s-%s.tar.gz", host, t.Format("20060102-150405"))
}

// Build writes a complete backup to w.
func (m *Module) Build(ctx context.Context, w io.Writer) error {
	host, _ := os.Hostname()
	c := Contents{Manifest: Manifest{
		Version: m.Version, Hostname: host, Created: time.Now().UTC(), Apps: m.appNames(),
	}}
	if specs, err := m.networkSpecs(ctx); err == nil {
		c.Manifest.Networks = specs
	}
	if m.Shares != nil {
		b, err := m.Shares.ExportPassdb(ctx)
		if err != nil {
			return fmt.Errorf("exporting share users: %w", err)
		}
		c.Smbpass = b
	}
	if m.EnvFile != "" {
		c.EnvFile, _ = os.ReadFile(m.EnvFile)
	}
	return Write(w, m.Dir, c)
}

func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	// Build in memory first so an error is a clean JSON error, not a
	// truncated download. Config backups are small (no app data).
	var buf bytes.Buffer
	if err := m.Build(r.Context(), &buf); err != nil {
		writeErr(w, 500, err)
		return
	}
	host, _ := os.Hostname()
	w.Header().Set("Content-Type", "application/gzip")
	w.Header().Set("Content-Disposition", `attachment; filename="`+FileName(host, time.Now())+`"`)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(buf.Bytes())
}

// Restore validates the backup in r and installs its state files. The
// rest (share users, networks, starting apps) happens in ResumeAtBoot
// after the restart, when every module has loaded the restored state.
func (m *Module) Restore(r io.Reader) (*Manifest, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	staging := filepath.Join(m.Dir, stagingDir)
	_ = os.RemoveAll(staging) // only ever our own leftovers
	defer os.RemoveAll(staging)
	u, err := Unpack(r, staging)
	if err != nil {
		return nil, err
	}
	if err := u.Install(m.Dir); err != nil {
		return nil, err
	}
	p := pending{Manifest: u.Manifest, Smbpass: u.Smbpass}
	b, _ := json.Marshal(p)
	if err := os.WriteFile(filepath.Join(m.Dir, pendingFile), b, 0o600); err != nil {
		return nil, err
	}
	_ = os.Remove(filepath.Join(m.Dir, resultFile))
	return &u.Manifest, nil
}

type pending struct {
	Manifest Manifest `json:"manifest"`
	Smbpass  []byte   `json:"smbpasswd,omitempty"`
}

func (m *Module) restore(w http.ResponseWriter, r *http.Request) {
	body := http.MaxBytesReader(w, r.Body, MaxUpload)
	mf, err := m.Restore(body)
	if err != nil {
		writeErr(w, 400, err)
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "manifest": mf, "restarting": true})
	if f, ok := w.(http.Flusher); ok {
		f.Flush()
	}
	go func() {
		time.Sleep(time.Second)
		m.restart()
	}()
}

func (m *Module) restart() {
	if m.Restart != nil {
		m.Restart()
		return
	}
	log.Print("config restored, restarting")
	os.Exit(0)
}

// ResumeAtBoot finishes a restore after the restart: share users and the
// Samba config, custom Docker networks, then every restored app. It does
// nothing when no restore is pending. Run it in a goroutine.
func (m *Module) ResumeAtBoot(ctx context.Context) {
	b, err := os.ReadFile(filepath.Join(m.Dir, pendingFile))
	if err != nil {
		return
	}
	var p pending
	if err := json.Unmarshal(b, &p); err != nil {
		log.Printf("configbackup: bad %s: %v", pendingFile, err)
		_ = os.Remove(filepath.Join(m.Dir, pendingFile))
		return
	}
	res := Result{From: p.Manifest.Hostname, Created: p.Manifest.Created}
	problem := func(format string, a ...any) {
		msg := fmt.Sprintf(format, a...)
		res.Problems = append(res.Problems, msg)
		log.Printf("configbackup: %s", msg)
	}
	if m.Shares != nil {
		if len(p.Smbpass) > 0 {
			if err := m.Shares.ImportPassdb(ctx, p.Smbpass); err != nil {
				problem("share users: %v", err)
			}
		}
		if err := m.Shares.Reapply(ctx); err != nil {
			problem("SMB shares: %v", err)
		}
	}
	ready := m.DockerReady
	if ready == nil {
		ready = func() error { return nil }
	}
	deadline := time.Now().Add(3 * time.Minute)
	for ready() != nil && time.Now().Before(deadline) {
		select {
		case <-ctx.Done():
			return
		case <-time.After(5 * time.Second):
		}
	}
	if err := ready(); err != nil {
		problem("Docker isn't running, so networks and apps were not started: %v", err)
	} else {
		m.restoreNetworks(ctx, p.Manifest.Networks, &res, problem)
		for _, name := range m.appNames() {
			if !contains(p.Manifest.Apps, name) {
				continue // an app that only this server has
			}
			if out, err := m.Apps.Action(ctx, name, "start"); err != nil {
				problem("app %s: %v %s", name, err, lastLine(out))
				continue
			}
			res.Apps = append(res.Apps, name)
		}
	}
	res.Restored = time.Now().UTC()
	rb, _ := json.MarshalIndent(res, "", "  ")
	_ = os.WriteFile(filepath.Join(m.Dir, resultFile), rb, 0o600)
	_ = os.Remove(filepath.Join(m.Dir, pendingFile))
	log.Printf("configbackup: restore from %s finished: %d apps started, %d problems", res.From, len(res.Apps), len(res.Problems))
}

func (m *Module) restoreNetworks(ctx context.Context, specs []network.Spec, res *Result, problem func(string, ...any)) {
	if m.Networks == nil || len(specs) == 0 {
		return
	}
	have := map[string]bool{}
	if nets, err := m.Networks.List(ctx); err == nil {
		for _, n := range nets {
			have[n.Name] = true
		}
	}
	for _, s := range specs {
		if have[s.Name] {
			continue
		}
		// New hardware often names its network card differently
		// (eth0 vs enp3s0). Fall back to the default-route interface.
		if s.Parent != "" && !ifaceExists(s.Parent) {
			if alt := defaultIface(); alt != "" {
				problem("network %s: interface %s isn't on this server, used %s instead", s.Name, s.Parent, alt)
				s.Parent = alt
			}
		}
		if _, err := m.Networks.Create(ctx, s); err != nil {
			problem("network %s: %v", s.Name, err)
			continue
		}
		res.Networks = append(res.Networks, s.Name)
	}
}

// networkSpecs returns the custom networks Procyon created, as specs.
func (m *Module) networkSpecs(ctx context.Context) ([]network.Spec, error) {
	if m.Networks == nil {
		return nil, nil
	}
	nets, err := m.Networks.List(ctx)
	if err != nil {
		return nil, err
	}
	var specs []network.Spec
	for _, n := range nets {
		if !n.Managed || n.Builtin || n.AppDefault != "" {
			continue
		}
		specs = append(specs, network.Spec{Name: n.Name, Driver: n.Driver, Subnet: n.Subnet, Gateway: n.Gateway,
			IPRange: n.IPRange, Parent: n.Parent, Mode: n.Mode, Internal: n.Internal, HostAccess: n.HostAccess != ""})
	}
	return specs, nil
}

// appNames lists the apps defined in the state folder.
func (m *Module) appNames() []string {
	entries, _ := os.ReadDir(filepath.Join(m.Dir, "apps"))
	var names []string
	for _, e := range entries {
		if _, err := os.Stat(filepath.Join(m.Dir, "apps", e.Name(), "app.json")); e.IsDir() && err == nil {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	return names
}

func (m *Module) lastResult() *Result {
	if _, err := os.Stat(filepath.Join(m.Dir, pendingFile)); err == nil {
		return &Result{Pending: true}
	}
	b, err := os.ReadFile(filepath.Join(m.Dir, resultFile))
	if err != nil {
		return nil
	}
	var r Result
	if json.Unmarshal(b, &r) != nil {
		return nil
	}
	return &r
}

// keepSaved is how many on-server backups SaveCopy keeps.
const keepSaved = 10

func (m *Module) savedDir() string { return filepath.Join(m.Dir, "config-backups") }

// SaveCopy writes a backup into <state>/config-backups and keeps the
// newest keepSaved. Copy that folder off the server (or let the Backups
// feature do it) to survive a dead boot disk.
func (m *Module) SaveCopy(ctx context.Context) (string, error) {
	if err := os.MkdirAll(m.savedDir(), 0o700); err != nil {
		return "", err
	}
	host, _ := os.Hostname()
	p := filepath.Join(m.savedDir(), FileName(host, time.Now()))
	f, err := os.OpenFile(p+".tmp", os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return "", err
	}
	if err := m.Build(ctx, f); err != nil {
		f.Close()
		os.Remove(p + ".tmp")
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(p+".tmp", p); err != nil {
		return "", err
	}
	list, _ := m.savedList()
	for i := keepSaved; i < len(list); i++ {
		_ = os.Remove(filepath.Join(m.savedDir(), list[i].Name))
	}
	return p, nil
}

// savedList returns on-server backups, newest first.
func (m *Module) savedList() ([]Saved, error) {
	entries, err := os.ReadDir(m.savedDir())
	if err != nil {
		return nil, err
	}
	var out []Saved
	for _, e := range entries {
		if e.IsDir() || !strings.HasPrefix(e.Name(), "procyon-config-") || !strings.HasSuffix(e.Name(), ".tar.gz") {
			continue
		}
		if info, err := e.Info(); err == nil {
			out = append(out, Saved{Name: e.Name(), Size: info.Size(), Created: info.ModTime()})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out, nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}

func ifaceExists(name string) bool {
	_, err := net.InterfaceByName(name)
	return err == nil
}

// defaultIface returns the interface of the IPv4 default route.
func defaultIface() string {
	b, err := os.ReadFile("/proc/net/route")
	if err != nil {
		return ""
	}
	for _, l := range strings.Split(string(b), "\n")[1:] {
		f := strings.Fields(l)
		if len(f) > 2 && f[1] == "00000000" {
			return f[0]
		}
	}
	return ""
}
