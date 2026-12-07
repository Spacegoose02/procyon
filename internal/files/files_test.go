package files

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestClean(t *testing.T) {
	for _, bad := range []string{"", "etc", "./x", "a/../b", "/x\x00y"} {
		if _, err := Clean(bad); !errors.Is(err, ErrBadPath) {
			t.Errorf("Clean(%q) = %v, want ErrBadPath", bad, err)
		}
	}
	if p, _ := Clean("/srv/../etc/./x/"); p != "/etc/x" {
		t.Errorf("Clean = %q", p)
	}
	for _, bad := range []string{"", ".", "..", "a/b"} {
		if ValidName(bad) == nil {
			t.Errorf("ValidName(%q) accepted", bad)
		}
	}
}

func TestGuard(t *testing.T) {
	tmp := t.TempDir()
	g := Guard{DataDir: "/var/lib/procyon"}
	os.Symlink("/usr", filepath.Join(tmp, "usrlink"))
	os.Symlink("/etc", filepath.Join(tmp, "etclink"))
	os.Symlink("/", filepath.Join(tmp, "rootlink"))

	for _, p := range []string{"/", "/etc", "/home", "/srv", "/mnt", "/usr/bin/ls", "/boot/grub", "/var/lib",
		"/var/lib/procyon", "/var/lib/procyon/apps/jellyfin", "/etc/fstab", "/etc/ssh", "/proc/1",
		filepath.Join(tmp, "usrlink", "bin"), // symlinked parent resolves into /usr
		filepath.Join(tmp, "rootlink", "etc"),
		filepath.Dir(tmp) + "/../../var/lib/docker",
	} {
		p = filepath.Clean(p)
		if err := g.CheckDestructive(p); !errors.Is(err, ErrProtected) {
			t.Errorf("CheckDestructive(%s) = %v, want ErrProtected", p, err)
		}
	}
	for _, p := range []string{filepath.Join(tmp, "a"), "/srv/appdata/jellyfin", "/etc/nginx/nginx.conf",
		filepath.Join(tmp, "etclink"), // deleting the symlink itself is fine
	} {
		if err := g.CheckDestructive(p); err != nil {
			t.Errorf("CheckDestructive(%s) = %v", p, err)
		}
	}

	for _, p := range []string{"/proc/sys/x", "/sys/x", "/dev/sda", "/usr/local/bin/x", "/var/lib/procyon/config.json",
		filepath.Join(tmp, "usrlink", "x")} {
		if err := g.CheckWrite(p); !errors.Is(err, ErrProtected) {
			t.Errorf("CheckWrite(%s) = %v, want ErrProtected", p, err)
		}
	}
	for _, p := range []string{"/etc/fstab", "/srv/appdata/x/config.yml", filepath.Join(tmp, "new", "deep", "file")} {
		if err := g.CheckWrite(p); err != nil {
			t.Errorf("CheckWrite(%s) = %v", p, err)
		}
	}
}

func TestUnescapeMount(t *testing.T) {
	if got := unescapeMount(`/mnt/my\040disk`); got != "/mnt/my disk" {
		t.Errorf("got %q", got)
	}
}

func TestWriteFile(t *testing.T) {
	tmp := t.TempDir()
	p := filepath.Join(tmp, "sub", "a.txt")
	if err := WriteFile(p, strings.NewReader("one"), false, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if err := WriteFile(p, strings.NewReader("two"), false, time.Time{}); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("no-overwrite: %v", err)
	}
	os.Chmod(p, 0o600)
	if err := WriteFile(p, strings.NewReader("two"), true, time.Time{}); err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(p)
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode not kept: %v", fi.Mode())
	}
	if err := WriteFile(p, strings.NewReader("three"), true, fi.ModTime().Add(-time.Hour)); !errors.Is(err, ErrChanged) {
		t.Errorf("stale write: %v", err)
	}
	// Writing through a symlink edits the target and keeps the link.
	link := filepath.Join(tmp, "link.txt")
	os.Symlink(p, link)
	if err := WriteFile(link, strings.NewReader("four"), true, time.Time{}); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != "four" {
		t.Errorf("target = %q", b)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&fs.ModeSymlink == 0 {
		t.Error("symlink replaced")
	}
	if b, _, err := ReadText(p); err != nil || string(b) != "four" {
		t.Errorf("ReadText = %q, %v", b, err)
	}
	bin := filepath.Join(tmp, "bin")
	os.WriteFile(bin, []byte{0, 1, 2}, 0o644)
	if _, _, err := ReadText(bin); !errors.Is(err, ErrBinary) {
		t.Errorf("binary: %v", err)
	}
	ents, _ := filepath.Glob(filepath.Join(tmp, "sub", ".*procyon*"))
	if len(ents) != 0 {
		t.Errorf("temp files left: %v", ents)
	}
}

