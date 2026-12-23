package terminal

import "os/exec"

// hangup ends the session. PTYs aren't supported on Windows (dev builds
// only), so this is rarely reached.
func hangup(cmd *exec.Cmd, _ bool) { _ = cmd.Process.Kill() }

func ownGroup(*exec.Cmd) {}
