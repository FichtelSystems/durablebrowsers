package connect

import (
	"strings"
	"testing"
	"unicode/utf16"
)

func TestTextOfWSL(t *testing.T) {
	var b []byte
	for _, u := range utf16.Encode([]rune("\ufeffUbuntu\r\nDebian\r\n")) {
		b = append(b, byte(u), byte(u>>8))
	}
	if got := lines(b); strings.Join(got, ",") != "Ubuntu,Debian" {
		t.Errorf("UTF-16: %q", got)
	}
	if got := lines([]byte("Ubuntu\nDebian\n")); strings.Join(got, ",") != "Ubuntu,Debian" {
		t.Errorf("UTF-8: %q", got)
	}
}

func TestBatchSafe(t *testing.T) {
	if batchSafe(`C:\npm\claude.cmd`, []string{"mcp", "--env", `K=C:\a b\c.key`}) != nil {
		t.Error("a plain argument refused")
	}
	for _, a := range []string{"a&b", "a|b", "%PATH%", `a"b`, "a^b", "(x)"} {
		if batchSafe(`C:\npm\claude.CMD`, []string{a}) == nil {
			t.Errorf("%q passed to cmd.exe", a)
		}
	}
	if batchSafe(`C:\bin\claude.exe`, []string{"a&b"}) != nil {
		t.Error("an exe is not run by cmd.exe")
	}
}

func TestLabel(t *testing.T) {
	if got := label("Ubuntu-24.04"); got != "claude-code-wsl-ubuntu-24-04" {
		t.Error(got)
	}
}
