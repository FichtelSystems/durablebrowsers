package chrome

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type Install struct {
	// Version is the newest version folder beside the binary.
	Version string
	// An update that renames a new binary into place changes it.
	Mod time.Time
	// Pending tells that Version waits to be swapped in: Chrome's installer found the binary in use, put
	// the new one beside it as new_chrome.exe and left the old one in place. Until the swap every launch
	// runs the version before, whatever the folders say: chrome.exe loads the chrome.dll of the version
	// it was built as. The swap is made by the first Chrome of the install that starts while no other runs
	// (Chromium's DoUpgradeTasks; it then starts itself again and ends), so a browser of the daemon that
	// runs on the installed Chrome holds it back, as the owner's own Chrome does.
	Pending bool
}

// pendingName is what Chrome's installer on Windows names a binary that waits to be swapped in.
const pendingName = "new_chrome.exe"

// Chrome and Chromium on Windows keep each version in a folder named by it next to the binary ("126.0.6478.127").
func Installed(path string) Install {
	var in Install
	if fi, err := os.Stat(path); err == nil {
		in.Mod = fi.ModTime()
	}
	if fi, err := os.Stat(filepath.Join(filepath.Dir(path), pendingName)); err == nil && fi.Mode().IsRegular() {
		in.Pending = true
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return in
	}
	for _, e := range entries {
		if e.IsDir() && isVersion(e.Name()) && (in.Version == "" || Newer(e.Name(), in.Version)) {
			in.Version = e.Name()
		}
	}
	return in
}

func ProductVersion(product string) string {
	_, v, ok := strings.Cut(product, "/")
	if !ok || !isVersion(v) {
		return ""
	}
	return v
}

// isVersion reports whether s is four numbers with dots between them, as Chrome writes its version.
func isVersion(s string) bool {
	_, ok := parts(s)
	return ok
}

func parts(s string) ([4]int, bool) {
	var out [4]int
	fields := strings.Split(s, ".")
	if len(fields) != 4 {
		return out, false
	}
	for i, f := range fields {
		if f == "" || len(f) > 9 || strings.TrimLeft(f, "0123456789") != "" {
			return out, false
		}
		out[i], _ = strconv.Atoi(f)
	}
	return out, true
}

// A version that does not read as one is never newer, and nothing is newer than it.
func Newer(a, b string) bool {
	pa, ok := parts(a)
	if !ok {
		return false
	}
	pb, ok := parts(b)
	if !ok {
		return false
	}
	for i := range pa {
		if pa[i] != pb[i] {
			return pa[i] > pb[i]
		}
	}
	return false
}
