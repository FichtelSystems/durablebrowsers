//go:build !windows

package chrome

// KillChildrenOnExit is the job object of Windows.
func KillChildrenOnExit() error { return nil }
