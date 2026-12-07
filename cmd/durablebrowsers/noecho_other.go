//go:build !windows && !linux

package main

import (
	"errors"
	"os"
)

// readNoEcho is not built here: a terminal cannot hide what is typed, so `secret set` takes its value
// from a pipe only.
func readNoEcho(f *os.File, prompt string) (line string, isTerm bool, err error) {
	if fi, err := f.Stat(); err == nil && fi.Mode()&os.ModeCharDevice != 0 {
		return "", true, errors.New("pipe the secret into `durablebrowsers secret set`: this system's terminal is not asked without echo")
	}
	return "", false, nil
}
