// Package cfttest is Chrome for Testing as chrome.InstallBuild asks it, on a local server: its version
// lists and an archive for every version, whose browser is a file that runs nothing.
package cfttest

import (
	"archive/zip"
	"bytes"
	"crypto/md5"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
)

type Server struct {
	*httptest.Server
	// Downloads counts the archives the server handed out.
	Downloads atomic.Int32
	versions  []string
	platform  string
}

// New serves versions, the first of them as the stable one, for this system's platform.
func New(t testing.TB, versions ...string) *Server {
	t.Helper()
	s := &Server{versions: versions, platform: chrome.Platform()}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /last-known-good-versions-with-downloads.json", func(w http.ResponseWriter, r *http.Request) {
		channels := map[string]any{}
		if len(versions) > 0 {
			channels["Stable"] = s.release(versions[0])
		}
		writeJSON(w, map[string]any{"channels": channels})
	})
	mux.HandleFunc("GET /latest-versions-per-milestone-with-downloads.json", func(w http.ResponseWriter, r *http.Request) {
		milestones := map[string]any{}
		for i := len(versions) - 1; i >= 0; i-- {
			major, _, _ := strings.Cut(versions[i], ".")
			if prev, ok := milestones[major].(map[string]any); !ok || chrome.Newer(versions[i], prev["version"].(string)) {
				milestones[major] = s.release(versions[i])
			}
		}
		writeJSON(w, map[string]any{"milestones": milestones})
	})
	mux.HandleFunc("GET /known-good-versions-with-downloads.json", func(w http.ResponseWriter, r *http.Request) {
		all := []any{}
		for _, v := range versions {
			all = append(all, s.release(v))
		}
		writeJSON(w, map[string]any{"versions": all})
	})
	mux.HandleFunc("GET /{version}/chrome.zip", func(w http.ResponseWriter, r *http.Request) {
		s.Downloads.Add(1)
		data := archive(t, s.platform, r.PathValue("version"))
		sum := md5.Sum(data)
		w.Header().Set("X-Goog-Hash", "md5="+base64.StdEncoding.EncodeToString(sum[:]))
		w.Write(data)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *Server) Index() chrome.Index { return chrome.Index{Base: s.URL, Client: s.Client()} }

func (s *Server) release(v string) map[string]any {
	return map[string]any{"version": v, "revision": "1", "downloads": map[string]any{
		"chrome": []any{map[string]string{"platform": s.platform, "url": s.URL + "/" + v + "/chrome.zip"}}}}
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func archive(t testing.TB, platform, version string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range map[string]string{
		filepath.ToSlash(chrome.Binary(platform)):          "not a browser",
		"chrome-" + platform + "/" + version + ".manifest": "<assembly/>",
	} {
		f, err := zw.Create(name)
		if err != nil {
			t.Error(err)
		}
		f.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Error(err)
	}
	return buf.Bytes()
}

// Put writes a build of a version into a data folder as an install leaves it, without a download.
func Put(t testing.TB, data, version string) chrome.Build {
	t.Helper()
	bin := filepath.Join(chrome.BuildsDir(data), version, chrome.Binary(chrome.Platform()))
	if err := os.MkdirAll(filepath.Dir(bin), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("not a browser"), 0o700); err != nil {
		t.Fatal(err)
	}
	b, err := chrome.FindBuild(chrome.BuildsDir(data), version)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
