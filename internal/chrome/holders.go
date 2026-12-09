package chrome

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Holder struct {
	PID         int
	Created     int64
	UserDataDir string
	Type        string
}

func kind(args []string) string {
	typ, sub := "", ""
	for i, a := range args {
		if i == 0 {
			continue // the program
		}
		if a == "--" {
			break // what follows is no switch to Chrome
		}
		switch switchName(a) {
		case "type":
			_, typ, _ = strings.Cut(a, "=")
		case "utility-sub-type":
			_, sub, _ = strings.Cut(a, "=")
		}
	}
	switch {
	case typ == "":
		return "browser"
	case sub != "":
		return typ + "/" + sub
	}
	return typ
}

type proc struct {
	pid, ppid int
	created   int64
	args      []string
}

var errNoProcesses = errors.New("chrome: reading the command lines of processes is not built for " + runtime.GOOS)

// switchPrefixes are what Chrome takes to begin a switch.
func switchPrefixes() []string {
	if runtime.GOOS == "windows" {
		return []string{"--", "-", "/"}
	}
	return []string{"--", "-"}
}

// switchName is the name of a switch as Chrome reads it ("" for an argument that is none).
func switchName(a string) string {
	for _, p := range switchPrefixes() {
		if rest, ok := strings.CutPrefix(a, p); ok && rest != "" {
			name, _, _ := strings.Cut(rest, "=")
			if runtime.GOOS == "windows" {
				name = strings.ToLower(name)
			}
			return name
		}
	}
	return ""
}

// switches reads a command line as Chrome does, for the switches the matcher cares about.
func switches(args []string) (dir string, pipe, ioPipes, ok bool) {
	n := 0
	ended := false // a bare "--": what follows is no switch to Chrome
	for i, a := range args {
		if i == 0 {
			continue // the program
		}
		if a == "--" {
			ended = true
			continue
		}
		name := switchName(a)
		switch name {
		case "user-data-dir":
			n++
			v, exact := strings.CutPrefix(a, "--user-data-dir=")
			if ended || !exact {
				return "", false, false, false
			}
			dir = v
		case "remote-debugging-pipe":
			if !ended && a == "--remote-debugging-pipe" {
				pipe = true
			}
		case "remote-debugging-io-pipes":
			if !ended && strings.HasPrefix(a, "--remote-debugging-io-pipes=") {
				ioPipes = true
			}
		}
	}
	return dir, pipe, ioPipes, n == 1
}

// retitled reads back a command line that a process wrote over its own: Chrome on Linux sets every process's
// title (the browser's too) to its arguments joined by spaces, unquoted, so /proc/<pid>/cmdline is one string. A
// word before the first switch belongs to the program's path; a word after a switch with a value ("=") continues
// that value ("--user-data-dir=/home/me/my profiles/p_1"); any other word is an argument of its own
// ("about:blank"). A value that holds " -" cannot be read back; none of the daemon's folders does.
func retitled(line string) []string {
	var args []string
	for _, w := range strings.Split(line, " ") {
		n := len(args)
		switch {
		case n == 0:
			args = append(args, w)
		case w == "":
			// Two spaces: a value or the program's path with a space in it ends in one.
			args[n-1] += " "
		case strings.HasPrefix(w, "-"):
			args = append(args, w)
		case n == 1 || strings.HasSuffix(args[n-1], " ") || (strings.HasPrefix(args[n-1], "-") && strings.Contains(args[n-1], "=")):
			args[n-1] += " " + w
		default:
			args = append(args, w)
		}
	}
	for i := range args {
		args[i] = strings.TrimSuffix(args[i], " ")
	}
	return args
}

