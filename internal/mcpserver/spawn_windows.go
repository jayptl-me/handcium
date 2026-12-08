//go:build windows

package mcpserver

import "os/exec"

// detach is a no-op on Windows: the bridge is started as a plain child.
// shortcut: bridge dies with the parent on Windows, upgrade if that bites.
func detach(cmd *exec.Cmd) {}
