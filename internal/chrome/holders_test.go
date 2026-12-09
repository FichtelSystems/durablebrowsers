package chrome

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// pipeArgs are the switches Launch adds and a Chrome started by hand has not.
func pipeArgs() []string {
	if runtime.GOOS == "windows" {
		return []string{"--remote-debugging-pipe", "--remote-debugging-io-pipes=123,456"}
	}
	return []string{"--remote-debugging-pipe"}
}

func browserArgs(dir string, more ...string) []string {
	a := append([]string{"chrome.exe", "--user-data-dir=" + dir}, pipeArgs()...)
	return append(a, more...)
}

func pidsOf(hs []Holder) []int {
	var out []int
	for _, h := range hs {
		out = append(out, h.PID)
	}
	return out
}

// Chrome on Linux writes every process's title over its command line: /proc/<pid>/cmdline is then one string, its
// arguments joined by spaces. Read back, the switches the holders go by are whole again, a folder with spaces too.
func TestRetitledCommandLine(t *testing.T) {
	for line, want := range map[string][]string{
		"/opt/chrome/chrome --type=renderer --user-data-dir=/home/me/.durablebrowsers/profiles/p_1 --lang=en-US": {
			"/opt/chrome/chrome", "--type=renderer", "--user-data-dir=/home/me/.durablebrowsers/profiles/p_1", "--lang=en-US"},
		"/opt/my chrome/chrome --user-data-dir=/home/me/my data/profiles/p 1 --remote-debugging-pipe --x about:blank": {
			"/opt/my chrome/chrome", "--user-data-dir=/home/me/my data/profiles/p 1", "--remote-debugging-pipe", "--x", "about:blank"},
		"/opt/chrome/chrome --host-resolver-rules=MAP rebind.test 127.0.0.1 --user-data-dir=/d/p --remote-debugging-pipe": {
			"/opt/chrome/chrome", "--host-resolver-rules=MAP rebind.test 127.0.0.1", "--user-data-dir=/d/p", "--remote-debugging-pipe"},
		"/opt/chrome/chrome --user-data-dir=/d/two  spaces --type=zygote": {
			"/opt/chrome/chrome", "--user-data-dir=/d/two  spaces", "--type=zygote"},
	} {
		if got := retitled(line); !slices.Equal(got, want) {
			t.Errorf("%s:\n got %q\nwant %q", line, got, want)
		}
	}
	// What the holders go by, from such a line.
	args := retitled("/opt/chrome/chrome --user-data-dir=/home/me/data/profiles/p_1 --remote-debugging-pipe --no-first-run about:blank")
	if dir, pipe, _, ok := switches(args); !ok || !pipe || dir != "/home/me/data/profiles/p_1" || kind(args) != "browser" {
		t.Errorf("switches %q %v %v, kind %s", dir, pipe, ok, kind(args))
	}
}