func inside(path, folder string) bool {
	if !filepath.IsAbs(path) || !filepath.IsAbs(folder) {
		return false
	}
	rel, err := filepath.Rel(folder, path)
	if err != nil || rel == "." || filepath.IsAbs(rel) {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func same(a, b string) bool {
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

func holds(args []string, dataDir, profileDir string) (string, bool) {
	dir, _, _, ok := switches(args)
	if !ok || dir == "" || !filepath.IsAbs(dir) {
		return "", false
	}
	dir = filepath.Clean(dir)
	if !inside(dir, dataDir) {
		return "", false
	}
	if profileDir != "" && !same(dir, profileDir) {
		return "", false
	}
	return dir, true
}

// A Chrome the owner opened by hand on a folder of the daemon, to sign in, has not.
func launched(args []string) bool {
	_, pipe, ioPipes, ok := switches(args)
	if !ok || !pipe {
		return false
	}
	return runtime.GOOS != "windows" || ioPipes
}

func absClean(dir string) (string, error) {
	if dir == "" {
		return "", errors.New("chrome: no folder given")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", fmt.Errorf("chrome: folder: %w", err)
	}
	return filepath.Clean(abs), nil
}

// A browser matches by its own command line, which must be one Launch wrote.
func match(ps []proc, dataDir, profileDir string) []Holder {
	self := os.Getpid()
	byPID := map[int]proc{}
	for _, p := range ps {
		byPID[p.pid] = p
	}
	browser := func(p proc) (string, bool) {
		if p.pid == self || p.pid <= 0 || !launched(p.args) {
			return "", false
		}
		return holds(p.args, dataDir, profileDir)
	}
	var out []Holder
	for _, p := range ps {
		if p.pid == self || p.pid <= 0 {
			continue
		}
		dir, ok := holds(p.args, dataDir, profileDir)
		if !ok {
			continue
		}
		if _, isBrowser := browser(p); !isBrowser {
			ok = false
			child := p
			for range 8 { // a browser's processes are its children, or theirs
				parent, found := byPID[child.ppid]
				if !found || parent.pid == child.pid || parent.created > child.created {
					break
				}
				if pdir, pok := browser(parent); pok {
					ok = same(pdir, dir)
					break
				}
				child = parent
			}
		}
		if ok {
			out = append(out, Holder{PID: p.pid, Created: p.created, UserDataDir: dir, Type: kind(p.args)})
		}
	}
	return out
}

func Holders(dataDir string) ([]Holder, error) {
	data, err := absClean(dataDir)
	if err != nil {
		return nil, err
	}
	ps, err := processes()
	if err != nil {
		return nil, err
	}
	return match(ps, data, ""), nil
}

func HoldersOf(dataDir, profileDir string) ([]Holder, error) {
	data, err := absClean(dataDir)
	if err != nil {
		return nil, err
	}
	dir, err := absClean(profileDir)
	if err != nil {
		return nil, err
	}
	if !inside(dir, data) {
		return nil, fmt.Errorf("chrome: %s is not inside the data folder", dir)
	}
	ps, err := processes()
	if errors.Is(err, errNoProcesses) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return naming(ps, data, dir), nil
}

func naming(ps []proc, dataDir, profileDir string) []Holder {
	self := os.Getpid()
	var out []Holder
	for _, p := range ps {
		if p.pid == self || p.pid <= 0 {
			continue
		}
		if dir, ok := holds(p.args, dataDir, profileDir); ok {
			out = append(out, Holder{PID: p.pid, Created: p.created, UserDataDir: dir})
		}
	}
	return out
}

// It never ends a process by its name, nor one whose profile folder is any other, nor a Chrome that Launch did not start.
func EndHolders(dataDir, profileDir string) (int, error) {
	data, err := absClean(dataDir)
	if err != nil {
		return 0, err
	}
	dir, err := absClean(profileDir)
	if err != nil {
		return 0, err
	}
	if !inside(dir, data) {
		return 0, fmt.Errorf("chrome: %s is not inside the data folder", dir)
	}
	ps, err := processes()
	if errors.Is(err, errNoProcesses) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	ended := 0
	var errs []error
	for _, h := range match(ps, data, dir) {
		err := end(h.PID, h.Created, func(args []string) bool {
			_, ok := holds(args, data, dir)
			return ok
		})
		if err == nil {
			ended++
		} else if !errors.Is(err, errGone) {
			errs = append(errs, fmt.Errorf("process %d: %w", h.PID, err))
		}
	}
	return ended, errors.Join(errs...)
}

var errGone = errors.New("chrome: the process is gone")
