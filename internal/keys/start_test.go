package keys

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// A start ends every login and every view link of the starts before, whoever made it, and nothing made after it.
func TestEndAtStart(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ws, err := st.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := st.CreateSession(store.Session{WorkspaceID: ws.ID, Kind: store.KindTab, State: store.StateLive})
	if err != nil {
		t.Fatal(err)
	}
	k, _, err := Mint(st, ws.ID, "board", "")
	if err != nil {
		t.Fatal(err)
	}
	page, err := RegisterLogin(st, MadeByPage, testKey(t).spki, "a.localhost:4330")
	if err != nil {
		t.Fatal(err)
	}
	window, err := RegisterLogin(st, MadeByWindow, testKey(t).spki, "a.localhost:4330")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	var before []string
	for _, by := range []struct{ key, login string }{{k.ID, ""}, {"", page.ID}, {"", ""}} {
		_, value, err := MintView(st, x.ID, by.key, by.login, ViewMaxLife, now)
		if err != nil {
			t.Fatal(err)
		}
		before = append(before, value)
	}
	// One past its end by the start's clock, which shows again when the clock is set back after the start.
	early := now.Add(-2 * time.Hour)
	_, past, err := MintView(st, x.ID, k.ID, "", ViewLife, early)
	if err != nil {
		t.Fatal(err)
	}

	logins, views, err := EndAtStart(st)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(logins, page.ID) || !slices.Contains(logins, window.ID) || len(logins) != 2 || views != 3 {
		t.Errorf("ended %v and %d view links, want the two logins and 3 (the one past its end not counted)", logins, views)
	}
	for i, value := range before {
		if _, err := CheckView(st, value, x.ID, now); !errors.Is(err, ErrInvalid) {
			t.Errorf("view link %d of the start before shows: %v", i, err)
		}
	}
	if _, err := CheckView(st, past, x.ID, early.Add(time.Minute)); !errors.Is(err, ErrInvalid) {
		t.Errorf("a view link past its end at the start shows when the clock goes back: %v", err)
	}
	// The key that made one still makes another, which shows.
	_, value, err := MintView(st, x.ID, k.ID, "", ViewLife, now)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckView(st, value, x.ID, now); err != nil {
		t.Errorf("a view link made after the start: %v", err)
	}
	if logins, views, err := EndAtStart(st); err != nil || len(logins) != 0 || views != 1 {
		t.Errorf("the next start: %v %d %v, want no login and 1 view link", logins, views, err)
	}
}
