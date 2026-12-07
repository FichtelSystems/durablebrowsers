//go:build !windows

package main

import "errors"

// webViewVersion is "": WebView2 is Windows' alone, so `window` opens the page as `open` does.
func webViewVersion() string { return "" }

func raiseWindow(string) bool { return false }

// forgetWebView2 has nothing to undo: no binding is loaded here.
func forgetWebView2() {}

func showWindow(windowConfig) (placement, error) {
	return placement{}, errors.New("the window needs WebView2, which only Windows has")
}
