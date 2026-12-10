package registries

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type call struct {
	stdin string
	args  string
}

func newTest(t *testing.T) (*Module, *[]call) {
	t.Helper()
	var calls []call
	m := &Module{ConfigDir: t.TempDir()}
	m.run = func(_ context.Context, stdin string, args ...string) (string, error) {
		calls = append(calls, call{stdin, strings.Join(args, " ")})
		if strings.Contains(stdin, "wrong") {
			return "WARNING! Using --password-stdin\nError response from daemon: unauthorized: bad credentials", errors.New("exit status 1")
		}
		return "Login Succeeded", nil
	}
	return m, &calls
}

func TestAddPassesPasswordOnStdinOnly(t *testing.T) {
	m, calls := newTest(t)
	if _, err := m.Add(context.Background(), "https://ghcr.io/", "me", "s3cret"); err != nil {
		t.Fatal(err)
	}
	c := (*calls)[0]
	if c.stdin != "s3cret" || c.args != "login --username=me --password-stdin ghcr.io" {
		t.Fatalf("call = %+v", c)
	}
	if strings.Contains(c.args, "s3cret") {
		t.Fatal("password on the command line")
	}
	// Docker Hub needs no server argument.
	if _, err := m.Add(context.Background(), "docker.io", "me", "x"); err != nil {
		t.Fatal(err)
	}
	if got := (*calls)[1].args; got != "login --username=me --password-stdin" {
		t.Errorf("hub login = %s", got)
	}
	_, err := m.Add(context.Background(), "ghcr.io", "me", "wrong")
	if err == nil || !strings.Contains(err.Error(), "unauthorized") || strings.Contains(err.Error(), "WARNING") {
		t.Errorf("err = %v", err)
	}
}

func TestValidation(t *testing.T) {
	m, calls := newTest(t)
	for _, c := range []struct{ server, user, pass string }{
		{"-H evil", "me", "x"},
		{"ghcr.io; rm -rf /", "me", "x"},
		{"ghcr.io", "", "x"},
		{"ghcr.io", "me\nroot", "x"},
		{"ghcr.io", "me", ""},
		{"ghcr.io", "me", "a\nb"},
		{"ghcr.io:99999999", "me", "x"},
	} {
		if _, err := m.Add(context.Background(), c.server, c.user, c.pass); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if err := m.Remove(context.Background(), "--all"); err == nil {
		t.Error("remove --all accepted")
	}
	if len(*calls) != 0 {
		t.Errorf("docker ran for bad input: %v", *calls)
	}
	for _, ok := range []string{"ghcr.io", "registry.example.com:5000", "localhost:5000", "git.sgiu.net", "quay.io/org"} {
		if _, err := NormalizeServer(ok); err != nil {
			t.Errorf("%s rejected: %v", ok, err)
		}
	}
}

func TestListNeverReturnsSecrets(t *testing.T) {
	m, _ := newTest(t)
	auth := base64.StdEncoding.EncodeToString([]byte("alice:topsecret"))
	cfg := `{"auths":{"https://index.docker.io/v1/":{"auth":"` + auth + `"},"ghcr.io":{"auth":"` + auth + `"},"quay.io":{}},"credsStore":"pass"}`
	if err := os.WriteFile(filepath.Join(m.ConfigDir, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	list, err := m.List()
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(list)
	if strings.Contains(string(b), "topsecret") || strings.Contains(string(b), auth) {
		t.Fatalf("secret leaked: %s", b)
	}
	if len(list) != 3 || list[0].Label != "Docker Hub" || list[0].Server != "" || list[0].Username != "alice" ||
		list[1].Server != "ghcr.io" || list[2].Server != "quay.io" || !list[2].Helper {
		t.Errorf("list = %s", b)
	}
}

func TestListWithoutConfig(t *testing.T) {
	m, _ := newTest(t)
	list, err := m.List()
	if err != nil || len(list) != 0 {
		t.Fatalf("%v %v", list, err)
	}
}

func TestRemove(t *testing.T) {
	m, calls := newTest(t)
	if err := m.Remove(context.Background(), "ghcr.io"); err != nil {
		t.Fatal(err)
	}
	if err := m.Remove(context.Background(), ""); err != nil {
		t.Fatal(err)
	}
	if (*calls)[0].args != "logout ghcr.io" || (*calls)[1].args != "logout" {
		t.Errorf("calls = %+v", *calls)
	}
}
