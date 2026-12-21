package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

type fakeReg map[string]string

func (r fakeReg) String(k, n string) (string, bool, error) { s, ok := r[k+"|"+n]; return s, ok, nil }
func (r fakeReg) SetString(k, n, s string, _ bool) error   { r[k+"|"+n] = s; return nil }
func (r fakeReg) DeleteValue(k, n string) error            { delete(r, k+"|"+n); return nil }
func (r fakeReg) DeleteKey(string) error                   { return nil }

type fakeLinks struct{ target, args string }

func (l *fakeLinks) Create(file, target, args, _ string) error {
	l.target, l.args = target, args
	return os.WriteFile(file, []byte("lnk"), 0o644)
}

func fakeSystem(t *testing.T) (func() (*winapp.Installer, error), *winapp.Installer, fakeReg, *fakeLinks) {
	root := t.TempDir()
	reg, links := fakeReg{}, &fakeLinks{}
	in := &winapp.Installer{Dir: filepath.Join(root, "app"), StartMenuDir: filepath.Join(root, "menu"), Reg: reg, Links: links}
	return func() (*winapp.Installer, error) { return in, nil }, in, reg, links
}

func payloadFS() fstest.MapFS {
	return fstest.MapFS{
		"payload/" + winapp.ExeName:      {Data: []byte("binary")},
		"payload/" + winapp.LauncherName: {Data: []byte("launcher")},
	}
}

func TestSetupInstallsAndOpensTheWindow(t *testing.T) {
	system, in, reg, links := fakeSystem(t)
	var started []string
	start := func(exe string, args ...string) error {
		started = append([]string{exe}, args...)
		return nil
	}
	if err := setup(payloadFS(), system, noUpgrade, start); err != nil {
		t.Fatal(err)
	}
	for file, want := range map[string]string{in.Exe(): "binary", in.Launcher(): "launcher"} {
		if b, _ := os.ReadFile(file); string(b) != want {
			t.Fatalf("%s: %q", file, b)
		}
	}
	if links.target != in.Launcher() || links.args != "window --with-tray" {
		t.Fatalf("shortcut: %+v", links)
	}
	if run := reg[winapp.RunKey+"|"+winapp.RunValue]; run != `"`+in.Launcher()+`" tray` {
		t.Fatalf("logon entry: %q", run)
	}
	if reg[winapp.UninstallKey+"|DisplayVersion"] != Version {
		t.Fatalf("installed apps: %v", reg)
	}
	if strings.Join(started, " ") != in.Launcher()+" window --with-tray" {
		t.Fatalf("started %q", started)
	}
}

func TestSetupWithoutItsPayload(t *testing.T) {
	system, in, _, _ := fakeSystem(t)
	err := setup(fstest.MapFS{"payload/README.md": {Data: []byte("x")}}, system, noUpgrade, func(string, ...string) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "built without") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(in.Dir); !os.IsNotExist(err) {
		t.Fatal("a setup without its payload installed something")
	}
}

func TestSetupSaysWhenTheAppDoesNotStart(t *testing.T) {
	system, in, _, _ := fakeSystem(t)
	err := setup(payloadFS(), system, noUpgrade, func(string, ...string) error { return errors.New("boom") })
	if err == nil || !strings.Contains(err.Error(), "Start menu") {
		t.Fatalf("err %v", err)
	}
	if _, err := os.Stat(in.Exe()); err != nil {
		t.Fatal("installed anyway: the binary should be there")
	}
}

func noUpgrade(string, string) (string, error) {
	panic("there is no install to upgrade")
}

func olderInstall(t *testing.T, in *winapp.Installer, reg fakeReg) {
	t.Helper()
	if err := os.MkdirAll(in.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Exe(), []byte("1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := in.Register(); err != nil {
		t.Fatal(err)
	}
	if reg[winapp.UninstallKey+"|InstallLocation"] != in.Dir {
		t.Fatal("the install is not recorded")
	}
}

func TestSetupUpgradesAnOlderInstall(t *testing.T) {
	system, in, reg, links := fakeSystem(t)
	olderInstall(t, in, reg)
	var calls []string
	upgrade := func(newExe, installed string) (string, error) {
		calls = append(calls, installed)
		sw, err := winapp.Stage(installed, newExe)
		if err != nil {
			return "", err
		}
		if err := sw.Swap(); err != nil {
			return "", err
		}
		if _, err := winapp.PlaceLauncher(installed, newExe); err != nil {
			return "", err
		}
		sw.Commit(0)
		return "", nil
	}
	var started []string
	start := func(exe string, args ...string) error { started = append([]string{exe}, args...); return nil }
	if err := setup(payloadFS(), system, upgrade, start); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 1 || calls[0] != in.Exe() {
		t.Fatalf("upgrade calls %v", calls)
	}
	for file, want := range map[string]string{in.Exe(): "binary", in.Launcher(): "launcher"} {
		if b, _ := os.ReadFile(file); string(b) != want {
			t.Fatalf("%s: %q", file, b)
		}
	}
	if links.target != in.Launcher() || reg[winapp.RunKey+"|"+winapp.RunValue] != `"`+in.Launcher()+`" tray` {
		t.Fatalf("entries: %+v %v", links, reg)
	}
	if reg[winapp.UninstallKey+"|DisplayVersion"] != Version || strings.Join(started, " ") != in.Launcher()+" window --with-tray" {
		t.Fatalf("version %q, started %q", reg[winapp.UninstallKey+"|DisplayVersion"], started)
	}
}

func TestSetupNamesAFailedUpgrade(t *testing.T) {
	system, in, reg, links := fakeSystem(t)
	olderInstall(t, in, reg)
	before := reg[winapp.RunKey+"|"+winapp.RunValue]
	*links = fakeLinks{}
	upgrade := func(string, string) (string, error) {
		return "the new daemon 1.1.0 did not come up (it ended at its start). Rolled back", errors.New("exit status 1")
	}
	err := setup(payloadFS(), system, upgrade, func(string, ...string) error {
		t.Fatal("the app started after a failed upgrade")
		return nil
	})
	if err == nil {
		t.Fatal("a failed upgrade is no error")
	}
	for _, want := range []string{"NOT upgraded", "did not come up", "What to do", "exit status 1"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the message has no %q:\n%v", want, err)
		}
	}
	if b, _ := os.ReadFile(in.Exe()); string(b) != "1.0.0" || reg[winapp.RunKey+"|"+winapp.RunValue] != before || links.target != "" {
		t.Fatal("the old install changed")
	}
}

func TestSilentSetupInstallsAndOpensNothing(t *testing.T) {
	system, in, _, _ := fakeSystem(t)
	if err := setup(payloadFS(), system, noUpgrade, nil); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(in.Launcher()); string(b) != "launcher" {
		t.Fatalf("launcher: %q", b)
	}
	for _, c := range []struct {
		args []string
		want bool
	}{{nil, false}, {[]string{"/S"}, true}, {[]string{"/s"}, true}, {[]string{"--silent"}, true}, {[]string{"/SILENT"}, false}} {
		if got := silent(c.args); got != c.want {
			t.Errorf("%q: %v", c.args, got)
		}
	}
}
