//go:build !windows

package mcpserver

import (
	"os/exec"
	"syscall"
)

// detach starts the bridge in its own session so it outlives this server.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
