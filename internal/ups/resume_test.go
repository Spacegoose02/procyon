package ups

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestResumeAfterShutdown(t *testing.T) {
	defer func(d time.Duration) { resumeRetry = d }(resumeRetry)
	resumeRetry = time.Millisecond
	m, n, _, now := testModule(t)
	m.stopContainers(context.Background(), 30)
	b, err := os.ReadFile(m.stoppedPath())
	if err != nil || !strings.Contains(string(b), `"abc"`) || strings.Contains(string(b), `"def"`) {
		t.Fatalf("stopped.json = %s, %v; want only abc, which has a restart policy", b, err)
	}

	// Next boot: Docker takes a while, one container was stopped by the
	// user since (a failed poweroff), one runs already, one is gone.
	m.saveStopped(stoppedFile{Containers: []string{"abc", "user", "up", "gone"}, Done: *now})
	at := func(d time.Duration) string { return now.Add(d).Format(time.RFC3339Nano) }
	down := 2
	var cmds []string
	m.Run = func(_ context.Context, name string, args ...string) ([]byte, error) {
		switch args[0] {
		case "version":
			if down > 0 {
				down--
				return nil, errors.New("no docker")
			}
		case "inspect":
			return []byte("abc|false|" + at(-time.Second) + "|unless-stopped\nuser|false|" + at(time.Hour) + "|unless-stopped\n" +
				"up|true|" + at(-time.Second) + "|always\nerror: no such object: gone\n"), errors.New("exit status 1")
		default:
			cmds = append(cmds, strings.Join(args, " "))
		}
		return nil, nil
	}
	m.Resume(context.Background())
	if !slices.Equal(cmds, []string{"start abc"}) {
		t.Errorf("ran %q", cmds)
	}
	if last := n.events[len(n.events)-1]; last.level != "info" || !strings.Contains(last.text, "started 1 container") {
		t.Errorf("event %+v", last)
	}
	m.Resume(context.Background()) // once only
	if len(cmds) != 1 {
		t.Errorf("ran again: %q", cmds)
	}
}

// The server goes down again before the apps of the last shutdown are back.
func TestSecondShutdownKeepsList(t *testing.T) {
	m, _, _, now := testModule(t)
	m.saveStopped(stoppedFile{Containers: []string{"old"}, Done: *now})
	m.stopContainers(context.Background(), 30)
	b, _ := os.ReadFile(m.stoppedPath())
	if !strings.Contains(string(b), `"old","abc"`) {
		t.Errorf("stopped.json = %s", b)
	}
	m.shutdown = &ShutdownState{}
	m.Resume(context.Background())
	if _, err := os.Stat(m.stoppedPath()); err != nil {
		t.Error("Resume took the list during a shutdown")
	}
}

func TestResumeWithoutDocker(t *testing.T) {
	defer func(r, d time.Duration) { resumeRetry, resumeTimeout = r, d }(resumeRetry, resumeTimeout)
	resumeRetry, resumeTimeout = time.Millisecond, 20*time.Millisecond
	m, _, _, _ := testModule(t)
	m.saveStopped(stoppedFile{Containers: []string{"abc"}})
	m.Run = func(context.Context, string, ...string) ([]byte, error) { return nil, errors.New("no docker") }
	m.Resume(context.Background())
	if _, err := os.Stat(m.stoppedPath()); err != nil {
		t.Error("the list is gone, so the next start can't try again")
	}
}

// TestResumeRealDocker needs PROCYON_TEST_DOCKER_IMAGE (an image whose
// command keeps running and ends on SIGTERM) and PROCYON_TEST_DOCKER_RESTART,
// a program that restarts the Docker daemon, standing in for a reboot.
func TestResumeRealDocker(t *testing.T) {
	image, restart := os.Getenv("PROCYON_TEST_DOCKER_IMAGE"), os.Getenv("PROCYON_TEST_DOCKER_RESTART")
	if image == "" || restart == "" {
		t.Skip("PROCYON_TEST_DOCKER_IMAGE and PROCYON_TEST_DOCKER_RESTART not set")
	}
	m, _, _, _ := testModule(t)
	m.Run, m.Now = ExecRunner, time.Now
	ctx := context.Background()
	docker := func(args ...string) string {
		out, err := ExecRunner(ctx, "docker", args...)
		if err != nil {
			t.Fatalf("docker %v: %v %s", args, err, out)
		}
		return string(out)
	}
	names := map[string]string{"pt-ups": "unless-stopped", "pt-always": "always", "pt-user": "unless-stopped", "pt-nopolicy": "no"}
	for n, p := range names {
		docker("run", "-d", "--network", "none", "--name", n, "--restart", p, image)
		defer ExecRunner(ctx, "docker", "rm", "-f", n)
	}
	docker("stop", "pt-user")
	m.stopContainers(ctx, 5)
	if out, err := ExecRunner(ctx, restart); err != nil {
		t.Fatalf("restart: %v %s", err, out)
	}
	state := func(n string) string { return strings.TrimSpace(docker("inspect", "-f", "{{.State.Running}}", n)) }
	if state("pt-ups") != "false" {
		t.Error("Docker started pt-ups by itself; this workaround may no longer be needed")
	}
	m.Resume(ctx)
	for n, want := range map[string]string{"pt-ups": "true", "pt-always": "true", "pt-user": "false", "pt-nopolicy": "false"} {
		if got := state(n); got != want {
			t.Errorf("%s running = %s, want %s", n, got, want)
		}
	}
}
