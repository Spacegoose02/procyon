package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/Spacegoose02/procyon/internal/ai"
)

var _ ai.ToolProvider = (*Module)(nil)

const (
	runDefault   = 60 * time.Second
	runMax       = 10 * time.Minute
	runOutputMax = 10000
)

type runIn struct {
	Command, App, Container string
	TimeoutSeconds          int
}

func (r *runIn) parse(in json.RawMessage) error {
	if err := json.Unmarshal(in, r); err != nil {
		return fmt.Errorf("bad tool input: %w", err)
	}
	if strings.TrimSpace(r.Command) == "" || strings.ContainsRune(r.Command, 0) {
		return errors.New("a command is required")
	}
	if len(r.Command) > 16<<10 {
		return errors.New("the command is too long")
	}
	if r.Container != "" && r.App == "" {
		return errors.New("container needs app too")
	}
	return nil
}

func (r *runIn) timeout() time.Duration {
	if r.TimeoutSeconds <= 0 {
		return runDefault
	}
	return min(time.Duration(r.TimeoutSeconds)*time.Second, runMax)
}

// AITools lets the assistant run one command at a time, each approved by the
// user, on the server or in an app's container.
func (m *Module) AITools() []ai.Tool {
	return []ai.Tool{{
		Name: "terminal_run",
		Description: "Run a shell command as root on the server, or inside an app's container when app is set, and return its output. " +
			"The user approves each command. Prefer the specific tools when one fits; use this for diagnosis and jobs without their own tool. " +
			"There is no keyboard input, so pass flags like -y and avoid interactive or endless programs.",
		Schema: map[string]any{"type": "object", "additionalProperties": false, "required": []string{"command"}, "properties": map[string]any{
			"command":        map[string]any{"type": "string", "description": "The command, run with sh -c."},
			"app":            map[string]any{"type": "string", "description": "Run it inside this app's container."},
			"container":      map[string]any{"type": "string", "description": "Which container, for apps with several."},
			"timeoutSeconds": map[string]any{"type": "integer", "description": "Stop it after this long (default 60, at most 600)."},
		}},
		Confirm: true,
		Preview: func(ctx context.Context, in json.RawMessage) (string, error) {
			var r runIn
			if err := r.parse(in); err != nil {
				return "", err
			}
			if r.App == "" {
				return "Run as root on the server:\n" + r.Command, nil
			}
			c, err := appContainer(ctx, r.App, r.Container)
			if err != nil {
				return "", err
			}
			return "Run in the " + c + " container:\n" + r.Command, nil
		},
		Run: func(ctx context.Context, in json.RawMessage) (any, error) {
			var r runIn
			if err := r.parse(in); err != nil {
				return nil, err
			}
			cmd := exec.Command("sh", "-c", r.Command)
			home := homeDir()
			cmd.Env = append(termEnv(home, ""), "TERM=dumb")
			if cmd.Dir = home; home == "" {
				cmd.Dir = "/"
			}
			if r.App != "" {
				c, err := appContainer(ctx, r.App, r.Container)
				if err != nil {
					return nil, err
				}
				cmd = exec.Command("docker", "exec", c, "sh", "-c", r.Command)
			}
			out, err := runCommand(ctx, cmd, r.timeout())
			if r.App != "" && errors.Is(err, errStopped) {
				// Killing docker exec doesn't stop what it started.
				err = fmt.Errorf("%w\n(The command may still be running inside the container.)", err)
			}
			return out, err
		},
	}}
}

var errStopped = errors.New("stopped")

// tailBuffer keeps the last max bytes written to it.
type tailBuffer struct {
	b   []byte
	max int
	cut bool
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.b = append(t.b, p...)
	if len(t.b) > t.max {
		t.b = append([]byte(nil), t.b[len(t.b)-t.max:]...)
		t.cut = true
	}
	return len(p), nil
}

// runCommand runs cmd in its own process group, stops the whole group at the
// time limit, and returns the end of its output with the exit code.
func runCommand(ctx context.Context, cmd *exec.Cmd, limit time.Duration) (any, error) {
	out := &tailBuffer{max: runOutputMax}
	cmd.Stdout, cmd.Stderr = out, out // the same writer: exec serializes writes
	ownGroup(cmd)
	// A background child can hold the output open after the shell exits.
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	timer := time.NewTimer(limit)
	defer timer.Stop()
	var err error
	stopped := ""
	select {
	case err = <-done:
	case <-timer.C:
		stopped = fmt.Sprintf("the command did not finish within %s", limit)
	case <-ctx.Done():
		stopped = "the request was canceled"
	}
	if stopped != "" {
		hangup(cmd, true)
		<-done
	}
	text := strings.ToValidUTF8(string(out.b), "�")
	if out.cut {
		text = "…(earlier output cut)\n" + text
	}
	if text == "" {
		text = "(no output)"
	}
	if stopped != "" {
		return nil, fmt.Errorf("%w: %s. Output so far:\n%s", errStopped, stopped, text)
	}
	var ee *exec.ExitError
	switch {
	case errors.As(err, &ee):
		return fmt.Sprintf("Exit code %d\n%s", ee.ExitCode(), text), nil
	case err != nil && !errors.Is(err, exec.ErrWaitDelay):
		return nil, err
	}
	return text, nil
}