func TestMoveCopyRemove(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	d := filepath.Join(tmp, "d")
	os.MkdirAll(filepath.Join(d, "inner"), 0o755)
	os.WriteFile(filepath.Join(d, "inner", "f"), []byte("x"), 0o644)

	if err := Move(ctx, d, filepath.Join(d, "inner", "d")); !errors.Is(err, ErrBadPath) {
		t.Errorf("move into itself: %v", err)
	}
	if err := Copy(ctx, d, filepath.Join(tmp, "c")); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(tmp, "c", "inner", "f")); string(b) != "x" {
		t.Error("copy content")
	}
	if err := Move(ctx, d, filepath.Join(tmp, "c")); !errors.Is(err, fs.ErrExist) {
		t.Errorf("move onto existing: %v", err)
	}
	if err := Move(ctx, d, filepath.Join(tmp, "e")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "e", "inner", "f")); err != nil {
		t.Error(err)
	}
	// Removing a symlink to a folder removes only the link.
	os.Symlink(filepath.Join(tmp, "e"), filepath.Join(tmp, "l"))
	if err := Remove(filepath.Join(tmp, "l")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(tmp, "e", "inner", "f")); err != nil {
		t.Error("symlink target was deleted")
	}
}

func TestPerms(t *testing.T) {
	tmp := t.TempDir()
	d := filepath.Join(tmp, "d")
	os.MkdirAll(filepath.Join(d, "sub"), 0o700)
	os.WriteFile(filepath.Join(d, "sub", "f"), nil, 0o600)
	os.WriteFile(filepath.Join(d, "run.sh"), nil, 0o700)
	if err := Perms(d, 0o750, true, -1, -1, false); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Stat(filepath.Join(d, "sub")); fi.Mode().Perm() != 0o700 {
		t.Error("non-recursive chmod touched children")
	}
	if err := FixPerms(d, os.Getuid(), os.Getgid()); err != nil {
		t.Fatal(err)
	}
	for p, want := range map[string]fs.FileMode{d: 0o775, filepath.Join(d, "sub"): 0o775,
		filepath.Join(d, "sub", "f"): 0o664, filepath.Join(d, "run.sh"): 0o775} {
		if fi, _ := os.Stat(p); fi.Mode().Perm() != want {
			t.Errorf("%s = %v, want %v", p, fi.Mode().Perm(), want)
		}
	}
	if m, err := ParseMode("2775"); err != nil || toOSMode(m)&fs.ModeSetgid == 0 {
		t.Errorf("ParseMode setgid: %v %v", m, err)
	}
	for _, bad := range []string{"", "9", "abc", "17777"} {
		if _, err := ParseMode(bad); err == nil {
			t.Errorf("ParseMode(%q) accepted", bad)
		}
	}
	if id, err := LookupUser("0"); err != nil || id != 0 {
		t.Errorf("LookupUser(0) = %d, %v", id, err)
	}
	if id, _ := LookupUser(""); id != -1 {
		t.Error("empty user should mean unchanged")
	}
	if _, err := LookupUser("no-such-user-procyon"); err == nil {
		t.Error("unknown user accepted")
	}
}

func TestZip(t *testing.T) {
	tmp := t.TempDir()
	d := filepath.Join(tmp, "album")
	os.MkdirAll(filepath.Join(d, "cd1"), 0o755)
	os.WriteFile(filepath.Join(d, "cd1", "song.txt"), []byte("la la"), 0o644)
	var buf bytes.Buffer
	if err := Zip(&buf, d); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	if got := strings.Join(names, ","); got != "album/,album/cd1/,album/cd1/song.txt" {
		t.Errorf("zip entries = %s", got)
	}
}

