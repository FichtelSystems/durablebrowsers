package userunit

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const golden = `[Unit]
Description=durablebrowsers: browsers for your agents
Documentation=https://github.com/FichtelSystems/durablebrowsers
# A daemon that cannot start (its port or data folder is taken) is tried five times in two
# minutes, then left alone, not restarted for ever.
StartLimitIntervalSec=120
StartLimitBurst=5

[Service]
Type=exec
ExecStart=/home/u/.local/bin/durablebrowsers serve --data "/home/u/my data" --port 4331
# The arguments of serve above, as install reads them back to keep them when it runs again.
# durablebrowsers-args: ["--data","/home/u/my data","--port","4331"]
# mixed: SIGTERM goes to the daemon alone, which closes its browsers itself (Browser.close is what
# writes a profile's cookies) and exits; systemd kills what is left only after that. The default
# (control-group) would send SIGTERM to every Chrome at once.
KillMode=mixed
TimeoutStopSec=60
Restart=on-failure
RestartSec=5

[Install]
WantedBy=default.target
`

func TestUnitGolden(t *testing.T) {
	got, err := Unit("/home/u/.local/bin/durablebrowsers", []string{"--data", "/home/u/my data", "--port", "4331"})
	if err != nil {
		t.Fatal(err)
	}
	if got != golden {
		t.Errorf("unit:\n%s", got)
	}
}

func TestQuote(t *testing.T) {
	for in, want := range map[string]string{
		"plain":      "plain",
		"/a/b-c_d.e": "/a/b-c_d.e",
		"a b":        `"a b"`,
		`a"b`:        `"a\"b"`,
		`a\b`:        `"a\\b"`,
		"":           `""`,
		"100%":       "100%%",
		"$HOME":      "$$HOME",
		"a b%$":      `"a b%%$$"`,
		"it's":       `"it's"`,
		"a;b":        `"a;b"`,
	} {
		got, err := Quote(in)
		if err != nil || got != want {
			t.Errorf("Quote(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"a\nb", "a\rb", "a\x00b"} {
		if _, err := Quote(bad); err == nil {
			t.Errorf("Quote(%q) did not fail", bad)
		}
	}
	if got, err := quoteWord("/o$t/100%/x", true); err != nil || got != "/o$t/100%%/x" {
		t.Errorf("exe word: %q, %v", got, err)
	}
	if _, err := Unit("/x", []string{"a\nExecStop=evil"}); err == nil {
		t.Error("a newline went into the unit")
	}
}

type fake struct {
	calls   []string
	failOn  string
	outputs map[string]string
}

func (f *fake) Run(args ...string) (string, error) {
	c := strings.Join(args, " ")
	f.calls = append(f.calls, c)
	if f.failOn != "" && strings.HasPrefix(c, f.failOn) {
		return "boom", errors.New("exit status 1")
	}
	return f.outputs[c], nil
}

func setup(t *testing.T, f *fake) (*Installer, string) {
	t.Helper()
	d := t.TempDir()
	src := filepath.Join(d, "src")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &Installer{BinDir: filepath.Join(d, "bin"), UnitDir: filepath.Join(d, "units"), Systemctl: f}, src
}

func TestInstall(t *testing.T) {
	f := &fake{}
	in, src := setup(t, f)
	in.Daemon = []string{"--port", "4331"}
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(f.calls, "|"); got != "show-environment|daemon-reload|enable durablebrowsers.service" {
		t.Errorf("calls: %s", got)
	}
	if b, _ := os.ReadFile(in.Exe()); string(b) != "binary" {
		t.Errorf("binary: %q", b)
	}
	u, _ := os.ReadFile(in.UnitPath())
	q, _ := quoteWord(in.Exe(), true)
	if !strings.Contains(string(u), "ExecStart="+q+" serve --port 4331\n") {
		t.Errorf("unit: %s", u)
	}
	if err := in.Install(in.Exe()); err != nil { // the same file: no copy, still fine
		t.Fatal(err)
	}
	entries, _ := os.ReadDir(in.BinDir)
	if len(entries) != 1 {
		t.Errorf("leftovers in the bin folder: %v", entries)
	}
}

func TestInstallWritesNothingWithoutSystemd(t *testing.T) {
	f := &fake{failOn: "show-environment"}
	in, src := setup(t, f)
	err := in.Install(src)
	if !errors.Is(err, ErrNoSystemd) {
		t.Fatalf("err: %v", err)
	}
	if len(f.calls) != 1 {
		t.Errorf("calls: %v", f.calls)
	}
	for _, p := range []string{in.BinDir, in.UnitDir} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s was made", p)
		}
	}
}

