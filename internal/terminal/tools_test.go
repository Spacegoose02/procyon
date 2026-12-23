package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestRunTool(t *testing.T) {
	tl := New(t.TempDir()).AITools()[0]
	if !tl.Confirm {
		t.Fatal("terminal_run must ask first")
	}
	run := func(in string) (string, error) {
		out, err := tl.Run(context.Background(), json.RawMessage(in))
		s, _ := out.(string)
		return s, err
	}
	if s, err := run(`{"command":"echo out; echo err >&2; exit 3"}`); err != nil || s != "Exit code 3\nout\nerr\n" {
		t.Errorf("got %q %v", s, err)
	}
	if s, err := run(`{"command":"true"}`); err != nil || s != "(no output)" {
		t.Errorf("got %q %v", s, err)
	}
	if s, err := run(`{"command":"seq 1 20000"}`); err != nil || !strings.HasSuffix(s, "20000\n") || len(s) > runOutputMax+100 {
		t.Errorf("long output: %d bytes, %v", len(s), err)
	}
	for _, bad := range []string{`{}`, `{"command":"  "}`, `{"command":"ls","container":"x"}`} {
		if _, err := run(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
	pv, err := tl.Preview(context.Background(), json.RawMessage(`{"command":"df -h"}`))
	if err != nil || !strings.Contains(pv, "as root") || !strings.Contains(pv, "df -h") {
		t.Errorf("preview %q %v", pv, err)
	}
}

func TestRunCommandStopsChildren(t *testing.T) {
	start := time.Now()
	_, err := runCommand(context.Background(), exec.Command("sh", "-c", "echo hi; sleep 30 & sleep 30"), 300*time.Millisecond)
	if !errors.Is(err, errStopped) || !strings.Contains(err.Error(), "hi") {
		t.Errorf("err = %v", err)
	}
	if time.Since(start) > 5*time.Second {
		t.Error("children kept it waiting")
	}
}
