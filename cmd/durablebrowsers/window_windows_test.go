//go:build windows

package main

import (
	"os"
	"testing"
)

// Loading the binding sets WEBVIEW2_* in this process; a command that shows no window takes them out
// again, so that no Chrome the daemon starts inherits them.
func TestWebView2VariablesAreTakenOut(t *testing.T) {
	if _, set := os.LookupEnv("WEBVIEW2_RELEASE_CHANNEL_PREFERENCE"); !set {
		t.Fatal("the binding no longer sets its variables at load: see forgetWebView2")
	}
	t.Cleanup(func() { os.Setenv("WEBVIEW2_RELEASE_CHANNEL_PREFERENCE", "0") })
	unsetWebView2Variables()
	for _, name := range webView2Variables {
		if v, set := os.LookupEnv(name); set {
			t.Errorf("%s stays: %q", name, v)
		}
	}
}
