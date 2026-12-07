package settings

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestHostPatterns(t *testing.T) {
	type req struct {
		host, port string
		match      bool
	}
	for pattern, reqs := range map[string][]req{
		"example.com": {
			{"example.com", "443", true}, {"EXAMPLE.com", "80", true}, {"example.com.", "443", true},
			{"www.example.com", "443", false}, {"notexample.com", "443", false}, {"example.com.evil.test", "443", false},
		},
		"*.example.com": {
			{"www.example.com", "443", true}, {"a.b.example.com", "443", true}, {"example.com", "443", false},
			{"badexample.com", "443", false}, {"www.example.com.evil.test", "443", false},
		},
		"example.com:8080": {
			{"example.com", "8080", true}, {"example.com", "80", false}, {"example.com", "443", false},
		},
		"*.example.com:443": {
			{"a.example.com", "443", true}, {"a.example.com", "80", false},
		},
		"10.1.2.3": {
			{"10.1.2.3", "80", true}, {"10.1.2.30", "80", false}, {"110.1.2.3", "80", false},
		},
		"[2001:db8::1]:443": {
			{"2001:db8::1", "443", true}, {"2001:0db8:0:0:0:0:0:1", "443", true}, {"2001:db8::1", "80", false},
			{"2001:db8::2", "443", false},
		},
		"[::ffff:10.0.0.1]": {
			{"::ffff:a00:1", "80", true}, {"10.0.0.1", "80", true}, {"10.0.0.2", "80", false},
		},
		"localhost:4300-4399": {
			{"localhost", "4300", true}, {"localhost", "4399", true}, {"LOCALHOST", "4350", true},
			{"localhost", "4299", false}, {"localhost", "4400", false}, {"localhost", "80", false}, {"other", "4350", false},
		},
		"127.0.0.1:5173-5199": {
			{"127.0.0.1", "5173", true}, {"127.0.0.1", "5199", true}, {"::ffff:127.0.0.1", "5180", true},
			{"::ffff:7f00:1", "5180", true}, {"64:ff9b::7f00:1", "5180", true}, {"127.0.0.1", "5200", false},
			{"127.0.0.2", "5180", false},
		},
		"[::1]:10-20": {{"::1", "15", true}, {"::1", "21", false}},
		"a.test:7-7":  {{"a.test", "7", true}, {"a.test", "8", false}},
		"10.0.0.1:8080": {
			{"::ffff:10.0.0.1", "8080", true}, {"64:ff9b::a00:1", "8080", true}, {"2002:a00:1::", "8080", true},
			{"::ffff:10.0.0.1", "80", false}, {"64:ff9b::a00:2", "8080", false},
		},
	} {
		p, why := ParseHostPattern(pattern)
		if why != "" {
			t.Errorf("%q: %s", pattern, why)
			continue
		}
		for _, r := range reqs {
			if got := p.Match(r.host, r.port); got != r.match {
				t.Errorf("%q matches %s:%s = %v, want %v", pattern, r.host, r.port, got, r.match)
			}
		}
	}
}

func TestHostPatternsAreValidated(t *testing.T) {
	for _, bad := range []string{
		"", " ", "https://example.com", "example.com/path", "example.com/", "user@example.com", "*", "*.", "**.example.com",
		"*example.com", "ex*mple.com", "www.*.com", "example.com:", "example.com:0", "example.com:65536", "example.com:http",
		"example.com:080", "example.com:8080:1", "::1", "[::1", "[::1]x", "[::1]:", "[example.com]", "[127.0.0.1]",
		"localhost:4399-4300", "localhost:0-10", "localhost:1-65536", "localhost:4300-", "localhost:-4399", "localhost:43-44-45",
		"localhost:04300-4399", "localhost:a-b", "[::1]:5-1", "localhost:4300 - 4399",
		"*.10.0.0.1", "exämple.com", "a..b", ".example.com", "exa mple.com", "(a|b).com", "^example.com$",
		strings.Repeat("a", 64) + ".com", strings.Repeat("a.", 140) + "com",
	} {
		if _, why := ParseHostPattern(bad); why == "" {
			t.Errorf("%q was taken", bad)
		} else if strings.Contains(why, bad) && len(bad) > 3 {
			t.Errorf("the reason for %q repeats it: %q", bad, why)
		}
	}
}

