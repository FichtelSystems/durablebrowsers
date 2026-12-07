package settings

import (
	"errors"
	"testing"
)

func TestApprovalPatternsAreASCII(t *testing.T) {
	for _, bad := range []string{"bücher.example/kasse", "shop.example/käse", "ｓｈｏｐ.test", "shop。test", "sho­p.test"} {
		var e *Error
		_, _, err := Patch("", []byte(`{"approvals": [{"pattern": "shop.test", "tools": ["browser_click"]}, {"pattern": "`+bad+`", "tools": ["browser_click"]}]}`))
		if !errors.As(err, &e) || e.Field != "approvals[1].pattern" {
			t.Errorf("%q: %v", bad, err)
		}
	}
	if _, _, err := Patch("", []byte(`{"approvals": [{"pattern": "xn--bcher-kva.example/kasse", "tools": ["browser_click"]}]}`)); err != nil {
		t.Errorf("a punycode host: %v", err)
	}
}

// A place that reaches several pages (a cookie's path, an origin) is covered by a rule on a page it reaches.
func TestApprovalForReach(t *testing.T) {
	_, w, err := Patch("", []byte(`{"approvals": [{"pattern": "shop.test/checkout", "tools": ["*"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for addr, want := range map[string]bool{
		"https://shop.test/":             true,
		"https://shop.test/checkout":     true,
		"https://shop.test/checkout/pay": true,
		"https://shop.test/cart":         false,
		"https://shop.test/check":        false,
		"https://other.test/":            false,
		"https://x.shop.test/":           false,
	} {
		if _, got := w.ApprovalForReach("browser_cookies", true, addr); got != want {
			t.Errorf("%s: %v, want %v", addr, got, want)
		}
	}
	if _, got := w.ApprovalFor("browser_cookies", true, "https://shop.test/"); got {
		t.Error("a page at / is covered by a rule on /checkout")
	}
}
