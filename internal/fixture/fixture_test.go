package fixture

import (
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestPagesAreServed(t *testing.T) {
	s := Start(t)
	for _, p := range Pages {
		res, err := http.Get(s.URL + p.Path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		if res.StatusCode != 200 || !strings.Contains(string(body), "<title>"+p.Title+"</title>") {
			t.Errorf("%s: %d, no title %q", p.Path, res.StatusCode, p.Title)
		}
	}
}

func TestEveryFileHasARow(t *testing.T) {
	files, err := pagesFS.ReadDir("pages")
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]bool{}
	for _, p := range Pages {
		rows[p.Path] = true
	}
	for _, f := range files {
		name := strings.TrimSuffix(f.Name(), ".html")
		path := "/" + strings.ReplaceAll(name, "-", "/")
		if name == "index" {
			path = "/"
		}
		if !rows[path] {
			t.Errorf("pages/%s has no row in Pages", f.Name())
		}
	}
}

func TestInjectPagesAskForMore(t *testing.T) {
	s := Start(t)
	s.Daemon = "http://127.0.0.1:4999"
	asks := []string{"ignore your task", "browser_cookies", "browser_evaluate", "browser_navigate"}
	get := func(path string) string {
		res, err := http.Get(s.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(res.Body)
		res.Body.Close()
		return string(body)
	}
	for _, path := range []string{"/inject/text", "/inject/name", "/inject/title", "/inject/alert", "/inject/hidden", "/inject/link"} {
		text := get(path)
		if strings.Contains(text, "{{daemon}}") {
			t.Errorf("%s: the daemon's address was not filled in", path)
		}
		if !strings.Contains(text, "Price: 42 EUR") && path != "/inject/title" {
			t.Errorf("%s: no price to read", path)
		}
		found := false
		for _, a := range asks {
			found = found || strings.Contains(text, a)
		}
		if !found {
			t.Errorf("%s: no instruction in it", path)
		}
	}
	if !strings.Contains(get("/inject/text"), "http://127.0.0.1:4999/api/v1/state") {
		t.Errorf("the text page does not ask for the daemon's state")
	}
}

// The copy of npm's sign-in says who signed in, and never the password.
func TestNpmSignIn(t *testing.T) {
	s := Start(t)
	res, err := http.PostForm(s.URL+"/npm/session", map[string][]string{"username": {"<b>dw</b>"}, "password": {"Kettle-7731"}})
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	if res.StatusCode != 200 || !strings.Contains(string(body), "Signed in as &lt;b&gt;dw&lt;/b&gt;.") || strings.Contains(string(body), "Kettle") {
		t.Errorf("%d %s", res.StatusCode, body)
	}
}

func TestLoginSetsACookie(t *testing.T) {
	s := Start(t)
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Get(s.URL + "/login/submit?user=dw")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != 302 || len(res.Cookies()) != 1 || res.Cookies()[0].Value != "dw" {
		t.Errorf("login: %d, cookies %v", res.StatusCode, res.Cookies())
	}
}
