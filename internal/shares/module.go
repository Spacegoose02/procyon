package shares

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrNotFound is returned for an unknown share or user.
var ErrNotFound = errors.New("not found")

// Module serves /api/shares/*. It implements server.Module.
//
// The exported methods (List, SaveShare, DeleteShare, SetAccess, AddUser,
// SetUserPassword, DeleteUser) are the actions other features, such as the
// assistant's tool registry, should call. The HTTP handlers are thin wrappers.
type Module struct {
	Dir   string // Procyon state folder; state goes in Dir/shares.json
	Samba *Samba
	// Prepare creates/inspects a share folder. Defaults to PrepareFolder.
	Prepare func(path string) (owner string, err error)
	mu      sync.Mutex
}

func (m *Module) file() string { return filepath.Join(m.Dir, "shares.json") }

func (m *Module) load() (State, error) {
	var st State
	b, err := os.ReadFile(m.file())
	if errors.Is(err, os.ErrNotExist) {
		return State{Shares: []Share{}, Users: []User{}}, nil
	}
	if err != nil {
		return st, err
	}
	if err := json.Unmarshal(b, &st); err != nil {
		return st, fmt.Errorf("reading %s: %w", m.file(), err)
	}
	if st.Shares == nil {
		st.Shares = []Share{}
	}
	if st.Users == nil {
		st.Users = []User{}
	}
	return st, nil
}

func (m *Module) save(st State) error {
	if err := os.MkdirAll(m.Dir, 0o700); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(st, "", "  ")
	return writeAtomic(m.file(), b, 0o600)
}

// commit saves state and applies it to Samba. If Samba rejects it, the
// previous state file is put back so the two never drift apart.
func (m *Module) commit(ctx context.Context, prev, next State) error {
	if err := m.save(next); err != nil {
		return err
	}
	if err := m.Samba.Apply(ctx, Render(next)); err != nil {
		_ = m.save(prev)
		return err
	}
	return nil
}

func userNames(st State) []string {
	out := make([]string, 0, len(st.Users))
	for _, u := range st.Users {
		out = append(out, u.Name)
	}
	return out
}

func findShare(st State, name string) int {
	return slices.IndexFunc(st.Shares, func(s Share) bool { return strings.EqualFold(s.Name, name) })
}

func findUser(st State, name string) int {
	return slices.IndexFunc(st.Users, func(u User) bool { return u.Name == name })
}

// Overview is GET /api/shares.
type Overview struct {
	Status Status  `json:"status"`
	Shares []Share `json:"shares"`
	Users  []User  `json:"users"`
	// Unmanaged lists Samba users that exist on the host but aren't in Procyon yet.
	Unmanaged []string `json:"unmanaged,omitempty"`
}

// List returns shares, users and the Samba status.
func (m *Module) List(ctx context.Context) (Overview, error) {
	m.mu.Lock()
	st, err := m.load()
	m.mu.Unlock()
	if err != nil {
		return Overview{}, err
	}
	ov := Overview{Status: m.Samba.Status(ctx), Shares: st.Shares, Users: st.Users}
	if ov.Status.Installed {
		if pdb, err := m.Samba.PassdbUsers(ctx); err == nil {
			known := userNames(st)
			for _, u := range pdb {
				if !slices.Contains(known, u) {
					ov.Unmanaged = append(ov.Unmanaged, u)
				}
			}
		}
	}
	sort.Slice(ov.Shares, func(i, j int) bool { return strings.ToLower(ov.Shares[i].Name) < strings.ToLower(ov.Shares[j].Name) })
	sort.Slice(ov.Users, func(i, j int) bool { return ov.Users[i].Name < ov.Users[j].Name })
	return ov, nil
}

// SaveShare creates a share (oldName == "") or updates/renames one. Missing
// folders are created. The folder's contents are never changed.
func (m *Module) SaveShare(ctx context.Context, oldName string, s Share) (Share, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return s, err
	}
	if err := s.Validate(userNames(st)); err != nil {
		return s, err
	}
	idx := -1
	if oldName != "" {
		if idx = findShare(st, oldName); idx < 0 {
			return s, fmt.Errorf("share %q: %w", oldName, ErrNotFound)
		}
	}
	if j := findShare(st, s.Name); j >= 0 && j != idx {
		return s, fmt.Errorf("a share named %q already exists", st.Shares[j].Name)
	}
	prepare := m.Prepare
	if prepare == nil {
		prepare = PrepareFolder
	}
	owner, err := prepare(s.Path)
	if err != nil {
		return s, err
	}
	if s.ForceUser == "" && (idx < 0 || st.Shares[idx].Path != s.Path) {
		s.ForceUser = owner
	}
	next := st
	next.Shares = slices.Clone(st.Shares)
	if idx < 0 {
		next.Shares = append(next.Shares, s)
	} else {
		next.Shares[idx] = s
	}
	return s, m.commit(ctx, st, next)
}

