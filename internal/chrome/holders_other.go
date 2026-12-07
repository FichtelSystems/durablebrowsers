//go:build !windows && !linux

package chrome

func processes() ([]proc, error) { return nil, errNoProcesses }

func end(int, int64, func([]string) bool) error { return errNoProcesses }
