package connect

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
	"github.com/FichtelSystems/durablebrowsers/internal/winui"
)

// Cmd is a program to run, with variables added to the daemon's own.
type Cmd struct {
	Name  string
	Args  []string
	Env   []string
	Dir   string
	Stdin []byte
}

// System is every outside effect of a setup: the programs it runs, the files it reads and writes on
// this machine, and the clock.
type System interface {
	// Run runs a program to its end and gives its standard output; an error carries the last line of its
	// standard error.
	Run(ctx context.Context, c Cmd) ([]byte, error)
	// Transport starts a program to speak MCP with on its standard input and output.
	Transport(ctx context.Context, c Cmd) (mcp.Transport, func() string, error)
	ReadFile(path string) ([]byte, error)
	// WriteFile replaces a file and makes its folder; private closes it to other users.
	WriteFile(path string, data []byte, private bool) error
	Remove(path string) error
	Exists(path string) bool
	LookPath(name string) (string, error)
	Getenv(name string) string
	Home() string
	Now() time.Time
}

func OS() System { return osSystem{} }

type osSystem struct{}

func (osSystem) command(ctx context.Context, c Cmd) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	cmd.Env = append(os.Environ(), c.Env...)
	cmd.Dir = c.Dir
	// wsl.exe hands its pipes to processes in the distro that may outlive it.
	cmd.WaitDelay = 2 * time.Second
	winui.Hide(cmd)
	return cmd
}

func (s osSystem) Run(ctx context.Context, c Cmd) ([]byte, error) {
	cmd := s.command(ctx, c)
	if c.Stdin != nil {
		cmd.Stdin = bytes.NewReader(c.Stdin)
	}
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if ctx.Err() != nil {
		return out.Bytes(), fmt.Errorf("%s did not end in time", filepath.Base(c.Name))
	}
	if err != nil {
		return out.Bytes(), fmt.Errorf("%s: %w%s", filepath.Base(c.Name), err, lastLine(errOut.Bytes()))
	}
	return out.Bytes(), nil
}

func (s osSystem) Transport(ctx context.Context, c Cmd) (mcp.Transport, func() string, error) {
	cmd := s.command(ctx, c)
	errOut := &capped{max: 4096}
	cmd.Stderr = errOut
	return &mcp.CommandTransport{Command: cmd, TerminateDuration: 2 * time.Second}, func() string { return lastLine(errOut.Bytes()) }, nil
}

func (osSystem) ReadFile(path string) ([]byte, error) { return os.ReadFile(path) }

func (osSystem) WriteFile(path string, data []byte, private bool) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if private {
		if err := winapp.RestrictFile(tmp); err != nil {
			f.Close()
			os.Remove(tmp)
			return fmt.Errorf("its access could not be closed to other users: %w", err)
		}
	}
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil && !private {
		err = os.Chmod(tmp, 0o644)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}

func (osSystem) Remove(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func (osSystem) Exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func (osSystem) LookPath(name string) (string, error) { return exec.LookPath(name) }
func (osSystem) Getenv(name string) string            { return os.Getenv(name) }
func (osSystem) Now() time.Time                       { return time.Now() }

func (osSystem) Home() string {
	home, _ := os.UserHomeDir()
	return home
}

// capped keeps the first bytes written to it.
type capped struct {
	buf bytes.Buffer
	max int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(room, len(p))])
	}
	return len(p), nil
}

func (c *capped) Bytes() []byte { return c.buf.Bytes() }

// lastLine is the last line of a program's error output, short, as ": line"; "" for none.
func lastLine(b []byte) string {
	lines := strings.Split(strings.TrimSpace(text(b)), "\n")
	line := strings.TrimSpace(lines[len(lines)-1])
	if line == "" {
		return ""
	}
	if len(line) > 300 {
		line = line[:300] + "…"
	}
	return ": " + line
}

// text reads what a program wrote: wsl.exe writes its own messages in UTF-16.
func text(b []byte) string {
	if len(b) >= 2 && len(b)%2 == 0 && (b[1] == 0 || b[0] == 0xff && b[1] == 0xfe) {
		u := make([]uint16, 0, len(b)/2)
		for i := 0; i+1 < len(b); i += 2 {
			u = append(u, uint16(b[i])|uint16(b[i+1])<<8)
		}
		return strings.TrimPrefix(string(utf16.Decode(u)), string(rune(0xfeff)))
	}
	return string(b)
}
