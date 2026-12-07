package chrome

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"

	"golang.org/x/sys/windows"
)

var pathNames = []string{"chrome.exe", "chromium.exe"}

func candidates() []string {
	var out []string
	for _, root := range []string{os.Getenv("ProgramFiles"), os.Getenv("ProgramFiles(x86)"), os.Getenv("LocalAppData")} {
		if root == "" {
			continue
		}
		out = append(out, filepath.Join(root, "Google", "Chrome", "Application", "chrome.exe"))
	}
	if root := os.Getenv("LocalAppData"); root != "" {
		out = append(out, filepath.Join(root, "Chromium", "Application", "chrome.exe"))
	}
	return out
}

// Windows has no numbered descriptors to hand over, so the browser is told the two handles by value and inherits exactly those.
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
	fail := func(err error) (io.WriteCloser, io.ReadCloser, error) {
		inR.Close()
		inW.Close()
		outR.Close()
		outW.Close()
		return nil, nil, err
	}
	childIn, childOut := windows.Handle(inR.Fd()), windows.Handle(outW.Fd())
	for _, h := range []windows.Handle{childIn, childOut} {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			return fail(err)
		}
	}
	last := len(cmd.Args) - 1
	url := cmd.Args[last]
	cmd.Args = append(cmd.Args[:last], fmt.Sprintf("--remote-debugging-io-pipes=%d,%d", childIn, childOut), url)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(childIn), syscall.Handle(childOut)},
	}
	if err := cmd.Start(); err != nil {
		return fail(err)
	}
	inR.Close()
	outW.Close()
	return inW, outR, nil
}
