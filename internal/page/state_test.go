package page

import (
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

func TestOnSite(t *testing.T) {
	for _, c := range []struct {
		domain, site string
		want         bool
	}{
		{"shop.test", "shop.test", true},
		{".shop.test", "https://www.shop.test/a?b=c", true}, // a parent's cookie the site sends
		{"api.shop.test", "shop.test", true},                // a subdomain's
		{"shop.test", "notshop.test", false},
		{"other.test", "shop.test", false},
		{"", "shop.test", false},
		{"shop.test", "", false},
	} {
		if got := OnSite(c.domain, c.site); got != c.want {
			t.Errorf("OnSite(%q, %q) = %v", c.domain, c.site, got)
		}
	}
}

func TestParseStateRefuses(t *testing.T) {
	for in, want := range map[string]string{
		`not json hunter2`: "not Playwright's",
		`{"cookies": [{"name": "a", "value": "hunter2"}]}`:                            "name and a domain",
		`{"origins": [{"origin": "ftp://x.test", "localStorage": []}]}`:               "not scheme://host",
		`{"origins": [{"origin": "https://x.test/p?q=hunter2", "localStorage": []}]}`: "not scheme://host",
	} {
		_, err := ParseState([]byte(in))
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
	for in, want := range map[string]string{
		`{"origins": [{"origin": "https://dw:hunter2@x.test", "localStorage": []}]}`:                          "not scheme://host",
		`{"cookies": [{"name": "a", "domain": "x.test", "sameSite": "hunter2"}]}`:                             "sameSite is Strict, Lax or None",
		`{"cookies": [{"name": "a", "domain": "x.test", "sameSite": "None"}]}`:                                "sameSite None needs secure",
		`{"cookies": [{"name": "a", "domain": "x.test", "sameSite": "None", "secure": true, "expires": -1}]}`: "",
	} {
		_, err := ParseState([]byte(in))
		if (want == "") != (err == nil) || (err != nil && (!strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "hunter2"))) {
			t.Errorf("%s: %v, want %q", in, err, want)
		}
	}
	big := `{"cookies": [` + strings.Repeat(`{"name":"a","value":"v","domain":"x.test"},`, MaxStateCookies+1) + `{"name":"a","value":"v","domain":"x.test"}]}`
	if _, err := ParseState([]byte(big)); err == nil || !strings.Contains(err.Error(), "at most") {
		t.Errorf("too many cookies: %v", err)
	}
}

// A browser's cookies come back with their flags, a cookie with no sameSite is Lax as Chrome treats it, and what the browser refuses is told without quoting it.
func TestCookiesOfTheContext(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	if err := p.SetCookies(ctx, []Cookie{{Name: "sid", Value: "hunter2", Domain: "shop.test", Secure: true, Expires: 4102444800}}); err != nil {
		t.Fatal(err)
	}
	got, err := p.Cookies(ctx)
	if err != nil || len(got) != 1 || got[0].SameSite != "Lax" || !got[0].Secure || got[0].Path != "/" || got[0].Expires != 4102444800 {
		t.Fatalf("%+v, %v", got, err)
	}
	if err := p.DeleteCookies(ctx, got); err != nil {
		t.Fatal(err)
	}
	if got, _ = p.Cookies(ctx); len(got) != 0 {
		t.Errorf("after a delete: %+v", got)
	}
	b.Fail["Storage.setCookies"] = "Invalid cookie fields: hunter2"
	err = p.SetCookies(ctx, []Cookie{{Name: "a", Value: "hunter2", Domain: "x.test"}})
	if err == nil || strings.Contains(err.Error(), "hunter2") {
		t.Errorf("a refused cookie: %v", err)
	}
	if err := p.SetCookies(ctx, []Cookie{{Name: "a", Value: "v", Domain: "x.test", SameSite: "hunter2"}}); err == nil || !strings.Contains(err.Error(), "sameSite") {
		t.Errorf("a bad sameSite: %v", err)
	}
	if err := p.SetCookies(ctx, []Cookie{{Name: "a", Value: "v"}}); err == nil {
		t.Error("a cookie with no domain was set")
	}
}
