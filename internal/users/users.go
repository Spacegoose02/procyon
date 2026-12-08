// Package users is the Users page, the way Unraid does accounts: one admin
// account (root) signs in to the web UI and does everything, and the other
// users exist for file sharing (SMB today) and never sign in to Procyon.
//
// The admin's password and two-factor sign-in live in internal/config. Share
// users and their access live in internal/shares (shares.json stays the
// source of truth); this package puts them on one page and one API.
package users

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/shares"
)

// Module serves /api/users/*. It implements server.Module.
type Module struct {
	Config *config.Store
	Shares *shares.Module
}

// Admin is the account that signs in to the web UI.
type Admin struct {
	Name      string           `json:"name"`
	TwoFactor config.TwoFactor `json:"twoFactor"`
}

// User is a share user with their access to every share.
type User struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// Created is true when Procyon made the Linux account.
	Created bool `json:"created,omitempty"`
	// Access maps share name to read or write. Missing means no access.
	// Public shares are left out: everyone can read and write them.
	Access map[string]string `json:"access"`
}

// ShareRef is a share as the Users page needs it.
type ShareRef struct {
	Name     string `json:"name"`
	Security string `json:"security"`
	Comment  string `json:"comment,omitempty"`
}

// Overview is GET /api/users.
type Overview struct {
	Admin  Admin         `json:"admin"`
	Users  []User        `json:"users"`
	Shares []ShareRef    `json:"shares"`
	Samba  shares.Status `json:"samba"`
	// Unmanaged lists Samba users on the host that Procyon doesn't manage yet.
	Unmanaged []string `json:"unmanaged,omitempty"`
}

// List returns the admin account, every user and the shares they can use.
func (m *Module) List(ctx context.Context) (Overview, error) {
	ov := Overview{Admin: Admin{Name: config.AdminName, TwoFactor: m.Config.TwoFactorStatus()}, Users: []User{}, Shares: []ShareRef{}}
	sov, err := m.Shares.List(ctx)
	if err != nil {
		return ov, err
	}
	ov.Samba, ov.Unmanaged = sov.Status, sov.Unmanaged
	for _, s := range sov.Shares {
		ov.Shares = append(ov.Shares, ShareRef{Name: s.Name, Security: s.Security, Comment: s.Comment})
	}
	for _, u := range sov.Users {
		acc := map[string]string{}
		for _, s := range sov.Shares {
			if l := s.Access[u.Name]; l != "" && s.Security != shares.Public {
				acc[s.Name] = l
			}
		}
		ov.Users = append(ov.Users, User{Name: u.Name, Description: u.Description, Created: u.Created, Access: acc})
	}
	sort.Slice(ov.Users, func(i, j int) bool { return ov.Users[i].Name < ov.Users[j].Name })
	return ov, nil
}

// NewUser is POST /api/users.
type NewUser struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	// Password may be empty only to adopt a Samba user that already exists.
	Password string            `json:"password"`
	Access   map[string]string `json:"access"`
}

// Create adds a user and gives them access to shares.
func (m *Module) Create(ctx context.Context, n NewUser) (User, error) {
	if config.ValidAdminName(n.Name) && strings.TrimSpace(n.Name) != "" {
		return User{}, errors.New("root is the admin account; pick another name")
	}
	u, err := m.Shares.AddUser(ctx, shares.User{Name: n.Name, Description: n.Description}, n.Password)
	if err != nil {
		return User{}, err
	}
	if len(n.Access) > 0 {
		if _, err := m.Shares.UpdateUser(ctx, u.Name, shares.UserChange{Access: n.Access}); err != nil {
			return User{}, errors.New("user added, but share access wasn't saved: " + err.Error())
		}
	}
	return m.get(ctx, u.Name)
}

// Update changes a user's description, password and share access.
func (m *Module) Update(ctx context.Context, name string, c shares.UserChange) (User, error) {
	if _, err := m.Shares.UpdateUser(ctx, name, c); err != nil {
		return User{}, err
	}
	return m.get(ctx, name)
}

// Delete removes a user from every share and from Samba. Files are kept.
func (m *Module) Delete(ctx context.Context, name string) error {
	return m.Shares.DeleteUser(ctx, name)
}

func (m *Module) get(ctx context.Context, name string) (User, error) {
	ov, err := m.List(ctx)
	if err != nil {
		return User{}, err
	}
	for _, u := range ov.Users {
		if u.Name == name {
			return u, nil
		}
	}
	return User{}, shares.ErrNotFound
}

// ---------- HTTP ----------

// Routes implements server.Module.
func (m *Module) Routes(mux *http.ServeMux, authed func(http.HandlerFunc) http.Handler) {
	mux.Handle("GET /api/users", authed(m.hList))
	mux.Handle("POST /api/users", authed(m.hCreate))
	mux.Handle("PUT /api/users/{name}", authed(m.hUpdate))
	mux.Handle("DELETE /api/users/{name}", authed(m.hDelete))
	mux.Handle("POST /api/users/root/2fa/setup", authed(m.h2faSetup))
	mux.Handle("POST /api/users/root/2fa/enable", authed(m.h2faEnable))
	mux.Handle("POST /api/users/root/2fa/disable", authed(m.h2faDisable))
	mux.Handle("POST /api/users/root/2fa/recovery", authed(m.h2faRecovery))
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

func (m *Module) hCreate(w http.ResponseWriter, r *http.Request) {
	var n NewUser
	if err := readJSON(r, &n); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	u, err := m.Create(ctx, n)
	reply(w, u, err)
}

func (m *Module) hUpdate(w http.ResponseWriter, r *http.Request) {
	var c shares.UserChange
	if err := readJSON(r, &c); err != nil {
		writeErr(w, 400, err)
		return
	}
	ctx, cancel := opCtx(r)
	defer cancel()
	u, err := m.Update(ctx, r.PathValue("name"), c)
	reply(w, u, err)
}

func (m *Module) hDelete(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := opCtx(r)
	defer cancel()
	reply(w, map[string]bool{"ok": true}, m.Delete(ctx, r.PathValue("name")))
}

func (m *Module) h2faSetup(w http.ResponseWriter, r *http.Request) {
	host, _ := os.Hostname()
	setup, err := m.Config.BeginTOTP(host)
	reply(w, setup, err)
}

func (m *Module) h2faEnable(w http.ResponseWriter, r *http.Request) {
	var body struct{ Code string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	codes, err := m.Config.EnableTOTP(body.Code)
	reply(w, map[string]any{"recoveryCodes": codes}, err)
}

func (m *Module) h2faDisable(w http.ResponseWriter, r *http.Request) {
	var body struct{ Password string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	err := m.Config.DisableTOTP(body.Password)
	if err != nil {
		time.Sleep(time.Second) // slow down password guessing
	}
	reply(w, map[string]bool{"ok": true}, err)
}

func (m *Module) h2faRecovery(w http.ResponseWriter, r *http.Request) {
	var body struct{ Password string }
	if err := readJSON(r, &body); err != nil {
		writeErr(w, 400, err)
		return
	}
	codes, err := m.Config.NewRecoveryCodes(body.Password)
	if err != nil {
		time.Sleep(time.Second)
	}
	reply(w, map[string]any{"recoveryCodes": codes}, err)
}

func reply(w http.ResponseWriter, v any, err error) {
	switch {
	case errors.Is(err, shares.ErrNotFound):
		writeErr(w, 404, err)
	case err != nil:
		writeErr(w, 400, err)
	default:
		writeJSON(w, 200, v)
	}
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
