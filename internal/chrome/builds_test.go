package chrome

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPlatformOf(t *testing.T) {
	for in, want := range map[string]string{
		"windows/amd64": "win64", "windows/386": "win32", "linux/amd64": "linux64", "linux/arm64": "linux-arm64",
		"darwin/arm64": "", "windows/arm64": "", "freebsd/amd64": "",
	} {
		goos, goarch, _ := strings.Cut(in, "/")
		if got := platformOf(goos, goarch); got != want {
			t.Errorf("platformOf(%s) = %q, want %q", in, got, want)
		}
	}
}

// buildServer is Chrome for Testing as far as InstallBuild asks it: the three lists and one archive for
// every version, on one httptest server.
type buildServer struct {
	*httptest.Server
	archive []byte
	md5     string // what x-goog-hash says; the archive's own when empty
	gets    int
}

func newBuildServer(t *testing.T, platform string, files map[string]string) *buildServer {
	t.Helper()
	s := &buildServer{archive: zipOf(t, files)}
	mux := http.NewServeMux()
	release := func(v string) string {
		return `{"version":"` + v + `","revision":"1","downloads":{"chrome":[` +
			`{"platform":"mac-arm64","url":"` + s.URL + `/` + v + `/mac-arm64.zip"},` +
			`{"platform":"` + platform + `","url":"` + s.URL + `/` + v + `/chrome.zip"}]}}`
	}
	mux.HandleFunc("/last-known-good-versions-with-downloads.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"timestamp":"x","channels":{"Stable":` + release("158.0.8127.107") + `,"Beta":` + release("160.0.8195.7") + `}}`))
	})
	mux.HandleFunc("/latest-versions-per-milestone-with-downloads.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"timestamp":"x","milestones":{"131":` + release("131.0.6778.85") + `}}`))
	})
	mux.HandleFunc("/known-good-versions-with-downloads.json", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"timestamp":"x","versions":[` + release("131.0.6778.85") + `,{"version":"112.0.5615.0","revision":"1","downloads":{}}]}`))
	})
	mux.HandleFunc("/{version}/chrome.zip", func(w http.ResponseWriter, r *http.Request) {
		s.gets++
		sum := md5.Sum(s.archive)
		h := base64.StdEncoding.EncodeToString(sum[:])
		if s.md5 != "" {
			h = s.md5
		}
		w.Header().Add("X-Goog-Hash", "crc32c=e2Y2eA==")
		w.Header().Add("X-Goog-Hash", "md5="+h)
		w.Write(s.archive)
	})
	s.Server = httptest.NewServer(mux)
	t.Cleanup(s.Close)
	return s
}

func (s *buildServer) index() Index { return Index{Base: s.URL, Client: s.Client()} }

// zipOf makes an archive of files: a name ending in "/" is a folder, a body "->target" a link.
func zipOf(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		switch {
		case strings.HasSuffix(name, "/"):
			h.SetMode(fs.ModeDir | 0o755)
		case strings.HasPrefix(body, "->"):
			h.SetMode(fs.ModeSymlink | 0o777)
			body = strings.TrimPrefix(body, "->")
		default:
			h.SetMode(0o755)
		}
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func buildFiles(platform string) map[string]string {
	return map[string]string{
		"chrome-" + platform + "/":                        "",
		filepath.ToSlash(Binary(platform)):                "the browser",
		"chrome-" + platform + "/chrome.dll":              "a library",
		"chrome-" + platform + "/locales/en-US.pak":       "words",
		"chrome-" + platform + "/158.0.8127.107.manifest": "<assembly/>",
	}
}

func TestResolve(t *testing.T) {
	s := newBuildServer(t, "win64", buildFiles("win64"))
	ctx := context.Background()
	for want, version := range map[string]string{
		"": "158.0.8127.107", "stable": "158.0.8127.107", "Beta": "160.0.8195.7",
		"131": "131.0.6778.85", "131.0.6778.85": "131.0.6778.85",
	} {
		v, from, err := s.index().resolve(ctx, want, "win64")
		if err != nil || v != version || from != s.URL+"/"+version+"/chrome.zip" {
			t.Errorf("resolve(%q) = %q, %q, %v", want, v, from, err)
		}
	}
	for want, says := range map[string]string{
		"canary":       "names no canary version",
		"99":           "no build of milestone 99",
		"131.0.0.1":    "no version 131.0.0.1",
		"112.0.5615.0": "has no build for win64",
		"latest":       "not a version",
		"../131":       "not a version",
		"0131":         "not a version",
	} {
		if _, _, err := s.index().resolve(ctx, want, "win64"); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("resolve(%q) = %v, want %q", want, err, says)
		}
	}
	if _, _, err := s.index().resolve(ctx, "stable", "linux64"); err == nil || !strings.Contains(err.Error(), "no build for linux64") {
		t.Errorf("resolve for a platform it lacks = %v", err)
	}
}

func TestCheckFrom(t *testing.T) {
	ix := Index{Base: "http://127.0.0.1:5000/"}
	for raw, ok := range map[string]bool{
		"https://storage.googleapis.com/chrome-for-testing-public/1.2.3.4/win64/chrome-win64.zip": true,
		"http://127.0.0.1:5000/1.2.3.4/chrome.zip":                                                true,
		"http://storage.googleapis.com/x.zip":                                                     false,
		"http://127.0.0.1:5001/x.zip":                                                             false,
		"file:///C:/x.zip":                                                                        false,
		"/x.zip":                                                                                  false,
	} {
		if err := ix.checkFrom(raw); (err == nil) != ok {
			t.Errorf("checkFrom(%q) = %v", raw, err)
		}
	}
	if err := (Index{}).checkFrom("http://storage.googleapis.com/x.zip"); err == nil {
		t.Error("the real index takes a download over http")
	}
}

func TestInstallAndRemove(t *testing.T) {
	p := Platform()
	if p == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	s := newBuildServer(t, p, buildFiles(p))
	data := t.TempDir()
	ctx := context.Background()
	b, fresh, err := InstallBuild(ctx, s.index(), BuildsDir(data), "131")
	if err != nil || !fresh {
		t.Fatalf("InstallBuild = %+v, %v, %v", b, fresh, err)
	}
	if b.Version != "131.0.6778.85" || b.Dir != filepath.Join(data, "browsers", "131.0.6778.85") || b.Path != filepath.Join(b.Dir, Binary(p)) {
		t.Errorf("build = %+v", b)
	}
	if got, err := os.ReadFile(filepath.Join(b.Dir, "chrome-"+p, "locales", "en-US.pak")); err != nil || string(got) != "words" {
		t.Errorf("a file of the build = %q, %v", got, err)
	}
	if b.Size() != int64(len("the browser")+len("a library")+len("words")+len("<assembly/>")) {
		t.Errorf("Size = %d", b.Size())
	}
	again, fresh, err := InstallBuild(ctx, s.index(), BuildsDir(data), "131.0.6778.85")
	if err != nil || fresh || again != b || s.gets != 1 {
		t.Errorf("a second InstallBuild = %+v, %v, %v after %d downloads", again, fresh, err, s.gets)
	}
	if _, _, err := InstallBuild(ctx, s.index(), BuildsDir(data), "stable"); err != nil {
		t.Fatal(err)
	}
	all, err := Builds(BuildsDir(data))
	if err != nil || len(all) != 2 || all[0].Version != "158.0.8127.107" || all[1].Version != "131.0.6778.85" {
		t.Errorf("Builds = %+v, %v", all, err)
	}
	if err := RemoveBuild(BuildsDir(data), "131.0.6778.85"); err != nil {
		t.Fatal(err)
	}
	if _, err := FindBuild(BuildsDir(data), "131.0.6778.85"); !errors.Is(err, ErrNoBuild) {
		t.Errorf("FindBuild after RemoveBuild = %v", err)
	}
	if err := RemoveBuild(BuildsDir(data), "131.0.6778.85"); !errors.Is(err, ErrNoBuild) {
		t.Errorf("RemoveBuild of none = %v", err)
	}
	entries, _ := os.ReadDir(BuildsDir(data))
	if len(entries) != 1 || entries[0].Name() != "158.0.8127.107" {
		t.Errorf("left in browsers: %v", entries)
	}
}

func TestInstallRefusesABadArchive(t *testing.T) {
	p := Platform()
	if p == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	for name, c := range map[string]struct {
		files map[string]string
		md5   string
		says  string
	}{
		"wrong md5":   {buildFiles(p), base64.StdEncoding.EncodeToString(make([]byte, 16)), "(MD5)"},
		"no browser":  {map[string]string{"chrome-" + p + "/chrome.dll": "a library"}, "", "holds no chrome-" + p},
		"a way out":   {map[string]string{"../evil.exe": "x"}, "", "no path inside it"},
		"a drive":     {map[string]string{"C:/evil.exe": "x"}, "", "no path inside it"},
		"a backslash": {map[string]string{`chrome-win64\..\..\evil.exe`: "x"}, "", "no path inside it"},
		"a link":      {map[string]string{"chrome-" + p + "/link": "->../../outside"}, "", "no file"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newBuildServer(t, p, c.files)
			s.md5 = c.md5
			data := t.TempDir()
			_, _, err := InstallBuild(context.Background(), s.index(), BuildsDir(data), "stable")
			if err == nil || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("InstallBuild = %v, want %q", err, c.says)
			}
			entries, _ := os.ReadDir(BuildsDir(data))
			if len(entries) != 0 {
				t.Errorf("left in browsers: %v", entries)
			}
			if _, err := os.Stat(filepath.Join(filepath.Dir(data), "evil.exe")); err == nil {
				t.Error("a file was written outside the data folder")
			}
		})
	}
}

func TestBuildsIgnoresWhatIsNoBuild(t *testing.T) {
	p := Platform()
	if p == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	data := t.TempDir()
	for _, dir := range []string{".part-1", ".gone-2", "131.0.6778.85", "notes"} {
		if err := os.MkdirAll(filepath.Join(BuildsDir(data), dir, "chrome-"+p), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	// A folder named like a version without its browser is not a build either.
	if all, err := Builds(BuildsDir(data)); err != nil || len(all) != 0 {
		t.Errorf("Builds = %+v, %v", all, err)
	}
	if all, err := Builds(filepath.Join(t.TempDir(), "browsers")); err != nil || all != nil {
		t.Errorf("Builds of a data folder without builds = %+v, %v", all, err)
	}
	SweepBuilds(BuildsDir(data))
	entries, _ := os.ReadDir(BuildsDir(data))
	var left []string
	for _, e := range entries {
		left = append(left, e.Name())
	}
	if strings.Join(left, ",") != "131.0.6778.85,notes" {
		t.Errorf("after SweepBuilds: %v", left)
	}
	if _, err := FindBuild(BuildsDir(data), "../131.0.6778.85"); !errors.Is(err, ErrNoBuild) {
		t.Errorf("FindBuild of a path = %v", err)
	}
}
