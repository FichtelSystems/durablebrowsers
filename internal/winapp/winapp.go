// Package winapp installs durablebrowsers for one Windows user and removes it again.
package winapp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

const (
	ExeName      = "durablebrowsers.exe"
	LauncherName = "durablebrowsersw.exe"
	RunValue     = "durablebrowsers"
	UninstallKey = `Software\Microsoft\Windows\CurrentVersion\Uninstall\durablebrowsers`
	RunKey       = `Software\Microsoft\Windows\CurrentVersion\Run`
	EnvKey       = `Environment`
	ShortcutName = "durablebrowsers.lnk"
)

type Registry interface {
	String(key, name string) (value string, ok bool, err error)
	SetString(key, name, value string, expand bool) error
	DeleteValue(key, name string) error
	DeleteKey(key string) error
}

type Shortcuts interface {
	Create(file, target, args, description string) error
}

type Installer struct {
	Dir          string // the install folder
	StartMenuDir string // the folder whose .lnk files the Start menu lists
	Reg          Registry
	Links        Shortcuts
	// Notify tells running programs that the environment changed.
	Notify  func()
	Daemon  []string
	Version string
}

func (i *Installer) Exe() string { return filepath.Join(i.Dir, ExeName) }

func (i *Installer) Launcher() string { return filepath.Join(i.Dir, LauncherName) }

func (i *Installer) Entries() (target, menuArgs, run string) {
	tray := JoinArgs(append([]string{"tray"}, i.Daemon...))
	if exists(i.Launcher()) {
		menu := append([]string{"window", "--with-tray"}, i.Daemon...)
		return i.Launcher(), JoinArgs(menu), Quote(i.Launcher()) + " " + tray
	}
	open := append([]string{"open"}, i.Daemon...)
	return i.Exe(), JoinArgs(open), Quote(i.Exe()) + " " + tray
}

func (i *Installer) Install(src string) error {
	if err := os.MkdirAll(i.Dir, 0o755); err != nil {
		return err
	}
	if err := placeFile(src, i.Exe()); err != nil {
		return err
	}
	if _, err := PlaceLauncher(i.Exe(), src); err != nil {
		return fmt.Errorf("the launcher: %w", err)
	}
	return i.Register()
}

func (i *Installer) Register() error {
	exe := i.Exe()
	if err := i.addToPath(); err != nil {
		return fmt.Errorf("PATH: %w", err)
	}
	if err := os.MkdirAll(i.StartMenuDir, 0o755); err != nil {
		return err
	}
	target, menuArgs, run := i.Entries()
	if err := i.Links.Create(filepath.Join(i.StartMenuDir, ShortcutName), target, menuArgs, "Browsers for your agents"); err != nil {
		return fmt.Errorf("Start menu: %w", err)
	}
	if err := i.Reg.SetString(RunKey, RunValue, run, false); err != nil {
		return fmt.Errorf("autostart: %w", err)
	}
	for _, kv := range [][2]string{
		{"DisplayName", "durablebrowsers"},
		{"DisplayVersion", i.Version},
		{"Publisher", "Fichtel Systems"},
		{"InstallLocation", i.Dir},
		{"DisplayIcon", exe},
		{"UninstallString", Quote(exe) + " uninstall"},
	} {
		if err := i.Reg.SetString(UninstallKey, kv[0], kv[1], false); err != nil {
			return fmt.Errorf("installed apps: %w", err)
		}
	}
	if i.Notify != nil {
		i.Notify()
	}
	return nil
}

func (i *Installer) Uninstall(removeData string) (left []string, err error) {
	var errs []error
	note := func(e error) {
		if e != nil {
			errs = append(errs, e)
		}
	}
	note(i.Reg.DeleteValue(RunKey, RunValue))
	note(i.Reg.DeleteKey(UninstallKey))
	note(i.removeFromPath())
	if e := os.Remove(filepath.Join(i.StartMenuDir, ShortcutName)); e != nil && !errors.Is(e, os.ErrNotExist) {
		note(e)
	}
	left = i.removeFiles()
	if i.Notify != nil {
		i.Notify()
	}
	if removeData != "" {
		note(os.RemoveAll(removeData))
	}
	return left, errors.Join(errs...)
}

func (i *Installer) removeFiles() (left []string) {
	entries, err := os.ReadDir(i.Dir)
	if err != nil {
		return nil
	}
	for _, e := range entries {
		p := filepath.Join(i.Dir, e.Name())
		if os.Remove(p) == nil {
			continue
		}
		aside := p + ".old"
		if os.Rename(p, aside) == nil && os.Remove(aside) == nil {
			continue
		}
		left = append(left, p)
	}
	if len(left) == 0 {
		_ = os.Remove(i.Dir)
	}
	return left
}

func PlaceLauncher(exe, src string) (placed bool, err error) {
	l := filepath.Join(filepath.Dir(src), LauncherName)
	if !exists(l) {
		return false, nil
	}
	return true, placeFile(l, filepath.Join(filepath.Dir(exe), LauncherName))
}

// placeFile writes src next to its final name dst and renames it in, so a failed copy never leaves half a binary.
func placeFile(src, dst string) error {
	if same(src, dst) {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	old := dst + ".old"
	_ = os.Remove(old)
	if _, err := os.Stat(dst); err == nil {
		if err := os.Rename(dst, old); err != nil {
			os.Remove(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Rename(old, dst)
		return err
	}
	_ = os.Remove(old) // fails while the old binary runs: the next install removes it
	return nil
}

func same(a, b string) bool {
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func (i *Installer) addToPath() error {
	cur, _, err := i.Reg.String(EnvKey, "Path")
	if err != nil {
		return err
	}
	next, changed := PathWith(cur, i.Dir)
	if !changed {
		return nil
	}
	return i.Reg.SetString(EnvKey, "Path", next, true)
}

func (i *Installer) removeFromPath() error {
	cur, ok, err := i.Reg.String(EnvKey, "Path")
	if err != nil || !ok {
		return err
	}
	next, changed := PathWithout(cur, i.Dir)
	if !changed {
		return nil
	}
	if next == "" { // Install made the value: leave none
		return i.Reg.DeleteValue(EnvKey, "Path")
	}
	return i.Reg.SetString(EnvKey, "Path", next, true)
}

func sameDir(a, b string) bool {
	trim := func(s string) string { return strings.TrimRight(strings.TrimSpace(s), `\/`) }
	return strings.EqualFold(trim(a), trim(b))
}

// PathWith returns a PATH value that lists dir, and whether it had to change.
func PathWith(path, dir string) (string, bool) {
	for _, p := range strings.Split(path, ";") {
		if sameDir(p, dir) {
			return path, false
		}
	}
	if strings.TrimSpace(path) == "" {
		return dir, true
	}
	return strings.TrimRight(path, ";") + ";" + dir, true
}

// PathWithout returns a PATH value without dir, and whether it had to change.
func PathWithout(path, dir string) (string, bool) {
	var keep []string
	changed := false
	for _, p := range strings.Split(path, ";") {
		if sameDir(p, dir) {
			changed = true
			continue
		}
		keep = append(keep, p)
	}
	return strings.Join(keep, ";"), changed
}

func Quote(s string) string { return `"` + s + `"` }

func JoinArgs(args []string) string {
	out := make([]string, len(args))
	for n, a := range args {
		if strings.ContainsAny(a, " \t") {
			a = Quote(a)
		}
		out[n] = a
	}
	return strings.Join(out, " ")
}
