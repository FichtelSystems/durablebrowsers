package winapp

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A running executable cannot be overwritten on Windows, but it can be renamed.
type Swap struct {
	Exe string // the installed binary
	New string // the staged copy of the new binary
	Old string // where the old binary waits after Swap
}

// committedTag marks an old binary that a finished update left because something still ran from it.
const committedTag = ".committed"

var (
	rename      = os.Rename
	remove      = os.Remove
	renameRetry = 5 * time.Second
)

func renameHard(from, to string) error {
	deadline := time.Now().Add(renameRetry)
	for {
		err := rename(from, to)
		if err == nil || errors.Is(err, os.ErrNotExist) || !time.Now().Before(deadline) {
			return err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func asideName(exe, tag string) string {
	ext := filepath.Ext(exe)
	return strings.TrimSuffix(exe, ext) + "." + tag + ext
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}

var ErrCutShort = errors.New("an update was cut short")

func Stage(exe, src string) (*Swap, error) {
	if !exists(exe) {
		return nil, fmt.Errorf("the installed binary %s is not there", exe)
	}
	if same(exe, src) {
		return nil, fmt.Errorf("%s is the installed binary itself: name the new one", src)
	}
	if err := RemoveLeftovers(exe); err != nil {
		return nil, err
	}
	s := &Swap{Exe: exe, New: asideName(exe, "new")}
	for n := 0; n < 10 && s.Old == ""; n++ {
		name := asideName(exe, "old")
		if n > 0 {
			name = asideName(exe, "old."+strconv.Itoa(n))
		}
		if !exists(name) {
			s.Old = name
		}
	}
	if s.Old == "" {
		return nil, fmt.Errorf("the old binaries beside %s are all in use: end what runs from them (a tray, a window, an MCP bridge) first", exe)
	}
	if err := copyFile(src, s.New); err != nil {
		return nil, fmt.Errorf("the new binary could not be copied next to the installed one: %w", err)
	}
	return s, nil
}

func (s *Swap) Swap() error {
	if err := renameHard(s.Exe, s.Old); err != nil {
		return fmt.Errorf("the installed binary could not be moved aside, nothing was swapped: %w", err)
	}
	if err := renameHard(s.New, s.Exe); err != nil {
		if back := renameHard(s.Old, s.Exe); back != nil {
			return fmt.Errorf("the new binary could not be moved in (%v) and the old one not back (%v): the old binary is %s, the new one %s; rename %s to %s by hand",
				err, back, s.Old, s.New, s.Old, filepath.Base(s.Exe))
		}
		return fmt.Errorf("the new binary could not be moved in; the old one is back: %w", err)
	}
	return nil
}

func (s *Swap) Commit(wait time.Duration) bool {
	for deadline := time.Now().Add(wait); ; time.Sleep(250 * time.Millisecond) {
		err := remove(s.Old)
		if err == nil || errors.Is(err, os.ErrNotExist) {
			_ = remove(s.Old + committedTag)
			return true
		}
		if !time.Now().Before(deadline) {
			_ = os.WriteFile(s.Old+committedTag, nil, 0o600)
			return false
		}
	}
}

func (s *Swap) Rollback() error {
	failed := asideName(s.Exe, "failed")
	_ = remove(failed)
	if err := renameHard(s.Exe, failed); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("the new binary %s could not be moved aside (%v): the old binary is %s; end what runs from %s, then rename %s to %s by hand",
			s.Exe, err, s.Old, filepath.Base(s.Exe), s.Old, filepath.Base(s.Exe))
	}
	if err := renameHard(s.Old, s.Exe); err != nil {
		return fmt.Errorf("the old binary could not be put back (%v): it is %s, the new one is %s; rename %s to %s by hand",
			err, s.Old, failed, s.Old, filepath.Base(s.Exe))
	}
	_ = remove(failed)
	return nil
}

func (s *Swap) Abort() { _ = remove(s.New) }

func RemoveLeftovers(exe string) error {
	ext := filepath.Ext(exe)
	dir := filepath.Dir(exe)
	stem := strings.TrimSuffix(filepath.Base(exe), ext)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var cut []string
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasPrefix(name, stem+".") || !strings.HasSuffix(name, ext) {
			continue
		}
		p := filepath.Join(dir, name)
		switch tag := strings.TrimSuffix(strings.TrimPrefix(name, stem+"."), ext); {
		case tag == "new" || tag == "failed":
			_ = remove(p)
		case tag == "old" || strings.HasPrefix(tag, "old."):
			if !exists(p + committedTag) {
				cut = append(cut, p)
				continue
			}
			if remove(p) == nil {
				_ = remove(p + committedTag)
			}
		}
	}
	if len(cut) > 0 {
		return fmt.Errorf("%w: %s is the binary from before it, and %s may be a new one that never answered. "+
			"Stop the daemon, then rename %s to %s to go back, or delete %s to keep the binary that is in place, and update again",
			ErrCutShort, cut[0], filepath.Base(exe), filepath.Base(cut[0]), filepath.Base(exe), filepath.Base(cut[0]))
	}
	return nil
}

func (i *Installer) Installed() (exe string, ok bool) {
	if i.Reg != nil {
		if dir, found, err := i.Reg.String(UninstallKey, "InstallLocation"); err == nil && found && dir != "" {
			if p := filepath.Join(dir, ExeName); exists(p) {
				return p, true
			}
		}
	}
	if i.Dir != "" {
		if p := i.Exe(); exists(p) {
			return p, true
		}
	}
	return "", false
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		os.Remove(dst)
		return err
	}
	return nil
}
