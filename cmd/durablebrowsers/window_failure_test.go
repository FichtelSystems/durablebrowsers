package main

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"
)

func TestWebViewFailureNamesStepHRESULTFolderAndLog(t *testing.T) {
	err := fmt.Errorf("navigate: %w", syscall.Errno(0x80070057))
	got := webViewFailure(stepNavigation, err, `C:\d\webview2`, `C:\d\window.log`)
	lines := strings.Split(got, "\n")
	if len(lines) != 3 {
		t.Fatalf("lines: %q", got)
	}
	if !strings.HasPrefix(lines[0], `WebView2 failed in step "navigation"`) || !strings.Contains(lines[0], "(HRESULT 0x80070057)") {
		t.Errorf("first line: %q", lines[0])
	}
	if lines[1] != `User data folder: C:\d\webview2` || lines[2] != `Details: C:\d\window.log` {
		t.Errorf("rest: %q", lines[1:])
	}
	if got := webViewFailure(stepStart, errors.New("plain"), "", ""); strings.Contains(got, "HRESULT") || strings.Contains(got, "\n") {
		t.Errorf("no HRESULT, folder or log expected: %q", got)
	}
}

func TestWebViewStepFromTheBindingsWords(t *testing.T) {
	for text, want := range map[string]string{
		"failed to create WebView2 environment: x":   stepEnvironment,
		"error calling Webview2Loader: x":            stepEnvironment,
		"error creating controller with 80070057: x": stepController,
		"something else":                             stepNavigation,
	} {
		if got := webViewStep(errors.New(text), stepNavigation); got != want {
			t.Errorf("%q: step %q, want %q", text, got, want)
		}
	}
	if got := webViewStep(errors.New("x"), ""); got != stepStart {
		t.Errorf("no current step: %q", got)
	}
}
