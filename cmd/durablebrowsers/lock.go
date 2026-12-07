package main

import (
	"fmt"
	"os"
	"path/filepath"
)

// lockData makes this process the one daemon of a data folder until release is called or the process
// ends.
func lockData(dir string) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, "daemon.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("another durablebrowsers runs on the data folder %s: stop it, or give this one its own --data", dir)
	}
	return func() { f.Close() }, nil
}