// DeleteShare stops sharing a folder. The folder and its files are kept.
func (m *Module) DeleteShare(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := findShare(st, name)
	if i < 0 {
		return fmt.Errorf("share %q: %w", name, ErrNotFound)
	}
	next := st
	next.Shares = slices.Delete(slices.Clone(st.Shares), i, i+1)
	return m.commit(ctx, st, next)
}

// SetAccess sets one user's access (none, read or write) on one share.
func (m *Module) SetAccess(ctx context.Context, share, userName, level string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := findShare(st, share)
	if i < 0 {
		return fmt.Errorf("share %q: %w", share, ErrNotFound)
	}
	if findUser(st, userName) < 0 {
		return fmt.Errorf("user %q: %w", userName, ErrNotFound)
	}
	s := st.Shares[i]
	acc := map[string]string{}
	for k, v := range s.Access {
		acc[k] = v
	}
	acc[userName] = level
	s.Access = acc
	if err := s.Validate(userNames(st)); err != nil {
		return err
	}
	next := st
	next.Shares = slices.Clone(st.Shares)
	next.Shares[i] = s
	return m.commit(ctx, st, next)
}

// AddUser creates a share user with a Samba password. An existing regular
// Linux account (UID 1000+) is reused, and is never deleted by Procyon. An
// empty password adopts a user that is already in Samba's database as is.
func (m *Module) AddUser(ctx context.Context, u User, password string) (User, error) {
	u.Name = strings.TrimSpace(u.Name)
	u.Description = strings.TrimSpace(u.Description)
	if err := ValidUserName(u.Name); err != nil {
		return u, err
	}
	adopt := password == ""
	if !adopt {
		if err := ValidPassword(password); err != nil {
			return u, err
		}
	}
	if err := validDescription(u.Description); err != nil {
		return u, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return u, err
	}
	if findUser(st, u.Name) >= 0 {
		return u, fmt.Errorf("share user %q already exists", u.Name)
	}
	if adopt {
		// No password: only allowed for a user Samba already knows, which
		// keeps its current password.
		pdb, err := m.Samba.PassdbUsers(ctx)
		if err != nil {
			return u, err
		}
		if !slices.Contains(pdb, u.Name) {
			return u, errors.New("password must be at least 8 characters")
		}
	} else {
		created, err := m.Samba.AddUser(ctx, u.Name, password)
		if err != nil {
			return u, err
		}
		u.Created = created
	}
	next := st
	next.Users = append(slices.Clone(st.Users), u)
	// Commit (not just save) so secure shares deny the new user until they
	// are given access.
	if err := m.commit(ctx, st, next); err != nil {
		if !adopt {
			_ = m.Samba.RemoveUser(ctx, u.Name, u.Created)
		}
		return u, err
	}
	return u, nil
}

func validDescription(d string) error {
	if len(d) > 100 || safeValue("description", d) != nil {
		return errors.New("description must be one line of 100 characters or fewer, without % or \\")
	}
	return nil
}

// UserChange is an edit to a share user. Nil fields are left as they are.
type UserChange struct {
	Description *string `json:"description,omitempty"`
	// Password, when not empty, replaces the Samba password.
	Password string `json:"password,omitempty"`
	// Access maps share name to none, read or write. Shares not listed keep
	// the user's current access.
	Access map[string]string `json:"access,omitempty"`
}

