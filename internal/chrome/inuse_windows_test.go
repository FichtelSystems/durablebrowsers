package chrome

import (
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestInUseSeesAnOpenCookieDatabase(t *testing.T) {
	dir := t.TempDir()
	if f, err := InUse(dir); err != nil || f != "" {
		t.Fatalf("a new folder: %q, %v", f, err)
	}
	cookies := filepath.Join(dir, "Default", "Network", "Cookies")
	if err := os.MkdirAll(filepath.Dir(cookies), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cookies, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if f, err := InUse(dir); err != nil || f != "" {
		t.Fatalf("a closed cookie database: %q, %v", f, err)
	}
	p, _ := windows.UTF16PtrFromString(cookies)
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	f, err := InUse(dir)
	windows.CloseHandle(h)
	if err != nil || f != filepath.Join("Default", "Network", "Cookies") {
		t.Errorf("an open cookie database: %q, %v", f, err)
	}
	if f, err := InUse(dir); err != nil || f != "" {
		t.Errorf("after it was closed: %q, %v", f, err)
	}
}
