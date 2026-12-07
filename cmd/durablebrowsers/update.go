package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

// The old binary waits beside the new one until the new daemon answers the health proof with the new
// version; when it does not within --wait, ends at its start, or the update is interrupted, the new
// daemon is killed, the old binary and the database copy are put back and the old daemon starts again.
// The command is a process of its own, never the daemon's child: the daemon's job object allows no
// breakaway, and the daemon it starts must outlive it.

// updateWait is how long a new daemon has to answer before the update is rolled back; lockWait how
// long a stopped daemon has to let go of its data folder.
const (
	updateWait = 60 * time.Second
	lockWait   = 30 * time.Second
)

const (
	dbFile    = "durablebrowsers.db"
	preUpdate = ".pre-update"
)

func updateCommand(args []string, out io.Writer) error {
	fs := flag.NewFlagSet("update", flag.ExitOnError)
	var c common
	c.add(fs)
	target := fs.String("target", "", "the binary to replace, for a copy that is not installed (default: the installed one)")
	wait := fs.Duration("wait", updateWait, "how long the new daemon has to answer before the old binary is put back")
	_ = fs.Parse(args)
	var err error
	if c.data, err = filepath.Abs(c.data); err != nil {
		return err
	}
	if fs.NArg() != 1 {
		return errors.New("usage: durablebrowsers update [--data DIR] [--port N] [--target PATH] [--wait 60s] NEW-BINARY")
	}
	exe, err := updateTarget(*target)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		return err
	}
	release, err := lockUpdate(c.data)
	if err != nil {
		return err
	}
	defer release()

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sig)

	u := newUpdater(c, exe, out)
	u.wait = *wait
	u.interrupted = sig
	if self, err := os.Executable(); err == nil {
		u.self = selfFileAt(self)
	}
	return u.run(fs.Arg(0))
}

func updateTarget(target string) (string, error) {
	if target != "" {
		abs, err := filepath.Abs(target)
		if err != nil {
			return "", err
		}
		if _, err := os.Stat(abs); err != nil {
			return "", fmt.Errorf("--target %s: %w", abs, err)
		}
		return abs, nil
	}
	in, err := winapp.System()
	if err != nil {
		return "", fmt.Errorf("no installed durablebrowsers here (%v): give --target PATH, the binary to replace", err)
	}
	exe, ok := in.Installed()
	if !ok {
		return "", fmt.Errorf("no installed durablebrowsers was found (neither in Installed apps nor in %s): run `durablebrowsers install`, or give --target PATH for a copy that is not installed", in.Dir)
	}
	return exe, nil
}

