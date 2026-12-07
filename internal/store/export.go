package store

import (
	"database/sql"
	"errors"
	"strings"
	"time"
)

type ExportQuery struct {
	After, Through int64
	Workspaces     []string
	SessionID      string
	From, To       int64
}

const ExportWindow = 1000

const ExportSlack = time.Hour

func (s *Store) ExportStart(since int64) (int64, error) {
	target := since - ExportSlack.Milliseconds()
	var lo, hi int64
	if err := s.db.QueryRow(`SELECT coalesce(min(id), 0), coalesce(max(id), 0) FROM events`).Scan(&lo, &hi); err != nil {
		return 0, err
	}
	if hi == 0 {
		return 0, nil
	}
	first := hi + 1
	for lo <= hi {
		mid := lo + (hi-lo)/2
		var id, at int64
		err := s.db.QueryRow(`SELECT id, at FROM events WHERE id >= ? ORDER BY id LIMIT 1`, mid).Scan(&id, &at)
		if errors.Is(err, sql.ErrNoRows) {
			hi = mid - 1
			continue
		}
		if err != nil {
			return 0, err
		}
		if at >= target {
			first, hi = id, mid-1
		} else {
			lo = id + 1
		}
	}
	return max(first-1, 0), nil
}

func (s *Store) ExportEvents(q ExportQuery) (events []Event, next int64, done bool, err error) {
	if q.Workspaces != nil && len(q.Workspaces) == 0 || q.After >= q.Through {
		return nil, q.Through, true, nil
	}
	next = min(q.After+ExportWindow, q.Through)
	where, args := []string{"id > ?", "id <= ?"}, []any{q.After, next}
	if q.SessionID != "" {
		where, args = append(where, "session_id = ?"), append(args, q.SessionID)
	}
	if q.Workspaces != nil {
		where = append(where, `workspace_id IN (`+strings.TrimSuffix(strings.Repeat("?, ", len(q.Workspaces)), ", ")+`)`)
		for _, w := range q.Workspaces {
			args = append(args, w)
		}
	}
	if q.From > 0 {
		where, args = append(where, "at >= ?"), append(args, q.From)
	}
	if q.To > 0 {
		where, args = append(where, "at < ?"), append(args, q.To)
	}
	rows, err := s.db.Query(`SELECT `+eventColumns+` FROM events WHERE `+strings.Join(where, " AND ")+` ORDER BY id`, args...)
	if err != nil {
		return nil, 0, false, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, 0, false, err
		}
		events = append(events, e)
	}
	return events, next, next >= q.Through, rows.Err()
}
