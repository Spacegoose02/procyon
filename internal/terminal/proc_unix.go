//go:build !windows

package terminal

import (
	"os/exec"
	"syscall"
)

// hangup signals the session's whole process group (the PTY makes the
// process a session leader, so its pid is the group id).
func hangup(cmd *exec.Cmd, kill bool) {
	sig := syscall.SIGHUP
	if kill {
		sig = syscall.SIGKILL
	}
	_ = syscall.Kill(-cmd.Process.Pid, sig)
}

// ownGroup starts cmd in its own process group, so hangup reaches its
// children too.
func ownGroup(cmd *exec.Cmd) { cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true} }
