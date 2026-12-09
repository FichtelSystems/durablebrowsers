// Package chrome finds a Chromium browser and runs it as a child that speaks the DevTools Protocol over a pipe.
package chrome

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp"
)

const EnvPath = "DURABLEBROWSERS_CHROME"

type Options struct {
	Path          string
	UserDataDir   string
	Headed        bool
	Width, Height int
	Args          []string
	Stderr        io.Writer
}

// ErrNoAnswer is a browser that started and never answered on its pipe.
var ErrNoAnswer = errors.New("chrome: no answer on the pipe")

type Process struct {
	Conn *cdp.Conn

	cmd           *exec.Cmd
	exited        chan struct{}
	once          sync.Once
	tail          *logTail
	path, version string
}

// It never picks Microsoft Edge.
func Find() (string, error) {
	if p := os.Getenv(EnvPath); p != "" {
		if _, err := os.Stat(p); err != nil {
			return "", fmt.Errorf("chrome: %s: %w", EnvPath, err)
		}
		return p, nil
	}
	for _, p := range candidates() {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	for _, name := range pathNames {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", errors.New("chrome: no Chrome or Chromium found; set " + EnvPath)
}

// Name is what the browser at a path is called: Chromium, or Chrome for anything else Find picks.
func Name(path string) string {
	if strings.Contains(strings.ToLower(path), "chromium") {
		return "Chromium"
	}
	return "Chrome"
}

func args(o Options) []string {
	w, h := o.Width, o.Height
	if w == 0 || h == 0 {
		w, h = 1280, 800
	}
	a := []string{
		"--user-data-dir=" + o.UserDataDir,
		"--remote-debugging-pipe",
		"--window-size=" + strconv.Itoa(w) + "," + strconv.Itoa(h),
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-default-apps",
		"--disable-sync",
		"--disable-component-update",
		"--disable-breakpad",
		"--disable-hang-monitor",
		"--disable-prompt-on-repost",
		"--disable-popup-blocking",
		"--disable-ipc-flooding-protection",
		// A tab nobody looks at must run at full speed.
		"--disable-background-timer-throttling",
		"--disable-backgrounding-occluded-windows",
		"--disable-renderer-backgrounding",
		// Renderers are never shared between contexts, whatever the flags. WebUIReloadButton: on Linux every
		// context's window loads the reload button as a top-chrome WebUI in a renderer of its own (#142);
		// SpareRendererForSitePerProcess: no spare renderer waits beside the tabs'.
		"--disable-features=Translate,MediaRouter,OptimizationHints,DialMediaRouteProvider,WebUIOmniboxPopup,WebUIReloadButton,SpareRendererForSitePerProcess",
		"--disable-component-extensions-with-background-pages",
		"--js-flags=--optimize-for-size",
		// Args must not bring either.
		"--metrics-recording-only",
		"--mute-audio",
		"--password-store=basic",
		// A dev server on this machine often has a self-signed certificate; this ignores certificate
		// errors for loopback names only, every other site keeps its checks.
		"--allow-insecure-localhost",
	}
	if !o.Headed {
		a = append(a, "--headless=new", "--disable-gpu")
	}
	a = append(a, o.Args...)
	return append(a, "about:blank")
}

func Launch(o Options) (*Process, error) {
	if o.UserDataDir == "" {
		return nil, errors.New("chrome: a profile folder is required")
	}
	// Chrome quits at once on a relative profile folder.
	dir, err := filepath.Abs(o.UserDataDir)
	if err != nil {
		return nil, fmt.Errorf("chrome: profile folder: %w", err)
	}
	o.UserDataDir = dir
	path := o.Path
	if path == "" {
		if path, err = Find(); err != nil {
			return nil, err
		}
	}
	cmd := exec.Command(path, args(o)...)
	logR, logW, err := os.Pipe()
	if err != nil {
		return nil, fmt.Errorf("chrome: start %s: %w", path, err)
	}
	cmd.Stderr = logW
	w, r, err := start(cmd)
	logW.Close() // the browser holds its own copy now
	if err != nil {
		logR.Close()
		return nil, fmt.Errorf("chrome: start %s: %w", path, err)
	}
	tail := &logTail{pid: cmd.Process.Pid}
	go func() {
		defer logR.Close()
		tail.read(logR, o.Stderr)
	}()
	p := &Process{Conn: cdp.NewConn(cdp.Pipe(r, w)), cmd: cmd, exited: make(chan struct{}), tail: tail, path: path}
	go func() {
		_ = cmd.Wait()
		close(p.exited)
		_ = p.Conn.Close()
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	var v struct {
		Product string `json:"product"`
	}
	if err := p.Conn.Browser().Call(ctx, "Browser.getVersion", nil, &v); err != nil {
		p.Kill()
		return nil, fmt.Errorf("%w: %w", ErrNoAnswer, err)
	}
	p.version = ProductVersion(v.Product)
	return p, nil
}

func (p *Process) Version() string { return p.version }

func (p *Process) Path() string { return p.path }

func (p *Process) PID() int { return p.cmd.Process.Pid }

func (p *Process) LogTail() string { return p.tail.String() }

func (p *Process) Exited() <-chan struct{} { return p.exited }

func (p *Process) Close(ctx context.Context) error {
	var err error
	p.once.Do(func() {
		_ = p.Conn.Browser().Call(ctx, "Browser.close", nil, nil)
		select {
		case <-p.exited:
		case <-ctx.Done():
			p.Kill()
			err = fmt.Errorf("chrome: the browser did not quit, killed: %w", ctx.Err())
		}
	})
	return err
}

func (p *Process) Kill() {
	_ = p.cmd.Process.Kill()
	<-p.exited
}
