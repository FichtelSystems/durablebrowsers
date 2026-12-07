package chrome

import "path/filepath"

// lockedFiles are the files of a profile folder that Chrome opens with no sharing on Windows.
var lockedFiles = []string{"lockfile", filepath.Join("Default", "Network", "Cookies")}

// Where files are not opened alone (anything but Windows) it finds none.
func InUse(profileDir string) (string, error) {
	dir, err := absClean(profileDir)
	if err != nil {
		return "", err
	}
	for _, f := range lockedFiles {
		held, err := openedElsewhere(filepath.Join(dir, f))
		if err != nil {
			return "", err
		}
		if held {
			return f, nil
		}
	}
	return "", nil
}
