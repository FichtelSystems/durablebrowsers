package store

import (
	"bytes"
	"path/filepath"
	"testing"
)

func TestMigrationEndsValueLogins(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:22])
	if err != nil {
		t.Fatal(err)
	}
	now := Now()
	for _, q := range []string{
		`INSERT INTO logins (id, hash, made_by, created_at, last_used_at, ends_at) VALUES ('l_live', x'00', 'page', 1, 1, 9999999999999)`,
		`INSERT INTO logins (id, hash, made_by, created_at, last_used_at, ends_at, revoked_at) VALUES ('l_gone', x'00', 'page', 1, 1, 9999999999999, 5)`,
	} {
		if _, err := s.db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	live, err := s.Login("l_live")
	if err != nil || live.RevokedAt < now-1000 || live.Valid(Now()) || len(live.PublicKey) != 0 || live.Addr != "" {
		t.Errorf("a value login after migration 23: %+v %v", live, err)
	}
	if gone, _ := s.Login("l_gone"); gone.RevokedAt != 5 {
		t.Errorf("a login ended before keeps its end: %+v", gone)
	}

	key := []byte{0x30, 0x59, 1, 2, 3}
	if err := s.CreateLogin(Login{ID: "l_key", PublicKey: key, Addr: "127.0.0.1:4330", MadeBy: "window", CreatedAt: now, EndsAt: now + 60_000}); err != nil {
		t.Fatal(err)
	}
	l, err := s.Login("l_key")
	if err != nil || !bytes.Equal(l.PublicKey, key) || l.Addr != "127.0.0.1:4330" || len(l.Hash) != 0 || !l.Valid(now) {
		t.Errorf("a login of a key: %+v %v", l, err)
	}
}
