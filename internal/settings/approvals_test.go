package settings

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestApprovalRulesAreRead(t *testing.T) {
	_, w, err := Patch("", []byte(`{"approvals": [{"pattern": "Shop.Example/checkout/", "tools": ["browser_click", "browser_click", "browser_type"]}, {"pattern": "localhost:4300-4399", "tools": ["*"]}]}`))
	if err != nil || len(w.Approvals) != 2 {
		t.Fatalf("approvals: %+v %v", w.Approvals, err)
	}
	if r := w.Approvals[0]; r.Pattern != "shop.example/checkout" || len(r.Tools) != 2 {
		t.Errorf("normal form: %+v", r)
	}
	if d := Default(); d.Approvals == nil || len(d.Approvals) != 0 {
		t.Errorf("the default: %#v", d.Approvals)
	}
	if got := OwnerOnlyIn(json.RawMessage(`{"approvals": []}`), ""); got != "settings.approvals" {
		t.Errorf("owner only: %q", got)
	}
}

func TestApprovalRulesRefused(t *testing.T) {
	for _, bad := range []string{
		`"x"`, `[{"pattern": "https://shop.example/", "tools": ["browser_click"]}]`,
		`[{"pattern": "shop.example/a?b=1", "tools": ["browser_click"]}]`,
		`[{"pattern": "shop.example", "tools": []}]`,
		`[{"pattern": "shop.example", "tools": ["click"]}]`,
		`[{"pattern": "shop.example", "tools": ["browser_click"], "extra": 1}]`,
		`[{"pattern": "", "tools": ["browser_click"]}]`,
	} {
		var e *Error
		if _, _, err := Patch("", []byte(`{"approvals": `+bad+`}`)); !errors.As(err, &e) {
			t.Errorf("%s: %v", bad, err)
		}
	}
}

func TestApprovalFor(t *testing.T) {
	_, w, err := Patch("", []byte(`{"approvals": [
		{"pattern": "shop.example/checkout", "tools": ["browser_click"]},
		{"pattern": "*.pay.example:8000-8100", "tools": ["*"]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		tool   string
		acting bool
		addr   string
		want   bool
	}{
		{"browser_click", true, "https://shop.example/checkout", true},
		{"browser_click", true, "https://shop.example/checkout/pay?x=1#y", true},
		{"browser_click", true, "https://SHOP.example/cart/../checkout", true},
		{"browser_click", true, "https://shop.example//checkout", true},
		{"browser_click", true, "https://shop.example/checkout-2", false},
		{"browser_click", true, "https://shop.example/", false},
		{"browser_type", true, "https://shop.example/checkout", false},
		{"browser_snapshot", false, "https://shop.example/checkout", false},
		{"browser_type", true, "http://a.pay.example:8050/x", true},
		{"browser_snapshot", false, "http://a.pay.example:8050/x", false},
		{"browser_type", true, "http://a.pay.example:9000/x", false},
		{"browser_type", true, "http://pay.example:8050/x", false},
		{"browser_click", true, "about:blank", false},
		{"browser_click", true, "https://shop.example/checkout;jsessionid=1", true},
		{"browser_click", true, "https://shop.example/checkout;x=1/pay", true},
	} {
		if _, got := w.ApprovalFor(c.tool, c.acting, c.addr); got != c.want {
			t.Errorf("%s on %s: %v, want %v", c.tool, c.addr, got, c.want)
		}
	}
}
