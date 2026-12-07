package store

import (
	"database/sql"
	"errors"
	"fmt"
)

const replaysStep = `CREATE TABLE replays (
		session_id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		started_at INTEGER NOT NULL,
		last_at INTEGER NOT NULL,
		saved_at INTEGER NOT NULL DEFAULT 0,
		steps INTEGER NOT NULL DEFAULT 0,
		bytes INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX replays_workspace ON replays (workspace_id, saved_at, last_at);
	CREATE TABLE replay_steps (
		session_id TEXT NOT NULL REFERENCES replays(session_id) ON DELETE CASCADE,
		n INTEGER NOT NULL,
		tool TEXT NOT NULL,
		args TEXT NOT NULL DEFAULT '',
		tab TEXT NOT NULL DEFAULT '',
		elements TEXT NOT NULL DEFAULT '',
		url_before TEXT NOT NULL DEFAULT '',
		url_after TEXT NOT NULL DEFAULT '',
		at INTEGER NOT NULL,
		millis INTEGER NOT NULL DEFAULT 0,
		failed INTEGER NOT NULL DEFAULT 0,
		width INTEGER NOT NULL DEFAULT 0,
		height INTEGER NOT NULL DEFAULT 0,
		before TEXT NOT NULL DEFAULT '',
		after TEXT NOT NULL DEFAULT '',
		clip INTEGER NOT NULL DEFAULT 0,
		held TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (session_id, n)
	);`

type Replay struct {
	SessionID   string
	WorkspaceID string
	StartedAt   int64
	LastAt      int64
	SavedAt     int64 // 0 when nobody saved it
	Steps       int
	Bytes       int64
	Name        string // the owner's, "" for none
}

type Step struct {
	SessionID string
	N         int // from 1, in the order the calls ran
	Tool      string
	Args      string
	Tab       string // the tab it acted on, "" for a session's only one
	Elements  string // JSON array of page.Element, "" for none
	URLBefore string
	URLAfter  string
	At        int64 // when it began, Unix milliseconds
	Millis    int64 // how long it took
	Failed    bool
	Width     int // the page's size in CSS pixels, for the boxes
	Height    int
	Before    string // file names in replays/<session>/, "" for none
	After     string
	Clip      int    // frames between them
	Held      string // why it kept no pictures, "" when it kept them
}

func (s *Store) AddStep(workspaceID string, st Step, bytes int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO replays (session_id, workspace_id, started_at, last_at, steps, bytes) VALUES (?, ?, ?, ?, 1, ?)
		ON CONFLICT (session_id) DO UPDATE SET last_at = excluded.last_at, steps = steps + 1, bytes = bytes + excluded.bytes`,
		st.SessionID, workspaceID, st.At, st.At, bytes); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO replay_steps (session_id, n, tool, args, tab, elements, url_before, url_after, at, millis, failed, width, height, before, after, clip, held)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		st.SessionID, st.N, st.Tool, st.Args, st.Tab, st.Elements, st.URLBefore, st.URLAfter, st.At, st.Millis, st.Failed,
		st.Width, st.Height, st.Before, st.After, st.Clip, st.Held); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) FinishStep(sessionID string, n int, after string, clip int, bytes int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE replay_steps SET after = ?, clip = ? WHERE session_id = ? AND n = ?`, after, clip, sessionID, n)
	if err != nil {
		return err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		return fmt.Errorf("step %d of %s: %w", n, sessionID, ErrNotFound)
	}
	if bytes > 0 {
		if _, err := tx.Exec(`UPDATE replays SET bytes = bytes + ? WHERE session_id = ?`, bytes, sessionID); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) NextStep(sessionID string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT coalesce(max(n), 0) FROM replay_steps WHERE session_id = ?`, sessionID).Scan(&n)
	return n + 1, err
}

const replayColumns = `session_id, workspace_id, started_at, last_at, saved_at, steps, bytes, name`

func scanReplay(row interface{ Scan(...any) error }) (Replay, error) {
	var r Replay
	err := row.Scan(&r.SessionID, &r.WorkspaceID, &r.StartedAt, &r.LastAt, &r.SavedAt, &r.Steps, &r.Bytes, &r.Name)
	return r, err
}

func (s *Store) Replay(sessionID string) (Replay, error) {
	r, err := scanReplay(s.db.QueryRow(`SELECT `+replayColumns+` FROM replays WHERE session_id = ?`, sessionID))
	if errors.Is(err, sql.ErrNoRows) {
		return r, fmt.Errorf("replay of %s: %w", sessionID, ErrNotFound)
	}
	return r, err
}

func (s *Store) Steps(sessionID string, after, limit int) ([]Step, error) {
	rows, err := s.db.Query(`SELECT session_id, n, tool, args, tab, elements, url_before, url_after, at, millis, failed, width, height, before, after, clip, held
		FROM replay_steps WHERE session_id = ? AND n > ? ORDER BY n LIMIT ?`, sessionID, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		var st Step
		if err := rows.Scan(&st.SessionID, &st.N, &st.Tool, &st.Args, &st.Tab, &st.Elements, &st.URLBefore, &st.URLAfter, &st.At, &st.Millis,
			&st.Failed, &st.Width, &st.Height, &st.Before, &st.After, &st.Clip, &st.Held); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, rows.Err()
}

func (s *Store) SaveReplay(sessionID string, at int64) error {
	return affected(s.db.Exec(`UPDATE replays SET saved_at = ? WHERE session_id = ?`, at, sessionID))
}

// affected is ErrNotFound for a statement that changed no row.
func affected(res sql.Result, err error) error {
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) UnsavedBefore(workspaceID string, at int64) ([]Replay, error) {
	rows, err := s.db.Query(`SELECT `+replayColumns+` FROM replays WHERE workspace_id = ? AND saved_at = 0 AND last_at < ? ORDER BY last_at`, workspaceID, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Replay
	for rows.Next() {
		r, err := scanReplay(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) DeleteReplay(sessionID string, unsaved bool) error {
	q := `DELETE FROM replays WHERE session_id = ?`
	if unsaved {
		q += ` AND saved_at = 0`
	}
	return affected(s.db.Exec(q, sessionID))
}

func (s *Store) RenameReplay(sessionID, name string) error {
	return affected(s.db.Exec(`UPDATE replays SET name = ? WHERE session_id = ?`, name, sessionID))
}

func (s *Store) Replays(workspaceID string, limit int) ([]Replay, error) {
	rows, err := s.db.Query(`SELECT `+replayColumns+` FROM replays WHERE workspace_id = ? ORDER BY last_at DESC, session_id LIMIT ?`, workspaceID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Replay{}
	for rows.Next() {
		r, err := scanReplay(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) AddReplay(r Replay, steps []Step) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO replays (session_id, workspace_id, started_at, last_at, saved_at, steps, bytes, name) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		r.SessionID, r.WorkspaceID, r.StartedAt, r.LastAt, r.SavedAt, len(steps), r.Bytes, r.Name); err != nil {
		return err
	}
	for _, st := range steps {
		if _, err := tx.Exec(`INSERT INTO replay_steps (session_id, n, tool, args, tab, elements, url_before, url_after, at, millis, failed, width, height, before, after, clip, held)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.SessionID, st.N, st.Tool, st.Args, st.Tab, st.Elements, st.URLBefore, st.URLAfter, st.At, st.Millis, st.Failed,
			st.Width, st.Height, st.Before, st.After, st.Clip, st.Held); err != nil {
			return err
		}
	}
	return tx.Commit()
}
