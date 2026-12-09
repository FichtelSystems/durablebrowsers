package main

import (
	"bytes"
	"flag"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/winapp"
)

type memReg map[string]string

func (r memReg) String(k, n string) (string, bool, error) { s, ok := r[k+"|"+n]; return s, ok, nil }
func (r memReg) SetString(k, n, s string, _ bool) error   { r[k+"|"+n] = s; return nil }
func (r memReg) DeleteValue(k, n string) error            { delete(r, k+"|"+n); return nil }
func (r memReg) DeleteKey(k string) error {
	for key := range r {
		if strings.HasPrefix(key, k+"|") {
			delete(r, key)
		}
	}
	return nil
}

type fileLinks struct{}

func (fileLinks) Create(file, _, _, _ string) error { return os.WriteFile(file, nil, 0o644) }

func TestInstallUninstallCommandsOnFakes(t *testing.T) {
	root := t.TempDir()
	src := filepath.Join(root, "db.exe")
	if err := os.WriteFile(src, []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg := memReg{}
	in := &winapp.Installer{Dir: filepath.Join(root, "app"), StartMenuDir: filepath.Join(root, "menu"), Reg: reg, Links: fileLinks{}}
	var out bytes.Buffer
	if err := runInstall(in, src, &out, nil); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "started at logon") {
		t.Fatal(out.String())
	}
	out.Reset()
	if err := runUninstall(in, "", &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "data folder is kept") || len(reg) != 0 {
		t.Fatalf("%s %v", out.String(), reg)
	}
	if _, err := os.Stat(in.Dir); !os.IsNotExist(err) {
		t.Fatal("install folder left")
	}
}

func TestDaemonArgsRepeatOnlyWhatWasGiven(t *testing.T) {
	parse := func(args ...string) []string {
		fs := flag.NewFlagSet("x", flag.ContinueOnError)
		var c common
		c.add(fs)
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return daemonArgs(fs, c)
	}
	if a := parse(); len(a) != 0 {
		t.Fatalf("defaults must not be written: %v", a)
	}
	a := parse("--port", "4331")
	if len(a) != 2 || a[0] != "--port" || a[1] != "4331" {
		t.Fatalf("%v", a)
	}
}

// On Linux the unit runs serve: install repeats serve's address beyond loopback and its certificate, the files
// as absolute paths, and refuses at once what serve would refuse at every start.
func TestDaemonArgsCarryTheListener(t *testing.T) {
	parse := func(args ...string) (*flag.FlagSet, common) {
		fs := flag.NewFlagSet("x", flag.ContinueOnError)
		var c common
		c.add(fs)
		fs.String("listen", "", "")
		fs.String("tls-cert", "", "")
		fs.String("tls-key", "", "")
		if err := fs.Parse(args); err != nil {
			t.Fatal(err)
		}
		return fs, c
	}
	fs, c := parse("--listen", "100.64.0.5:4331", "--tls-cert", "c.pem", "--tls-key", "k.pem")
	if err := checkRemoteFlags(fs); err != nil {
		t.Fatal(err)
	}
	a := daemonArgs(fs, c)
	cert, _ := filepath.Abs("c.pem")
	key, _ := filepath.Abs("k.pem")
	if want := []string{"--listen", "100.64.0.5:4331", "--tls-cert", cert, "--tls-key", key}; !slices.Equal(a, want) {
		t.Errorf("%v, want %v", a, want)
	}
	for _, bad := range [][]string{{"--listen", "100.64.0.5:4331", "--tls-cert=", "--tls-key="}, {"--listen="}, {"--listen", "100.64.0.5:4331", "--tls-cert", "c.pem", "--tls-key="},
		{"--listen", "0.0.0.0:4331"}, {"--listen", "127.0.0.1:4331"}, {"--tls-cert", "c.pem", "--tls-key", "k.pem"},
		{"--listen", "100.64.0.5:4331", "--tls-cert", "c.pem"}} {
		if fs, _ := parse(bad...); checkRemoteFlags(fs) == nil {
			t.Errorf("%v was taken", bad)
		}
	}
}

func TestDaemonArgsNeverWriteAnEmptyValue(t *testing.T) {
	fs := flag.NewFlagSet("x", flag.ContinueOnError)
	var c common
	c.add(fs)
	fs.String("listen", "", "")
	fs.String("tls-cert", "", "")
	fs.String("tls-key", "", "")
	if err := fs.Parse([]string{"--listen=", "--tls-cert=", "--tls-key="}); err != nil {
		t.Fatal(err)
	}
	if a := daemonArgs(fs, c); len(a) != 0 {
		t.Errorf("%v", a)
	}
}

func older(t *testing.T) (in *winapp.Installer, reg memReg, src string) {
	t.Helper()
	root := t.TempDir()
	reg = memReg{}
	in = &winapp.Installer{Dir: filepath.Join(root, "app"), StartMenuDir: filepath.Join(root, "menu"), Reg: reg, Links: fileLinks{}, Version: "1.0.0"}
	if err := os.MkdirAll(in.Dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(in.Exe(), []byte("1.0.0"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := in.Register(); err != nil {
		t.Fatal(err)
	}
	src = filepath.Join(root, "new", winapp.ExeName)
	if err := os.MkdirAll(filepath.Dir(src), 0o755); err != nil {
		t.Fatal(err)
	}
	for p, b := range map[string]string{src: "2.0.0", filepath.Join(filepath.Dir(src), winapp.LauncherName): "launcher"} {
		if err := os.WriteFile(p, []byte(b), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return in, reg, src
}

func TestInstallUpgradesAnOlderInstallThatRuns(t *testing.T) {
	in, reg, src := older(t)
	if run := reg[winapp.RunKey+"|"+winapp.RunValue]; !strings.Contains(run, winapp.ExeName) {
		t.Fatalf("1.0.0's logon entry runs %q", run)
	}
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "answers"})
	var out bytes.Buffer
	up := func(exe, s string) error { return f.updater(exe, &out).run(s) }
	if err := runInstall(in, src, &out, up); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	fileIs(t, in.Exe(), "2.0.0")
	fileIs(t, in.Launcher(), "launcher")
	if f.stopped != 1 || strings.Join(f.started, ",") != "2.0.0" || f.up == nil || f.up.version != "2.0.0" {
		t.Fatalf("stopped %d, started %v, up %+v", f.stopped, f.started, f.up)
	}
	if run := reg[winapp.RunKey+"|"+winapp.RunValue]; !strings.Contains(run, winapp.LauncherName) {
		t.Fatalf("the logon entry runs %q", run)
	}
}

func TestInstallOverAnOlderInstallRollsBack(t *testing.T) {
	in, reg, src := older(t)
	before := reg[winapp.RunKey+"|"+winapp.RunValue]
	f := newFakeSystem(t, map[string]string{"1.0.0": "answers", "2.0.0": "exits"})
	var out bytes.Buffer
	up := func(exe, s string) error { return f.updater(exe, &out).run(s) }
	err := runInstall(in, src, &out, up)
	if err == nil || !strings.Contains(err.Error(), "was not upgraded") || !strings.Contains(err.Error(), "did not come up") {
		t.Fatalf("err %v", err)
	}
	fileIs(t, in.Exe(), "1.0.0")
	if _, e := os.Stat(in.Launcher()); !os.IsNotExist(e) {
		t.Fatal("the launcher was placed although the upgrade failed")
	}
	if reg[winapp.RunKey+"|"+winapp.RunValue] != before {
		t.Fatal("the entries changed")
	}
	if f.up == nil || f.up.version != "1.0.0" {
		t.Fatalf("the old daemon is not back: %+v", f.up)
	}
}
