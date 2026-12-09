package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

func installCommand(args []string) error {
	fs := flag.NewFlagSet("install", flag.ExitOnError)
	var c common
	c.add(fs)
	dir := fs.String("dir", "", "the install folder (default %LocalAppData%\\Programs\\durablebrowsers)")
	if runtime.GOOS == "linux" {
		// The unit runs serve itself, so it takes serve's address beyond loopback; on Windows the logon entry
		// runs the tray, which starts the daemon on loopback.
		fs.String("listen", "", "the unit's daemon also serves the API and MCP on this address, IP:PORT, over TLS to keys alone (serve --listen)")
		fs.String("tls-cert", "", "with --listen: the certificate (PEM); without it the daemon makes one")
		fs.String("tls-key", "", "with --tls-cert: its key (PEM)")
	}
	_ = fs.Parse(args)
	if runtime.GOOS == "linux" {
		if err := checkRemoteFlags(fs); err != nil {
			return err
		}
		return installUnitCommand(fs, c, *dir)
	}
	in, err := winapp.System()
	if err != nil {
		return err
	}
	if *dir != "" {
		if in.Dir, err = filepath.Abs(*dir); err != nil {
			return err
		}
	}
	in.Daemon = daemonArgs(fs, c)
	in.Version = Version
	src, err := os.Executable()
	if err != nil {
		return err
	}
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}
	return runInstall(in, src, os.Stdout, updateInstalled(c, os.Stdout))
}

// On Windows it stops no daemon; on Linux the unit's daemon is stopped. It keeps the data folder unless
// --remove-data is given.
func uninstallCommand(args []string) error {
	fs := flag.NewFlagSet("uninstall", flag.ExitOnError)
	var c common
	c.add(fs)
	dir := fs.String("dir", "", "the install folder (default %LocalAppData%\\Programs\\durablebrowsers)")
	removeData := fs.Bool("remove-data", false, "also delete the data folder (--data): profiles, keys, the database")
	_ = fs.Parse(args)
	if runtime.GOOS == "linux" {
		return uninstallUnitCommand(c, *dir, *removeData)
	}
	in, err := winapp.System()
	if err != nil {
		return err
	}
	if *dir != "" {
		if in.Dir, err = filepath.Abs(*dir); err != nil {
			return err
		}
	}
	data := ""
	if *removeData {
		if data, err = filepath.Abs(c.data); err != nil {
			return err
		}
	}
	return runUninstall(in, data, os.Stdout)
}

// upgradeFunc replaces the installed binary exe with src as `update` does: the daemon stops with its
// sessions asleep, the binaries are swapped by renames, the new daemon starts and must answer, else
// the old binary is put back.
type upgradeFunc func(exe, src string) error

func updateInstalled(c common, out io.Writer) upgradeFunc {
	return func(exe, src string) error {
		if err := os.MkdirAll(c.data, 0o700); err != nil {
			return err
		}
		release, err := lockUpdate(c.data)
		if err != nil {
			return err
		}
		defer release()
		return newUpdater(c, exe, out).run(src)
	}
}

// upgradeInstalled is what Install over a binary that may run must do first: when an install is there
// and src is not it, upgrade swaps the binaries and the folder of that install is the one to register.
func upgradeInstalled(in *winapp.Installer, src string, upgrade upgradeFunc) (bool, error) {
	exe, ok := in.Installed()
	if !ok || upgrade == nil {
		return false, nil
	}
	a, err1 := os.Stat(exe)
	b, err2 := os.Stat(src)
	if err1 == nil && err2 == nil && os.SameFile(a, b) {
		return false, nil
	}
	if err := upgrade(exe, src); err != nil {
		return false, fmt.Errorf("the installed %s was not upgraded: %w", exe, err)
	}
	in.Dir = filepath.Dir(exe)
	return true, nil
}

func runInstall(in *winapp.Installer, src string, out io.Writer, upgrade upgradeFunc) error {
	upgraded, err := upgradeInstalled(in, src, upgrade)
	if err != nil {
		return err
	}
	if upgraded {
		err = in.Register()
	} else {
		err = in.Install(src)
	}
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "installed in %s\n", in.Dir)
	fmt.Fprintln(out, "on your PATH (new terminals), in the Start menu, the tray started at logon.")
	if target, _, _ := in.Entries(); target != in.Launcher() {
		fmt.Fprintf(out, "%s was not beside this binary: the Start menu and logon entries run %s, which shows a console.\n", winapp.LauncherName, winapp.ExeName)
	}
	fmt.Fprintln(out, "`durablebrowsers tray` shows the icon and starts the daemon now; `durablebrowsers start` starts only the daemon.")
	return nil
}

func runUninstall(in *winapp.Installer, removeData string, out io.Writer) error {
	left, err := in.Uninstall(removeData)
	for _, p := range left {
		fmt.Fprintf(out, "could not remove %s (in use): delete it after the daemon and the tray have stopped\n", p)
	}
	if err != nil {
		return err
	}
	fmt.Fprintln(out, "uninstalled; a running daemon and tray were not stopped (the tray's Quit, or `durablebrowsers stop`).")
	if removeData == "" {
		fmt.Fprintln(out, "the data folder is kept; --remove-data deletes it.")
	} else {
		fmt.Fprintf(out, "removed the data folder %s\n", removeData)
	}
	return nil
}

