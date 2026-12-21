// Command durablebrowsersw starts durablebrowsers.exe, the exe beside it, with its own arguments and
// without a console, as pythonw does for python: the Start menu entry runs `durablebrowsersw window
// --with-tray` and the logon entry `durablebrowsersw tray`. durablebrowsers.exe stays a console
// program, so a terminal and an MCP client keep its standard input and output; this one is built for
// the GUI subsystem (-ldflags -H=windowsgui), so Windows opens no console for it, and it starts the
// other with CREATE_NO_WINDOW. It waits launchWait for the program it started.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/winui"
)

const target = "durablebrowsers.exe"

const launchWait = 40 * time.Second

func main() {
	winui.Started()
	self, err := os.Executable()
	if err == nil {
		err = launch(filepath.Join(filepath.Dir(self), target), launchArgs(os.Args[1:]), launchWait)
	}
	if err != nil {
		winui.Error(err.Error())
		os.Exit(1)
	}
}

// launchArgs are args, or for none what the Start menu entry runs: an app launcher's "Open" or a
// double-click starts this one without arguments.
func launchArgs(args []string) []string {
	if len(args) == 0 {
		return []string{"window", "--with-tray"}
	}
	return args
}

func launch(exe string, args []string, wait time.Duration) error {
	if _, err := os.Stat(exe); err != nil {
		return fmt.Errorf("%s is not beside this launcher: install durablebrowsers again (%v)", filepath.Base(exe), err)
	}
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	stderr := &headBuffer{max: 16384}
	cmd.Stderr = stderr
	winui.Hide(cmd)
	winui.LetForward()
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("%s did not start: %w", filepath.Base(exe), err)
	}
	// A process that the program started (WebView2's) may hold the pipe of its standard error after the
	// program ended: Wait does not wait for it longer.
	cmd.WaitDelay = 2 * time.Second
	ended := make(chan error, 1)
	go func() { ended <- cmd.Wait() }()
	select {
	case err := <-ended:
		if err == nil || (errors.Is(err, exec.ErrWaitDelay) && cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 0) {
			return nil
		}
		msg := boxText(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return errors.New(msg)
	case <-time.After(wait):
		return nil
	}
}

// chromiumLog matches a line of Chromium's own log, [MMDD/HHMMSS.mmm:LEVEL:file(line)], which a
// process of WebView2 or of a browser may write to the standard error it inherited: it says nothing
// the owner can use.
var chromiumLog = regexp.MustCompile(`^\[\d{4}/\d{6}(\.\d+)?:[A-Z]+:[^\]]*\]`)

const (
	boxLines = 8
	boxBytes = 1200
)

func boxText(stderr string) string {
	var kept []string
	cut := false
	for _, line := range strings.Split(stderr, "\n") {
		line = strings.TrimRight(line, "\r \t")
		if line == "" || chromiumLog.MatchString(line) {
			continue
		}
		if len(kept) == boxLines {
			cut = true
			break
		}
		kept = append(kept, line)
	}
	s := strings.Join(kept, "\n")
	if len(s) > boxBytes {
		s = strings.ToValidUTF8(s[:boxBytes], "") + " …"
	} else if cut {
		s += "\n…"
	}
	return s
}

type headBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *headBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if room := t.max - len(t.b); room > 0 {
		t.b = append(t.b, p[:min(room, len(p))]...)
	}
	return len(p), nil
}

func (t *headBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(bytes.ToValidUTF8(t.b, nil))
}