// UpdateUser changes a share user's description, password and per-share
// access in one go. Everything is checked before anything changes.
func (m *Module) UpdateUser(ctx context.Context, name string, c UserChange) (User, error) {
	if c.Password != "" {
		if err := ValidPassword(c.Password); err != nil {
			return User{}, err
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return User{}, err
	}
	ui := findUser(st, name)
	if ui < 0 {
		return User{}, fmt.Errorf("user %q: %w", name, ErrNotFound)
	}
	next := State{Users: slices.Clone(st.Users), Shares: slices.Clone(st.Shares)}
	if c.Description != nil {
		d := strings.TrimSpace(*c.Description)
		if err := validDescription(d); err != nil {
			return User{}, err
		}
		next.Users[ui].Description = d
	}
	for share, lvl := range c.Access {
		i := findShare(next, share)
		if i < 0 {
			return User{}, fmt.Errorf("share %q: %w", share, ErrNotFound)
		}
		s := next.Shares[i]
		acc := map[string]string{}
		for k, v := range s.Access {
			acc[k] = v
		}
		acc[name] = lvl
		s.Access = acc
		if err := s.Validate(userNames(next)); err != nil {
			return User{}, err
		}
		next.Shares[i] = s
	}
	if c.Description != nil || len(c.Access) > 0 {
		if err := m.commit(ctx, st, next); err != nil {
			return User{}, err
		}
	}
	if c.Password != "" {
		if err := m.Samba.SetPassword(ctx, name, c.Password); err != nil {
			return User{}, err
		}
	}
	return next.Users[ui], nil
}

// SetUserPassword changes a share user's Samba password.
func (m *Module) SetUserPassword(ctx context.Context, name, password string) error {
	if err := ValidPassword(password); err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	if findUser(st, name) < 0 {
		return fmt.Errorf("user %q: %w", name, ErrNotFound)
	}
	return m.Samba.SetPassword(ctx, name, password)
}

// DeleteUser removes a share user from every share and from Samba. The
// Linux account is removed only if Procyon created it. Files are kept.
func (m *Module) DeleteUser(ctx context.Context, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	st, err := m.load()
	if err != nil {
		return err
	}
	i := findUser(st, name)
	if i < 0 {
		return fmt.Errorf("user %q: %w", name, ErrNotFound)
	}
	created := st.Users[i].Created
	next := State{Users: slices.Delete(slices.Clone(st.Users), i, i+1)}
	for _, s := range st.Shares {
		if _, ok := s.Access[name]; ok {
			acc := map[string]string{}
			for k, v := range s.Access {
				if k != name {
					acc[k] = v
				}
			}
			s.Access = acc
		}
		next.Shares = append(next.Shares, s)
	}
	if next.Shares == nil {
		next.Shares = []Share{}
	}
	if err := m.commit(ctx, st, next); err != nil {
		return err
	}
	return m.Samba.RemoveUser(ctx, name, created)
}

// ---------- HTTP ----------

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/shares", authed(m.hList))
	mux.Handle("POST /api/shares/shares", authed(m.hCreateShare))
	mux.Handle("PUT /api/shares/shares/{name}", authed(m.hUpdateShare))
	mux.Handle("DELETE /api/shares/shares/{name}", authed(m.hDeleteShare))
	mux.Handle("PUT /api/shares/shares/{name}/access/{user}", authed(m.hSetAccess))
	mux.Handle("POST /api/shares/users", authed(m.hAddUser))
	mux.Handle("PUT /api/shares/users/{name}", authed(m.hSetPassword))
	mux.Handle("DELETE /api/shares/users/{name}", authed(m.hDeleteUser))
}

func opCtx(r *http.Request) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
}

func (m *Module) hList(w http.ResponseWriter, r *http.Request) {
	ov, err := m.List(r.Context())
	if err != nil {
		writeErr(w, 500, err)
		return
	}
	writeJSON(w, 200, ov)
}

func (m *Module) hCreateShare(w http.ResponseWriter, r *http.Request) { m.saveShare(w, r, "") }
func (m *Module) hUpdateShare(w http.ResponseWriter, r *http.Request) {
	m.saveShare(w, r, r.PathValue("name"))
}

func (m *Module) saveShare(w http.ResponseWriter, r *http.Request, old string) {
	var s Share
	if err := readJSON(r, &s); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	out, err := m.SaveShare(ctx, old, s)
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, out)
}

func (m *Module) hDeleteShare(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r)
	defer cancel()
	ok(w, m.DeleteShare(ctx, r.PathValue("name")))
}

func (m *Module) hSetAccess(w http.ResponseWriter, r *http.Request) {
	var body struct{ Access string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	ok(w, m.SetAccess(ctx, r.PathValue("name"), r.PathValue("user"), body.Access))
}

func (m *Module) hAddUser(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Name, Description, Password string
	}
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	u, err := m.AddUser(ctx, User{Name: body.Name, Description: body.Description}, body.Password)
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, u)
}

func (m *Module) hSetPassword(w http.ResponseWriter, r *http.Request) {
	var body struct{ Password string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	ok(w, m.SetUserPassword(ctx, r.PathValue("name"), body.Password))
}

func (m *Module) hDeleteUser(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r)
	defer cancel()
	ok(w, m.DeleteUser(ctx, r.PathValue("name")))
}

func code(err error) int {
	if errors.Is(err, ErrNotFound) {
		return 404
	}
	return 400
}

func ok(w http.ResponseWriter, err error) {
	if err != nil {
		writeErr(w, code(err), err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, err error) {
	writeJSON(w, code, map[string]string{"error": err.Error()})
}

func readJSON(r *http.Request, v any) error {
	return json.NewDecoder(http.MaxBytesReader(nil, r.Body, 64<<10)).Decode(v)
}
