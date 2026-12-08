package users

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Spacegoose02/procyon/internal/config"
	"github.com/Spacegoose02/procyon/internal/shares"
)

func newModule(t *testing.T) (*Module, *[]string) {
	t.Helper()
	dir := t.TempDir()
	smb := filepath.Join(dir, "smb.conf")
	if err := os.WriteFile(smb, []byte("[global]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var calls []string
	sm := &shares.Module{Dir: dir, Prepare: func(string) (string, error) { return "nobody", nil },
		Samba: &shares.Samba{SmbConf: smb, Conf: filepath.Join(dir, "procyon.conf"),
			LookPath: func(string) (string, error) { return "/usr/bin/x", nil },
			Run: func(_ context.Context, _ string, name string, args ...string) (string, error) {
				calls = append(calls, strings.Join(append([]string{name}, args...), " "))
				return "", nil
			}}}
	cfg, err := config.Load(dir, "/srv/appdata")
	if err != nil {
		t.Fatal(err)
	}
	if err := cfg.SetPassword("", "correct horse"); err != nil {
		t.Fatal(err)
	}
	return &Module{Config: cfg, Shares: sm}, &calls
}

func TestUsersLifecycle(t *testing.T) {
	m, _ := newModule(t)
	ctx := context.Background()
	for _, s := range []shares.Share{
		{Name: "Media", Path: "/srv/media", Security: shares.Secure},
		{Name: "Docs", Path: "/srv/docs"},
		{Name: "Drop", Path: "/srv/drop", Security: shares.Public},
	} {
		if _, err := m.Shares.SaveShare(ctx, "", s); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.Create(ctx, NewUser{Name: "root", Password: "longpassword"}); err == nil {
		t.Fatal("root accepted as a share user")
	}
	u, err := m.Create(ctx, NewUser{Name: "alice", Description: "Laptop", Password: "longpassword",
		Access: map[string]string{"Media": shares.Write, "Docs": shares.Read}})
	if err != nil {
		t.Fatal(err)
	}
	if u.Access["Media"] != shares.Write || u.Access["Docs"] != shares.Read || len(u.Access) != 2 {
		t.Fatalf("create: %+v", u)
	}
	desc := "Alice's phone"
	u, err = m.Update(ctx, "alice", shares.UserChange{Description: &desc, Access: map[string]string{"Docs": shares.None}})
	if err != nil || u.Description != desc || len(u.Access) != 1 {
		t.Fatalf("update: %+v %v", u, err)
	}
	ov, err := m.List(ctx)
	if err != nil || ov.Admin.Name != "root" || ov.Admin.TwoFactor.Enabled || len(ov.Users) != 1 || len(ov.Shares) != 3 {
		t.Fatalf("list: %+v %v", ov, err)
	}
	if err := m.Delete(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	if err := m.Delete(ctx, "alice"); err == nil {
		t.Fatal("deleted twice")
	}
}

func TestRoutes(t *testing.T) {
	m, _ := newModule(t)
	mux := http.NewServeMux()
	m.Routes(mux, func(h http.HandlerFunc) http.Handler { return h })
	do := func(method, path, body string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest(method, path, strings.NewReader(body)))
		return w
	}
	if w := do("POST", "/api/users", `{"name":"bob","password":"longpassword"}`); w.Code != 200 {
		t.Fatalf("create: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/users", `{"name":"Bad Name","password":"longpassword"}`); w.Code != 400 {
		t.Fatalf("bad name: %d", w.Code)
	}
	if w := do("PUT", "/api/users/zed", `{"description":"x"}`); w.Code != 404 {
		t.Fatalf("unknown user: %d", w.Code)
	}
	if w := do("PUT", "/api/users/bob", `{"password":"short"}`); w.Code != 400 {
		t.Fatalf("short password: %d", w.Code)
	}
	w := do("GET", "/api/users", "")
	var ov Overview
	if err := json.Unmarshal(w.Body.Bytes(), &ov); err != nil || len(ov.Users) != 1 || ov.Users[0].Name != "bob" {
		t.Fatalf("list: %s", w.Body)
	}
	// Two-factor: setup gives a secret; a wrong code doesn't turn it on.
	w = do("POST", "/api/users/root/2fa/setup", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"uri":"otpauth://totp/`) {
		t.Fatalf("setup: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/users/root/2fa/enable", `{"code":"000000"}`); w.Code != 400 {
		t.Fatalf("wrong code: %d", w.Code)
	}
	if m.Config.TwoFactorStatus().Enabled {
		t.Fatal("two-factor on after a wrong code")
	}
	if w := do("DELETE", "/api/users/bob", ""); w.Code != 200 {
		t.Fatalf("delete: %d", w.Code)
	}
}

func TestAITools(t *testing.T) {
	m, _ := newModule(t)
	ctx := context.Background()
	if _, err := m.Shares.SaveShare(ctx, "", shares.Share{Name: "Media", Path: "/srv/media"}); err != nil {
		t.Fatal(err)
	}
	tools := map[string]func(context.Context, json.RawMessage) (any, error){}
	for _, tl := range m.AITools() {
		if tl.Name != "users_list" && !tl.Confirm {
			t.Errorf("%s changes state but doesn't need confirmation", tl.Name)
		}
		if strings.Contains(tl.Name, "2fa") || strings.Contains(tl.Name, "password") {
			t.Errorf("%s: admin sign-in must not be an AI tool", tl.Name)
		}
		tools[tl.Name] = tl.Run
	}
	for _, s := range []struct{ tool, in string }{
		{"users_create", `{"name":"carol","password":"longpassword","access":{"Media":"read"}}`},
		{"users_update", `{"name":"carol","description":"Kids' tablet","access":{"Media":"write"}}`},
	} {
		if _, err := tools[s.tool](ctx, json.RawMessage(s.in)); err != nil {
			t.Fatalf("%s: %v", s.tool, err)
		}
	}
	out, err := tools["users_list"](ctx, nil)
	ov := out.(Overview)
	if err != nil || len(ov.Users) != 1 || ov.Users[0].Description != "Kids' tablet" || ov.Users[0].Access["Media"] != shares.Write {
		t.Fatalf("list: %+v %v", ov, err)
	}
	if _, err := tools["users_delete"](ctx, json.RawMessage(`{"name":"carol"}`)); err != nil {
		t.Fatal(err)
	}
}
