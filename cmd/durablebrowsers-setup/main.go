// Command durablebrowsers-setup is the one-file setup: it carries durablebrowsers.exe and its launcher
// durablebrowsersw.exe, installs them for the user as `durablebrowsers install` does (no administrator
// rights), and opens the window. With /S it opens nothing and shows no message box: a failure is its
// exit code and a line on standard error, for an app launcher that installs it.
package main

import (
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
	"github.com/FichtelSystems/durablebrowsers/internal/winui"
)

var Version = "0.1.0"

//go:embed payload
var payload embed.FS

func main() {
	winui.Started()
	start := startApp
	quiet := silent(os.Args[1:])
	if quiet {
		start = nil
	}
	if err := setup(payload, winapp.System, upgradeInstalled, start); err != nil {
		if quiet {
			fmt.Fprintln(os.Stderr, "durablebrowsers setup:", err)
		} else {
			winui.Error(err.Error())
		}
		os.Exit(1)
	}
}

// silent is /S, as NSIS setups take it (and --silent).
func silent(args []string) bool {
	for _, a := range args {
		if strings.EqualFold(a, "/S") || strings.EqualFold(a, "--silent") {
			return true
		}
	}
	return false
}

func setup(files fs.FS, system func() (*winapp.Installer, error), upgrade func(newExe, installed string) (string, error), start func(exe string, args ...string) error) error {
	tmp, err := os.MkdirTemp("", "durablebrowsers-setup-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, name := range []string{winapp.ExeName, winapp.LauncherName} {
		b, err := fs.ReadFile(files, "payload/"+name)
		if errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("this setup was built without %s (scripts/release.sh builds it with both exes)", name)
		}
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(tmp, name), b, 0o755); err != nil {
			return err
		}
	}
	in, err := system()
	if err != nil {
		return err
	}
	in.Version = Version
	newExe := filepath.Join(tmp, winapp.ExeName)
	if installed, ok := in.Installed(); ok && !sameFile(installed, newExe) {
		// The old daemon stops with its sessions asleep, the binaries are swapped by renames, the new daemon
		// must answer or the old binary comes back; the tray starts itself again from the new binary.
		if log, err := upgrade(newExe, installed); err != nil {
			return fmt.Errorf("durablebrowsers was NOT upgraded: the installed %s stays as it was.\n\nThe step that failed: %w\n%s\n\nWhat to do: end what the message names (the tray's Quit, `durablebrowsers stop`) or read daemon.log in the data folder, then run this setup again.", installed, err, log)
		}
		in.Dir = filepath.Dir(installed)
		if err := in.Register(); err != nil {
			return fmt.Errorf("durablebrowsers %s is installed and runs, but registering it failed (%w): the Start menu and logon entries still point at the old files; run this setup again", Version, err)
		}
	} else if err := in.Install(newExe); err != nil {
		return fmt.Errorf("durablebrowsers was not installed (%w): nothing was started; run this setup again", err)
	}
	if start == nil {
		return nil
	}
	target, _, _ := in.Entries()
	if err := start(target, "window", "--with-tray"); err != nil {
		return fmt.Errorf("installed in %s, but the app did not start (%w): start it from the Start menu", in.Dir, err)
	}
	return nil
}

func sameFile(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func upgradeInstalled(newExe, installed string) (string, error) {
	cmd := exec.Command(newExe, "update", "--target", installed, newExe)
	cmd.Dir = filepath.Dir(newExe)
	winui.Hide(cmd)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func startApp(exe string, args ...string) error {
	cmd := exec.Command(exe, args...)
	cmd.Dir = filepath.Dir(exe)
	winui.LetForward()
	if err := cmd.Start(); err != nil {
		return err
	}
	return cmd.Process.Release()
}
