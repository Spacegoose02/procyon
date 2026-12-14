// Package docker is a thin wrapper around the docker CLI. Shelling out to the
// CLI (instead of linking the Docker SDK) keeps the binary small and means
// Procyon behaves exactly like `docker compose` does on the command line.
package docker

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// Run executes `docker <args...>` and returns combined stdout+stderr.
func Run(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	s := strings.TrimSpace(out.String())
	if err != nil {
		return s, fmt.Errorf("%s (%v)", lastLine(s), err)
	}
	return s, nil
}

// RunInput is Run with stdin, for secrets such as `docker login
// --password-stdin` that must not appear in the process list.
func RunInput(ctx context.Context, stdin string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Stdin = strings.NewReader(stdin)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	s := strings.TrimSpace(out.String())
	if err != nil {
		return s, fmt.Errorf("%s (%v)", lastLine(s), err)
	}
	return s, nil
}

// RunLines is Run that also hands each line of output to line as it
// arrives, for commands whose progress is shown live.
func RunLines(ctx context.Context, line func(string), args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	pr, pw := io.Pipe()
	cmd.Stdout = pw
	cmd.Stderr = pw
	var out bytes.Buffer
	done := make(chan struct{})
	go func() {
		defer close(done)
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 64*1024), 1<<20)
		for sc.Scan() {
			out.WriteString(sc.Text() + "\n")
			line(sc.Text())
		}
		_, _ = io.Copy(&out, pr) // a line too long to scan
	}()
	err := cmd.Run()
	_ = pw.Close()
	<-done
	s := strings.TrimSpace(out.String())
	if err != nil {
		return s, fmt.Errorf("%s (%v)", lastLine(s), err)
	}
	return s, nil
}

// ComposeLines is Compose with RunLines.
func ComposeLines(ctx context.Context, line func(string), project, file string, args ...string) (string, error) {
	full := append([]string{"compose", "-p", project, "-f", file}, args...)
	return RunLines(ctx, line, full...)
}

// Compose runs `docker compose -p <project> -f <file> <args...>`.
func Compose(ctx context.Context, project, file string, args ...string) (string, error) {
	full := append([]string{"compose", "-p", project, "-f", file}, args...)
	return Run(ctx, full...)
}

// Container is the subset of `docker ps` output Procyon cares about.
type Container struct {
	App    string `json:"app"`
	Name   string `json:"name"`
	State  string `json:"state"`
	Status string `json:"status"`
	Image  string `json:"image"`
}

// ListByLabel lists containers (running or not) that carry the given label.
func ListByLabel(ctx context.Context, label string) ([]Container, error) {
	format := fmt.Sprintf(`{{.Label %q}}\t{{.Names}}\t{{.State}}\t{{.Status}}\t{{.Image}}`, label)
	out, err := Run(ctx, "ps", "-a", "--filter", "label="+label, "--format", format)
	if err != nil {
		return nil, err
	}
	var res []Container
	for _, line := range strings.Split(out, "\n") {
		f := strings.Split(line, "\t")
		if len(f) != 5 {
			continue
		}
		res = append(res, Container{App: f[0], Name: f[1], State: f[2], Status: f[3], Image: f[4]})
	}
	return res, nil
}

// Available reports whether the docker daemon is reachable.
func Available() error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err := Run(ctx, "version", "--format", "{{.Server.Version}}")
	return err
}

// lastLine returns the most useful single line of CLI output for an error.
func lastLine(s string) string {
	lines := strings.Split(strings.TrimSpace(s), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := strings.TrimSpace(lines[i]); l != "" {
			return l
		}
	}
	return "docker command failed"
}
