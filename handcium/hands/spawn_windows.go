//go:build windows

package hands

import "os/exec"

// detachProcess is a no-op on Windows.
// shortcut: job shares the server console on Windows, upgrade if that bites.
func detachProcess(cmd *exec.Cmd) {}
