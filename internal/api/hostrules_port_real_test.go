package api_test

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// TestRealBlockedPortByRedirectAndForm: a host:port of addresses.blockedHosts (alone, and as a range of
// ports) is refused when a page reaches it by a 302 from an allowed host and by a form's POST, not only by a
// navigation.
func TestRealBlockedPortByRedirectAndForm(t *testing.T) {
	d, site, cs := startReal(t, "blockedport")
	u, err := url.Parse(site.URL)
	if err != nil {
		t.Fatal(err)
	}
	port, _ := strconv.Atoi(u.Port())
	from := "http://rebind.test:" + u.Port() // allowed: a name, not the blocked address
	target := site.URL                       // 127.0.0.1:<port>
	to := func(path, address string) string { return from + path + "?to=" + url.QueryEscape(address) }
	ws, err := d.st.Workspace("default")
	if err != nil {
		t.Fatal(err)
	}
	for name, blocked := range map[string]string{
		"port":  "127.0.0.1:" + u.Port(),
		"range": "127.0.0.1:" + strconv.Itoa(port-1) + "-" + strconv.Itoa(port+1),
	} {
		t.Run(name, func(t *testing.T) {
			settings := `{"addresses":{"blockedHosts":["` + blocked + `"]}}`
			if _, err := d.st.UpdateWorkspace(ws.ID, "", func(string) (string, error) { return settings, nil }); err != nil {
				t.Fatal(err)
			}
			before := len(site.Hits())
			// The control: the allowed name loads.
			tool(t, cs, false, "browser_open", map[string]any{"url": from + "/"})
			// By a navigation.
			if a := tool(t, cs, true, "browser_navigate", map[string]any{"url": target + "/rules/collect/10"}); !strings.Contains(a, "blocked") {
				t.Errorf("the navigation: %.400s", a)
			}
			// By a redirect (302) from the allowed name.
			if a := tool(t, cs, true, "browser_navigate", map[string]any{"url": to("/rules/redirect", target+"/rules/collect/11")}); !strings.Contains(a, "blocked") {
				t.Errorf("the redirect: %.400s", a)
			}
			// By a form's POST.
			page := tool(t, cs, false, "browser_navigate", map[string]any{"url": to("/rules/form", target+"/rules/collect/12")})
			a := tool(t, cs, false, "browser_click", map[string]any{"ref": refIn(t, page, `button "Send it"`)})
			if !strings.Contains(a, "stopped") || !strings.Contains(a, "blocked list") {
				t.Errorf("the form: %.600s", a)
			}
			for _, h := range site.Hits()[before:] {
				if slices.Contains([]string{"/rules/collect/10", "/rules/collect/11", "/rules/collect/12"}, h) {
					t.Errorf("the site received %s from a blocked host:port: %q", h, site.Hits()[before:])
				}
			}
		})
	}
}
