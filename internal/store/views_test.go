package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func TestViewTokens(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	ws, err := s.CreateWorkspace("default", "")
	if err != nil {
		t.Fatal(err)
	}
	x, err := s.CreateSession(Session{WorkspaceID: ws.ID, Kind: KindTab, State: StateLive})
	if err != nil {
		t.Fatal(err)
	}
	now := Now()
	v := ViewToken{ID: "v_one", SessionID: x.ID, KeyID: "k_one", LoginID: "l_one", Hash: []byte("h"), CreatedAt: now, EndsAt: now + 1000}
	if err := s.CreateViewToken(v); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateViewToken(ViewToken{ID: "v_none", SessionID: "s_nobody", Hash: []byte("h"), CreatedAt: now, EndsAt: now + 1000}); !errors.Is(err, ErrSessionClosed) {
		t.Errorf("a token of no session: %v", err)
	}
	got, err := s.ViewToken("v_one")
	if err != nil || got.SessionID != x.ID || got.KeyID != "k_one" || got.LoginID != "l_one" || !got.Valid(now) || got.Valid(now+1000) {
		t.Errorf("read back: %+v %v", got, err)
	}
	if list, err := s.ViewTokens(x.ID, now); err != nil || len(list) != 1 {
		t.Errorf("listed: %v %v", list, err)
	}
	if list, _ := s.ViewTokens(x.ID, now+1000); len(list) != 0 {
		t.Errorf("an ended token is listed: %v", list)
	}
	if err := s.RevokeViewToken("s_other", "v_one", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked through another session: %v", err)
	}
	if err := s.RevokeViewToken(x.ID, "v_one", now); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeViewToken(x.ID, "v_one", now); !errors.Is(err, ErrNotFound) {
		t.Errorf("revoked twice: %v", err)
	}
	if got, _ := s.ViewToken("v_one"); got.Valid(now) {
		t.Error("a revoked token still shows")
	}

	if err := s.CreateViewToken(ViewToken{ID: "v_two", SessionID: x.ID, Hash: []byte("h"), CreatedAt: now, EndsAt: now + 1000}); err != nil {
		t.Fatal(err)
	}
	if err := s.SetState(x.ID, StateClosed, "done"); err != nil {
		t.Fatal(err)
	}
	if err := s.CreateViewToken(ViewToken{ID: "v_three", SessionID: x.ID, Hash: []byte("h"), CreatedAt: now, EndsAt: now + 1000}); !errors.Is(err, ErrSessionClosed) {
		t.Errorf("a token of a closed session: %v", err)
	}
	if _, err := s.DeleteSession(x.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ViewToken("v_two"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a token outlives its session's record: %v", err)
	}
}

func TestDaemonSettings(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if v, ok, err := s.DaemonSetting("embedOrigins"); err != nil || ok || v != "" {
		t.Errorf("unset: %q %v %v", v, ok, err)
	}
	for _, want := range []string{`["https://a.test"]`, `["https://b.test"]`} {
		if err := s.SetDaemonSetting("embedOrigins", want); err != nil {
			t.Fatal(err)
		}
		if v, ok, err := s.DaemonSetting("embedOrigins"); err != nil || !ok || v != want {
			t.Errorf("set: %q %v %v", v, ok, err)
		}
	}
	if err := s.SetDaemonSetting("embedOrigins", ""); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.DaemonSetting("embedOrigins"); ok {
		t.Error("a removed setting is still set")
	}
}
