//go:build !windows

// Package winui is the little the launcher and the setup show and do of Windows' own.
package winui

import (
	"fmt"
	"os"
	"os/exec"
)

func Hide(*exec.Cmd) {}

func Started() {}

func LetForward() {}

func Error(text string) { fmt.Fprintln(os.Stderr, "durablebrowsers:", text) }
