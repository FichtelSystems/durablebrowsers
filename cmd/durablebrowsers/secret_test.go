package main

import (
	"bytes"
	"encoding/base32"
	"io"
	"strings"
	"testing"
)

func secretCmd(args []string, out *bytes.Buffer) error { return secretCommand(args, out) }

// withInput makes `secret set` read text, as from a pipe.
func withInput(t *testing.T, text string) {
	t.Helper()
	was := secretInput
	secretInput = strings.NewReader(text)
	t.Cleanup(func() { secretInput = was })
}

// The value comes from the standard input, never an argument, and no command prints it back.
func TestSecretCommands(t *testing.T) {
	d := startTrayDaemon(t)
	const value = "pipe-Pa55word"
	var printed []string
	run := func(input string, args ...string) (string, error) {
		t.Helper()
		withInput(t, input)
		out, err := cliRun(t, d, secretCmd, args...)
		printed = append(printed, out)
		if err != nil {
			printed = append(printed, err.Error())
		}
		return out, err
	}
	if out, err := run("", "ls"); err != nil || !strings.HasPrefix(out, "NAME") || strings.Count(out, "\n") != 1 {
		t.Fatalf("an empty ls: %v\n%s", err, out)
	}
	if _, err := run(value+"\n", "set", "shop"); err == nil {
		t.Error("a new secret without --site was made")
	}
	out, err := run(value+"\r\n", "set", "shop", "--site", "shop.test", "--site", "*.shop.test")
	if err != nil || !strings.Contains(out, "shop made") || !strings.Contains(out, "value yes") {
		t.Fatalf("set: %v\n%s", err, out)
	}
	seed := base32.StdEncoding.EncodeToString([]byte("12345678901234567890"))
	if out, err := run(seed+"\n", "set", "shop", "--code"); err != nil || !strings.Contains(out, "code yes") || !strings.Contains(out, "value yes") {
		t.Fatalf("set --code: %v\n%s", err, out)
	}
	if out, err := run("", "set", "shop", "--site", "shop.test"); err != nil || !strings.Contains(out, "shop changed: password, sites shop.test, value yes, code yes") {
		t.Fatalf("set --site: %v\n%s", err, out)
	}
	// A username is a text secret.
	if out, err := run("", "set", "shop", "--text"); err != nil || !strings.Contains(out, "shop changed: text,") {
		t.Fatalf("set --text: %v\n%s", err, out)
	}
	if _, err := run("", "set", "shop", "--text", "--password"); err == nil {
		t.Error("--text and --password were both taken")
	}
	if _, err := run("abc\n", "set", "tiny", "--site", "shop.test"); err == nil || strings.Contains(err.Error(), "abc") {
		t.Errorf("a value of 3 characters: %v", err)
	}
	if _, err := run("", "set", "shop"); err == nil || !strings.Contains(err.Error(), "nothing to change") {
		t.Errorf("a set of nothing: %v", err)
	}
	var list []secretInfo
	out, _ = run("", "ls", "--json")
	asJSON(t, out, &list)
	if len(list) != 1 || list[0].Name != "shop" || !list[0].HasValue || !list[0].HasCode || len(list[0].Sites) != 1 {
		t.Fatalf("ls --json: %+v", list)
	}
	if out, err := run("", "set", "shop", "--clear"); err != nil || !strings.Contains(out, "value no") {
		t.Errorf("--clear: %v\n%s", err, out)
	}
	if _, err := run("", "set", "shop", "--clear", "--code"); err == nil {
		t.Error("a secret with nothing in it was kept")
	}
	if out, err := run("", "rm", "shop"); err != nil || strings.TrimSpace(out) != "shop deleted" {
		t.Errorf("rm: %v %q", err, out)
	}
	if _, err := run("", "rm", "shop"); err == nil {
		t.Error("rm of a secret that is gone")
	}
	for _, p := range printed {
		if strings.Contains(p, value) || strings.Contains(p, seed) {
			t.Errorf("a command printed the secret: %s", p)
		}
	}
	for _, bad := range [][]string{{}, {"rm"}, {"set"}, {"get", "shop"}} {
		if _, err := run("", bad...); err == nil || !strings.Contains(err.Error(), "usage") {
			t.Errorf("secret %v: %v", bad, err)
		}
	}
}

func TestReadSecret(t *testing.T) {
	for in, want := range map[string]string{"abc\n": "abc", "abc\r\nnext\n": "abc", "abc": "abc", "": ""} {
		if got, err := readSecret(strings.NewReader(in), "?"); err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
	got, _ := readSecret(io.MultiReader(strings.NewReader(strings.Repeat("x", maxSecretInput+10))), "?")
	if len(got) != maxSecretInput {
		t.Errorf("a long input: %d bytes", len(got))
	}
}
