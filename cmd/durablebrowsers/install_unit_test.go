package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/userunit"
)

type recSystemctl struct {
	calls  []string
	fail   map[string]bool
	active bool
	onRun  func(call string)
}

func (r *recSystemctl) Run(args ...string) (string, error) {
	c := strings.Join(args, " ")
	r.calls = append(r.calls, c)
	if r.onRun != nil {
		r.onRun(c)
	}
	if r.fail[args[0]] {
		return "", errors.New("exit status 1")
	}
	if args[0] == "is-active" {
		if r.active {
			return "active", nil
		}
		return "inactive", errors.New("exit status 3")
	}
	return "", nil
}

func unitFixture(t *testing.T, r *recSystemctl) (*userunit.Installer, string, common) {
	t.Helper()
	d := t.TempDir()
	src := filepath.Join(d, "src")
	if err := os.WriteFile(src, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := &userunit.Installer{BinDir: filepath.Join(d, "bin"), UnitDir: filepath.Join(d, "units"), Systemctl: r}
	return in, src, common{data: filepath.Join(d, "data")}
}

func calls(r *recSystemctl) string { return strings.Join(r.calls, "|") }

const enableCalls = "show-environment|daemon-reload|enable durablebrowsers.service|is-active durablebrowsers.service"

func TestInstallUnitSystemdMissing(t *testing.T) {
	r := &recSystemctl{fail: map[string]bool{"show-environment": true}}
	in, src, c := unitFixture(t, r)
	var out bytes.Buffer
	err := runUnitInstall(in, src, c, &out, unitEnv{answers: func() bool { return false }})
	if err == nil || !strings.Contains(err.Error(), "systemd=true") || !strings.Contains(err.Error(), "serve") {
		t.Fatalf("err: %v", err)
	}
	if calls(r) != "show-environment" {
		t.Errorf("calls: %s", calls(r))
	}
	if _, err := os.Stat(in.BinDir); err == nil {
		t.Error("the bin folder was made")
	}
	if _, err := os.Stat(in.UnitDir); err == nil {
		t.Error("the unit folder was made")
	}
}

func TestInstallUnitFresh(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	up := false
	r.onRun = func(call string) {
		if call == "start durablebrowsers.service" {
			up = true
		}
	}
	var out bytes.Buffer
	env := unitEnv{answers: func() bool { return up }, wait: time.Second, tick: time.Millisecond, path: "/usr/bin"}
	if err := runUnitInstall(in, src, c, &out, env); err != nil {
		t.Fatal(err)
	}
	if calls(r) != enableCalls+"|start durablebrowsers.service" {
		t.Errorf("calls: %s", calls(r))
	}
	s := out.String()
	for _, want := range []string{in.Exe(), in.UnitPath(), "started", "enable-linger", "is not on your PATH"} {
		if !strings.Contains(s, want) {
			t.Errorf("output lacks %q:\n%s", want, s)
		}
	}
}

func TestInstallUnitOnPathSaysNothingOfIt(t *testing.T) {
	r := &recSystemctl{active: true}
	in, src, c := unitFixture(t, r)
	var out bytes.Buffer
	env := unitEnv{answers: func() bool { return true }, wait: time.Second, tick: time.Millisecond, path: "/usr/bin" + string(os.PathListSeparator) + in.BinDir}
	if err := runUnitInstall(in, src, c, &out, env); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "is not on your PATH") {
		t.Errorf("output: %s", out.String())
	}
}

func TestInstallUnitReinstallRestarts(t *testing.T) {
	r := &recSystemctl{active: true}
	in, src, c := unitFixture(t, r)
	var out bytes.Buffer
	env := unitEnv{answers: func() bool { return true }, wait: time.Second, tick: time.Millisecond}
	if err := runUnitInstall(in, src, c, &out, env); err != nil {
		t.Fatal(err)
	}
	if calls(r) != enableCalls+"|restart durablebrowsers.service" {
		t.Errorf("calls: %s", calls(r))
	}
	if !strings.Contains(out.String(), "restarted") {
		t.Errorf("output: %s", out.String())
	}
}

func TestInstallUnitDaemonOutsideTheUnitIsLeftRunning(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	var out bytes.Buffer
	env := unitEnv{answers: func() bool { return true }, wait: time.Second, tick: time.Millisecond}
	if err := runUnitInstall(in, src, c, &out, env); err != nil {
		t.Fatal(err)
	}
	if calls(r) != enableCalls {
		t.Errorf("calls: %s", calls(r))
	}
	if !strings.Contains(out.String(), "durablebrowsers stop && systemctl --user start durablebrowsers") {
		t.Errorf("output: %s", out.String())
	}
}

func TestInstallUnitStartThatDoesNotAnswerFails(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	env := unitEnv{answers: func() bool { return false }, wait: 20 * time.Millisecond, tick: time.Millisecond}
	err := runUnitInstall(in, src, c, &bytes.Buffer{}, env)
	if err == nil || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("err: %v", err)
	}
}

func TestUninstallUnit(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	env := unitEnv{answers: func() bool { return true }}
	if err := runUnitInstall(in, src, c, &bytes.Buffer{}, env); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		t.Fatal(err)
	}
	r.calls = nil
	var out bytes.Buffer
	if err := runUnitUninstall(in, "", &out); err != nil {
		t.Fatal(err)
	}
	if calls(r) != "disable --now durablebrowsers.service|daemon-reload" {
		t.Errorf("calls: %s", calls(r))
	}
	if _, err := os.Stat(c.data); err != nil || !strings.Contains(out.String(), "data folder is kept") || !strings.Contains(out.String(), "sessions with a profile sleep") {
		t.Errorf("data kept: %v\n%s", err, out.String())
	}
	out.Reset()
	if err := runUnitUninstall(in, c.data, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "no unit was installed") {
		t.Errorf("output: %s", out.String())
	}
	if _, err := os.Stat(c.data); err == nil {
		t.Error("--remove-data kept the data folder")
	}
}

