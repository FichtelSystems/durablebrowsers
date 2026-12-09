// Package web holds the built page.
package web

import (
	"embed"
	"io/fs"
	"net/http"
	"strings"
)

//go:embed all:dist
var dist embed.FS

const placeholder = `<!doctype html><meta charset="utf-8"><title>durablebrowsers</title>
<h1>durablebrowsers</h1>
<p>The daemon runs. The page is not built into this binary: run <code>npm run build</code> in <code>web/</code> and build again.</p>`

// Policy is the Content-Security-Policy of every answer of the page.
const Policy = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' blob: data:; " +
	"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

const embedPlaceholder = `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>durablebrowsers</title>
<p>The page is not built into this binary.</p>`

// EmbedPolicy is the Content-Security-Policy of the embedded picture (/embed/s_…).
func EmbedPolicy(ancestors []string) string {
	frame := "'none'"
	if len(ancestors) > 0 {
		frame = strings.Join(ancestors, " ")
	}
	return "default-src 'none'; script-src 'self'; style-src 'self'; img-src blob:; " +
		"connect-src 'self'; object-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors " + frame
}

func EmbedPage() []byte {
	if data, err := fs.ReadFile(dist, "dist/embed.html"); err == nil {
		return data
	}
	return []byte(embedPlaceholder)
}

const notHere = `<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><title>durablebrowsers</title>
<h1>durablebrowsers</h1>
<p>The page is not at this address. It has an address of its own for each start of the daemon, which
<code>durablebrowsers open</code> opens signed in, and the app's window signs in by itself.</p>`

// notHerePolicy runs nothing: the answer is text.
const notHerePolicy = "default-src 'none'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

// NotHere answers a request for the page on an address that is not the page's origin of this start of the
// daemon (#108): 127.0.0.1 and localhost, where commands and clients call, and the origin of an earlier start.
// 421: the daemon does not serve the page for this name.
func NotHere(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", notHerePolicy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
	h.Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusMisdirectedRequest)
	_, _ = w.Write([]byte(notHere))
}

func fresh(w http.ResponseWriter) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Clear-Site-Data", `"cache"`)
}

func secure(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Content-Security-Policy", Policy)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
}

func Handler() http.Handler {
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	return handler(sub)
}

func handler(sub fs.FS) http.Handler {
	if _, err := fs.Stat(sub, "index.html"); err != nil {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			secure(w)
			fresh(w)
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte(placeholder))
		})
	}
	files := http.FileServerFS(sub)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		secure(w)
		if r.URL.Path != "/" {
			if _, err := fs.Stat(sub, r.URL.Path[1:]); err != nil {
				r = r.Clone(r.Context())
				r.URL.Path = "/"
			}
		}
		if r.URL.Path == "/" || r.URL.Path == "/index.html" {
			fresh(w)
		}
		files.ServeHTTP(w, r)
	})
}
