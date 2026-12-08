package shares

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type call struct {
	stdin string
	argv  string
}

type fakeHost struct {
	calls    []call
	fail     map[string]error // keyed by command name
	pdb      string
	smbConf  string
	procConf string
}

func newFake(t *testing.T) (*fakeHost, *Samba) {
	t.Helper()
	dir := t.TempDir()
	f := &fakeHost{fail: map[string]error{}, smbConf: filepath.Join(dir, "smb.conf"), procConf: filepath.Join(dir, "procyon.conf")}
	if err := os.WriteFile(f.smbConf, []byte("[global]\n   workgroup = WORKGROUP\n\n[homes]\n   browseable = no"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := &Samba{SmbConf: f.smbConf, Conf: f.procConf,
		LookPath: func(string) (string, error) { return "/usr/bin/x", nil },
		Run: func(_ context.Context, stdin, name string, args ...string) (string, error) {
			f.calls = append(f.calls, call{stdin, strings.Join(append([]string{name}, args...), " ")})
			if name == "pdbedit" {
				return f.pdb, nil
			}
			return "", f.fail[name]
		}}
	return f, s
}

func (f *fakeHost) ran(prefix string) *call {
	for i := range f.calls {
		if strings.HasPrefix(f.calls[i].argv, prefix) {
			return &f.calls[i]
		}
	}
	return nil
}

func newModule(t *testing.T) (*fakeHost, *Module) {
	f, s := newFake(t)
	return f, &Module{Dir: t.TempDir(), Samba: s, Prepare: func(string) (string, error) { return "nobody", nil }}
}

func TestValidate(t *testing.T) {
	users := []string{"alice", "bob"}
	good := Share{Name: "Media", Path: "/srv/media/", Access: map[string]string{"alice": "write", "bob": "none"}}
	if err := good.Validate(users); err != nil {
		t.Fatal(err)
	}
	if good.Path != "/srv/media" || good.Security != Private || len(good.Access) != 1 {
		t.Fatalf("not normalized: %+v", good)
	}
	bad := []Share{
		{Name: "", Path: "/srv/x"},
		{Name: "has space", Path: "/srv/x"},
		{Name: "global", Path: "/srv/x"},
		{Name: "IPC$", Path: "/srv/x"},
		{Name: "x", Path: "relative"},
		{Name: "x", Path: "/"},
		{Name: "x", Path: "/etc"},
		{Name: "x", Path: "/etc/samba"},
		{Name: "x", Path: "/var/lib/procyon/apps"},
		{Name: "x", Path: "/srv/%u"},
		{Name: "x", Path: "/srv/a\nevil = yes"},
		{Name: "x", Path: "/srv/x", Comment: "line\n[evil]"},
		{Name: "x", Path: "/srv/x", Comment: `ends in \`},
		{Name: "x", Path: "/srv/x", Security: "open"},
		{Name: "x", Path: "/srv/x", Access: map[string]string{"carol": "read"}},
		{Name: "x", Path: "/srv/x", Access: map[string]string{"alice": "admin"}},
		{Name: "x", Path: "/srv/x", ForceUser: "Root Admin"},
	}
	for _, s := range bad {
		if err := s.Validate(users); err == nil {
			t.Errorf("expected error for %+v", s)
		}
	}
	for _, n := range []string{"root", "nobody", "Alice", "-x", "a b", ""} {
		if ValidUserName(n) == nil {
			t.Errorf("user name %q should be rejected", n)
		}
	}
	if ValidPassword("short") == nil || ValidPassword("long enough\npw") == nil || ValidPassword("long enough") != nil {
		t.Error("password rules")
	}
}

func TestRender(t *testing.T) {
	st := State{
		Users: []User{{Name: "alice"}, {Name: "bob"}, {Name: "carol"}},
		Shares: []Share{
			{Name: "private", Path: "/srv/p", Security: Private, Access: map[string]string{"alice": Write, "bob": Read}, ForceUser: "nobody"},
			{Name: "secure", Path: "/srv/s", Security: Secure, Access: map[string]string{"alice": Write, "bob": Read}, Hidden: true},
			{Name: "public", Path: "/srv/pub", Security: Public, Comment: "Everyone"},
			{Name: "empty", Path: "/srv/e", Security: Private},
		},
	}
	out := string(Render(st))
	section := func(name string) string {
		i := strings.Index(out, "["+name+"]")
		if i < 0 {
			t.Fatalf("no section %s in\n%s", name, out)
		}
		rest := out[i+1:]
		if j := strings.Index(rest, "\n["); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	has := func(sec, line string) {
		t.Helper()
		if !strings.Contains(section(sec), "   "+line+"\n") {
			t.Errorf("[%s] missing %q:\n%s", sec, line, section(sec))
		}
	}
	not := func(sec, s string) {
		t.Helper()
		if strings.Contains(section(sec), s) {
			t.Errorf("[%s] should not contain %q", sec, s)
		}
	}
	has("global", "map to guest = Bad User")
	has("private", "guest ok = no")
	has("private", "valid users = alice bob")
	has("private", "write list = alice")
	has("private", "read only = yes")
	has("private", "force user = nobody")
	has("secure", "guest ok = yes")
	has("secure", "write list = alice")
	has("secure", "invalid users = carol")
	has("secure", "browseable = no")
	not("secure", "   valid users")
	has("public", "guest ok = yes")
	has("public", "read only = no")
	has("public", "comment = Everyone")
	not("public", "   valid users")
	has("empty", "invalid users = root")
	if !strings.HasPrefix(out, Header) {
		t.Error("missing header")
	}
}

func TestEnsureInclude(t *testing.T) {
	_, s := newFake(t)
	for i := 0; i < 2; i++ {
		if err := s.EnsureInclude(); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(s.SmbConf)
	if got := strings.Count(string(b), IncludeLine(s.Conf)); got != 1 {
		t.Fatalf("include appears %d times:\n%s", got, b)
	}
	if !strings.HasPrefix(string(b), "[global]\n   workgroup = WORKGROUP\n\n[homes]\n   browseable = no\n") {
		t.Fatalf("original config changed:\n%s", b)
	}
}

func TestShareLifecycle(t *testing.T) {
	f, m := newModule(t)
	ctx := context.Background()
	if _, err := m.AddUser(ctx, User{Name: "alice"}, "hunter22hunter"); err != nil {
		t.Fatal(err)
	}
	pw := f.ran("smbpasswd -a -s alice")
	if pw == nil || pw.stdin != "hunter22hunter\nhunter22hunter\n" {
		t.Fatalf("smbpasswd not run with password on stdin: %+v", f.calls)
	}
	if _, err := m.AddUser(ctx, User{Name: "alice"}, "hunter22hunter"); err == nil {
		t.Fatal("duplicate user allowed")
	}
	s, err := m.SaveShare(ctx, "", Share{Name: "Media", Path: "/srv/media", Access: map[string]string{"alice": Read}})
	if err != nil {
		t.Fatal(err)
	}
	if s.ForceUser != "nobody" {
		t.Errorf("force user = %q", s.ForceUser)
	}
	if _, err := m.SaveShare(ctx, "", Share{Name: "media", Path: "/srv/other"}); err == nil {
		t.Fatal("case-insensitive duplicate share allowed")
	}
	if f.ran("smbcontrol smbd reload-config") == nil && f.ran("systemctl enable --now smbd") == nil {
		t.Error("samba not reloaded")
	}
	if err := m.SetAccess(ctx, "media", "alice", Write); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(m.Samba.Conf)
	if !strings.Contains(string(conf), "write list = alice") {
		t.Fatalf("access not applied:\n%s", conf)
	}
	// Rename.
	if _, err := m.SaveShare(ctx, "Media", Share{Name: "Movies", Path: "/srv/media", Access: map[string]string{"alice": Write}, ForceUser: "nobody"}); err != nil {
		t.Fatal(err)
	}
	ov, err := m.List(ctx)
	if err != nil || len(ov.Shares) != 1 || ov.Shares[0].Name != "Movies" {
		t.Fatalf("list after rename: %+v %v", ov, err)
	}
	// Deleting the user removes them from shares.
	if err := m.DeleteUser(ctx, "alice"); err != nil {
		t.Fatal(err)
	}
	ov, _ = m.List(ctx)
	if len(ov.Users) != 0 || len(ov.Shares[0].Access) != 0 {
		t.Fatalf("user not cleaned up: %+v", ov)
	}
	if f.ran("smbpasswd -x alice") == nil {
		t.Error("samba user not removed")
	}
	if err := m.DeleteShare(ctx, "movies"); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteShare(ctx, "movies"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestApplyFailureRollsBack(t *testing.T) {
	f, m := newModule(t)
	ctx := context.Background()
	if _, err := m.SaveShare(ctx, "", Share{Name: "a", Path: "/srv/a"}); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(m.Samba.Conf)
	f.fail["testparm"] = errors.New("bad config")
	if _, err := m.SaveShare(ctx, "", Share{Name: "b", Path: "/srv/b"}); err == nil {
		t.Fatal("expected failure")
	}
	after, _ := os.ReadFile(m.Samba.Conf)
	if string(before) != string(after) {
		t.Error("procyon.conf not restored")
	}
	ov, _ := m.List(ctx)
	if len(ov.Shares) != 1 {
		t.Errorf("state not rolled back: %+v", ov.Shares)
	}
}

func TestAdoptExistingUser(t *testing.T) {
	f, m := newModule(t)
	f.pdb = "dave:1001:\nerin:1002:\n"
	ctx := context.Background()
	ov, _ := m.List(ctx)
	if strings.Join(ov.Unmanaged, ",") != "dave,erin" {
		t.Fatalf("unmanaged = %v", ov.Unmanaged)
	}
	u, err := m.AddUser(ctx, User{Name: "dave"}, "")
	if err != nil || u.Created {
		t.Fatalf("adopt: %+v %v", u, err)
	}
	if f.ran("smbpasswd") != nil || f.ran("useradd") != nil {
		t.Error("adopting must not touch the account")
	}
	if _, err := m.AddUser(ctx, User{Name: "zed"}, ""); err == nil {
		t.Error("empty password allowed for a new user")
	}
}

func TestNotInstalled(t *testing.T) {
	_, m := newModule(t)
	m.Samba.LookPath = func(string) (string, error) { return "", errors.New("missing") }
	ov, err := m.List(context.Background())
	if err != nil || ov.Status.Installed || ov.Status.Error == "" {
		t.Fatalf("status: %+v %v", ov.Status, err)
	}
	if _, err := m.SaveShare(context.Background(), "", Share{Name: "a", Path: "/srv/a"}); err == nil {
		t.Fatal("save should fail without samba")
	}
}

func TestRoutes(t *testing.T) {
	_, m := newModule(t)
	mux := http.NewServeMux()
	m.Routes(mux, func(fn http.HandlerFunc) http.Handler { return fn })
	do := func(method, path, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w
	}
	if w := do("POST", "/api/shares/users", `{"name":"bob","password":"longpassword"}`); w.Code != 200 {
		t.Fatalf("add user: %d %s", w.Code, w.Body)
	}
	if w := do("POST", "/api/shares/shares", `{"name":"Docs","path":"/srv/docs","security":"secure","access":{"bob":"write"}}`); w.Code != 200 {
		t.Fatalf("create share: %d %s", w.Code, w.Body)
	}
	if w := do("PUT", "/api/shares/shares/Docs/access/bob", `{"access":"read"}`); w.Code != 200 {
		t.Fatalf("set access: %d %s", w.Code, w.Body)
	}
	if w := do("PUT", "/api/shares/users/nobody-here", `{"password":"longpassword"}`); w.Code != 404 {
		t.Fatalf("unknown user: %d", w.Code)
	}
	if w := do("POST", "/api/shares/shares", `{"name":"x","path":"/etc"}`); w.Code != 400 {
		t.Fatalf("bad share: %d", w.Code)
	}
	w := do("GET", "/api/shares", "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"bob":"read"`) {
		t.Fatalf("list: %d %s", w.Code, w.Body)
	}
}

func TestAITools(t *testing.T) {
	_, m := newModule(t)
	tools := map[string]func(context.Context, json.RawMessage) (any, error){}
	for _, tl := range m.AITools() {
		if tl.Name != "shares_list" && !tl.Confirm {
			t.Errorf("%s changes state but doesn't need confirmation", tl.Name)
		}
		tools[tl.Name] = tl.Run
	}
	ctx := context.Background()
	if _, err := m.AddUser(ctx, User{Name: "alice"}, "longpassword"); err != nil {
		t.Fatal(err)
	}
	steps := []struct{ tool, in string }{
		{"shares_create", `{"name":"Media","path":"/srv/media","access":{"alice":"read"}}`},
		{"shares_set_access", `{"share":"Media","user":"alice","access":"write"}`},
		{"shares_update", `{"current_name":"Media","share":{"name":"Movies","path":"/srv/media","security":"secure","access":{"alice":"write"}}}`},
	}
	for _, s := range steps {
		if _, err := tools[s.tool](ctx, json.RawMessage(s.in)); err != nil {
			t.Fatalf("%s: %v", s.tool, err)
		}
	}
	out, err := tools["shares_list"](ctx, nil)
	ov := out.(Overview)
	if err != nil || len(ov.Shares) != 1 || ov.Shares[0].Name != "Movies" || ov.Shares[0].Access["alice"] != Write {
		t.Fatalf("list: %+v %v", ov, err)
	}
	if _, err := tools["shares_create"](ctx, json.RawMessage(`{"name":"x","path":"/etc"}`)); err == nil {
		t.Error("tool input not validated")
	}
}

func TestFilterSmbpasswd(t *testing.T) {
	in := "alice:1001:XX:AAAA:[U          ]:LCT-1:\nroot:0:XX:BBBB:[U]:LCT-1:\nbob:1002:XX:CCCC:[U]:LCT-1:\n"
	got := string(FilterSmbpasswd([]byte(in), []string{"alice", "root"}, func(n string) (string, bool) {
		if n == "root" {
			return "", false
		}
		return "2001", true
	}))
	if got != "alice:2001:XX:AAAA:[U          ]:LCT-1:\n" {
		t.Fatalf("got %q", got)
	}
}

func TestUpdateUser(t *testing.T) {
	f, m := newModule(t)
	ctx := context.Background()
	for _, n := range []string{"alice", "bob"} {
		if _, err := m.AddUser(ctx, User{Name: n}, "longpassword"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := m.SaveShare(ctx, "", Share{Name: "Media", Path: "/srv/media", Security: Secure, Access: map[string]string{"bob": Write}}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SaveShare(ctx, "", Share{Name: "Docs", Path: "/srv/docs", Access: map[string]string{"alice": Read}}); err != nil {
		t.Fatal(err)
	}
	desc := " Alice's laptop "
	u, err := m.UpdateUser(ctx, "alice", UserChange{Description: &desc, Password: "newpassword", Access: map[string]string{"Media": Write, "docs": None}})
	if err != nil || u.Description != "Alice's laptop" {
		t.Fatalf("update: %+v %v", u, err)
	}
	if c := f.calls[len(f.calls)-2]; c.argv != "smbpasswd -a -s alice" || c.stdin != "newpassword\nnewpassword\n" {
		t.Errorf("password not changed: %+v", f.calls)
	}
	ov, _ := m.List(ctx)
	acc := map[string]map[string]string{}
	for _, s := range ov.Shares {
		acc[s.Name] = s.Access
	}
	if acc["Media"]["alice"] != Write || acc["Media"]["bob"] != Write || len(acc["Docs"]) != 0 {
		t.Fatalf("access: %+v", acc)
	}
	// Bad input changes nothing, not even the password.
	f.calls = nil
	if _, err := m.UpdateUser(ctx, "alice", UserChange{Password: "anotherpassword", Access: map[string]string{"Nope": Read}}); err == nil {
		t.Fatal("unknown share accepted")
	}
	if _, err := m.UpdateUser(ctx, "alice", UserChange{Access: map[string]string{"Media": "admin"}}); err == nil {
		t.Fatal("bad level accepted")
	}
	if f.ran("smbpasswd") != nil {
		t.Error("password changed although the edit was refused")
	}
	if _, err := m.UpdateUser(ctx, "zed", UserChange{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want not found, got %v", err)
	}
}

func TestAddUserDeniedOnSecureShares(t *testing.T) {
	f, m := newModule(t)
	ctx := context.Background()
	if _, err := m.SaveShare(ctx, "", Share{Name: "Media", Path: "/srv/media", Security: Secure}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddUser(ctx, User{Name: "carol"}, "longpassword"); err != nil {
		t.Fatal(err)
	}
	conf, _ := os.ReadFile(m.Samba.Conf)
	if !strings.Contains(string(conf), "invalid users = carol") {
		t.Fatalf("new user not denied on a secure share:\n%s", conf)
	}
	// If Samba rejects the config, the new Samba user is taken out again.
	f.fail["testparm"] = errors.New("bad config")
	if _, err := m.AddUser(ctx, User{Name: "dan"}, "longpassword"); err == nil {
		t.Fatal("expected failure")
	}
	if f.ran("smbpasswd -x dan") == nil {
		t.Error("samba user not rolled back")
	}
}
