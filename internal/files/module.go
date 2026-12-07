// Package files is Procyon's web file manager: browse, upload, download,
// rename, move, copy, delete, edit text files and change permissions.
//
// Procyon runs as root, so this module can reach the whole filesystem. The
// Guard refuses writes to kernel and package-managed folders and refuses
// destructive operations on system paths, including through symlinks.
package files

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Module implements server.Module.
type Module struct {
	// AppData returns the current default app data folder (it can change in Settings).
	AppData func() string
	Guard   Guard
}

// New returns the module. dataDir is Procyon's own state folder.
func New(dataDir string, appData func() string) *Module {
	abs, err := filepath.Abs(dataDir)
	if err != nil {
		abs = dataDir
	}
	return &Module{AppData: appData, Guard: Guard{DataDir: abs}}
}

// Routes registers /api/files/* handlers.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/files/places", authed(m.places))
	mux.Handle("GET /api/files/list", authed(m.list))
	mux.Handle("GET /api/files/read", authed(m.read))
	mux.Handle("GET /api/files/download", authed(m.download))
	mux.Handle("PUT /api/files/write", authed(m.write))
	mux.Handle("POST /api/files/mkdir", authed(m.mkdir))
	mux.Handle("POST /api/files/move", authed(m.move))
	mux.Handle("POST /api/files/copy", authed(m.copy))
	mux.Handle("POST /api/files/delete", authed(m.delete))
	mux.Handle("POST /api/files/perms", authed(m.perms))
	mux.Handle("POST /api/files/fixperms", authed(m.fixPerms))
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func fail(w http.ResponseWriter, err error) {
	code := http.StatusInternalServerError
	switch {
	case errors.Is(err, fs.ErrNotExist):
		code = http.StatusNotFound
	case errors.Is(err, fs.ErrExist), errors.Is(err, ErrChanged):
		code = http.StatusConflict
	case errors.Is(err, ErrProtected), errors.Is(err, fs.ErrPermission):
		code = http.StatusForbidden
	case errors.Is(err, ErrTooLarge):
		code = http.StatusRequestEntityTooLarge
	case errors.Is(err, ErrBinary):
		code = http.StatusUnsupportedMediaType
	case errors.Is(err, ErrBadPath):
		code = http.StatusBadRequest
	}
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v); err != nil {
		return fmt.Errorf("%w: %v", ErrBadPath, err)
	}
	return nil
}

func queryPath(r *http.Request) (string, error) { return Clean(r.URL.Query().Get("path")) }

func opCtx(r *http.Request) (context.Context, context.CancelFunc) {
	// Big copies outlive a flaky browser connection.
	return context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Hour)
}

// Place is a shortcut in the sidebar.
type Place struct {
	Label string `json:"label"`
	Path  string `json:"path"`
	Kind  string `json:"kind"` // place, appdata, disk
}

var diskFS = map[string]bool{"ext4": true, "ext3": true, "xfs": true, "btrfs": true, "zfs": true, "ntfs": true,
	"ntfs3": true, "fuseblk": true, "exfat": true, "vfat": true, "fuse.mergerfs": true, "nfs": true, "nfs4": true, "cifs": true, "smb3": true}

func (m *Module) places(w http.ResponseWriter, r *http.Request) {
	out := []Place{{"Root", "/", "place"}}
	seen := map[string]bool{"/": true}
	add := func(label, p, kind string) {
		if seen[p] {
			return
		}
		if fi, err := os.Stat(p); err == nil && fi.IsDir() {
			seen[p] = true
			out = append(out, Place{label, p, kind})
		}
	}
	if m.AppData != nil {
		add("App data", m.AppData(), "appdata")
	}
	for _, mt := range mountsWithType() {
		p := mt[0]
		if !diskFS[mt[1]] || p == "/" || under(p, "/boot") || under(p, "/var/lib/docker") || under(p, "/snap") || strings.HasPrefix(p, "/etc/") {
			continue
		}
		add(filepath.Base(p), p, "disk")
	}
	for _, p := range []string{"/mnt", "/media", "/srv", "/home", "/root", "/opt", "/etc"} {
		add(p, p, "place")
	}
	writeJSON(w, 200, out)
}

