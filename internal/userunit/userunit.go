// Package userunit installs the daemon as a systemd user unit: the binary into a folder, the unit file
// into the user's unit folder, and `systemctl --user` to enable and run it. Every outside effect but the
// files is the Systemctl, so tests run on any system and never touch a real systemd.
package userunit

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	// UnitName is the unit's file name and the name systemctl is given.
	UnitName = "durablebrowsers.service"
	// BinName is the installed binary's name.
	BinName = "durablebrowsers"
)

// ArgsPrefix starts the comment line of a unit that holds serve's arguments as a JSON array of strings.
const ArgsPrefix = "# durablebrowsers-args: "

// ReadArgs gives the arguments of serve that the unit file at path names on its ArgsPrefix line. ok is
// false when the file cannot be read, has no such line or the line does not parse.
func ReadArgs(path string) (args []string, ok bool) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimRight(line, "\r")
		if rest, found := strings.CutPrefix(line, ArgsPrefix); found {
			if err := json.Unmarshal([]byte(rest), &args); err != nil || args == nil {
				return nil, false
			}
			return args, true
		}
	}
	return nil, false
}

// Unit is the text of durablebrowsers.service: exe serve args. It refuses an argument with a line break.
func Unit(exe string, args []string) (string, error) {
	words := append([]string{exe, "serve"}, args...)
	quoted := make([]string, len(words))
	for i, w := range words {
		q, err := quoteWord(w, i == 0)
		if err != nil {
			return "", err
		}
		quoted[i] = q
	}
	if args == nil {
		args = []string{}
	}
	argsJSON, err := json.Marshal(args)
	if err != nil {
		return "", err
	}
	return `[Unit]
Description=durablebrowsers: browsers for your agents
Documentation=https://github.com/FichtelSystems/durablebrowsers
# A daemon that cannot start (its port or data folder is taken) is tried five times in two
# minutes, then left alone, not restarted for ever.
StartLimitIntervalSec=120
StartLimitBurst=5

[Service]
Type=exec
ExecStart=` + strings.Join(quoted, " ") + `
# The arguments of serve above, as install reads them back to keep them when it runs again.
` + ArgsPrefix + string(argsJSON) + `
# mixed: SIGTERM goes to the daemon alone, which closes its browsers itself (Browser.close is what
# writes a profile's cookies) and exits; systemd kills what is left only after that. The default
# (control-group) would send SIGTERM to every Chrome at once.
KillMode=mixed
TimeoutStopSec=60
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`, nil
}

// Quote writes one argument of an ExecStart line by systemd's rules: a word with a space, a quote, a
// backslash, a semicolon or nothing in it is double-quoted with " and \ escaped; % and $ are doubled,
// because systemd expands specifiers and variables in arguments.
func Quote(s string) (string, error) { return quoteWord(s, false) }