func TestHoldersMatchOnlyInsideTheDataFolder(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	profile := filepath.Join(data, "profiles", "p_1")
	other := filepath.Join(data, "profiles", "p_2")
	pool := filepath.Join(data, "pool", "abc")
	owner := filepath.Join(root, "Google", "Chrome", "User Data")
	sep := string(filepath.Separator)
	ps := []proc{
		{pid: 1001, ppid: 10, created: 100, args: browserArgs(profile)},
		{pid: 1002, ppid: 1001, created: 101, args: []string{"chrome.exe", "--type=renderer", "--user-data-dir=" + profile}},
		{pid: 1005, ppid: 1002, created: 102, args: []string{"chrome.exe", "--type=utility", "--user-data-dir=" + profile}},
		{pid: 1003, ppid: 10, created: 100, args: browserArgs(other)},
		{pid: 1004, ppid: 10, created: 100, args: browserArgs(pool)},
		// The owner's own Chrome, by name the same program.
		{pid: 2001, ppid: 10, created: 100, args: browserArgs(owner)},
		{pid: 2002, ppid: 10, created: 100, args: []string{"chrome.exe"}},
		// A Chrome the owner opened by hand on the profile folder, to sign in, and its renderer.
		{pid: 2010, ppid: 10, created: 100, args: []string{"chrome.exe", "--user-data-dir=" + profile}},
		{pid: 2011, ppid: 2010, created: 101, args: []string{"chrome.exe", "--type=renderer", "--user-data-dir=" + profile}},
		{pid: 2012, ppid: 9999, created: 101, args: []string{"chrome.exe", "--type=renderer", "--user-data-dir=" + profile}},
		{pid: 2013, ppid: 1001, created: 50, args: []string{"chrome.exe", "--type=renderer", "--user-data-dir=" + profile}},
		{pid: 2014, ppid: 1003, created: 101, args: []string{"chrome.exe", "--type=renderer", "--user-data-dir=" + profile}},
		{pid: 2003, ppid: 10, created: 100, args: browserArgs(data)},
		{pid: 2004, ppid: 10, created: 100, args: browserArgs(data + "-other" + sep + "p_1")},
		{pid: 2005, ppid: 10, created: 100, args: browserArgs(filepath.Join(data, "profiles") + sep + ".." + sep + ".." + sep + "elsewhere")},
		{pid: 2006, ppid: 10, created: 100, args: browserArgs("data/profiles/p_1")},
		{pid: 2007, ppid: 10, created: 100, args: browserArgs(profile, "--user-data-dir="+owner)},
		{pid: 2015, ppid: 10, created: 100, args: browserArgs(profile, "-user-data-dir="+owner)},
		{pid: 2016, ppid: 10, created: 100, args: browserArgs(profile, "--USER-DATA-DIR="+owner)},
		{pid: 2017, ppid: 10, created: 100, args: browserArgs(profile, "--", "--user-data-dir="+profile)},
		{pid: 2018, ppid: 10, created: 100, args: append([]string{"chrome.exe", "--user-data-dir=" + profile, "--"}, pipeArgs()...)},
		{pid: 2008, ppid: 10, created: 100, args: append([]string{"backup.exe", "--source=" + profile}, pipeArgs()...)},
		{pid: os.Getpid(), ppid: 10, created: 100, args: browserArgs(profile)},
	}
	if runtime.GOOS == "windows" {
		ps = append(ps,
			proc{pid: 2019, ppid: 10, created: 100, args: browserArgs(profile, "/user-data-dir="+owner)},
			proc{pid: 2020, ppid: 10, created: 100, args: []string{"chrome.exe", "--user-data-dir=" + profile, "--remote-debugging-pipe"}},
		)
	}

	// Elsewhere a switch's name is matched in its case: 2016's --USER-DATA-DIR is no switch there, so that
	// browser runs on the profile, with the pipe, and is a holder like 1001.
	holders, inData := []int{1001, 1002, 1005}, []int{1001, 1002, 1005, 1003, 1004}
	if runtime.GOOS != "windows" {
		holders, inData = append(holders, 2016), append(inData, 2016)
	}
	if got := pidsOf(match(ps, data, profile)); !slices.Equal(got, holders) {
		t.Errorf("holders of the profile: %v, want %v", got, holders)
	}
	if got := pidsOf(match(ps, data, "")); !slices.Equal(got, inData) {
		t.Errorf("holders inside the data folder: %v, want %v", got, inData)
	}
	want := []int{1001, 1002, 1005, 2010, 2011, 2012, 2013, 2014}
	if runtime.GOOS != "windows" {
		want = append(want, 2016) // the switch's name in another case is no switch there
	}
	want = append(want, 2018)
	if runtime.GOOS == "windows" {
		want = append(want, 2020)
	}
	if got := pidsOf(naming(ps, data, profile)); !slices.Equal(got, want) {
		t.Errorf("what names the profile: %v, want %v", got, want)
	}
	for _, h := range match(ps, data, "") {
		if !inside(h.UserDataDir, data) {
			t.Errorf("a holder outside the data folder: %+v", h)
		}
	}
	if runtime.GOOS == "windows" {
		// Windows paths ignore case.
		up := []proc{{pid: 3001, created: 1, args: browserArgs(strings.ToUpper(profile))}}
		if got := pidsOf(match(up, data, profile)); !slices.Equal(got, []int{3001}) {
			t.Errorf("the same folder in other case: %v", got)
		}
	}
}

// EndHolders refuses a profile folder outside the data folder before it looks at any process.
func TestEndHoldersRefusesAFolderOutside(t *testing.T) {
	root := t.TempDir()
	data := filepath.Join(root, "data")
	for _, dir := range []string{root, data, filepath.Join(root, "Google", "Chrome", "User Data")} {
		if n, err := EndHolders(data, dir); err == nil || n != 0 {
			t.Errorf("EndHolders(%q): %d, %v", dir, n, err)
		}
	}
}

func TestHoldersOfAFreshFolder(t *testing.T) {
	hs, err := Holders(t.TempDir())
	if err != nil && err != errNoProcesses {
		t.Fatal(err)
	}
	if len(hs) != 0 {
		t.Errorf("holders of a fresh folder: %+v", hs)
	}
}

const envSleep = "DURABLEBROWSERS_TEST_SLEEP"

func TestHelperSleep(t *testing.T) {
	if os.Getenv(envSleep) == "" {
		t.Skip("only the process of TestEndChecksAgain")
	}
	time.Sleep(time.Minute)
	os.Exit(0)
}

