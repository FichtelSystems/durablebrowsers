package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// SQLite checks the triggers that name a table when it is renamed, and the rename fails while they do.
const sitesStep = `CREATE TABLE sites (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		site TEXT NOT NULL,
		profile_id TEXT REFERENCES profiles(id) ON DELETE SET NULL,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		PRIMARY KEY (workspace_id, site)
	);
	CREATE TRIGGER sites_profile_insert BEFORE INSERT ON sites
		WHEN NEW.profile_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM profiles WHERE id = NEW.profile_id AND workspace_id = NEW.workspace_id)
		BEGIN SELECT RAISE(ABORT, 'site profile of another workspace'); END;
	CREATE TRIGGER sites_profile_update BEFORE UPDATE OF profile_id ON sites
		WHEN NEW.profile_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM profiles WHERE id = NEW.profile_id AND workspace_id = NEW.workspace_id)
		BEGIN SELECT RAISE(ABORT, 'site profile of another workspace'); END;
	CREATE TABLE site_notes (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		site TEXT NOT NULL,
		project_id TEXT NOT NULL DEFAULT '',
		text TEXT NOT NULL CHECK (length(text) BETWEEN 1 AND 280 AND instr(text, char(10)) = 0 AND instr(text, char(13)) = 0),
		key_id TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE INDEX site_notes_site ON site_notes (workspace_id, site, project_id);`

const (
	MaxNoteRunes = 280
	MaxSiteNotes = 5
)

type Site struct {
	WorkspaceID    string
	Site           string
	ProfileID      string
	ProfileName    string
	ProfileTrashed bool
	Notes          int
	Workflows      int
	UpdatedAt      int64
}

type SiteNote struct {
	ID          string
	WorkspaceID string
	Site        string
	ProjectID   string // "" for every project
	Text        string
	KeyID       string // who wrote it: "" for the owner, else the app's key
	CreatedAt   int64
	UpdatedAt   int64
}

// errOtherProfile is the trigger's refusal, by its text.
const errOtherProfile = "site profile of another workspace"

func (s *Store) SetSiteProfile(workspaceID, site, profileID string) error {
	var p any
	if profileID != "" {
		p = profileID
	}
	now := Now()
	res, err := s.db.Exec(`INSERT INTO sites (workspace_id, site, profile_id, created_at, updated_at)
		SELECT ?, ?, ?, ?, ? WHERE `+liveWorkspace+`
		ON CONFLICT (workspace_id, site) DO UPDATE SET profile_id = excluded.profile_id, updated_at = excluded.updated_at`,
		workspaceID, site, p, now, now, workspaceID)
	if err != nil && (strings.Contains(err.Error(), errOtherProfile) || strings.Contains(err.Error(), "FOREIGN KEY")) {
		return fmt.Errorf("profile %s: %w", profileID, ErrNotFound)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("workspace %s: %w", workspaceID, ErrNotFound)
	}
	return nil
}

const liveWorkspace = `EXISTS (SELECT 1 FROM workspaces WHERE id = ? AND deleted_at = 0)`

const siteColumns = `coalesce(x.profile_id, ''), coalesce(p.name, ''), coalesce(p.trashed_at, 0) != 0, coalesce(x.updated_at, 0)`

func (s *Store) Site(workspaceID, site string) (Site, error) {
	out := Site{WorkspaceID: workspaceID, Site: site}
	err := s.db.QueryRow(`SELECT `+siteColumns+` FROM sites x LEFT JOIN profiles p ON p.id = x.profile_id WHERE x.workspace_id = ? AND x.site = ?`, workspaceID, site).
		Scan(&out.ProfileID, &out.ProfileName, &out.ProfileTrashed, &out.UpdatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		err = nil
	}
	if err != nil {
		return out, err
	}
	err = s.db.QueryRow(`SELECT (SELECT count(*) FROM site_notes WHERE workspace_id = ? AND site = ?), (SELECT count(*) FROM workflows WHERE workspace_id = ? AND site = ?)`,
		workspaceID, site, workspaceID, site).Scan(&out.Notes, &out.Workflows)
	return out, err
}

