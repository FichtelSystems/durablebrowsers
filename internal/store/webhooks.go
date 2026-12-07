package store

import (
	"strings"
)

type Webhook struct {
	ID          string // "w_…"
	WorkspaceID string
	URL         string
	// Hash is the SHA-256 of the secret, which signs every send (package keys).
	Hash      []byte
	Types     string
	CreatedBy string
	CreatedAt int64
	Cursor    int64
	// LastError is the last one's reason, a word of the daemon's own, never the receiver's text.
	Failures   int
	LastError  string
	LastSentAt int64 // the last send that was taken, 0 for none
	PausedAt   int64 // 0 unless it failed too often
}

const MaxWebhooks = 10

const webhookColumns = `id, workspace_id, url, hash, types, created_by, created_at, cursor, failures, last_error, last_sent_at, paused_at`

func scanWebhook(sc interface{ Scan(...any) error }) (Webhook, error) {
	var h Webhook
	err := sc.Scan(&h.ID, &h.WorkspaceID, &h.URL, &h.Hash, &h.Types, &h.CreatedBy, &h.CreatedAt, &h.Cursor, &h.Failures, &h.LastError, &h.LastSentAt, &h.PausedAt)
	return h, err
}

// Its workspace must not be deleted and must have fewer than MaxWebhooks.
func (s *Store) CreateWebhook(h Webhook) (Webhook, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Webhook{}, err
	}
	defer tx.Rollback()
	var n, alive int
	if err := tx.QueryRow(`SELECT count(*) FROM workspaces WHERE id = ? AND deleted_at = 0`, h.WorkspaceID).Scan(&alive); err != nil {
		return Webhook{}, err
	}
	if alive == 0 {
		return Webhook{}, ErrNotFound
	}
	if err := tx.QueryRow(`SELECT count(*) FROM webhooks WHERE workspace_id = ?`, h.WorkspaceID).Scan(&n); err != nil {
		return Webhook{}, err
	}
	if n >= MaxWebhooks {
		return Webhook{}, ErrLimit
	}
	if err := tx.QueryRow(`SELECT coalesce(max(id), 0) FROM events`).Scan(&h.Cursor); err != nil {
		return Webhook{}, err
	}
	_, err = tx.Exec(`INSERT INTO webhooks (`+webhookColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, 0, '', 0, 0)`,
		h.ID, h.WorkspaceID, h.URL, h.Hash, h.Types, h.CreatedBy, h.CreatedAt, h.Cursor)
	if exists(err) {
		return Webhook{}, ErrExists
	}
	if err != nil {
		return Webhook{}, err
	}
	h.Failures, h.LastError, h.LastSentAt, h.PausedAt = 0, "", 0, 0
	return h, tx.Commit()
}

func (s *Store) Webhook(id string) (Webhook, error) {
	h, err := scanWebhook(s.db.QueryRow(`SELECT `+webhookColumns+` FROM webhooks
		WHERE id = ? AND workspace_id IN (SELECT id FROM workspaces WHERE deleted_at = 0)`, id))
	return h, one(err)
}

func (s *Store) Webhooks(workspaceID string) ([]Webhook, error) {
	return s.webhooksWhere(`(? = '' OR workspace_id = ?)`, workspaceID, workspaceID)
}

func (s *Store) ActiveWebhooks() ([]Webhook, error) {
	return s.webhooksWhere(`paused_at = 0`)
}

func (s *Store) PausedWebhooks() ([]Webhook, error) {
	return s.webhooksWhere(`paused_at != 0`)
}

func (s *Store) webhooksWhere(where string, args ...any) ([]Webhook, error) {
	rows, err := s.db.Query(`SELECT `+webhookColumns+` FROM webhooks
		WHERE `+where+` AND workspace_id IN (SELECT id FROM workspaces WHERE deleted_at = 0) ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Webhook
	for rows.Next() {
		h, err := scanWebhook(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

// DeleteWebhook deletes a webhook and its secret.
func (s *Store) DeleteWebhook(id string) error {
	res, err := s.db.Exec(`DELETE FROM webhooks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// A cursor never moves back.
func (s *Store) WebhookSent(id string, cursor, at int64) error {
	if at == 0 {
		_, err := s.db.Exec(`UPDATE webhooks SET cursor = max(cursor, ?) WHERE id = ?`, cursor, id)
		return err
	}
	_, err := s.db.Exec(`UPDATE webhooks SET cursor = max(cursor, ?), failures = 0, last_error = '', last_sent_at = ? WHERE id = ?`, cursor, at, id)
	return err
}

func (s *Store) WebhookFailed(id, why string) (int, error) {
	var n int
	err := s.db.QueryRow(`UPDATE webhooks SET failures = failures + 1, last_error = ? WHERE id = ? RETURNING failures`, why, id).Scan(&n)
	return n, one(err)
}

func (s *Store) PauseWebhook(id string, at int64) (bool, error) {
	res, err := s.db.Exec(`UPDATE webhooks SET paused_at = ? WHERE id = ? AND paused_at = 0`, at, id)
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n > 0, nil
}

func (s *Store) ResumeWebhook(id string) error {
	_, err := s.db.Exec(`UPDATE webhooks SET paused_at = 0, failures = 0 WHERE id = ?`, id)
	return err
}

func (s *Store) LastEventID() (int64, error) {
	var id int64
	err := s.db.QueryRow(`SELECT coalesce(max(id), 0) FROM events`).Scan(&id)
	return id, err
}

func (s *Store) EventsAfter(after int64, workspaces []string, limit int) ([]Event, error) {
	if workspaces != nil && len(workspaces) == 0 {
		return nil, nil
	}
	if limit <= 0 || limit > MaxEventPage {
		limit = MaxEventPage
	}
	where, args := `id > ?`, []any{after}
	if workspaces != nil {
		where += ` AND workspace_id IN (` + strings.TrimSuffix(strings.Repeat("?, ", len(workspaces)), ", ") + `)`
		for _, w := range workspaces {
			args = append(args, w)
		}
	}
	args = append(args, limit)
	rows, err := s.db.Query(`SELECT `+eventColumns+` FROM events WHERE `+where+` ORDER BY id LIMIT ?`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}
