//go:build !windows

package tools

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

var errNetwork = errors.New("a network path")

func finalPath(f *os.File) (string, error) {
	if runtime.GOOS == "linux" {
		return os.Readlink(fmt.Sprintf("/proc/self/fd/%d", f.Fd()))
	}
	return filepath.EvalSymlinks(f.Name())
}
