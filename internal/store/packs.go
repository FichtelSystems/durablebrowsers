package store

import "fmt"

const packsStep = `CREATE TABLE site_packs (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		pack TEXT NOT NULL,
		enabled INTEGER NOT NULL CHECK (enabled IN (0, 1)),
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (workspace_id, pack)
	);`

func (s *Store) SetPackOn(workspaceID, pack string, on bool) error {
	res, err := s.db.Exec(`INSERT INTO site_packs (workspace_id, pack, enabled, updated_at)
		SELECT ?, ?, ?, ? WHERE `+liveWorkspace+`
		ON CONFLICT (workspace_id, pack) DO UPDATE SET enabled = excluded.enabled, updated_at = excluded.updated_at`,
		workspaceID, pack, on, Now(), workspaceID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("workspace %s: %w", workspaceID, ErrNotFound)
	}
	return nil
}

func (s *Store) PacksOff(workspaceID string) (map[string]bool, error) {
	rows, err := s.db.Query(`SELECT pack FROM site_packs WHERE workspace_id = ? AND enabled = 0`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var p string
		if err := rows.Scan(&p); err != nil {
			return nil, err
		}
		out[p] = true
	}
	return out, rows.Err()
}
