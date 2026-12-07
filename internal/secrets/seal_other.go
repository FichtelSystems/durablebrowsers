//go:build !windows

package secrets

// The Secret Service over D-Bus is not built yet.
func NewSealer(dataDir string) (Sealer, error) { return FileSealer(dataDir) }
