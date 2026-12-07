package winapp

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readFile(t *testing.T, p string) string {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func gone(t *testing.T, p string) {
	t.Helper()
	if _, err := os.Stat(p); !os.IsNotExist(err) {
		t.Errorf("%s is still there", p)
	}
}

func swapSetup(t *testing.T) (exe, src string) {
	t.Helper()
	dir := t.TempDir()
	exe = filepath.Join(dir, "durablebrowsers.exe")
	src = filepath.Join(t.TempDir(), "new.exe")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(src, []byte("new"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe, src
}

func failing(t *testing.T, fail func(from, to string) bool) {
	t.Helper()
	oldRename, oldRetry := rename, renameRetry
	t.Cleanup(func() { rename, renameRetry = oldRename, oldRetry })
	renameRetry = 50 * time.Millisecond
	rename = func(from, to string) error {
		if fail(from, to) {
			return errors.New("access is denied")
		}
		return oldRename(from, to)
	}
}

func TestSwapCommit(t *testing.T) {
	exe, src := swapSetup(t)
	dir := filepath.Dir(exe)
	for _, n := range []string{"durablebrowsers.old.1.exe", "durablebrowsers.old.1.exe.committed", "durablebrowsers.failed.exe", "durablebrowsers.new.exe"} {
		_ = os.WriteFile(filepath.Join(dir, n), []byte("x"), 0o755)
	}
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "old" || readFile(t, s.New) != "new" {
		t.Fatal("Stage changed the installed binary or did not copy the new one")
	}
	gone(t, filepath.Join(dir, "durablebrowsers.old.1.exe"))
	gone(t, filepath.Join(dir, "durablebrowsers.old.1.exe.committed"))
	gone(t, filepath.Join(dir, "durablebrowsers.failed.exe"))
	if err := s.Swap(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "new" || readFile(t, s.Old) != "old" {
		t.Fatal("after Swap the new binary is not in place or the old one not beside it")
	}
	if s.Old != filepath.Join(dir, "durablebrowsers.old.exe") {
		t.Errorf("old: %s", s.Old)
	}
	if !s.Commit(0) {
		t.Fatal("Commit left the old binary")
	}
	gone(t, s.Old)
	gone(t, s.New)
}

func TestSwapRollback(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Swap(); err != nil {
		t.Fatal(err)
	}
	if err := s.Rollback(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "old" {
		t.Fatal("the old binary is not back")
	}
	gone(t, s.Old)
	gone(t, s.New)
	gone(t, filepath.Join(filepath.Dir(exe), "durablebrowsers.failed.exe"))
}

func TestStageAbortAndRefusals(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	s.Abort()
	gone(t, s.New)
	if readFile(t, exe) != "old" {
		t.Fatal("Abort touched the installed binary")
	}
	if _, err := Stage(exe, exe); err == nil {
		t.Error("the installed binary was staged over itself")
	}
	if _, err := Stage(filepath.Join(t.TempDir(), "durablebrowsers.exe"), src); err == nil {
		t.Error("a binary that is not installed was staged")
	}
}

// Stage refuses it and keeps it.
func TestStageRefusesWhatACutShortUpdateLeft(t *testing.T) {
	exe, src := swapSetup(t)
	old := filepath.Join(filepath.Dir(exe), "durablebrowsers.old.exe")
	if err := os.WriteFile(old, []byte("before"), 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := Stage(exe, src)
	if !errors.Is(err, ErrCutShort) || !strings.Contains(err.Error(), "rename durablebrowsers.old.exe to durablebrowsers.exe") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, old) != "before" {
		t.Fatal("the old binary was touched")
	}
	gone(t, filepath.Join(filepath.Dir(exe), "durablebrowsers.new.exe"))
}

func TestStageTakesTheNextNameForAnOldBinaryInUse(t *testing.T) {
	exe, src := swapSetup(t)
	old := filepath.Join(filepath.Dir(exe), "durablebrowsers.old.exe")
	if err := os.WriteFile(old, []byte("in use"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(old+committedTag, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	oldRemove := remove
	t.Cleanup(func() { remove = oldRemove })
	remove = func(p string) error {
		if p == old {
			return errors.New("the file is in use")
		}
		return oldRemove(p)
	}
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	if s.Old != filepath.Join(filepath.Dir(exe), "durablebrowsers.old.1.exe") {
		t.Fatalf("old: %s", s.Old)
	}
	if err := s.Swap(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, old) != "in use" || readFile(t, s.Old) != "old" {
		t.Fatal("the binary in use was touched")
	}
}

func TestSwapFirstRenameFails(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	failing(t, func(from, _ string) bool { return from == exe })
	if err := s.Swap(); err == nil || !strings.Contains(err.Error(), "nothing was swapped") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, exe) != "old" {
		t.Fatal("the installed binary changed")
	}
}

func TestSwapSecondRenameFailsAndTheOldOneGoesBack(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	failing(t, func(from, _ string) bool { return from == s.New })
	if err := s.Swap(); err == nil || !strings.Contains(err.Error(), "the old one is back") {
		t.Fatalf("err = %v", err)
	}
	if readFile(t, exe) != "old" {
		t.Fatal("the old binary is not back")
	}
}

func TestSwapSecondRenameAndTheWayBackFail(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	failing(t, func(from, _ string) bool { return from == s.New || from == s.Old })
	err = s.Swap()
	if err == nil || !strings.Contains(err.Error(), "the old binary is "+s.Old) || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("err = %v", err)
	}
}

func TestSwapTriesARenameAgain(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	failing(t, func(from, _ string) bool { n++; return from == s.New && n < 4 })
	renameRetry = 5 * time.Second
	if err := s.Swap(); err != nil {
		t.Fatal(err)
	}
	if readFile(t, exe) != "new" {
		t.Fatal("the new binary is not in place")
	}
}

func TestRollbackFails(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Swap(); err != nil {
		t.Fatal(err)
	}
	failing(t, func(from, _ string) bool { return from == s.Old })
	err = s.Rollback()
	if err == nil || !strings.Contains(err.Error(), "it is "+s.Old) || !strings.Contains(err.Error(), "by hand") {
		t.Fatalf("err = %v", err)
	}
	failing(t, func(from, _ string) bool { return from == exe })
	err = s.Rollback()
	if err == nil || !strings.Contains(err.Error(), "the old binary is "+s.Old) {
		t.Fatalf("err = %v", err)
	}
}

func TestCommitMarksAnOldBinaryInUse(t *testing.T) {
	exe, src := swapSetup(t)
	s, err := Stage(exe, src)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Swap(); err != nil {
		t.Fatal(err)
	}
	oldRemove := remove
	remove = func(p string) error {
		if p == s.Old {
			return errors.New("the file is in use")
		}
		return oldRemove(p)
	}
	ok := s.Commit(0)
	remove = oldRemove
	if ok || !exists(s.Old+committedTag) {
		t.Fatal("an old binary in use was not marked")
	}
	if err := RemoveLeftovers(exe); err != nil {
		t.Fatal(err)
	}
	gone(t, s.Old)
	gone(t, s.Old+committedTag)
}

func TestInstalled(t *testing.T) {
	in, reg, _, _ := setup(t)
	if _, ok := in.Installed(); ok {
		t.Fatal("found an install before one was made")
	}
	other := t.TempDir()
	if err := os.WriteFile(filepath.Join(other, ExeName), []byte("x"), 0o755); err != nil {
		t.Fatal(err)
	}
	reg.v[UninstallKey+"|InstallLocation"] = other
	if exe, ok := in.Installed(); !ok || exe != filepath.Join(other, ExeName) {
		t.Fatalf("installed: %s %v", exe, ok)
	}
}
