//go:build !windows

package chrome

import "os/exec"

// hide is nothing beyond Windows.
func hide(*exec.Cmd) {}