func TestUninstall(t *testing.T) {
	f := &fake{}
	in, src := setup(t, f)
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	f.calls = nil
	unit, errs := in.Uninstall()
	if !unit || len(errs) != 0 {
		t.Fatalf("unit %v errs %v", unit, errs)
	}
	if got := strings.Join(f.calls, "|"); got != "disable --now durablebrowsers.service|daemon-reload" {
		t.Errorf("calls: %s", got)
	}
	for _, p := range []string{in.Exe(), in.UnitPath()} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
	// Without a unit: no systemctl call, no failure.
	f.calls = nil
	unit, errs = in.Uninstall()
	if unit || len(errs) != 0 || len(f.calls) != 0 {
		t.Errorf("second: %v %v %v", unit, errs, f.calls)
	}
}

func TestUninstallContinuesAfterAFailure(t *testing.T) {
	f := &fake{}
	in, src := setup(t, f)
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	f.failOn = "disable"
	_, errs := in.Uninstall()
	if len(errs) != 1 {
		t.Fatalf("errs: %v", errs)
	}
	for _, p := range []string{in.Exe(), in.UnitPath()} {
		if _, err := os.Stat(p); err == nil {
			t.Errorf("%s is still there", p)
		}
	}
}

func TestActive(t *testing.T) {
	f := &fake{outputs: map[string]string{"is-active durablebrowsers.service": "active"}}
	in, _ := setup(t, f)
	if !in.Active() {
		t.Error("not active")
	}
	f.outputs = nil
	if in.Active() {
		t.Error("active")
	}
}

func TestNewDefaults(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	in, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if in.BinDir != filepath.Join(home, ".local", "bin") || in.UnitDir != filepath.Join(home, ".config", "systemd", "user") {
		t.Errorf("%s %s", in.BinDir, in.UnitDir)
	}
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	in, _ = New()
	if in.UnitDir != filepath.Join(xdg, "systemd", "user") {
		t.Errorf("%s", in.UnitDir)
	}
}

func TestUnitDollarInExePathStaysLiteral(t *testing.T) {
	got, err := Unit("/home/u/$d/100%/durablebrowsers", []string{"--data", "/x/$y"})
	if err != nil {
		t.Fatal(err)
	}
	if want := "ExecStart=/home/u/$d/100%%/durablebrowsers serve --data /x/$$y\n"; !strings.Contains(got, want) {
		t.Errorf("unit:\n%s", got)
	}
}

func TestReadArgs(t *testing.T) {
	d := t.TempDir()
	write := func(text string) string {
		p := filepath.Join(d, "u.service")
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	want := []string{"--data", "/h/a b", "--listen", "100.64.0.5:4331"}
	u, _ := Unit("/x", want)
	got, ok := ReadArgs(write(u))
	if !ok || strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("read back %v, %v", got, ok)
	}
	u, _ = Unit("/x", nil)
	if got, ok := ReadArgs(write(u)); !ok || len(got) != 0 {
		t.Errorf("no arguments: %v, %v", got, ok)
	}
	for _, text := range []string{"[Service]\nExecStart=/x serve\n", ArgsPrefix + "not json\n", ArgsPrefix + "null\n", ArgsPrefix + "[1]\n"} {
		if got, ok := ReadArgs(write(text)); ok {
			t.Errorf("%q read as %v", text, got)
		}
	}
	if _, ok := ReadArgs(filepath.Join(d, "none")); ok {
		t.Error("a missing file read")
	}
}
