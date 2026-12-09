package webtest_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/web"
	"github.com/FichtelSystems/durablebrowsers/internal/web/webtest"
)

// The checks see what they are for: an empty view, an error in the console, an uncaught exception, a
// script the policy refuses.
func TestPageChecksCatch(t *testing.T) {
	webtest.Real(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", web.Policy)
		if r.URL.Path == "/a.js" {
			w.Header().Set("Content-Type", "text/javascript")
			_, _ = w.Write([]byte(`console.error("seen"); setTimeout(() => { throw new Error("thrown") });`))
			return
		}
		_, _ = w.Write([]byte(`<!doctype html><div class="shell"><main><nav class="tabs"></nav><div></div></main></div>` +
			`<script src="/a.js"></script><script>1</script>`))
	}))
	defer srv.Close()
	b := webtest.Start(t, 800, 600)
	b.Goto(srv.URL + "/")
	b.Settle(time.Second)
	problem := b.Problem()
	got := strings.Join(b.TakeErrors(), "\n")
	for _, want := range []string{"console.error: seen", "exception:", "thrown", "Content Security Policy"} {
		if !strings.Contains(got, want) {
			t.Errorf("not seen: %q in\n%s", want, got)
		}
	}
	if problem != "an empty view" {
		t.Errorf("the empty view is seen as %q", problem)
	}
}

// The mock build (npm run build:mock) on its fixtures, under the daemon's policy: every route of view.ts
// shows a view with something in it, and the page reports nothing wrong.
func TestPageMock(t *testing.T) {
	webtest.Real(t)
	dir := webtest.Built(t, "dist-mock")
	files := http.FileServer(http.Dir(dir))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Security-Policy", web.Policy)
		if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(r.URL.Path))); err != nil {
			r.URL.Path = "/"
		}
		files.ServeHTTP(w, r)
	}))
	defer srv.Close()

	b := webtest.Start(t, 1440, 900)
	// The mock's second WSL distro has interop off on purpose: Connect shows what to do about it.
	b.Allowed = []string{"Windows interop is off in this distro"}
	b.Goto(srv.URL + "/")
	shown := b.Walk()
	t.Logf("walked %d views: %v", len(shown), shown)
	if missed := webtest.Missed(t, shown); len(missed) > 0 {
		t.Errorf("the walk reached no view of %v", missed)
	}
}
