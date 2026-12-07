package store

import (
	"encoding/json"
)

// Secret is a workspace's secret for logins as the store keeps it.
type Secret struct {
	ID          string // "x_…"
	WorkspaceID string
	Name        string
	Sites       []string
	Kind        string
	// Seal names how Sealed was sealed ("dpapi", "file"), Sealed the bytes.
	Seal   string
	Sealed []byte
	// HasValue and HasCode say what the sealed bytes hold.
	HasValue, HasCode bool
	CreatedAt         int64
	UpdatedAt         int64
	UsedAt            int64 // the last fill, 0 for none
	Uses              int
}

// MaxSecrets is how many secrets a workspace holds at most.
const MaxSecrets = 200

const secretColumns = `id, workspace_id, name, sites, kind, seal, sealed, has_value, has_code, created_at, updated_at, used_at, uses`

func scanSecret(sc interface{ Scan(...any) error }) (Secret, error) {
	var x Secret
	var sites string
	err := sc.Scan(&x.ID, &x.WorkspaceID, &x.Name, &sites, &x.Kind, &x.Seal, &x.Sealed, &x.HasValue, &x.HasCode, &x.CreatedAt, &x.UpdatedAt, &x.UsedAt, &x.Uses)
	if err == nil && json.Unmarshal([]byte(sites), &x.Sites) != nil {
		x.Sites = nil
	}
	return x, err
}

func sitesJSON(sites []string) string {
	if sites == nil {
		sites = []string{}
	}
	data, _ := json.Marshal(sites)
	return string(data)
}

// CreateSecret stores a new secret.
func (s *Store) CreateSecret(x Secret) (Secret, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Secret{}, err
	}
	defer tx.Rollback()
	var alive, n int
	if err := tx.QueryRow(`SELECT count(*) FROM workspaces WHERE id = ? AND deleted_at = 0`, x.WorkspaceID).Scan(&alive); err != nil {
		return Secret{}, err
	}
	if alive == 0 {
		return Secret{}, ErrNotFound
	}
	if err := tx.QueryRow(`SELECT count(*) FROM secrets WHERE workspace_id = ?`, x.WorkspaceID).Scan(&n); err != nil {
		return Secret{}, err
	}
	if n >= MaxSecrets {
		return Secret{}, ErrLimit
	}
	now := Now()
	x.CreatedAt, x.UpdatedAt, x.UsedAt, x.Uses = now, now, 0, 0
	x.Kind = kindOr(x.Kind)
	_, err = tx.Exec(`INSERT INTO secrets (`+secretColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0, 0)`,
		x.ID, x.WorkspaceID, x.Name, sitesJSON(x.Sites), kindOr(x.Kind), x.Seal, x.Sealed, x.HasValue, x.HasCode, x.CreatedAt, x.UpdatedAt)
	if exists(err) {
		return Secret{}, ErrExists
	}
	if err != nil {
		return Secret{}, err
	}
	return x, tx.Commit()
}

// UpdateSecret writes a secret's sites and sealed bytes, by its id.
func (s *Store) UpdateSecret(x Secret) (Secret, error) {
	x.UpdatedAt = Now()
	res, err := s.db.Exec(`UPDATE secrets SET sites = ?, kind = ?, seal = ?, sealed = ?, has_value = ?, has_code = ?, updated_at = ? WHERE id = ?`,
		sitesJSON(x.Sites), kindOr(x.Kind), x.Seal, x.Sealed, x.HasValue, x.HasCode, x.UpdatedAt, x.ID)
	if err != nil {
		return Secret{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Secret{}, ErrNotFound
	}
	return s.secretBy(`id = ?`, x.ID)
}

// Secret finds a workspace's secret by its name.
func (s *Store) Secret(workspaceID, name string) (Secret, error) {
	return s.secretBy(`workspace_id = ? AND name = ?`, workspaceID, name)
}

func (s *Store) secretBy(where string, args ...any) (Secret, error) {
	x, err := scanSecret(s.db.QueryRow(`SELECT `+secretColumns+` FROM secrets WHERE `+where, args...))
	return x, one(err)
}

// Secrets lists a workspace's secrets by name.
func (s *Store) Secrets(workspaceID string) ([]Secret, error) {
	rows, err := s.db.Query(`SELECT `+secretColumns+` FROM secrets WHERE workspace_id = ? ORDER BY name`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Secret{}
	for rows.Next() {
		x, err := scanSecret(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// DeleteSecret deletes a workspace's secret by its name.
func (s *Store) DeleteSecret(workspaceID, name string) error {
	res, err := s.db.Exec(`DELETE FROM secrets WHERE workspace_id = ? AND name = ?`, workspaceID, name)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// kindOr is a secret's kind, password when none was given.
func kindOr(kind string) string {
	if kind == "" {
		return "password"
	}
	return kind
}

// UseSecret counts a fill of a secret, now.
func (s *Store) UseSecret(id string) error {
	_, err := s.db.Exec(`UPDATE secrets SET used_at = ?, uses = uses + 1 WHERE id = ?`, Now(), id)
	return err
}
