//go:build !windows

package chrome

import (
	"io"
	"os"
	"os/exec"
	"runtime"
)

var pathNames = []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser"}

func candidates() []string {
	if runtime.GOOS == "darwin" {
		return []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Chromium.app/Contents/MacOS/Chromium",
		}
	}
	return nil
}

func start(cmd *exec.Cmd) (toBrowser io.WriteCloser, fromBrowser io.ReadCloser, err error) {
	inR, inW, err := os.Pipe()
	if err != nil {
		return nil, nil, err
	}
	outR, outW, err := os.Pipe()
	if err != nil {
		inR.Close()
		inW.Close()
		return nil, nil, err
	}
	cmd.ExtraFiles = []*os.File{inR, outW}
	cmd.SysProcAttr = procAttr()
	if err := cmd.Start(); err != nil {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, nil, err
	}
	inR.Close()
	outW.Close()
	return inW, outR, nil
}
