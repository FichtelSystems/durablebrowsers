//go:build !windows

package chrome

// Elsewhere Chrome's files are not opened alone.
func openedElsewhere(string) (bool, error) { return false, nil }
