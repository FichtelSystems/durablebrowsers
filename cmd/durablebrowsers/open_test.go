package main

import (
	"bytes"
	"encoding/json"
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

// testLabel is the label of the fake daemons' page origin.
const testLabel = "0f1e2d3c4b5a69788796a5b4c3d2e1f0"

// testDaemonKey stands for the daemon's key in a ticket's answer: base64url, as the page takes it.
const testDaemonKey = "MFkwEwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAE-_x"

func ticketDaemon(t *testing.T, dir string) (port string) {
	t.Helper()
	return ticketDaemonNaming(t, dir, func(port string) string { return "http://" + testLabel + ".localhost:" + port })
}

// ticketDaemonNaming is a daemon that proves itself and answers owner/ticket with the origin origin(port) names.
func ticketDaemonNaming(t *testing.T, dir string, origin func(port string) string) (port string) {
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
		json.NewEncoder(w).Encode(loginTicket{Ticket: "tk5ecret", Origin: origin(port), DaemonKey: testDaemonKey})
	})))
	t.Cleanup(srv.Close)
	announce(t, dir, srv.URL)
	port = srv.URL[strings.LastIndex(srv.URL, ":")+1:]
	return port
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
	want := regexp.MustCompile(`location\.replace\("http://` + testLabel + `\.localhost:` + port + `/\?v=[0-9a-f]{16}#ticket=tk5ecret\\u0026key=` + testDaemonKey + `"\)`)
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
	return regexp.MustCompile(`^http://` + testLabel + `\.localhost:` + port + `/\?v=[0-9a-f]{16}#ticket=tk5ecret&key=` + testDaemonKey + `$`).MatchString(address)
}

func TestOpenAddressesDiffer(t *testing.T) {
	tk := loginTicket{Ticket: "tk", Origin: "http://" + testLabel + ".localhost:4471", DaemonKey: testDaemonKey}
	a, _, _ := pageAddress("http://127.0.0.1:4471", tk)
	b, _, _ := pageAddress("http://127.0.0.1:4471", tk)
	if a == b || !strings.HasSuffix(a, "#ticket=tk&key="+testDaemonKey) {
		t.Errorf("two addresses: %q %q", a, b)
	}
}

// The page opens at the page's origin the daemon names for its start (#108), and only at one that is a name under
// localhost on the daemon's own port: a daemon that proved itself still opens nothing elsewhere.
func TestOpenGoesToTheOriginOfTheStart(t *testing.T) {
	base := "http://127.0.0.1:4471"
	for origin, ok := range map[string]bool{
		"http://" + testLabel + ".localhost:4471":  true,
		"http://" + testLabel + ".localhost:4471/": true,
		"": true, // a daemon from before #108: its page is on its address
		"http://" + testLabel + ".localhost:4472":    false,
		"http://" + testLabel + ".localhost":         false,
		"https://" + testLabel + ".localhost:4471":   false,
		"http://127.0.0.1:4471":                      false,
		"http://localhost:4471":                      false,
		"http://a.b.localhost:4471":                  false,
		"http://evil.example:4471":                   false,
		"http://u@" + testLabel + ".localhost:4471":  false,
		"http://" + testLabel + ".localhost:4471/x":  false,
		"http://" + testLabel + ".localhost:4471/?a": false,
		"http://AB.localhost:4471":                   false,
	} {
		address, got, err := pageAddress(base, loginTicket{Ticket: "tk", Origin: origin, DaemonKey: testDaemonKey})
		if (err == nil) != ok {
			t.Errorf("%q: %q %v", origin, address, err)
			continue
		}
		if ok && origin != "" && (got != strings.TrimSuffix(origin, "/") || !strings.HasPrefix(address, got+"/?v=")) {
			t.Errorf("%q: opens %q at %q", origin, address, got)
		}
	}
	for _, bad := range []loginTicket{{Ticket: "", Origin: base}, {Ticket: "tk&key=x", Origin: base}, {Ticket: "tk", Origin: base, DaemonKey: "a+b"}} {
		if address, _, err := pageAddress(base, bad); err == nil {
			t.Errorf("%+v: %q", bad, address)
		}
	}
	dir := t.TempDir()
	port := ticketDaemonNaming(t, dir, func(string) string { return "http://" + testLabel + ".localhost:1" })
	f := &fake{found: true}
	var out, errs bytes.Buffer
	if err := openWith([]string{"--data", dir, "--port", port}, f.opener(), &out, &errs); err == nil || len(f.started)+len(f.addresses) != 0 {
		t.Errorf("open went to another port's origin: %v, started %v %v", err, f.started, f.addresses)
	}
}