func (m *Module) list(w http.ResponseWriter, r *http.Request) {
	p, err := queryPath(r)
	if err != nil {
		fail(w, err)
		return
	}
	// A file path (e.g. an app volume like /etc/localtime) opens its folder
	// with the file selected.
	sel := ""
	if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
		p, sel = filepath.Dir(p), filepath.Base(p)
	}
	self, err := Stat(p)
	if err != nil {
		fail(w, err)
		return
	}
	entries, err := List(p)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"path": p, "real": real(p), "self": self, "entries": entries, "select": sel,
		"writable": m.Guard.CheckWrite(filepath.Join(p, "x")) == nil,
	})
}

func (m *Module) read(w http.ResponseWriter, r *http.Request) {
	p, err := queryPath(r)
	if err != nil {
		fail(w, err)
		return
	}
	b, mod, err := ReadText(p)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"path": p, "content": string(b), "modTime": mod.Format(time.RFC3339Nano),
		"writable": m.Guard.CheckWrite(p) == nil})
}

// download sends a file (with Range support, so videos and resumes work) or
// a folder as a zip. Always as an attachment: serving user files inline from
// Procyon's origin would let an uploaded HTML file run scripts as the admin.
func (m *Module) download(w http.ResponseWriter, r *http.Request) {
	p, err := queryPath(r)
	if err != nil {
		fail(w, err)
		return
	}
	fi, err := os.Stat(p)
	if err != nil {
		fail(w, err)
		return
	}
	name := filepath.Base(p)
	if p == "/" {
		name = "root"
	}
	w.Header().Set("Content-Security-Policy", "sandbox")
	if fi.IsDir() {
		w.Header().Set("Content-Type", "application/zip")
		w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
		_ = Zip(w, p) // headers are gone by the time an error could surface
		return
	}
	if !fi.Mode().IsRegular() {
		fail(w, fmt.Errorf("%w: not a regular file", ErrBadPath))
		return
	}
	disp, ctype := "attachment", "application/octet-stream"
	if r.URL.Query().Get("inline") == "1" {
		// Raster images only (no SVG or HTML), for the preview dialog.
		if t, ok := previewTypes[strings.ToLower(filepath.Ext(name))]; ok {
			disp, ctype = "inline", t
		}
	}
	f, err := os.Open(p)
	if err != nil {
		fail(w, err)
		return
	}
	defer f.Close()
	w.Header().Set("Content-Type", ctype)
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": name}))
	http.ServeContent(w, r, name, fi.ModTime(), f)
}

var previewTypes = map[string]string{".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg",
	".gif": "image/gif", ".webp": "image/webp", ".avif": "image/avif", ".bmp": "image/bmp", ".ico": "image/x-icon"}

// write saves the raw request body to ?path=. Used by uploads and the editor.
// ?overwrite=1 replaces an existing file; ?modTime=<RFC3339> refuses the save
// if the file changed after that time.
func (m *Module) write(w http.ResponseWriter, r *http.Request) {
	p, err := queryPath(r)
	if err != nil {
		fail(w, err)
		return
	}
	if err := ValidName(filepath.Base(p)); err != nil {
		fail(w, err)
		return
	}
	if err := m.Guard.CheckWrite(p); err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	var notAfter time.Time
	if s := q.Get("modTime"); s != "" {
		if notAfter, err = time.Parse(time.RFC3339Nano, s); err != nil {
			fail(w, fmt.Errorf("%w: modTime", ErrBadPath))
			return
		}
	}
	if err := WriteFile(p, r.Body, q.Get("overwrite") == "1", notAfter); err != nil {
		fail(w, err)
		return
	}
	e, err := Stat(p)
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, e)
}