// daemonArgs are the flags of fs that were given, to repeat on the command lines the install writes: a
// default is not written, so an installed binary follows the defaults of the binary that replaces it.
func daemonArgs(fs *flag.FlagSet, c common) []string {
	var a []string
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "data":
			if abs, err := filepath.Abs(c.data); err == nil {
				a = append(a, "--data", abs)
			}
		case "port":
			a = append(a, "--port", strconv.Itoa(c.port))
		case "listen":
			if f.Value.String() != "" {
				a = append(a, "--listen", f.Value.String())
			}
		case "tls-cert", "tls-key":
			if f.Value.String() == "" {
				break
			}
			if abs, err := filepath.Abs(f.Value.String()); err == nil {
				a = append(a, "--"+f.Name, abs)
			}
		}
	})
	return a
}

// checkRemoteFlags refuses at install what serve would refuse at every start of the unit: an address it does
// not take, a certificate without --listen, or a certificate without its key.
func checkRemoteFlags(fs *flag.FlagSet) error {
	val := func(name string) string {
		if f := fs.Lookup(name); f != nil {
			return f.Value.String()
		}
		return ""
	}
	set := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { set[f.Name] = true })
	for _, name := range []string{"listen", "tls-cert", "tls-key"} {
		if set[name] && val(name) == "" {
			return fmt.Errorf("--%s is empty: give it a value or leave it out", name)
		}
	}
	listen, cert, key := val("listen"), val("tls-cert"), val("tls-key")
	if listen == "" {
		if cert != "" || key != "" {
			return errors.New("--tls-cert and --tls-key go with --listen")
		}
		return nil
	}
	if _, err := listenAddr(listen); err != nil {
		return err
	}
	if (cert == "") != (key == "") {
		return errors.New("--tls-cert and --tls-key go together")
	}
	return nil
}

const startWait = 15 * time.Second

// startCommand starts the daemon as a process of its own, unless one answers already, and waits until
// it answers.
func startCommand(args []string) error {
	fs := flag.NewFlagSet("start", flag.ExitOnError)
	var c common
	c.add(fs)
	_ = fs.Parse(args)
	if abs, err := filepath.Abs(c.data); err == nil {
		c.data = abs
	}
	return startAndWait(c, spawnDaemonWatched, os.Stdout, startWait)
}

type watchedSpawn func(common) (exited <-chan struct{}, err error)

func spawnDaemonWatched(c common) (<-chan struct{}, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	cmd, err := spawnDaemonFrom(exe, c)
	if err != nil {
		return nil, err
	}
	done := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(done)
	}()
	return done, nil
}

// When the process ends first or wait runs out, the error carries the end of daemon.log (which holds
// no secret).
func startAndWait(c common, spawn watchedSpawn, w io.Writer, wait time.Duration) error {
	say := func(base string) error {
		fmt.Fprintf(w, "durablebrowsers runs on %s\n", base)
		return nil
	}
	if base, err := findDaemon(c); err == nil {
		return say(base)
	}
	exited, err := spawn(c)
	if err != nil {
		return err
	}
	deadline := time.NewTimer(wait)
	defer deadline.Stop()
	tick := time.NewTicker(100 * time.Millisecond)
	defer tick.Stop()
	for {
		select {
		case <-tick.C:
			if base, err := findDaemon(c); err == nil {
				return say(base)
			}
		case <-exited:
			if base, err := findDaemon(c); err == nil {
				return say(base)
			}
			return startFailed(c, "the daemon ended before it answered")
		case <-deadline.C:
			return startFailed(c, fmt.Sprintf("the daemon does not answer after %s", wait))
		}
	}
}

func startFailed(c common, why string) error {
	msg := why + " (data folder " + c.data + ")"
	if tail := logTail(filepath.Join(c.data, "daemon.log"), 5); tail != "" {
		msg += ", the end of daemon.log:\n" + tail
	}
	return errors.New(msg + "\nrun `durablebrowsers doctor --data " + c.data + "` to see what is wrong")
}

func logTail(path string, n int) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 8192 {
		_, _ = f.Seek(-8192, io.SeekEnd)
	}
	raw, _ := io.ReadAll(f)
	var lines []string
	for _, l := range strings.Split(strings.ReplaceAll(string(raw), "\r\n", "\n"), "\n") {
		if strings.TrimSpace(l) != "" {
			lines = append(lines, "  "+l)
		}
	}
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

// startUnlessUp starts the daemon with spawn unless the data folder's own daemon answers (one daemon
// per data folder; a program that merely holds the port is not it).
func startUnlessUp(c common, spawn func(common) error) error {
	if answers(c) {
		return nil
	}
	return spawn(c)
}
