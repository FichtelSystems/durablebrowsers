//go:build !windows

package winapp

import (
	"errors"
	"os"
)

// ErrWindowsOnly is what install says elsewhere.
var ErrWindowsOnly = errors.New("install and uninstall are for Windows; a Linux user unit is planned")

func RestrictDir(dir string) error { return os.Chmod(dir, 0o700) }

func RestrictFile(path string) error { return os.Chmod(path, 0o600) }

func System() (*Installer, error) { return nil, ErrWindowsOnly }
