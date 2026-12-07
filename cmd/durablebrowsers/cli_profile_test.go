package main

import (
	"strings"
	"testing"
)

func TestProfileCommands(t *testing.T) {
	d := startTrayDaemon(t)
	names := func(args ...string) []profile {
		t.Helper()
		out, err := cliRun(t, d, profileCmd, append(args, "--json")...)
		var list []profile
		asJSON(t, out, &list)
		if err != nil {
			t.Fatalf("profile %v: %v", args, err)
		}
		return list
	}
	if out, err := cliRun(t, d, profileCmd, "ls"); err != nil || !strings.HasPrefix(out, "ID") || strings.Count(out, "\n") != 1 {
		t.Fatalf("an empty ls: %v\n%s", err, out)
	}
	if got := names("ls"); len(got) != 0 {
		t.Fatalf("profiles of an empty daemon: %v", got)
	}

	d.open(t, "shop")
	list := names("ls")
	if len(list) != 1 || list[0].Name != "shop" || list[0].HeldBy == nil {
		t.Fatalf("ls --json: %+v", list)
	}
	id := list[0].ID

	out, err := cliRun(t, d, profileCmd, "rename", "shop", "store")
	if err != nil || !strings.Contains(out, "store") || !strings.Contains(out, id) {
		t.Fatalf("rename: %v\n%s", err, out)
	}
	if got := names("ls"); len(got) != 1 || got[0].Name != "store" {
		t.Fatalf("after rename: %+v", got)
	}
	if _, err := cliRun(t, d, profileCmd, "rename", "shop", "x"); err == nil || !strings.Contains(err.Error(), "no profile") {
		t.Errorf("rename of an unknown profile: %v", err)
	}

	if _, err := cliRun(t, d, profileCmd, "rm", "store", "--purge"); err == nil || !strings.Contains(err.Error(), "in the trash") {
		t.Errorf("a purge of a profile that is not in the trash: %v", err)
	}
	if out, err = cliRun(t, d, profileCmd, "rm", "store"); err != nil || strings.TrimSpace(out) != id+" store trashed" {
		t.Fatalf("rm: %v %q", err, out)
	}
	if got := names("ls"); len(got) != 0 {
		t.Errorf("a trashed profile is listed: %+v", got)
	}
	if got := names("ls", "--trashed"); len(got) != 1 || got[0].ID != id || got[0].TrashedAt == 0 {
		t.Errorf("the trash: %+v", got)
	}
	if out, err = cliRun(t, d, profileCmd, "restore", "store"); err != nil || !strings.Contains(out, id) {
		t.Fatalf("restore: %v\n%s", err, out)
	}
	if got := names("ls"); len(got) != 1 || got[0].TrashedAt != 0 {
		t.Errorf("after restore: %+v", got)
	}
	if _, err := cliRun(t, d, profileCmd, "restore", "store"); err == nil {
		t.Error("restore of a profile that is not in the trash: no error")
	}

	if _, err := cliRun(t, d, profileCmd, "rm", "store"); err != nil {
		t.Fatal(err)
	}
	out, err = cliRun(t, d, profileCmd, "rm", "store", "--purge", "--json")
	if err != nil || !strings.Contains(out, `"purged"`) {
		t.Fatalf("purge: %v %s", err, out)
	}
	if got := names("ls", "--trashed"); len(got) != 0 {
		t.Errorf("the trash after a purge: %+v", got)
	}

	for _, bad := range [][]string{{}, {"rm"}, {"restore"}, {"rename", "a"}, {"export", "a"}} {
		if _, err := cliRun(t, d, profileCmd, bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("profile %v: %v", bad, err)
		}
	}
}
