package store

import (
	"database/sql"
	"errors"
	"fmt"
)

// Hash is the SHA-256 of its secret.
type ViewToken struct {
	ID        string
	SessionID string
	KeyID     string // the key that made it; empty when the owner made it
	LoginID   string // the owner's login that made it; empty for a key or the owner's token
	Hash      []byte
	CreatedAt int64
	EndsAt    int64
	RevokedAt int64
}

func (v ViewToken) Valid(at int64) bool { return v.RevokedAt == 0 && at < v.EndsAt }

var ErrSessionClosed = errors.New("the session is closed")

func (s *Store) CreateViewToken(v ViewToken) error {
	res, err := s.db.Exec(`INSERT INTO view_tokens (id, session_id, key_id, login_id, hash, created_at, ends_at)
		SELECT ?, id, ?, ?, ?, ?, ? FROM sessions WHERE id = ? AND state != ?`,
		v.ID, v.KeyID, v.LoginID, v.Hash, v.CreatedAt, v.EndsAt, v.SessionID, StateClosed)
	if exists(err) {
		return fmt.Errorf("view token %s: %w", v.ID, ErrExists)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("session %s: %w", v.SessionID, ErrSessionClosed)
	}
	return nil
}

const viewColumns = `id, session_id, key_id, login_id, hash, created_at, ends_at, revoked_at`

func scanView(row interface{ Scan(...any) error }) (ViewToken, error) {
	var v ViewToken
	err := row.Scan(&v.ID, &v.SessionID, &v.KeyID, &v.LoginID, &v.Hash, &v.CreatedAt, &v.EndsAt, &v.RevokedAt)
	return v, err
}

func (s *Store) ViewToken(id string) (ViewToken, error) {
	v, err := scanView(s.db.QueryRow(`SELECT `+viewColumns+` FROM view_tokens WHERE id = ?`, id))
	return v, one(err)
}

func (s *Store) ViewTokens(sessionID string, at int64) ([]ViewToken, error) {
	rows, err := s.db.Query(`SELECT `+viewColumns+` FROM view_tokens WHERE session_id = ? AND revoked_at = 0 AND ends_at > ? ORDER BY created_at DESC, id`, sessionID, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ViewToken{}
	for rows.Next() {
		v, err := scanView(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) RevokeViewToken(sessionID, id string, at int64) error {
	res, err := s.db.Exec(`UPDATE view_tokens SET revoked_at = ? WHERE id = ? AND session_id = ? AND revoked_at = 0 AND ends_at > ?`, at, id, sessionID, at)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("view token %s: %w", id, ErrNotFound)
	}
	return nil
}

// RevokeAllViewTokens ends every view token, and says how many still showed at at. One past its end by this
// clock is ended as well: a clock that is set back later would make it show again.
func (s *Store) RevokeAllViewTokens(at int64) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	var showed int64
	if err := tx.QueryRow(`SELECT COUNT(*) FROM view_tokens WHERE revoked_at = 0 AND ends_at > ?`, at).Scan(&showed); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`UPDATE view_tokens SET revoked_at = ? WHERE revoked_at = 0`, at); err != nil {
		return 0, err
	}
	return showed, tx.Commit()
}

func (s *Store) PruneViewTokens(before int64) error {
	_, err := s.db.Exec(`DELETE FROM view_tokens WHERE ends_at < ? OR (revoked_at != 0 AND revoked_at < ?)`, before, before)
	return err
}

func (s *Store) DaemonSetting(name string) (value string, ok bool, err error) {
	err = s.db.QueryRow(`SELECT value FROM daemon_settings WHERE name = ?`, name).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return value, err == nil, err
}

func (s *Store) SetDaemonSetting(name, value string) error {
	if value == "" {
		_, err := s.db.Exec(`DELETE FROM daemon_settings WHERE name = ?`, name)
		return err
	}
	_, err := s.db.Exec(`INSERT INTO daemon_settings (name, value) VALUES (?, ?) ON CONFLICT (name) DO UPDATE SET value = excluded.value`, name, value)
	return err
}