func (m *Module) mkdir(w http.ResponseWriter, r *http.Request) {
	var body struct{ Path string }
	if err := readJSON(r, &body); err != nil {
		fail(w, err)
		return
	}
	p, err := Clean(body.Path)
	if err == nil {
		err = ValidName(filepath.Base(p))
	}
	if err == nil {
		err = m.Guard.CheckWrite(p)
	}
	if err == nil {
		err = Mkdir(p)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

type fromTo struct{ From, To string }

func (m *Module) fromTo(r *http.Request) (string, string, error) {
	var body fromTo
	if err := readJSON(r, &body); err != nil {
		return "", "", err
	}
	from, err := Clean(body.From)
	if err != nil {
		return "", "", err
	}
	to, err := Clean(body.To)
	if err != nil {
		return "", "", err
	}
	if err := ValidName(filepath.Base(to)); err != nil {
		return "", "", err
	}
	if err := m.Guard.CheckWrite(to); err != nil {
		return "", "", err
	}
	return from, to, nil
}

// move renames or moves one path. The destination must not exist.
func (m *Module) move(w http.ResponseWriter, r *http.Request) {
	from, to, err := m.fromTo(r)
	if err == nil {
		err = m.Guard.CheckDestructive(from)
	}
	if err == nil {
		err = CheckNoMounts(from)
	}
	if err == nil {
		ctx, cancel := opCtx(r)
		defer cancel()
		err = Move(ctx, from, to)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) copy(w http.ResponseWriter, r *http.Request) {
	from, to, err := m.fromTo(r)
	if err == nil {
		ctx, cancel := opCtx(r)
		defer cancel()
		err = Copy(ctx, from, to)
	}
	if err != nil {
		fail(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

// paths decodes {"paths": [...]} and runs check on each before anything is changed.
func paths(r *http.Request, v any, get func() []string, check func(string) error) ([]string, error) {
	if err := readJSON(r, v); err != nil {
		return nil, err
	}
	raw := get()
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: no paths given", ErrBadPath)
	}
	out := make([]string, 0, len(raw))
	for _, s := range raw {
		p, err := Clean(s)
		if err != nil {
			return nil, err
		}
		if err := check(p); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, nil
}

// delete removes every path, or none if any of them is protected.
func (m *Module) delete(w http.ResponseWriter, r *http.Request) {
	var body struct{ Paths []string }
	ps, err := paths(r, &body, func() []string { return body.Paths }, func(p string) error {
		if err := m.Guard.CheckDestructive(p); err != nil {
			return err
		}
		return CheckNoMounts(p)
	})
	if err != nil {
		fail(w, err)
		return
	}
	for _, p := range ps {
		if err := Remove(p); err != nil {
			fail(w, err)
			return
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) checkPerms(p string) error {
	if err := m.Guard.CheckDestructive(p); err != nil {
		return err
	}
	return m.Guard.CheckWrite(p)
}

type permsBody struct {
	Paths     []string
	Mode      string // octal; "" keeps the mode
	Owner     string // name or uid; "" keeps the owner
	Group     string // name or gid; "" keeps the group
	Recursive bool
}

func (m *Module) perms(w http.ResponseWriter, r *http.Request) {
	var body permsBody
	ps, err := paths(r, &body, func() []string { return body.Paths }, m.checkPerms)
	if err != nil {
		fail(w, err)
		return
	}
	var mode fs.FileMode
	if body.Mode != "" {
		if mode, err = ParseMode(body.Mode); err != nil {
			fail(w, err)
			return
		}
	}
	uid, err := LookupUser(body.Owner)
	if err != nil {
		fail(w, err)
		return
	}
	gid, err := LookupGroup(body.Group)
	if err != nil {
		fail(w, err)
		return
	}
	for _, p := range ps {
		if err := Perms(p, mode, body.Mode != "", uid, gid, body.Recursive); err != nil {
			fail(w, err)
			return
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (m *Module) fixPerms(w http.ResponseWriter, r *http.Request) {
	var body permsBody
	ps, err := paths(r, &body, func() []string { return body.Paths }, m.checkPerms)
	if err != nil {
		fail(w, err)
		return
	}
	uid, err := LookupUser(body.Owner)
	if err == nil && uid < 0 {
		err = fmt.Errorf("%w: owner is required", ErrBadPath)
	}
	if err != nil {
		fail(w, err)
		return
	}
	gid, err := LookupGroup(body.Group)
	if err == nil && gid < 0 {
		err = fmt.Errorf("%w: group is required", ErrBadPath)
	}
	if err != nil {
		fail(w, err)
		return
	}
	for _, p := range ps {
		if err := FixPerms(p, uid, gid); err != nil {
			fail(w, err)
			return
		}
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
