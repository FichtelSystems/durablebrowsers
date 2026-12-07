package host_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func TestCloseWaitsForAPictureBeingWritten(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "gitlab")
	dir := b.h.ReplayDir(x.ID)

	end, ok := b.h.BeginWrite(x.ID)
	if !ok {
		t.Fatal("a running host refused a writer")
	}
	closed := make(chan error, 1)
	go func() { closed <- b.h.Close(host.Everywhere(), x.ID, false, "done") }()
	select {
	case err := <-closed:
		t.Fatalf("the close returned with a picture being written: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "0001-a.jpg"), []byte("jpeg"), 0o600); err != nil {
		t.Fatal(err)
	}
	end()
	if err := within(t, "Close", closed); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	b.h.Shutdown()
	if _, ok := b.h.BeginWrite(x.ID); ok {
		t.Error("a stopped host took a writer")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the folder came back")
	}
}