func TestHTTP(t *testing.T) {
	tmp := t.TempDir()
	m := New(filepath.Join(tmp, "procyon-data"), func() string { return tmp })
	os.MkdirAll(filepath.Join(tmp, "procyon-data"), 0o755)
	mux := http.NewServeMux()
	m.Routes(mux, func(fn http.HandlerFunc) http.Handler { return fn })
	do := func(method, path, body string) *httptest.ResponseRecorder {
		rr := httptest.NewRecorder()
		mux.ServeHTTP(rr, httptest.NewRequest(method, path, strings.NewReader(body)))
		return rr
	}
	q := func(p string) string { return url.QueryEscape(p) }

	f := filepath.Join(tmp, "notes.txt")
	if rr := do("PUT", "/api/files/write?path="+q(f), "hello"); rr.Code != 200 {
		t.Fatalf("write: %d %s", rr.Code, rr.Body)
	}
	if rr := do("PUT", "/api/files/write?path="+q(f), "again"); rr.Code != 409 {
		t.Errorf("write without overwrite: %d", rr.Code)
	}
	rr := do("GET", "/api/files/list?path="+q(tmp), "")
	var list struct {
		Entries  []Entry
		Writable bool
	}
	json.Unmarshal(rr.Body.Bytes(), &list)
	if rr.Code != 200 || len(list.Entries) != 2 || list.Entries[0].Name != "procyon-data" || !list.Writable {
		t.Errorf("list: %d %s", rr.Code, rr.Body)
	}
	if rr := do("GET", "/api/files/read?path="+q(f), ""); !strings.Contains(rr.Body.String(), `"content":"hello"`) {
		t.Errorf("read: %s", rr.Body)
	}
	rr = do("GET", "/api/files/download?path="+q(f), "")
	if rr.Body.String() != "hello" || !strings.Contains(rr.Header().Get("Content-Disposition"), "attachment") {
		t.Errorf("download: %q %v", rr.Body, rr.Header())
	}
	if rr := do("GET", "/api/files/list?path=relative", ""); rr.Code != 400 {
		t.Errorf("relative path: %d", rr.Code)
	}
	if rr := do("GET", "/api/files/list?path="+q(filepath.Join(tmp, "nope")), ""); rr.Code != 404 {
		t.Errorf("missing: %d", rr.Code)
	}
	// Procyon's own data folder and system paths are refused.
	if rr := do("PUT", "/api/files/write?path="+q(filepath.Join(tmp, "procyon-data", "config.json")), "{}"); rr.Code != 403 {
		t.Errorf("write into data dir: %d", rr.Code)
	}
	if rr := do("POST", "/api/files/delete", `{"paths":["`+f+`","/etc"]}`); rr.Code != 403 {
		t.Errorf("delete /etc: %d", rr.Code)
	}
	if _, err := os.Stat(f); err != nil {
		t.Error("a refused batch must not delete anything")
	}
	if rr := do("POST", "/api/files/move", `{"from":"`+f+`","to":"`+tmp+`/renamed.txt"}`); rr.Code != 200 {
		t.Errorf("rename: %d %s", rr.Code, rr.Body)
	}
	if rr := do("POST", "/api/files/move", `{"from":"`+tmp+`/renamed.txt","to":"/usr/renamed.txt"}`); rr.Code != 403 {
		t.Errorf("move into /usr: %d", rr.Code)
	}
	if rr := do("POST", "/api/files/mkdir", `{"path":"`+tmp+`/new"}`); rr.Code != 200 {
		t.Errorf("mkdir: %d %s", rr.Code, rr.Body)
	}
	if rr := do("POST", "/api/files/perms", `{"paths":["`+tmp+`/new"],"mode":"750"}`); rr.Code != 200 {
		t.Errorf("perms: %d %s", rr.Code, rr.Body)
	}
	if fi, _ := os.Stat(tmp + "/new"); fi.Mode().Perm() != 0o750 {
		t.Errorf("perms not applied: %v", fi.Mode())
	}
	if rr := do("POST", "/api/files/delete", `{"paths":["`+tmp+`/new","`+tmp+`/renamed.txt"]}`); rr.Code != 200 {
		t.Errorf("delete: %d %s", rr.Code, rr.Body)
	}
	rr = do("GET", "/api/files/places", "")
	if !strings.Contains(rr.Body.String(), `"kind":"appdata"`) {
		t.Errorf("places: %s", rr.Body)
	}
}
