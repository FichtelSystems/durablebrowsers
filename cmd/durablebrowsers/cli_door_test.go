package main

import (
	"strings"
	"testing"
)

func TestKeyCDPCommands(t *testing.T) {
	d := startTrayDaemon(t)
	out, err := cliRun(t, d, keyCmd, "create", "--name", "playwright", "--cdp", "--json")
	var made struct {
		Key    apiKey `json:"key"`
		Secret string `json:"secret"`
	}
	asJSON(t, out, &made)
	if err != nil || !made.Key.CDP {
		t.Fatalf("create --cdp: %v %s", err, out)
	}
	if out, err = cliRun(t, d, keyCmd, "cdp", made.Key.ID, "off"); err != nil || !strings.Contains(out, "may not open the CDP door") {
		t.Errorf("cdp off: %v %q", err, out)
	}
	if out, err = cliRun(t, d, keyCmd, "cdp", made.Key.ID, "on"); err != nil || !strings.Contains(out, "may open the CDP door") {
		t.Errorf("cdp on: %v %q", err, out)
	}
	if _, err := cliRun(t, d, keyCmd, "cdp", made.Key.ID, "maybe"); err == nil {
		t.Error("cdp maybe was taken")
	}
	out, err = cliRun(t, d, keyCmd, "create", "--name", "board", "--role", "view", "--cdp")
	if err == nil || !strings.Contains(err.Error(), "cdp") {
		t.Errorf("a view key with --cdp: %v %s", err, out)
	}
}
