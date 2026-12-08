//go:build !windows

package hands

import (
	"os/exec"
	"syscall"
)

// detachProcess puts the job in its own session so closing the hands server
// does not kill jobs already collecting output.
func detachProcess(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
