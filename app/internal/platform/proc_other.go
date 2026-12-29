//go:build !windows

package platform

import "os/exec"

// HideWindow keeps a console program from opening a console window, which only
// happens on Windows.
func HideWindow(*exec.Cmd) {}
