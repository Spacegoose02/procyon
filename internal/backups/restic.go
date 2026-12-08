package backups

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Restic runs the restic CLI. The repository and its password always go
// through the environment, never argv, so they don't show up in ps.
type Restic struct {
	Bin      string // default "restic"
	Rclone   string // default "rclone"
	CacheDir string // RESTIC_CACHE_DIR
}

func (r *Restic) bin() string {
	if r.Bin != "" {
		return r.Bin
	}
	return "restic"
}

func (r *Restic) rclone() string {
	if r.Rclone != "" {
		return r.Rclone
	}
	return "rclone"
}

// env builds the environment for one repository.
func (r *Restic) env(ctx context.Context, repo Repository) ([]string, error) {
	env := append(os.Environ(),
		"RESTIC_REPOSITORY="+repo.Location(),
		"RESTIC_PASSWORD="+repo.Password,
		"RESTIC_PROGRESS_FPS=1",
	)
	if r.CacheDir != "" {
		env = append(env, "RESTIC_CACHE_DIR="+r.CacheDir)
	}
	for k, v := range repo.Env {
		if k == "RCLONE_SMB_PASS" && v != "" {
			// rclone wants obscured passwords. Pass it on stdin, not argv.
			ob, err := r.obscure(ctx, v)
			if err != nil {
				return nil, err
			}
			v = ob
		}
		env = append(env, k+"="+v)
	}
	return env, nil
}

func (r *Restic) obscure(ctx context.Context, pw string) (string, error) {
	cmd := exec.CommandContext(ctx, r.rclone(), "obscure", "-")
	cmd.Stdin = strings.NewReader(pw)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("rclone obscure: %w (is rclone installed?)", err)
	}
	return strings.TrimSpace(string(out)), nil
}

func (r *Restic) command(ctx context.Context, repo Repository, args ...string) (*exec.Cmd, error) {
	env, err := r.env(ctx, repo)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, r.bin(), args...)
	cmd.Env = env
	// Let restic remove its lock when canceled instead of being killed.
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 30 * time.Second
	return cmd, nil
}

// Output runs restic and returns stdout. Errors carry the end of stderr.
func (r *Restic) Output(ctx context.Context, repo Repository, args ...string) ([]byte, error) {
	cmd, err := r.command(ctx, repo, args...)
	if err != nil {
		return nil, err
	}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return out, resticErr(err, stderr.String())
	}
	return out, nil
}

// Stream runs restic, calling onLine for each stdout line and copying stderr
// to log. It returns the exit code (-1 if restic didn't run).
func (r *Restic) Stream(ctx context.Context, repo Repository, log io.Writer, onLine func(string), args ...string) (int, error) {
	cmd, err := r.command(ctx, repo, args...)
	if err != nil {
		return -1, err
	}
	var tail tailBuf
	cmd.Stderr = io.MultiWriter(log, &tail)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return -1, err
	}
	if err := cmd.Start(); err != nil {
		return -1, fmt.Errorf("starting restic: %w (is restic installed?)", err)
	}
	sc := bufio.NewScanner(stdout)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		onLine(sc.Text())
	}
	err = cmd.Wait()
	code := cmd.ProcessState.ExitCode()
	if err != nil {
		return code, resticErr(err, tail.String())
	}
	return code, nil
}

// resticErr turns an exec error into the most useful line restic printed.
func resticErr(err error, stderr string) error {
	if errors.Is(err, exec.ErrNotFound) {
		return errors.New("restic is not installed. Install it with: sudo apt install restic")
	}
	lines := strings.Split(strings.TrimSpace(stderr), "\n")
	var keep []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "{") {
			continue
		}
		keep = append(keep, l)
	}
	if len(keep) > 4 {
		keep = keep[len(keep)-4:]
	}
	if len(keep) == 0 {
		return err
	}
	return errors.New(strings.Join(keep, "\n"))
}

// tailBuf keeps the last 8 KB written to it.
type tailBuf struct{ b []byte }

func (t *tailBuf) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > 8<<10 {
		t.b = t.b[len(t.b)-8<<10:]
	}
	return len(p), nil
}
func (t *tailBuf) String() string { return string(t.b) }

// Tools reports which helper programs are installed.
type Tools struct {
	Restic        bool     `json:"restic"`
	ResticVersion string   `json:"resticVersion,omitempty"`
	Rclone        bool     `json:"rclone"`
	RcloneRemotes []string `json:"rcloneRemotes,omitempty"`
}

// Detect checks for restic and rclone and lists configured rclone remotes.
func (r *Restic) Detect(ctx context.Context) Tools {
	var t Tools
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, r.bin(), "version").Output(); err == nil {
		t.Restic = true
		if f := strings.Fields(string(out)); len(f) > 1 {
			t.ResticVersion = f[1]
		}
	}
	if out, err := exec.CommandContext(ctx, r.rclone(), "listremotes").Output(); err == nil {
		t.Rclone = true
		for _, l := range strings.Split(string(out), "\n") {
			if l = strings.TrimSpace(l); l != "" {
				t.RcloneRemotes = append(t.RcloneRemotes, l)
			}
		}
	} else if _, err := exec.LookPath(r.rclone()); err == nil {
		t.Rclone = true
	}
	return t
}
