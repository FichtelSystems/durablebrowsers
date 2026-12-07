package main

import (
	"strings"
	"testing"
)

func TestOneDaemonPerDataFolder(t *testing.T) {
	dir := t.TempDir()
	release, err := lockData(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := lockData(dir); err == nil || !strings.Contains(err.Error(), "another durablebrowsers") {
		t.Errorf("a second daemon on the folder: %v", err)
	}
	other, err := lockData(t.TempDir())
	if err != nil {
		t.Errorf("a daemon on another folder: %v", err)
	} else {
		other()
	}
	release()
	again, err := lockData(dir)
	if err != nil {
		t.Fatalf("the folder after its daemon ended: %v", err)
	}
	again()
}
