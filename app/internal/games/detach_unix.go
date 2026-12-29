//go:build unix

package games

import (
	"os/exec"
	"syscall"
)

// detach keeps the game running when the app and its terminal go away.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}