// lockUpdate makes this process the one update of a data folder for as long as it runs.
func lockUpdate(dir string) (release func(), err error) {
	f, err := os.OpenFile(filepath.Join(dir, "update.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, fmt.Errorf("another update runs on the data folder %s", dir)
	}
	return func() { f.Close() }, nil
}

type launched interface {
	exited() <-chan struct{}
	// kill ends it and waits a little for it to be gone.
	kill()
}

type launchedCmd struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func launch(cmd *exec.Cmd) *launchedCmd {
	l := &launchedCmd{cmd: cmd, done: make(chan struct{})}
	go func() {
		_ = cmd.Wait()
		close(l.done)
	}()
	return l
}

func (l *launchedCmd) exited() <-chan struct{} { return l.done }

func (l *launchedCmd) kill() {
	_ = l.cmd.Process.Kill()
	select {
	case <-l.done:
	case <-time.After(10 * time.Second):
	}
}

type updater struct {
	c   common
	exe string
	out io.Writer
	// wait is how long a new daemon has to answer; commitWait how long the old binary's removal waits for
	// what still runs from it; lockWait how long a stopped daemon has to let go of the data folder.
	wait, commitWait, lockWait time.Duration
	// interrupted delivers an interrupt of the owner's; nil is never.
	interrupted <-chan os.Signal
	self        *selfFile

	version func(exe string) (string, error)
	running func(c common) (port int, ok bool)
	stop    func(c common) (asleep, closed int, err error)
	// free reports whether no daemon holds the data folder's lock.
	free      func(c common) bool
	start     func(exe string, c common) (launched, error)
	answering func(c common) (version string, ok bool)
	trayRuns  func(c common) bool
}

func newUpdater(c common, exe string, out io.Writer) *updater {
	return &updater{
		c: c, exe: exe, out: out, wait: updateWait, commitWait: 10 * time.Second, lockWait: lockWait,
		version: binaryVersion,
		running: func(c common) (int, bool) {
			base, err := findDaemon(c)
			if err != nil {
				return 0, false
			}
			_, port, _ := net.SplitHostPort(strings.TrimPrefix(base, "http://"))
			n, err := strconv.Atoi(port)
			return n, err == nil
		},
		stop: stopForUpdate,
		free: func(c common) bool {
			release, err := lockData(c.data)
			if err != nil {
				return false
			}
			release()
			return true
		},
		start: func(exe string, c common) (launched, error) {
			cmd, err := spawnDaemonFrom(exe, c)
			if err != nil {
				return nil, err
			}
			return launch(cmd), nil
		},
		answering: daemonVersion,
		trayRuns: func(c common) bool {
			release, err := lockTray(c.data)
			if err != nil {
				return true
			}
			release()
			return false
		},
	}
}

func (u *updater) say(format string, a ...any) { fmt.Fprintf(u.out, format+"\n", a...) }

func (u *updater) wasInterrupted() bool {
	select {
	case <-u.interrupted:
		return true
	default:
		return false
	}
}

func (u *updater) waitFree() bool {
	for deadline := time.Now().Add(u.lockWait); ; time.Sleep(200 * time.Millisecond) {
		if u.free(u.c) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
	}
}

// restartOld starts the old daemon again after an update that never swapped.
func (u *updater) restartOld(oldVersion string) string {
	p, err := u.start(u.exe, u.c)
	if err != nil {
		return "its daemon did not start again: " + err.Error()
	}
	if ok, why := u.await(p, oldVersion); !ok {
		return "its daemon " + why
	}
	return fmt.Sprintf("its daemon answers again on 127.0.0.1:%d", u.c.port)
}

func (u *updater) run(path string) error {
	src, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	newVersion, err := u.version(src)
	if err != nil {
		return fmt.Errorf("the new binary does not run, nothing was changed: %w", err)
	}
	oldVersion, err := u.version(u.exe)
	if err != nil {
		oldVersion = "the old version"
	}
	sw, err := winapp.Stage(u.exe, src)
	if err != nil {
		return fmt.Errorf("nothing was changed: %w", err)
	}
	if u.wasInterrupted() {
		sw.Abort()
		return errors.New("interrupted: nothing was changed")
	}

	port, wasUp := u.running(u.c)
	if wasUp {
		u.c.port = port
		asleep, closed, err := u.stop(u.c)
		if err != nil {
			sw.Abort()
			return fmt.Errorf("the daemon did not stop, nothing was changed: %w", err)
		}
		u.say("the daemon %s stopped: %s, %s.", oldVersion,
			plural(asleep, "session with a profile sleeps and wakes on its next call", "sessions with a profile sleep and wake on their next call"),
			plural(closed, "session without a profile closed (it has nothing to wake to)", "sessions without a profile closed (they have nothing to wake to)"))
	} else {
		u.say("no daemon ran on the data folder %s: the new one is started to prove the update.", u.c.data)
	}
	if !u.waitFree() {
		sw.Abort()
		return fmt.Errorf("the daemon stopped answering but still holds the data folder %s after %s: nothing was swapped; when it has ended, `durablebrowsers start` starts it again", u.c.data, u.lockWait)
	}
	if u.wasInterrupted() {
		sw.Abort()
		if !wasUp {
			return errors.New("interrupted: nothing was swapped")
		}
		return fmt.Errorf("interrupted: nothing was swapped; %s", u.restartOld(oldVersion))
	}
	saved, err := saveDatabase(u.c.data)
	if err != nil {
		sw.Abort()
		if !wasUp {
			return fmt.Errorf("the database could not be copied, nothing was swapped: %w", err)
		}
		return fmt.Errorf("the database could not be copied, nothing was swapped (%v); %s", err, u.restartOld(oldVersion))
	}

	if err := sw.Swap(); err != nil {
		dropDatabaseCopy(u.c.data)
		if wasUp {
			return fmt.Errorf("%w; %s", err, u.restartOld(oldVersion))
		}
		return err
	}
	u.say("%s is %s now; the old binary waits as %s until the new daemon answers.", u.exe, newVersion, filepath.Base(sw.Old))

	why := ""
	p, err := u.start(u.exe, u.c)
	if err != nil {
		why = "it did not start: " + err.Error()
	} else if ok, w := u.await(p, newVersion); ok {
		u.say("the daemon %s answers on 127.0.0.1:%d; sessions wake on their next call.", newVersion, u.c.port)
		dropDatabaseCopy(u.c.data)
		u.placeLauncher(src)
		if u.trayRuns(u.c) {
			u.say("the tray starts itself again from the new binary within a few seconds.")
		}
		if !sw.Commit(u.commitWaitFor(sw.Old)) {
			u.say("%s stays while something runs from it (this command, a window or an MCP bridge); the next update or the tray removes it.", sw.Old)
		}
		return nil
	} else {
		why = w
	}
	return u.rollback(sw, p, saved, oldVersion, newVersion, why)
}

func (u *updater) placeLauncher(src string) {
	_, statErr := os.Stat(filepath.Join(filepath.Dir(u.exe), winapp.LauncherName))
	had := statErr == nil
	placed, err := winapp.PlaceLauncher(u.exe, src)
	switch {
	case err != nil:
		u.say("the launcher %s was not replaced (%v); the one in place starts the new binary all the same.", winapp.LauncherName, err)
	case placed && !had:
		u.say("%s is installed beside it: `durablebrowsers install` (or the setup) points the Start menu and the logon entry at it, which start without a console.", winapp.LauncherName)
	}
}

// commitWaitFor is how long the removal of the old binary waits: not at all when this command runs
// from it (it was started from the installed binary), as no wait makes that file free.
func (u *updater) commitWaitFor(old string) time.Duration {
	if u.self.is(old) {
		return 0
	}
	return u.commitWait
}

func (u *updater) rollback(sw *winapp.Swap, p launched, saved bool, oldVersion, newVersion, why string) error {
	if p != nil {
		p.kill()
	}
	u.interrupted = nil
	log := filepath.Join(u.c.data, "daemon.log")
	failed := fmt.Sprintf("the new daemon %s did not come up (%s; see %s)", newVersion, why, log)
	if err := sw.Rollback(); err != nil {
		return fmt.Errorf("%s, and %w; the database from before the update is %s", failed, err, filepath.Join(u.c.data, dbFile+preUpdate))
	}
	if v, ok := u.answering(u.c); ok {
		dropDatabaseCopy(u.c.data)
		return fmt.Errorf("%s. Rolled back: %s is back; a daemon %s answers already", failed, oldVersion, v)
	}
	if !u.waitFree() {
		return fmt.Errorf("%s. Rolled back: %s is back, but the new daemon still holds the data folder after %s; the database from before the update is %s: "+
			"when nothing holds the folder, put it back as %s and run `durablebrowsers start`", failed, oldVersion, u.lockWait, filepath.Join(u.c.data, dbFile+preUpdate), dbFile)
	}
	if saved {
		if err := restoreDatabase(u.c.data); err != nil {
			return fmt.Errorf("%s. Rolled back: %s is back, but the database could not be put back (%v): it is %s", failed, oldVersion, err, filepath.Join(u.c.data, dbFile+preUpdate))
		}
	}
	q, err := u.start(u.exe, u.c)
	if err != nil {
		return fmt.Errorf("%s. Rolled back: %s is back, but its daemon did not start: %w", failed, oldVersion, err)
	}
	if ok, w := u.await(q, oldVersion); !ok {
		return fmt.Errorf("%s. Rolled back: %s is back, but its daemon %s", failed, oldVersion, w)
	}
	return fmt.Errorf("%s. Rolled back: %s is back and its daemon answers on 127.0.0.1:%d", failed, oldVersion, u.c.port)
}

func (u *updater) await(p launched, want string) (ok bool, why string) {
	deadline := time.NewTimer(u.wait)
	defer deadline.Stop()
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		if v, ok := u.answering(u.c); ok && v == want {
			return true, ""
		}
		select {
		case <-p.exited():
			if v, ok := u.answering(u.c); ok && v == want {
				return true, ""
			}
			return false, "it ended at its start"
		case <-u.interrupted:
			return false, "the update was interrupted"
		case <-deadline.C:
			return false, "it did not answer within " + u.wait.String()
		case <-tick.C:
		}
	}
}