func TestEndChecksAgain(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperSleep$", "durable-end-marker")
	cmd.Env = append(os.Environ(), envSleep+"=1")
	hide(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	defer func() { _ = cmd.Process.Kill(); <-exited }()
	pid := cmd.Process.Pid
	var me proc
	for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline) && me.pid == 0; time.Sleep(20 * time.Millisecond) {
		ps, err := processes()
		if err == errNoProcesses {
			t.Skip("command lines are not read here")
		}
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p.pid == pid {
				me = p
			}
		}
	}
	if me.pid == 0 {
		t.Fatal("the process is not listed")
	}
	marked := func(args []string) bool { return slices.Contains(args, "durable-end-marker") }
	if !marked(me.args) {
		t.Fatalf("its command line: %q", me.args)
	}
	alive := func() bool {
		select {
		case <-exited:
			return false
		case <-time.After(300 * time.Millisecond):
			return true
		}
	}
	if err := end(pid, me.created+1, marked); err != errGone || !alive() {
		t.Errorf("end with another start time: %v", err)
	}
	if err := end(pid, me.created, func([]string) bool { return false }); err != errGone || !alive() {
		t.Errorf("end with a command line that no longer matches: %v", err)
	}
	if err := end(pid, me.created, marked); err != nil {
		t.Fatalf("end: %v", err)
	}
	select {
	case <-exited:
	case <-time.After(5 * time.Second):
		t.Error("the process did not end")
	}
}

func TestLogTailKeepsNoSecret(t *testing.T) {
	tl := logTail{pid: 4242}
	in := strings.Join([]string{
		`[4242:7:1206/101112.131415:ERROR:gpu_init.cc(123)] Passthrough is not supported`,
		`[4242:7:1206/101112.131416:ERROR:CONSOLE(1)] "token dbk_secret1", source: https://a.test/app.js (1)`,
		`[4242:7:1206/101112.131416:ERROR:CONSOLE:12] "first line`,
		`secret2 on the second line`,
		`[1:2:1206/101112.131415:ERROR:x.cc(1)] secret3 forged`,
		`Uncaught Error: secret4 page text`,
		`[4242:7:1206/101112.131417:ERROR:navigation.cc(9)] failed https://user:secret5@shop.test/login?session=secret6#secret7`,
		`[4242:7:1206/101112.131418:WARNING:x.cc(1)] password=secret8 apiKey: secret9`,
		`[4242:7:1206/101112.131419:ERROR:loader.cc:44] could not load data:text/html,secret10 or javascript:secret11`,
		`[4242:7:1206/101112.131420:ERROR:dns.cc(2)] no answer from secret12.example.com at 10.1.2.3`,
		`[4242:7:1206/101112.131421:INFO:x.cc(1)] secret13 at info`,
		`DevTools listening on ws://127.0.0.1:9222/devtools/browser/0b5c-secret14`,
		`[4242:7:1206/101112.131422:WARNING:y.cc(3)] the daemon at http://127.0.0.1:4331/secret15 ` + strings.Repeat("x", 1000),
	}, "\n")
	var also strings.Builder
	tl.read(strings.NewReader(in), &also)
	got := tl.String()
	for _, s := range []string{"secret", "shop.test", "example.com", "10.1.2.3", "CONSOLE"} {
		if strings.Contains(got, s) {
			t.Errorf("the tail keeps %q:\n%s", s, got)
		}
	}
	for _, s := range []string{"Passthrough is not supported", "failed https://…", "data:…", "javascript:…", "http://127.0.0.1:4331/…"} {
		if !strings.Contains(got, s) {
			t.Errorf("the tail lost %q:\n%s", s, got)
		}
	}
	lines := strings.Split(got, "\n")
	if len(lines) != 6 || len(lines[5]) > tailLine+len("…") {
		t.Errorf("the tail's lines: %d, the long one %d bytes:\n%s", len(lines), len(lines[len(lines)-1]), got)
	}
	if !strings.Contains(also.String(), "secret1") {
		t.Error("Stderr did not get the whole log")
	}

	for i := range 40 {
		tl.add("[4242:7:1206/101112.131415:ERROR:z.cc(1)] line " + strings.Repeat("y", i))
	}
	if lines := strings.Split(tl.String(), "\n"); len(lines) != tailLines {
		t.Errorf("%d lines kept", len(lines))
	}
}

func TestHolderType(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{browserArgs("x"), "browser"},
		{[]string{"chrome.exe", "--type=renderer", "--user-data-dir=x"}, "renderer"},
		{[]string{"chrome.exe", "--type=gpu-process"}, "gpu-process"},
		{[]string{"chrome.exe", "--type=utility", "--utility-sub-type=network.mojom.NetworkService", "--lang=en"}, "utility/network.mojom.NetworkService"},
		{[]string{"chrome.exe", "--", "--type=renderer"}, "browser"},
	} {
		if got := kind(c.args); got != c.want {
			t.Errorf("%v: %q, want %q", c.args, got, c.want)
		}
	}
	data := t.TempDir()
	pool := filepath.Join(data, "pool", "abc")
	hs := match([]proc{
		{pid: 1, ppid: 10, created: 100, args: browserArgs(pool)},
		{pid: 2, ppid: 1, created: 101, args: []string{"chrome.exe", "--type=renderer", "--user-data-dir=" + pool}},
	}, data, "")
	if len(hs) != 2 || hs[0].Type != "browser" || hs[1].Type != "renderer" {
		t.Errorf("matched %+v", hs)
	}
}
