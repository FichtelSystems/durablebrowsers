//go:build !windows

package chrome

// openToSandbox is Windows' app containers (builds_windows.go); elsewhere the sandbox reads what the user
// reads.
func openToSandbox(string) error { return nil }