var dbFiles = []string{dbFile, dbFile + "-wal", dbFile + "-shm"}

func saveDatabase(data string) (saved bool, err error) {
	dropDatabaseCopy(data)
	if _, err := os.Stat(filepath.Join(data, dbFile)); errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	for _, name := range dbFiles {
		from := filepath.Join(data, name)
		if _, err := os.Stat(from); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := copyData(from, from+preUpdate); err != nil {
			dropDatabaseCopy(data)
			return false, err
		}
	}
	return true, nil
}

func restoreDatabase(data string) error {
	for _, name := range dbFiles {
		p := filepath.Join(data, name)
		if err := os.Remove(p); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	for _, name := range dbFiles {
		p := filepath.Join(data, name)
		if _, err := os.Stat(p + preUpdate); errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err := os.Rename(p+preUpdate, p); err != nil {
			return err
		}
	}
	return nil
}

func dropDatabaseCopy(data string) {
	for _, name := range dbFiles {
		_ = os.Remove(filepath.Join(data, name+preUpdate))
	}
}

func copyData(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

const versionWait = updateWait

func binaryVersion(exe string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), versionWait)
	defer cancel()
	cmd := exec.CommandContext(ctx, exe, "version")
	hideWindow(cmd)
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return "", fmt.Errorf("`%s version` did not answer within %s (a virus scanner may still hold a new file)", exe, versionWait)
	}
	if err != nil {
		return "", fmt.Errorf("`%s version`: %w", exe, err)
	}
	v, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	v = strings.TrimSpace(v)
	if v == "" || len(v) > 64 || strings.ContainsAny(v, " \t") {
		return "", fmt.Errorf("`%s version` answered no version", exe)
	}
	return v, nil
}

func stopForUpdate(c common) (asleep, closed int, err error) {
	var out struct {
		Hibernated int `json:"hibernated"`
		Left       int `json:"left"`
	}
	if err := ownerCall(c, http.MethodPost, "/api/v1/hibernate", nil, &out); err != nil {
		return 0, 0, err
	}
	if err := stopAt(c); err != nil {
		return 0, 0, err
	}
	return out.Hibernated, out.Left, nil
}

func daemonVersion(c common) (string, bool) {
	base, err := findDaemon(c)
	if err != nil {
		return "", false
	}
	res, err := probeClient.Get(base + "/api/v1/health")
	if err != nil {
		return "", false
	}
	defer res.Body.Close()
	var h struct {
		Version string `json:"version"`
	}
	if res.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(res.Body, 1<<16)).Decode(&h) != nil {
		return "", false
	}
	return h.Version, true
}
