//go:build !windows

package main

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func webProgram(target string) (*exec.Cmd, string) {
	if runtime.GOOS != "linux" {
		return nil, ""
	}
	out, err := exec.Command("xdg-mime", "query", "default", "x-scheme-handler/http").Output()
	name := strings.TrimSpace(string(out))
	if err != nil || name == "" || strings.ContainsAny(name, `/\`) {
		return nil, ""
	}
	var dirs []string
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		dirs = append(dirs, d)
	} else if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "share"))
	}
	system := os.Getenv("XDG_DATA_DIRS")
	if system == "" {
		system = "/usr/local/share:/usr/share"
	}
	dirs = append(dirs, filepath.SplitList(system)...)
	for _, d := range dirs {
		line := execLine(filepath.Join(d, "applications", name))
		if line == "" {
			continue
		}
		if sandboxed(line) {
			return nil, "the browser for http addresses (" + name + ") runs in a snap or a flatpak and cannot read the data folder"
		}
		args := desktopExec(line, target)
		if len(args) == 0 {
			return nil, ""
		}
		return exec.Command(args[0], args[1:]...), ""
	}
	return nil, ""
}

func execLine(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	main := false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "[") {
			main = line == "[Desktop Entry]"
			continue
		}
		if v, ok := strings.CutPrefix(line, "Exec="); ok && main {
			return v
		}
	}
	return ""
}
