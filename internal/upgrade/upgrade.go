// Package upgrade checks GitHub Releases for a newer Procyon and swaps the
// running binary in place. systemd then restarts the service.
package upgrade

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
)

// Repo is the GitHub repository releases come from.
const Repo = "Spacegoose02/procyon"

type asset struct {
	Name string `json:"name"`
	URL  string `json:"url"` // API URL; works for private repos with a token
}

// Release is the latest published release.
type Release struct {
	Tag    string  `json:"tag_name"`
	Notes  string  `json:"body"`
	URL    string  `json:"html_url"`
	Assets []asset `json:"assets"`
}

// Check describes whether an update is available.
type Check struct {
	Current   string `json:"current"`
	Latest    string `json:"latest"`
	Available bool   `json:"available"`
	Notes     string `json:"notes,omitempty"`
	URL       string `json:"url,omitempty"`
}

var client = &http.Client{Timeout: 5 * time.Minute}

func request(ctx context.Context, url, accept string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", accept)
	req.Header.Set("User-Agent", "procyon-updater")
	// Optional token, needed only while the repo is private.
	if tok := os.Getenv("PROCYON_GITHUB_TOKEN"); tok != "" {
		req.Header.Set("Authorization", "Bearer "+tok)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	return resp, nil
}

// Latest fetches the newest release.
func Latest(ctx context.Context) (*Release, error) {
	resp, err := request(ctx, "https://api.github.com/repos/"+Repo+"/releases/latest", "application/vnd.github+json")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var r Release
	return &r, json.NewDecoder(resp.Body).Decode(&r)
}

// CheckFor compares the running version with the latest release.
func CheckFor(ctx context.Context, current string) (*Check, error) {
	r, err := Latest(ctx)
	if err != nil {
		return nil, err
	}
	return &Check{Current: current, Latest: r.Tag, Available: Newer(r.Tag, current), Notes: r.Notes, URL: r.URL}, nil
}

// Newer reports whether version a is newer than b ("v1.2.3" style). A "dev"
// build is never considered older, so dev builds don't auto-replace themselves.
func Newer(a, b string) bool {
	if b == "dev" || b == "" {
		return false
	}
	pa, pb := parse(a), parse(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}

func parse(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(v, "v")
	v = strings.SplitN(v, "-", 2)[0]
	for i, p := range strings.SplitN(v, ".", 3) {
		out[i], _ = strconv.Atoi(p)
	}
	return out
}

// AssetName is the release file for this machine.
func AssetName() string { return "procyon-linux-" + runtime.GOARCH }

// Apply downloads the latest binary, verifies its checksum and replaces the
// current executable. The caller should then exit so systemd restarts it.
func Apply(ctx context.Context, current string) (string, error) {
	r, err := Latest(ctx)
	if err != nil {
		return "", err
	}
	if !Newer(r.Tag, current) {
		return current, errors.New("already up to date")
	}
	var bin, sums *asset
	for i := range r.Assets {
		switch r.Assets[i].Name {
		case AssetName():
			bin = &r.Assets[i]
		case "checksums.txt":
			sums = &r.Assets[i]
		}
	}
	if bin == nil || sums == nil {
		return "", fmt.Errorf("release %s has no %s or checksums.txt", r.Tag, AssetName())
	}
	want, err := expectedSum(ctx, sums.URL, bin.Name)
	if err != nil {
		return "", err
	}
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	exe, _ = filepath.EvalSymlinks(exe)
	tmp := exe + ".new"
	if err := download(ctx, bin.URL, tmp, want); err != nil {
		os.Remove(tmp)
		return "", err
	}
	// Sanity-check the new binary runs before swapping it in.
	if out, err := exec.CommandContext(ctx, tmp, "version").CombinedOutput(); err != nil {
		os.Remove(tmp)
		return "", fmt.Errorf("new binary failed to run: %v: %s", err, out)
	}
	_ = os.Rename(exe, exe+".old") // kept for manual rollback
	if err := os.Rename(tmp, exe); err != nil {
		_ = os.Rename(exe+".old", exe)
		return "", err
	}
	return r.Tag, nil
}

func expectedSum(ctx context.Context, url, name string) (string, error) {
	resp, err := request(ctx, url, "application/octet-stream")
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(resp.Body)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return f[0], nil
		}
	}
	return "", fmt.Errorf("no checksum for %s", name)
}

func download(ctx context.Context, url, dst, wantSum string) error {
	resp, err := request(ctx, url, "application/octet-stream")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	f, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(f, h), resp.Body); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if got := hex.EncodeToString(h.Sum(nil)); got != wantSum {
		return fmt.Errorf("checksum mismatch: got %s want %s", got, wantSum)
	}
	return nil
}