func TestAddressSettings(t *testing.T) {
	d := Default().Addresses
	if !d.AllowPrivate || d.AllowedHosts == nil || len(d.AllowedHosts) != 0 || d.BlockedHosts == nil || len(d.BlockedHosts) != 0 {
		t.Errorf("defaults: %+v", d)
	}
	next, w, err := Patch("", []byte(`{"addresses": {"allowedHosts": ["Shop.Example.com", "*.cdn.example.com", "shop.example.com", "[::1]:3000"], "blockedHosts": ["ads.test"], "allowPrivate": false}}`))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"shop.example.com", "*.cdn.example.com", "[::1]:3000"}; !slices.Equal(w.Addresses.AllowedHosts, want) {
		t.Errorf("allowed %q, want %q (normal form, each once)", w.Addresses.AllowedHosts, want)
	}
	if w.Addresses.AllowPrivate || !slices.Equal(w.Addresses.BlockedHosts, []string{"ads.test"}) {
		t.Errorf("addresses: %+v", w.Addresses)
	}
	if !w.Addresses.Blocked("ads.test", "443") || w.Addresses.NotAllowed("shop.example.com", "443") || !w.Addresses.NotAllowed("other.test", "443") {
		t.Error("the lists do not decide")
	}
	next, w, err = Patch(next, []byte(`{"addresses": {"allowedHosts": null}}`))
	if err != nil || len(w.Addresses.AllowedHosts) != 0 || w.Addresses.AllowPrivate || len(w.Addresses.BlockedHosts) != 1 {
		t.Errorf("after null: %+v %v", w.Addresses, err)
	}
	if w.Addresses.NotAllowed("anything.test", "80") {
		t.Error("an empty allowed list refused a host")
	}
	if _, w, err = Patch(next, []byte(`null`)); err != nil || !w.Addresses.AllowPrivate {
		t.Errorf("null of everything: %+v %v", w.Addresses, err)
	}

	for patch, field := range map[string]string{
		`{"addresses": {"allowedHosts": "example.com"}}`:            "addresses.allowedHosts",
		`{"addresses": {"allowedHosts": [1]}}`:                      "addresses.allowedHosts",
		`{"addresses": {"allowedHosts": ["ok.test", "https://x"]}}`: "addresses.allowedHosts[1]",
		`{"addresses": {"blockedHosts": ["*"]}}`:                    "addresses.blockedHosts[0]",
		`{"addresses": {"allowPrivate": "yes"}}`:                    "addresses.allowPrivate",
		`{"addresses": {"allowedHost": []}}`:                        "addresses.allowedHost",
		`{"addresses": []}`:                                         "addresses",
		`{"addresses": {"blockedHosts": ` + manyHosts(101) + `}}`:   "addresses.blockedHosts",
	} {
		_, _, err := Patch("", []byte(patch))
		var e *Error
		if !errors.As(err, &e) || e.Field != field {
			t.Errorf("%s: %v, want an error at %s", patch, err, field)
		}
	}
	if _, _, err := Patch("", []byte(`{"addresses": {"blockedHosts": `+manyHosts(100)+`}}`)); err != nil {
		t.Errorf("100 patterns: %v", err)
	}
	// What was stored is never made shorter.
	got, _ := Effective(`{"addresses": {"allowedHosts": ["ok.test", "https://bad"], "blockedHosts": ["x.test"]}}`)
	if !slices.Equal(got.Addresses.AllowedHosts, []string{"ok.test", "https://bad"}) || got.Addresses.NotAllowed("ok.test", "80") || !got.Addresses.NotAllowed("other.test", "80") {
		t.Errorf("stored: %q", got.Addresses.AllowedHosts)
	}
	for _, stored := range []string{
		`{"addresses": {"allowedHosts": "ok.test"}}`, `{"addresses": {"allowedHosts": [5]}}`,
		`{"addresses": {"allowedHosts": ["https://only-bad"]}}`, `{"addresses": {"allowedHosts": ` + manyHosts(150) + `}}`,
	} {
		got, _ := Effective(stored)
		if len(got.Addresses.AllowedHosts) == 0 || !got.Addresses.NotAllowed("anything.test", "80") {
			t.Errorf("%.60s: a list that was set became one that allows every host: %q", stored, got.Addresses.AllowedHosts)
		}
	}
}

func manyHosts(n int) string {
	var list []string
	for i := range n {
		list = append(list, "h"+strings.Repeat("x", i%5)+string(rune('a'+i%26))+string(rune('a'+i/26))+".test")
	}
	b, _ := json.Marshal(list)
	return string(b)
}

func TestAddressSettingsAreOwnerOnly(t *testing.T) {
	for _, path := range []string{"addresses.allowedHosts", "addresses.blockedHosts", "addresses.allowPrivate"} {
		if !slices.Contains(OwnerOnly, path) {
			t.Errorf("%s is not owner only", path)
		}
	}
	stored := `{"addresses":{"blockedHosts":["x.test"]}}`
	for patch, want := range map[string]string{
		`{"addresses": {"allowPrivate": false}}`:      "settings.addresses.allowPrivate",
		`{"addresses": {"blockedHosts": []}}`:         "settings.addresses.blockedHosts",
		`{"addresses": {"allowedHosts": ["a.test"]}}`: "settings.addresses.allowedHosts",
		`{"addresses": null}`:                         "settings.addresses.blockedHosts",
		`null`:                                        "settings.addresses.blockedHosts",
		`{"motion": "off"}`:                           "",
	} {
		if got := OwnerOnlyIn(json.RawMessage(patch), stored); got != want {
			t.Errorf("%s: %q, want %q", patch, got, want)
		}
	}
}