func TestUninstallUnitReportsEveryFailure(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	if err := runUnitInstall(in, src, c, &bytes.Buffer{}, unitEnv{answers: func() bool { return true }}); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(c.data, 0o700); err != nil {
		t.Fatal(err)
	}
	r.fail = map[string]bool{"disable": true, "daemon-reload": true}
	var out bytes.Buffer
	err := runUnitUninstall(in, c.data, &out)
	if err == nil || strings.Count(out.String(), "failed:") != 2 {
		t.Fatalf("err %v\n%s", err, out.String())
	}
	if _, err := os.Stat(in.Exe()); err == nil {
		t.Error("the binary stayed")
	}
	if _, err := os.Stat(c.data); err != nil {
		t.Error("the data folder went with a failed stop")
	}
}

func TestOnPath(t *testing.T) {
	sep := string(os.PathListSeparator)
	if !onPath("/a/b", "/x"+sep+"/a/b/") || onPath("/a/b", "/x"+sep) {
		t.Error("onPath")
	}
}

func unitText(t *testing.T, in *userunit.Installer) string {
	t.Helper()
	b, err := os.ReadFile(in.UnitPath())
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInstallUnitReinstallKeepsTheArguments(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	env := unitEnv{answers: func() bool { return true }, wait: time.Second, tick: time.Millisecond, flagsGiven: true}
	in.Daemon = []string{"--data", "/d/a b", "--port", "4400", "--listen", "100.64.0.5:4331", "--tls-cert", "/c.pem", "--tls-key", "/k.pem"}
	first := append([]string(nil), in.Daemon...)
	if err := runUnitInstall(in, src, c, &bytes.Buffer{}, env); err != nil {
		t.Fatal(err)
	}
	before := unitText(t, in)

	in.Daemon = nil
	env.flagsGiven = false
	var out bytes.Buffer
	if err := runUnitInstall(in, src, c, &out, env); err != nil {
		t.Fatal(err)
	}
	if got := unitText(t, in); got != before {
		t.Errorf("unit changed:\n%s\nwas\n%s", got, before)
	}
	if !strings.Contains(out.String(), `kept the unit's arguments: serve --data "/d/a b" --port 4400 --listen 100.64.0.5:4331 --tls-cert /c.pem --tls-key /k.pem; give --data, --port or --listen to set them anew`) {
		t.Errorf("output: %s", out.String())
	}
	if got, _ := userunit.ReadArgs(in.UnitPath()); !slices.Equal(got, first) {
		t.Errorf("args %v", got)
	}

	// one flag given: it is the whole set
	in.Daemon = []string{"--port", "4500"}
	env.flagsGiven = true
	out.Reset()
	if err := runUnitInstall(in, src, c, &out, env); err != nil {
		t.Fatal(err)
	}
	if got, _ := userunit.ReadArgs(in.UnitPath()); !slices.Equal(got, []string{"--port", "4500"}) {
		t.Errorf("args %v", got)
	}
	if strings.Contains(out.String(), "kept") || strings.Contains(out.String(), "could not be read") {
		t.Errorf("output: %s", out.String())
	}
}

func TestInstallUnitWithoutTheArgumentsLineIsRewritten(t *testing.T) {
	for name, old := range map[string]string{
		"none":   "[Service]\nExecStart=/x serve --port 1\n",
		"broken": "[Service]\n" + userunit.ArgsPrefix + "[\"--port\"\n",
	} {
		r := &recSystemctl{}
		in, src, c := unitFixture(t, r)
		if err := os.MkdirAll(in.UnitDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(in.UnitPath(), []byte(old), 0o644); err != nil {
			t.Fatal(err)
		}
		in.Daemon = []string{"--data", "/dd"}
		var out bytes.Buffer
		env := unitEnv{answers: func() bool { return true }, wait: time.Second, tick: time.Millisecond}
		if err := runUnitInstall(in, src, c, &out, env); err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out.String(), "could not be read") || !strings.Contains(out.String(), "serve --data /dd") {
			t.Errorf("%s: output: %s", name, out.String())
		}
		if got, ok := userunit.ReadArgs(in.UnitPath()); !ok || !slices.Equal(got, []string{"--data", "/dd"}) {
			t.Errorf("%s: args %v, %v", name, got, ok)
		}
	}
}

func TestInstallUnitDollarInTheInstallFolder(t *testing.T) {
	r := &recSystemctl{}
	in, src, c := unitFixture(t, r)
	in.BinDir = filepath.Join(filepath.Dir(in.BinDir), "$bin")
	in.Daemon = []string{"--data", "/d/$x"}
	env := unitEnv{answers: func() bool { return true }, wait: time.Second, tick: time.Millisecond, flagsGiven: true}
	if err := runUnitInstall(in, src, c, &bytes.Buffer{}, env); err != nil {
		t.Fatal(err)
	}
	line := ""
	for _, l := range strings.Split(unitText(t, in), "\n") {
		if strings.HasPrefix(l, "ExecStart=") {
			line = l
		}
	}
	// (on Windows the path's backslashes get it quoted; the $ stays single either way)
	if !strings.Contains(line, "$bin") || strings.Contains(line, "$$bin") || !strings.HasSuffix(line, " serve --data /d/$$x") {
		t.Errorf("ExecStart: %s", line)
	}
}
