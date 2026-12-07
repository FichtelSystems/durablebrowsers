package web

import (
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

func TestPolicy(t *testing.T) {
	built := fstest.MapFS{
		"index.html":   {Data: []byte(`<!doctype html><script type="module" src="/assets/a.js"></script><link rel="stylesheet" href="/assets/a.css"><div id="app"></div>`)},
		"assets/a.js":  {Data: []byte("export {}")},
		"assets/a.css": {Data: []byte("body{}")},
	}
	for _, c := range []struct {
		name string
		fsys fstest.MapFS
		path string
	}{
		{"built", built, "/"},
		{"built", built, "/assets/a.js"},
		{"built", built, "/sessions/s_x"},
		{"placeholder", fstest.MapFS{}, "/"},
	} {
		rec := httptest.NewRecorder()
		handler(c.fsys).ServeHTTP(rec, httptest.NewRequest("GET", c.path, nil))
		if got := rec.Header().Get("Content-Security-Policy"); got != Policy {
			t.Errorf("%s %s: policy %q", c.name, c.path, got)
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s %s: no nosniff", c.name, c.path)
		}
		if strings.HasSuffix(c.path, ".js") {
			continue
		}
		body := rec.Body.String()
		if regexp.MustCompile(`<script(?:\s[^>]*)?>\s*[^<\s]|<style|\sstyle=|\son[a-z]+=`).MatchString(body) {
			t.Errorf("%s %s: inline script or style the policy blocks:\n%s", c.name, c.path, body)
		}
	}
	for _, want := range []string{"default-src 'self'", "connect-src 'self'", "img-src 'self' blob: data:", "object-src 'none'", "base-uri 'none'", "frame-ancestors 'none'"} {
		if !strings.Contains(Policy, want) {
			t.Errorf("the policy lacks %s", want)
		}
	}
	if strings.Contains(Policy, "unsafe") {
		t.Error("the policy allows something unsafe")
	}
}

func TestThePageIsNotCached(t *testing.T) {
	built := fstest.MapFS{
		"index.html":  {Data: []byte(`<!doctype html><div id="app"></div>`)},
		"assets/a.js": {Data: []byte("export {}")},
	}
	for _, c := range []struct {
		fsys       fstest.MapFS
		path, want string
	}{
		{built, "/", "page"},
		{built, "/index.html", "page"},
		{built, "/?v=0123456789abcdef", "page"},
		{built, "/sessions/s_x", "page"},
		{built, "/assets/a.js", "file"},
		{fstest.MapFS{}, "/", "page"},
		{fstest.MapFS{}, "/sessions/s_x", "page"},
	} {
		rec := httptest.NewRecorder()
		handler(c.fsys).ServeHTTP(rec, httptest.NewRequest("GET", c.path, nil))
		cache, clear := rec.Header().Get("Cache-Control"), rec.Header().Get("Clear-Site-Data")
		page := cache == "no-store" && clear == `"cache"`
		if page != (c.want == "page") || (c.want == "file" && (cache != "" || clear != "")) {
			t.Errorf("%s (%d files): Cache-Control %q, Clear-Site-Data %q, want the %s's", c.path, len(c.fsys), cache, clear, c.want)
		}
	}
}

func TestBuiltPageHasNothingInline(t *testing.T) {
	rec := httptest.NewRecorder()
	Handler().ServeHTTP(rec, httptest.NewRequest("GET", "/", nil))
	if regexp.MustCompile(`<script(?:\s[^>]*)?>\s*[^<\s]|<style|\sstyle=|\son[a-z]+=`).MatchString(rec.Body.String()) {
		t.Errorf("the page has inline script or style:\n%s", rec.Body.String())
	}
}

func TestEmbedPolicy(t *testing.T) {
	if p := EmbedPolicy(nil); !strings.HasSuffix(p, "frame-ancestors 'none'") {
		t.Errorf("no ancestors: %s", p)
	}
	p := EmbedPolicy([]string{"https://board.test", "http://localhost:3000"})
	if !strings.HasSuffix(p, "frame-ancestors https://board.test http://localhost:3000") {
		t.Errorf("two ancestors: %s", p)
	}
	for _, want := range []string{"default-src 'none'", "script-src 'self'", "connect-src 'self'", "img-src blob:", "base-uri 'none'", "form-action 'none'"} {
		if !strings.Contains(p, want) {
			t.Errorf("the embed policy lacks %s", want)
		}
	}
	if strings.Contains(p, "unsafe") || strings.Contains(p, "*") {
		t.Error("the embed policy allows something unsafe")
	}
	page := string(EmbedPage())
	if regexp.MustCompile(`<script(?:\s[^>]*)?>\s*[^<\s]|<style|\sstyle=|\son[a-z]+=`).MatchString(page) {
		t.Errorf("the embed page has inline script or style:\n%s", page)
	}
	if !strings.Contains(page, `<meta name="referrer" content="no-referrer"`) {
		t.Errorf("the embed page does not keep its address from what it loads:\n%s", page)
	}
}
