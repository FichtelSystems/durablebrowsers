package host_test

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func TestShotsAreKeptForTheirScope(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	b.navigate(x.ID, "https://example.com/")
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	pic := []byte("jpeg one")
	if _, err := b.h.KeepShot(host.InWorkspace(other.ID), x.ID, pic); !errors.Is(err, host.ErrNoSession) {
		t.Errorf("a picture kept from another workspace: %v", err)
	}
	id, err := b.h.KeepShot(host.InWorkspace(b.ws), x.ID, pic)
	if err != nil || id != x.ID+"-p1" {
		t.Fatalf("kept as %q, %v", id, err)
	}
	got, sid, _, err := b.h.Shot(host.InWorkspace(b.ws), id)
	if err != nil || sid != x.ID || !bytes.Equal(got, pic) {
		t.Errorf("given back %q of %s, %v", got, sid, err)
	}
	for _, s := range []host.Scope{host.InWorkspace(other.ID), {}} {
		if _, _, _, err := b.h.Shot(s, id); !errors.Is(err, host.ErrNoShot) {
			t.Errorf("outside the scope: %v, want ErrNoShot", err)
		}
	}
	for _, bad := range []string{"", x.ID, x.ID + "-p0", x.ID + "-p01", x.ID + "-p9", "s_none-p1", "../x-p1"} {
		if _, _, _, err := b.h.Shot(host.Everywhere(), bad); !errors.Is(err, host.ErrNoShot) {
			t.Errorf("%q: %v, want ErrNoShot", bad, err)
		}
	}

	// The count is held, and a number is never given twice.
	for i := 2; i <= host.MaxShots+3; i++ {
		if id, err = b.h.KeepShot(host.Everywhere(), x.ID, []byte(fmt.Sprint("jpeg ", i))); err != nil {
			t.Fatal(err)
		}
	}
	if id != fmt.Sprintf("%s-p%d", x.ID, host.MaxShots+3) {
		t.Errorf("the last id is %s", id)
	}
	if _, _, _, err := b.h.Shot(host.Everywhere(), x.ID+"-p3"); !errors.Is(err, host.ErrNoShot) {
		t.Errorf("a picture past the count: %v", err)
	}
	if _, _, _, err := b.h.Shot(host.Everywhere(), x.ID+"-p4"); err != nil {
		t.Errorf("the oldest kept: %v", err)
	}
	if _, err := b.h.KeepShot(host.Everywhere(), x.ID, make([]byte, host.MaxShotBytes+1)); err == nil {
		t.Error("a picture over the limit was kept")
	}

	// One past its age is gone.
	old := time.Now().Add(-host.ShotAge - time.Minute)
	if err := os.Chtimes(filepath.Join(b.h.DataDir(), "sessions", x.ID, "pictures", "5.jpg"), old, old); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.h.Shot(host.Everywhere(), x.ID+"-p5"); !errors.Is(err, host.ErrNoShot) {
		t.Errorf("a picture past its age: %v", err)
	}

	// The pictures end with the session.
	if err := b.h.Close(host.Everywhere(), x.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := b.h.Shot(host.Everywhere(), id); !errors.Is(err, host.ErrNoShot) {
		t.Errorf("a picture of a closed session: %v", err)
	}
	if _, err := b.h.KeepShot(host.Everywhere(), x.ID, pic); err == nil {
		t.Error("a picture was kept for a closed session")
	}
	if _, err := os.Stat(filepath.Join(b.h.DataDir(), "sessions", x.ID)); !os.IsNotExist(err) {
		t.Errorf("the session's folder is still there: %v", err)
	}
}