func (s *Store) Sites(workspaceID string) ([]Site, error) {
	rows, err := s.db.Query(`WITH known (site) AS (
			SELECT site FROM sites WHERE workspace_id = ?1 AND profile_id IS NOT NULL
			UNION SELECT site FROM site_notes WHERE workspace_id = ?1
			UNION SELECT site FROM workflows WHERE workspace_id = ?1)
		SELECT k.site, `+siteColumns+`,
			(SELECT count(*) FROM site_notes n WHERE n.workspace_id = ?1 AND n.site = k.site),
			(SELECT count(*) FROM workflows w WHERE w.workspace_id = ?1 AND w.site = k.site)
		FROM known k LEFT JOIN sites x ON x.workspace_id = ?1 AND x.site = k.site LEFT JOIN profiles p ON p.id = x.profile_id
		ORDER BY k.site`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Site{}
	for rows.Next() {
		x := Site{WorkspaceID: workspaceID}
		if err := rows.Scan(&x.Site, &x.ProfileID, &x.ProfileName, &x.ProfileTrashed, &x.UpdatedAt, &x.Notes, &x.Workflows); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) AddSiteNote(n SiteNote) (SiteNote, error) {
	n.ID = NewID("sn_", 8)
	n.CreatedAt = Now()
	n.UpdatedAt = n.CreatedAt
	res, err := s.db.Exec(`INSERT INTO site_notes (id, workspace_id, site, project_id, text, key_id, created_at, updated_at)
		SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE (SELECT count(*) FROM site_notes WHERE workspace_id = ? AND site = ?) < ? AND `+liveWorkspace,
		n.ID, n.WorkspaceID, n.Site, n.ProjectID, n.Text, n.KeyID, n.CreatedAt, n.UpdatedAt, n.WorkspaceID, n.Site, MaxSiteNotes, n.WorkspaceID)
	if err != nil {
		return n, err
	}
	if k, _ := res.RowsAffected(); k == 0 {
		if full, err := s.SiteFull(n.WorkspaceID, n.Site); err != nil || !full {
			return n, fmt.Errorf("workspace %s: %w", n.WorkspaceID, ErrNotFound)
		}
		return n, fmt.Errorf("%s has %d notes, as many as a site has: %w", n.Site, MaxSiteNotes, ErrLimit)
	}
	return n, nil
}

func (s *Store) SiteFull(workspaceID, site string) (bool, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM site_notes WHERE workspace_id = ? AND site = ?`, workspaceID, site).Scan(&n)
	return n >= MaxSiteNotes, err
}

const noteColumns = `id, workspace_id, site, project_id, text, key_id, created_at, updated_at`

func scanNote(row interface{ Scan(...any) error }) (SiteNote, error) {
	var n SiteNote
	err := row.Scan(&n.ID, &n.WorkspaceID, &n.Site, &n.ProjectID, &n.Text, &n.KeyID, &n.CreatedAt, &n.UpdatedAt)
	return n, err
}

func (s *Store) SiteNote(id string) (SiteNote, error) {
	n, err := scanNote(s.db.QueryRow(`SELECT `+noteColumns+` FROM site_notes WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return n, fmt.Errorf("note %s: %w", id, ErrNotFound)
	}
	return n, err
}

func (s *Store) SiteNotes(workspaceID, site, projectID string, all bool) ([]SiteNote, error) {
	rows, err := s.db.Query(`SELECT `+noteColumns+` FROM site_notes WHERE workspace_id = ? AND site = ? AND (? OR project_id IN ('', ?))
		ORDER BY project_id = '', created_at, id`, workspaceID, site, all, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteNote{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}

// EditSiteNote changes a note's text, and who wrote it to its editor (keyID, "" for the owner).
func (s *Store) EditSiteNote(id, text, keyID string) error {
	return affected(s.db.Exec(`UPDATE site_notes SET text = ?, key_id = ?, updated_at = ? WHERE id = ?`, text, keyID, Now(), id))
}

func (s *Store) DeleteSiteNote(id string) error {
	return affected(s.db.Exec(`DELETE FROM site_notes WHERE id = ?`, id))
}

type SavedReplay struct {
	Replay
	FirstBefore, FirstAfter string
	ProjectID               string
}

func (s *Store) SavedReplays(workspaceID string) ([]SavedReplay, error) {
	rows, err := s.db.Query(`SELECT r.session_id, r.workspace_id, r.started_at, r.last_at, r.saved_at, r.steps, r.bytes, r.name,
			coalesce(f.url_before, ''), coalesce(f.url_after, ''), coalesce(x.project_id, '')
		FROM replays r
		LEFT JOIN replay_steps f ON f.session_id = r.session_id AND f.n = (SELECT min(n) FROM replay_steps WHERE session_id = r.session_id)
		LEFT JOIN sessions x ON x.id = r.session_id
		WHERE r.workspace_id = ? AND r.saved_at > 0 ORDER BY r.saved_at DESC, r.session_id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SavedReplay{}
	for rows.Next() {
		var x SavedReplay
		if err := rows.Scan(&x.SessionID, &x.WorkspaceID, &x.StartedAt, &x.LastAt, &x.SavedAt, &x.Steps, &x.Bytes, &x.Name, &x.FirstBefore, &x.FirstAfter, &x.ProjectID); err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

type ProjectSummary struct {
	Project
	Open      int   // its sessions that are not closed
	Sessions  int   // all its sessions the store still has
	Workflows int   // its own workflows
	Notes     int   // notes for it alone
	LastUsed  int64 // its newest session's last use, 0 for none
}

func (s *Store) Projects(workspaceID string) ([]ProjectSummary, error) {
	rows, err := s.db.Query(`SELECT p.id, p.workspace_id, p.path, p.name, p.remote, p.created_at,
			(SELECT count(*) FROM sessions x WHERE x.project_id = p.id AND x.state != ?),
			(SELECT count(*) FROM sessions x WHERE x.project_id = p.id),
			(SELECT count(*) FROM workflows w WHERE w.project_id = p.id),
			(SELECT count(*) FROM site_notes n WHERE n.project_id = p.id),
			coalesce((SELECT max(last_used_at) FROM sessions x WHERE x.project_id = p.id), 0) AS used
		FROM projects p WHERE p.workspace_id = ? ORDER BY used DESC, p.name, p.id`, StateClosed, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProjectSummary{}
	for rows.Next() {
		var p ProjectSummary
		if err := rows.Scan(&p.ID, &p.WorkspaceID, &p.Path, &p.Name, &p.Remote, &p.CreatedAt, &p.Open, &p.Sessions, &p.Workflows, &p.Notes, &p.LastUsed); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) ProjectSessions(projectID string, limit int) ([]Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionColumns+` FROM sessions WHERE project_id = ? ORDER BY state = ?, last_used_at DESC, id LIMIT ?`, projectID, StateClosed, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Session{}
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) ProjectWorkflows(projectID string) ([]Workflow, error) {
	rows, err := s.db.Query(`SELECT `+workflowColumns+` FROM workflows w WHERE w.project_id = ? ORDER BY w.site, w.name`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Workflow{}
	for rows.Next() {
		w, err := scanWorkflow(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) ProjectNotes(projectID string) ([]SiteNote, error) {
	rows, err := s.db.Query(`SELECT `+noteColumns+` FROM site_notes WHERE project_id = ? ORDER BY site, created_at, id`, projectID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SiteNote{}
	for rows.Next() {
		n, err := scanNote(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, n)
	}
	return out, rows.Err()
}
