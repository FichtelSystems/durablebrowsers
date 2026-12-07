package tools

import "testing"

// What stepAddress writes, CheckStepAddress accepts, the masked fragment too; what it would change, it
// refuses.
func TestCheckStepAddress(t *testing.T) {
	for _, raw := range []string{
		"https://shop.test/", "https://shop.test/p?q=hunter2&a=1", "https://shop.test/p#token=abc", "https://bob:pw@shop.test/x?k=v#a=b",
		"about:blank", "chrome-error://chromewebdata/", "https://shop.test/a%20b?x=%E2%80%A2",
	} {
		kept := stepAddress(raw)
		if !CheckStepAddress(kept) {
			t.Errorf("recording kept %q of %q and the check refuses it", kept, raw)
		}
	}
	for _, u := range []string{"https://bob:pw@shop.test/", "https://shop.test/?pass=hunter2", "https://shop.test/#token=abc", "https://shop.test/#x=1#••••"} {
		if CheckStepAddress(u) {
			t.Errorf("%q passes the check", u)
		}
	}
}

// A failed navigation to a page of the browser's own is recorded as its origin, and a file may hold it.
func TestCheckStepArgsTakesAnyScheme(t *testing.T) {
	for _, a := range []string{"url=chrome://settings", "url=https://shop.test:8443", "url=http://[::1]:80", "url=?"} {
		if !CheckStepArgs("browser_navigate", a) {
			t.Errorf("%q refused", a)
		}
	}
	for _, a := range []string{"url=chrome://settings/path", "url=//x", "url=javascript:alert(1)", "url=https://a b"} {
		if CheckStepArgs("browser_navigate", a) {
			t.Errorf("%q passes", a)
		}
	}
}
