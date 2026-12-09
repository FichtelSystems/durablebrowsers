package main

import (
	"bytes"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/chrome"
)

func browsersCmd(args []string, out *bytes.Buffer) error { return browsersCommand(args, out) }

func TestBrowsersCommands(t *testing.T) {
	if chrome.Platform() == "" {
		t.Skip("Chrome for Testing has no build for this system")
	}
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, browsersCmd)
	if err != nil || !strings.HasPrefix(out, "BROWSER") || !strings.Contains(out, "Chrome (installed)") || strings.Contains(out, "Chrome for Testing") {
		t.Fatalf("ls of a data folder without builds: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, browsersCmd, "install", "131"); err != nil || !strings.HasPrefix(out, "Chrome for Testing 131.0.6778.85 installed: ") ||
		!strings.Contains(out, "browsers pin PROFILE 131.0.6778.85") {
		t.Fatalf("install: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, browsersCmd, "install", "131.0.6778.85"); err != nil || !strings.Contains(out, "was installed already") {
		t.Errorf("install again: %v\n%s", err, out)
	}
	if _, err = cliRun(t, d, browsersCmd, "install", "newest"); err == nil || !strings.Contains(err.Error(), "milestone") {
		t.Errorf("install of no version: %v", err)
	}

	d.open(t, "shop")
	if out, err = cliRun(t, d, browsersCmd, "pin", "shop", "130.0.6723.116"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("a pin on a build that is not installed: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, browsersCmd, "pin", "shop", "131.0.6778.85"); err != nil || !strings.HasPrefix(out, "profile shop runs on Chrome for Testing 131.0.6778.85\n") ||
		!strings.Contains(out, "from its next call") {
		t.Fatalf("pin: %v\n%s", err, out)
	}
	if _, err = cliRun(t, d, browsersCmd, "pin", "nobody", "131.0.6778.85"); err == nil || !strings.Contains(err.Error(), `no profile "nobody"`) {
		t.Errorf("a pin of no profile: %v", err)
	}
	if out, err = cliRun(t, d, browsersCmd, "ls"); err != nil || !strings.Contains(out, "131.0.6778.85") || !strings.Contains(out, "default/shop") {
		t.Errorf("ls with a pin: %v\n%s", err, out)
	}
	var list browserList
	out, err = cliRun(t, d, browsersCmd, "ls", "--json")
	asJSON(t, out, &list)
	if err != nil || len(list.Builds) != 1 || len(list.Builds[0].Profiles) != 1 || list.Builds[0].Profiles[0].Name != "shop" {
		t.Errorf("ls --json: %v %+v", err, list)
	}
	if _, err = cliRun(t, d, browsersCmd, "rm", "131.0.6778.85"); err == nil || !strings.Contains(err.Error(), `profile "shop" of workspace default`) {
		t.Errorf("rm of a pinned build: %v", err)
	}
	if out, err = cliRun(t, d, browsersCmd, "pin", "shop", "installed"); err != nil || !strings.HasPrefix(out, "profile shop runs on the installed Chrome") {
		t.Fatalf("unpin: %v\n%s", err, out)
	}
	if out, err = cliRun(t, d, browsersCmd, "rm", "131.0.6778.85"); err != nil || strings.TrimSpace(out) != "Chrome for Testing 131.0.6778.85 removed" {
		t.Errorf("rm: %v %q", err, out)
	}
	for _, bad := range [][]string{{"rm"}, {"pin", "shop"}, {"install", "a", "b"}, {"upgrade"}} {
		if _, err := cliRun(t, d, browsersCmd, bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("browsers %v: %v", bad, err)
		}
	}
}

func TestMegabytes(t *testing.T) {
	for n, want := range map[int64]string{0: "-", 1: "0 MB", 1 << 20: "1 MB", 471971656: "450 MB"} {
		if got := megabytes(n); got != want {
			t.Errorf("megabytes(%d) = %q, want %q", n, got, want)
		}
	}
}
