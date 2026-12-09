package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/userunit"
)

// unitEnv is what install and uninstall on Linux ask of the outside besides the files and systemctl:
// whether a daemon answers on the data folder, how long to wait for one, and the PATH.
type unitEnv struct {
	answers func() bool
	wait    time.Duration
	tick    time.Duration
	path    string
	// flagsGiven: one of --data, --port, --listen, --tls-cert or --tls-key was on the command line, so the
	// Installer's Daemon is the whole set; without one an existing unit's arguments are kept.
	flagsGiven bool
}

func newUnitInstaller(dir string) (*userunit.Installer, error) {
	in, err := userunit.New()
	if err != nil {
		return nil, err
	}
	if dir != "" {
		if in.BinDir, err = filepath.Abs(dir); err != nil {
			return nil, err
		}
	}
	return in, nil
}

func installUnitCommand(fs *flag.FlagSet, c common, dir string) error {
	in, err := newUnitInstaller(dir)
	if err != nil {
		return err
	}
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}
	in.Daemon = daemonArgs(fs, c)
	src, err := os.Executable()
	if err != nil {
		return err
	}
	given := false
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "data", "port", "listen", "tls-cert", "tls-key":
			given = true
		}
	})
	env := unitEnv{answers: func() bool { return answers(c) }, wait: startWait, tick: 100 * time.Millisecond, path: os.Getenv("PATH"), flagsGiven: given}
	return runUnitInstall(in, src, c, os.Stdout, env)
}

func uninstallUnitCommand(c common, dir string, removeData bool) error {
	in, err := newUnitInstaller(dir)
	if err != nil {
		return err
	}
	data := ""
	if removeData {
		if data, err = filepath.Abs(c.data); err != nil {
			return err
		}
	}
	return runUnitUninstall(in, data, os.Stdout)
}

// serveLine is "serve" and its arguments as one line to read; a word with a space is quoted.
func serveLine(args []string) string {
	words := []string{"serve"}
	for _, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\"'") {
			a = strconv.Quote(a)
		}
		words = append(words, a)
	}
	return strings.Join(words, " ")
}

// unitArgsNote decides the unit's arguments: with no daemon flag given and a unit already there, the
// arguments that unit names stay (in.Daemon is set to them); otherwise in.Daemon, the given flags, is the
// whole set. It gives the line to print once the install succeeded, or "".
func unitArgsNote(in *userunit.Installer, env unitEnv) string {
	if env.flagsGiven {
		return ""
	}
	if _, err := os.Stat(in.UnitPath()); err != nil {
		return ""
	}
	if old, ok := userunit.ReadArgs(in.UnitPath()); ok {
		in.Daemon = old
		return "kept the unit's arguments: " + serveLine(old) + "; give --data, --port or --listen to set them anew"
	}
	return "the existing unit's arguments could not be read (no durablebrowsers-args line, or one that does not parse); wrote " + serveLine(in.Daemon) + " from the flags given"
}

func runUnitInstall(in *userunit.Installer, src string, c common, out io.Writer, env unitEnv) error {
	note := unitArgsNote(in, env)
	if err := in.Install(src); err != nil {
		if errors.Is(err, userunit.ErrNoSystemd) {
			return fmt.Errorf("%w\nnothing was installed. In WSL, put\n  [boot]\n  systemd=true\ninto /etc/wsl.conf and run `wsl --shutdown` from Windows. Elsewhere run `durablebrowsers serve` yourself", err)
		}
		return err
	}
	fmt.Fprintf(out, "binary: %s\nunit:   %s\nenabled: it starts when you log in.\n", in.Exe(), in.UnitPath())
	if note != "" {
		fmt.Fprintln(out, note)
	}
	switch {
	case in.Active():
		if err := in.Restart(); err != nil {
			return err
		}
		if err := waitAnswers(c, env); err != nil {
			return err
		}
		fmt.Fprintln(out, "restarted: the unit runs this binary now; sessions with a profile sleep and wake on their next call.")
	case !env.answers():
		if err := in.Start(); err != nil {
			return err
		}
		if err := waitAnswers(c, env); err != nil {
			return err
		}
		fmt.Fprintln(out, "started: the daemon answers.")
	default:
		fmt.Fprintln(out, "not started: a daemon that the unit did not start already answers on this data folder and keeps running.")
		fmt.Fprintln(out, "to hand it to the unit: `durablebrowsers stop && systemctl --user start durablebrowsers`")
	}
	fmt.Fprintln(out, "a user's services run while the user is logged in; `loginctl enable-linger $USER` keeps the daemon running without a login.")
	if !onPath(in.BinDir, env.path) {
		fmt.Fprintf(out, "%s is not on your PATH; add it with: export PATH=\"%s:$PATH\"\n", in.BinDir, in.BinDir)
	}
	return nil
}

func waitAnswers(c common, env unitEnv) error {
	deadline := time.Now().Add(env.wait)
	for !env.answers() {
		if time.Now().After(deadline) {
			return startFailed(c, fmt.Sprintf("the daemon does not answer after %s", env.wait))
		}
		time.Sleep(env.tick)
	}
	return nil
}

func onPath(dir, path string) bool {
	for _, p := range filepath.SplitList(path) {
		if p != "" && filepath.Clean(p) == filepath.Clean(dir) {
			return true
		}
	}
	return false
}

func runUnitUninstall(in *userunit.Installer, removeData string, out io.Writer) error {
	unit, errs := in.Uninstall()
	if unit {
		fmt.Fprintf(out, "unit stopped and removed: %s (the daemon stopped as `durablebrowsers stop` does: sessions with a profile sleep)\n", in.UnitPath())
	} else {
		fmt.Fprintf(out, "no unit was installed (%s is not there)\n", in.UnitPath())
	}
	for _, err := range errs {
		fmt.Fprintf(out, "failed: %v\n", err)
	}
	if len(errs) == 0 {
		fmt.Fprintf(out, "removed %s (when it was there)\n", in.Exe())
	}
	switch {
	case removeData == "":
		fmt.Fprintln(out, "the data folder is kept; --remove-data deletes it.")
	case len(errs) > 0:
		fmt.Fprintf(out, "the data folder %s is kept: a step above failed, a daemon may still use it.\n", removeData)
	default:
		if err := os.RemoveAll(removeData); err != nil {
			errs = append(errs, err)
			fmt.Fprintf(out, "failed: %v\n", err)
		} else {
			fmt.Fprintf(out, "removed the data folder %s\n", removeData)
		}
	}
	return errors.Join(errs...)
}
