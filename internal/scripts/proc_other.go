//go:build !unix

package scripts

import "os/exec"

func setProcessGroup(cmd *exec.Cmd) {}
