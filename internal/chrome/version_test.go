package chrome

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"127.0.0.1", "126.0.6478.127", true},
		{"126.0.6478.128", "126.0.6478.127", true},
		{"126.0.6478.127", "126.0.6478.127", false},
		{"126.0.10000.0", "126.0.9999.9", true}, // numbers, not text
		{"126.0.6478.127", "127.0.0.1", false},
		{"fake", "126.0.0.0", false},
		{"127.0.0.0", "", false},
		{"127.0.0", "126.0.0.0", false},
	} {
		if got := Newer(c.a, c.b); got != c.want {
			t.Errorf("Newer(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func TestProductVersion(t *testing.T) {
	for product, want := range map[string]string{
		"HeadlessChrome/126.0.6478.127": "126.0.6478.127",
		"Chrome/158.0.7000.12":          "158.0.7000.12",
		"Chrome/fake":                   "",
		"":                              "",
	} {
		if got := ProductVersion(product); got != want {
			t.Errorf("ProductVersion(%q) = %q", product, got)
		}
	}
}

func TestInstalled(t *testing.T) {
	dir := t.TempDir()
	exe := filepath.Join(dir, "chrome.exe")
	if err := os.WriteFile(exe, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, sub := range []string{"126.0.6478.127", "127.0.6533.5", "SetupMetrics", "99.0.0"} {
		if err := os.Mkdir(filepath.Join(dir, sub), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	in := Installed(exe)
	if in.Version != "127.0.6533.5" || in.Mod.IsZero() || in.Pending {
		t.Errorf("Installed = %+v", in)
	}
	// An update the installer could not swap in, as Chrome's leaves it while a Chrome of the install runs.
	if err := os.WriteFile(filepath.Join(dir, "new_chrome.exe"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if in := Installed(exe); in.Version != "127.0.6533.5" || !in.Pending {
		t.Errorf("Installed with new_chrome.exe beside it = %+v", in)
	}
	if in := Installed(filepath.Join(t.TempDir(), "chrome")); in.Version != "" || !in.Mod.IsZero() {
		t.Errorf("Installed of nothing = %+v", in)
	}
}
