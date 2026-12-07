package winapp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type fakeReg struct{ v map[string]string } // "key|name" -> value

func (r *fakeReg) String(k, n string) (string, bool, error) { s, ok := r.v[k+"|"+n]; return s, ok, nil }
func (r *fakeReg) SetString(k, n, s string, _ bool) error   { r.v[k+"|"+n] = s; return nil }
func (r *fakeReg) DeleteValue(k, n string) error            { delete(r.v, k+"|"+n); return nil }
func (r *fakeReg) DeleteKey(k string) error {
	for key := range r.v {
		if strings.HasPrefix(key, k+"|") {
			delete(r.v, key)
		}
	}
	return nil
}

type fakeLinks struct{ made [][4]string }

func (l *fakeLinks) Create(file, target, args, desc string) error {
	l.made = append(l.made, [4]string{file, target, args, desc})
	return os.WriteFile(file, []byte("lnk"), 0o644)
}

func setup(t *testing.T) (*Installer, *fakeReg, *fakeLinks, string) {
	t.Helper()
	root := t.TempDir()
	src := filepath.Join(root, "src.exe")
	if err := os.WriteFile(src, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg := &fakeReg{v: map[string]string{EnvKey + "|Path": `C:\Windows;C:\Tools`}}
	links := &fakeLinks{}
	in := &Installer{
		Dir: filepath.Join(root, "app"), StartMenuDir: filepath.Join(root, "menu"),
		Reg: reg, Links: links, Version: "1.2.3",
	}
	return in, reg, links, src
}

func TestInstallWritesEverything(t *testing.T) {
	in, reg, links, src := setup(t)
	in.Daemon = []string{"--data", `C:\my data`, "--port", "4331"}
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(in.Exe()); string(b) != "binary" {
		t.Fatalf("binary not copied: %q", b)
	}
	if p := reg.v[EnvKey+"|Path"]; p != `C:\Windows;C:\Tools;`+in.Dir {
		t.Fatalf("path: %q", p)
	}
	run := reg.v[RunKey+"|"+RunValue]
	if want := `"` + in.Exe() + `" tray --data "C:\my data" --port 4331`; run != want {
		t.Fatalf("run entry %q, want %q", run, want)
	}
	if reg.v[UninstallKey+"|DisplayVersion"] != "1.2.3" || reg.v[UninstallKey+"|UninstallString"] == "" {
		t.Fatalf("uninstall entry: %v", reg.v)
	}
	if len(links.made) != 1 || links.made[0][1] != in.Exe() || links.made[0][2] != `open --data "C:\my data" --port 4331` {
		t.Fatalf("shortcut: %v", links.made)
	}
}

func TestInstallWithTheLauncher(t *testing.T) {
	in, reg, links, src := setup(t)
	if err := os.WriteFile(filepath.Join(filepath.Dir(src), LauncherName), []byte("launcher"), 0o755); err != nil {
		t.Fatal(err)
	}
	in.Daemon = []string{"--data", `C:\my data`}
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(in.Launcher()); string(b) != "launcher" {
		t.Fatalf("launcher not copied: %q", b)
	}
	if run, want := reg.v[RunKey+"|"+RunValue], `"`+in.Launcher()+`" tray --data "C:\my data"`; run != want {
		t.Fatalf("run entry %q, want %q", run, want)
	}
	if len(links.made) != 1 || links.made[0][1] != in.Launcher() || links.made[0][2] != `window --with-tray --data "C:\my data"` {
		t.Fatalf("shortcut: %v", links.made)
	}
	if reg.v[UninstallKey+"|DisplayIcon"] != in.Exe() || reg.v[UninstallKey+"|UninstallString"] != `"`+in.Exe()+`" uninstall` {
		t.Fatalf("installed apps: %v", reg.v)
	}
	if err := in.Install(in.Exe()); err != nil {
		t.Fatal(err)
	}
	if links.made[1][1] != in.Launcher() {
		t.Fatalf("the second install forgot the launcher: %v", links.made[1])
	}
	if left, err := in.Uninstall(""); err != nil || len(left) != 0 {
		t.Fatalf("uninstall: %v %v", left, err)
	}
	if _, err := os.Stat(in.Launcher()); !os.IsNotExist(err) {
		t.Fatal("uninstall left the launcher")
	}
}

func TestPlaceLauncher(t *testing.T) {
	root := t.TempDir()
	app, dl := filepath.Join(root, "app"), filepath.Join(root, "download")
	for _, d := range []string{app, dl} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	exe, src := filepath.Join(app, ExeName), filepath.Join(dl, ExeName)
	if placed, err := PlaceLauncher(exe, src); placed || err != nil {
		t.Fatalf("no launcher beside the new binary: placed %v, %v", placed, err)
	}
	for n, body := range []string{"old", "new"} {
		dir := app
		if n == 1 {
			dir = dl
		}
		if err := os.WriteFile(filepath.Join(dir, LauncherName), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if placed, err := PlaceLauncher(exe, src); !placed || err != nil {
		t.Fatalf("placed %v, %v", placed, err)
	}
	if b, _ := os.ReadFile(filepath.Join(app, LauncherName)); string(b) != "new" {
		t.Fatalf("launcher: %q", b)
	}
	if entries, _ := os.ReadDir(app); len(entries) != 1 {
		t.Fatalf("leftovers: %v", entries)
	}
}

func TestInstallTwiceIsAnUpdate(t *testing.T) {
	in, reg, _, src := setup(t)
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("newer"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(in.Exe()); string(b) != "newer" {
		t.Fatalf("binary: %q", b)
	}
	if n := strings.Count(reg.v[EnvKey+"|Path"], in.Dir); n != 1 {
		t.Fatalf("dir on PATH %d times: %q", n, reg.v[EnvKey+"|Path"])
	}
	entries, _ := os.ReadDir(in.Dir)
	if len(entries) != 1 {
		t.Fatalf("leftovers in the install folder: %v", entries)
	}
}

func TestUninstallLeavesNothingBehindAndKeepsData(t *testing.T) {
	in, reg, _, src := setup(t)
	before := map[string]string{}
	for k, v := range reg.v {
		before[k] = v
	}
	data := filepath.Join(filepath.Dir(src), "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	left, err := in.Uninstall("")
	if err != nil || len(left) != 0 {
		t.Fatalf("uninstall: %v %v", left, err)
	}
	if len(reg.v) != len(before) || reg.v[EnvKey+"|Path"] != before[EnvKey+"|Path"] {
		t.Fatalf("registry not restored: %v", reg.v)
	}
	for _, p := range []string{in.Dir, filepath.Join(in.StartMenuDir, ShortcutName)} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("%s is still there", p)
		}
	}
	if _, err := os.Stat(data); err != nil {
		t.Fatal("the data folder must stay")
	}
}

func TestUninstallRemovesDataWhenAsked(t *testing.T) {
	in, _, _, src := setup(t)
	data := filepath.Join(filepath.Dir(src), "data")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := in.Install(src); err != nil {
		t.Fatal(err)
	}
	if _, err := in.Uninstall(data); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatal("the data folder should be gone")
	}
}

func TestUninstallWithoutInstallIsQuiet(t *testing.T) {
	in, _, _, _ := setup(t)
	if left, err := in.Uninstall(""); err != nil || len(left) != 0 {
		t.Fatalf("%v %v", left, err)
	}
}

func TestPathEdits(t *testing.T) {
	if p, ch := PathWith(`A;B\`, `b`); ch || p != `A;B\` {
		t.Fatalf("%q %v", p, ch)
	}
	if p, ch := PathWith(``, `X`); !ch || p != `X` {
		t.Fatalf("%q %v", p, ch)
	}
	if p, ch := PathWith(`A;`, `X`); !ch || p != `A;X` {
		t.Fatalf("%q %v", p, ch)
	}
	if p, ch := PathWithout(`A;X\;B`, `x`); !ch || p != `A;B` {
		t.Fatalf("%q %v", p, ch)
	}
}
