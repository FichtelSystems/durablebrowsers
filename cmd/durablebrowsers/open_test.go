package main

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func ticketDaemon(t *testing.T, dir string) (port string) {
	t.Helper()
	const token = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if err := os.WriteFile(filepath.Join(dir, "owner.token"), []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(proving(token, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/owner/ticket" || r.Header.Get("Authorization") != "Bearer "+token {
			http.Error(w, `{"error": {"code": "unauthorized", "message": "no"}}`, http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"ticket": "tk5ecret"}`))
	})))
	t.Cleanup(srv.Close)
	announce(t, dir, srv.URL)
	return srv.URL[strings.LastIndex(srv.URL, ":")+1:]
}

type fake struct {
	found     bool
	why       string
	started   [][]string
	addresses []string
}

func (f *fake) opener() opener {
	return opener{
		web: func(target string) (*exec.Cmd, string) {
			if !f.found {
				return nil, f.why
			}
			return exec.Command("fake-browser", "--single-argument", target), ""
		},
		start: func(cmd *exec.Cmd) error {
			f.started = append(f.started, cmd.Args)
			return nil
		},
		address: func(a string) error {
			f.addresses = append(f.addresses, a)
			return nil
		},
	}
}

func TestOpenHandsTheTicketOverInAFile(t *testing.T) {
	dir := t.TempDir()
	port := ticketDaemon(t, dir)
	f := &fake{found: true}
	var out, errs bytes.Buffer
	if err := openWith([]string{"--data", dir, "--port", port}, f.opener(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if len(f.started) != 1 || len(f.addresses) != 0 {
		t.Fatalf("started %v, opened %v", f.started, f.addresses)
	}
	args := f.started[0]
	if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, "tk5ecret") }) {
		t.Errorf("the ticket is on the command line: %q", args)
	}
	page := filepath.Join(dir, pageFile)
	if args[len(args)-1] != fileURL(page) || !strings.HasPrefix(args[len(args)-1], "file:///") {
		t.Errorf("the program was not started on the page: %q, want %s", args, fileURL(page))
	}
	data, err := os.ReadFile(page)
	if err != nil {
		t.Fatal(err)
	}
	want := regexp.MustCompile(`location\.replace\("http://127\.0\.0\.1:` + port + `/\?v=[0-9a-f]{16}#ticket=tk5ecret"\)`)
	if !want.Match(data) {
		t.Errorf("the page does not lead to the address:\n%s", data)
	}
	if runtime.GOOS != "windows" {
		if st, _ := os.Stat(page); st.Mode().Perm() != 0o600 {
			t.Errorf("the page's mode is %v", st.Mode().Perm())
		}
	}
	if strings.Contains(out.String()+errs.String(), "tk5ecret") {
		t.Errorf("the ticket was printed: %q %q", out.String(), errs.String())
	}

	os.Chmod(page, 0o400)
	if err := openWith([]string{"--data", dir, "--port", port}, f.opener(), &out, &errs); err != nil {
		t.Fatalf("a second open: %v", err)
	}
}

func TestOpenFallsBackToTheAddressAndSaysSo(t *testing.T) {
	dir := t.TempDir()
	port := ticketDaemon(t, dir)
	f := &fake{}
	var out, errs bytes.Buffer
	if err := openWith([]string{"--data", dir, "--port", port}, f.opener(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if len(f.started) != 0 || len(f.addresses) != 1 || !pageAt(f.addresses[0], port) {
		t.Fatalf("started %v, opened %v", f.started, f.addresses)
	}
	if !strings.Contains(errs.String(), "command line") {
		t.Errorf("the fallback was not told: %q", errs.String())
	}
	if _, err := os.Stat(filepath.Join(dir, pageFile)); !os.IsNotExist(err) {
		t.Errorf("a page that nothing opens was left: %v", err)
	}

	f = &fake{why: "the browser for http addresses (firefox_firefox.desktop) runs in a snap or a flatpak and cannot read the data folder"}
	errs.Reset()
	if err := openWith([]string{"--data", dir, "--port", port}, f.opener(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if len(f.addresses) != 1 || !strings.Contains(errs.String(), "snap or a flatpak") || !strings.Contains(errs.String(), "command line") {
		t.Errorf("the sandboxed fallback: %v %q", f.addresses, errs.String())
	}
}

func TestSandboxed(t *testing.T) {
	for line, want := range map[string]bool{
		"/snap/bin/firefox %u": true,
		"/usr/bin/flatpak run --branch=stable --arch=x86_64 --command=chromium org.chromium.Chromium @@u %U @@":          true,
		"env BAMF_DESKTOP_FILE_HINT=/var/lib/snapd/desktop/applications/chromium_chromium.desktop /snap/bin/chromium %U": true,
		"/usr/bin/google-chrome-stable %U": false,
		"firefox %u":                       false,
	} {
		if got := sandboxed(line); got != want {
			t.Errorf("sandboxed(%s) = %v", line, got)
		}
	}
}

func TestOpenPrints(t *testing.T) {
	dir := t.TempDir()
	port := ticketDaemon(t, dir)
	f := &fake{found: true}
	var out, errs bytes.Buffer
	if err := openWith([]string{"--data", dir, "--port", port, "--print"}, f.opener(), &out, &errs); err != nil {
		t.Fatal(err)
	}
	if !pageAt(strings.TrimSpace(out.String()), port) || len(f.started)+len(f.addresses) != 0 {
		t.Errorf("print: %q, started %v %v", out.String(), f.started, f.addresses)
	}
}

func TestWindowsCommand(t *testing.T) {
	const target = "file:///C:/Users/a%20b/open.html"
	for _, c := range []struct{ template, program, cmdline string }{
		{`"C:\Program Files\Google\Chrome\Application\chrome.exe" --single-argument %1`,
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`"C:\Program Files\Google\Chrome\Application\chrome.exe" --single-argument ` + target},
		{`C:\PROGRA~1\MOZILL~1\firefox.exe -osint -url "%1"`,
			`C:\PROGRA~1\MOZILL~1\firefox.exe`,
			`C:\PROGRA~1\MOZILL~1\firefox.exe -osint -url "` + target + `"`},
		{`"C:\b\browser.exe"`, `C:\b\browser.exe`, `"C:\b\browser.exe" "` + target + `"`},
		{`"C:\b\browser.exe" %1 %*`, `C:\b\browser.exe`, `"C:\b\browser.exe" ` + target},
	} {
		program, cmdline, err := windowsCommand(c.template, target)
		if err != nil || program != c.program || cmdline != c.cmdline {
			t.Errorf("windowsCommand(%s):\n %q\n %q %v", c.template, program, cmdline, err)
		}
	}
	if _, _, err := windowsCommand(`"C:\b\browser.exe %1`, target); err == nil {
		t.Error("a quote that does not end")
	}
}

func TestDesktopExec(t *testing.T) {
	const u = "file:///home/a/open.html"
	for line, want := range map[string][]string{
		"/usr/bin/google-chrome-stable %U":           {"/usr/bin/google-chrome-stable", u},
		"firefox --name firefox %u %i %c":            {"firefox", "--name", "firefox", u},
		`"/opt/my browser/b" --x=100%% %F`:           {"/opt/my browser/b", "--x=100%", u},
		"browser":                                    {"browser", u},
		`sh -c "exec \"/a b/c\" \"$1\"" sh %u %U %f`: {"sh", "-c", `exec "/a b/c" "$1"`, "sh", u},
	} {
		if got := desktopExec(line, u); !slices.Equal(got, want) {
			t.Errorf("desktopExec(%s) = %q, want %q", line, got, want)
		}
	}
}

func TestFileURL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "a b", pageFile)
	got := fileURL(path)
	if !strings.HasPrefix(got, "file:///") || strings.Contains(got, " ") || !strings.HasSuffix(got, "/a%20b/"+pageFile) {
		t.Errorf("fileURL(%s) = %s", path, got)
	}
}

func pageAt(address, port string) bool {
	return regexp.MustCompile(`^http://127\.0\.0\.1:` + port + `/\?v=[0-9a-f]{16}#ticket=tk5ecret$`).MatchString(address)
}

func TestOpenAddressesDiffer(t *testing.T) {
	a, _ := pageAddress("http://127.0.0.1:4471", "tk")
	b, _ := pageAddress("http://127.0.0.1:4471", "tk")
	if a == b || !strings.HasSuffix(a, "#ticket=tk") {
		t.Errorf("two addresses: %q %q", a, b)
	}
}