// quoteWord is Quote for word 0 too, the executable: systemd expands specifiers there but never variables,
// so exe keeps a $ as it is and only % is doubled.
func quoteWord(s string, exe bool) (string, error) {
	if strings.ContainsAny(s, "\n\r\x00") {
		return "", fmt.Errorf("an argument with a line break cannot go into a unit file: %q", s)
	}
	s = strings.ReplaceAll(s, "%", "%%")
	if !exe {
		s = strings.ReplaceAll(s, "$", "$$")
	}
	if s != "" && !strings.ContainsAny(s, " \t\"'\\;") {
		return s, nil
	}
	s = strings.ReplaceAll(s, `\`, `\\`)
	s = strings.ReplaceAll(s, `"`, `\"`)
	return `"` + s + `"`, nil
}

// Systemctl runs `systemctl --user args...` and gives its output (stdout and stderr together).
type Systemctl interface {
	Run(args ...string) (string, error)
}

type realSystemctl struct{}

func (realSystemctl) Run(args ...string) (string, error) {
	out, err := exec.Command("systemctl", append([]string{"--user"}, args...)...).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// Installer is one user's install: where the binary and the unit go, and the systemctl that enables it.
type Installer struct {
	BinDir  string
	UnitDir string
	Daemon  []string // the arguments of `serve` the unit repeats; none are defaults
	Systemctl
}

// New fills the folders from the environment: BinDir is $HOME/.local/bin, UnitDir is
// $XDG_CONFIG_HOME/systemd/user or $HOME/.config/systemd/user.
func New() (*Installer, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	conf := os.Getenv("XDG_CONFIG_HOME")
	if conf == "" || !filepath.IsAbs(conf) {
		conf = filepath.Join(home, ".config")
	}
	return &Installer{
		BinDir:    filepath.Join(home, ".local", "bin"),
		UnitDir:   filepath.Join(conf, "systemd", "user"),
		Systemctl: realSystemctl{},
	}, nil
}

// Exe is the installed binary's path; UnitPath the unit file's.
func (in *Installer) Exe() string      { return filepath.Join(in.BinDir, BinName) }
func (in *Installer) UnitPath() string { return filepath.Join(in.UnitDir, UnitName) }

// ErrNoSystemd is wrapped by the error of Check.
var ErrNoSystemd = errors.New("the user's systemd does not answer")

// Check asks the user's systemd for its environment: it answers or nothing is installed. A missing
// systemctl counts as no answer.
func (in *Installer) Check() error {
	if out, err := in.Run("show-environment"); err != nil {
		if out != "" {
			err = fmt.Errorf("%w (%s)", err, out)
		}
		return fmt.Errorf("%w: %v", ErrNoSystemd, err)
	}
	return nil
}

// Install checks systemd, then puts src at Exe (swapped in by a rename, so a running binary is replaced
// safely), writes the unit, reloads systemd and enables the unit. It writes nothing when Check fails.
func (in *Installer) Install(src string) error {
	if err := in.Check(); err != nil {
		return err
	}
	unit, err := Unit(in.Exe(), in.Daemon)
	if err != nil {
		return err
	}
	if err := in.copyBinary(src); err != nil {
		return err
	}
	if err := writeAtomic(in.UnitPath(), []byte(unit), 0o644); err != nil {
		return err
	}
	if out, err := in.Run("daemon-reload"); err != nil {
		return cmdErr("daemon-reload", out, err)
	}
	if out, err := in.Run("enable", UnitName); err != nil {
		return cmdErr("enable", out, err)
	}
	return nil
}

// Active says whether the unit runs now.
func (in *Installer) Active() bool {
	out, err := in.Run("is-active", UnitName)
	return err == nil && strings.TrimSpace(out) == "active"
}

// Start and Restart run the unit.
func (in *Installer) Start() error {
	out, err := in.Run("start", UnitName)
	return cmdErr("start", out, err)
}

func (in *Installer) Restart() error {
	out, err := in.Run("restart", UnitName)
	return cmdErr("restart", out, err)
}

// Uninstall disables and stops the unit, removes its file and the installed binary, and reloads
// systemd. It does every step it can and gives what failed. unit says whether a unit file was there.
func (in *Installer) Uninstall() (unit bool, errs []error) {
	_, statErr := os.Stat(in.UnitPath())
	unit = statErr == nil
	if unit {
		if out, err := in.Run("disable", "--now", UnitName); err != nil {
			errs = append(errs, cmdErr("disable --now", out, err))
		}
		if err := os.Remove(in.UnitPath()); err != nil && !os.IsNotExist(err) {
			errs = append(errs, err)
		}
		if out, err := in.Run("daemon-reload"); err != nil {
			errs = append(errs, cmdErr("daemon-reload", out, err))
		}
	}
	if err := os.Remove(in.Exe()); err != nil && !os.IsNotExist(err) {
		errs = append(errs, err)
	}
	return unit, errs
}

func cmdErr(what, out string, err error) error {
	if err == nil {
		return nil
	}
	if out != "" {
		return fmt.Errorf("systemctl --user %s: %v (%s)", what, err, out)
	}
	return fmt.Errorf("systemctl --user %s: %v", what, err)
}

func (in *Installer) copyBinary(src string) error {
	if a, err := os.Stat(src); err == nil {
		if b, err := os.Stat(in.Exe()); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	return writeAtomic(in.Exe(), data, 0o755)
}

// writeAtomic writes a temporary file beside path and renames it over path.
func writeAtomic(path string, data []byte, mode os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Chmod(tmp, mode)
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}
