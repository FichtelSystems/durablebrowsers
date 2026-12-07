package chrome

import (
	"slices"
	"strings"
	"testing"
)

// Chrome reads only the last of a repeated switch, so each of these is there once.
func TestTunedCommandLine(t *testing.T) {
	a := args(Options{UserDataDir: "x"})
	for _, want := range []string{"--disable-component-extensions-with-background-pages", "--js-flags=--optimize-for-size", "--headless=new", "--disable-gpu", "--allow-insecure-localhost"} {
		if !slices.Contains(a, want) {
			t.Errorf("no %s in %v", want, a)
		}
	}
	var features []string
	for _, s := range a {
		if v, ok := strings.CutPrefix(s, "--disable-features="); ok {
			features = append(features, v)
		}
	}
	if len(features) != 1 || !slices.Contains(strings.Split(features[0], ","), "WebUIOmniboxPopup") {
		t.Errorf("--disable-features: %v", features)
	}
	for _, unwanted := range []string{"--disable-site-isolation-trials", "--process-per-site", "--single-process", "--ignore-certificate-errors"} {
		if slices.ContainsFunc(a, func(s string) bool { return strings.HasPrefix(s, unwanted) }) {
			t.Errorf("%s weakens the isolation of sessions", unwanted)
		}
	}
	if slices.Contains(args(Options{UserDataDir: "x", Headed: true}), "--disable-gpu") {
		t.Error("a window on a screen without its GPU")
	}
}
