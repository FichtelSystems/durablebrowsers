package tools

import (
	"errors"
	"os"
	"strings"

	"golang.org/x/sys/windows"
)

var errNetwork = errors.New("a network path")

func finalPath(f *os.File) (string, error) {
	h := windows.Handle(f.Fd())
	buf := make([]uint16, 512)
	for {
		n, err := windows.GetFinalPathNameByHandle(h, &buf[0], uint32(len(buf)), 0) // VOLUME_NAME_DOS
		if err != nil {
			return "", err
		}
		if int(n) < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]uint16, n+1)
	}
	p := windows.UTF16ToString(buf)
	switch {
	case strings.HasPrefix(p, `\\?\UNC\`):
		return "", errNetwork
	case strings.HasPrefix(p, `\\?\`):
		p = p[4:]
	}
	if strings.HasPrefix(p, `\\`) {
		return "", errNetwork
	}
	return p, nil
}
