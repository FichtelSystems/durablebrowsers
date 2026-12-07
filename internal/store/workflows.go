package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

// A step takes its value from value or from a parameter of its version (param, NULL for none), never both.
const workflowsStep = `CREATE TABLE workflows (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		site TEXT NOT NULL,
		project_id TEXT NOT NULL DEFAULT '',
		version INTEGER NOT NULL DEFAULT 1,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX workflows_name ON workflows (workspace_id, site, project_id, name COLLATE NOCASE);
	CREATE TABLE workflow_versions (
		workflow_id TEXT NOT NULL REFERENCES workflows(id) ON DELETE CASCADE,
		version INTEGER NOT NULL CHECK (version >= 1),
		created_at INTEGER NOT NULL,
		key_id TEXT NOT NULL DEFAULT '',
		client TEXT NOT NULL DEFAULT '',
		note TEXT NOT NULL DEFAULT '',
		from_session TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (workflow_id, version)
	);
	CREATE TABLE workflow_params (
		workflow_id TEXT NOT NULL,
		version INTEGER NOT NULL,
		name TEXT NOT NULL,
		kind TEXT NOT NULL,
		about TEXT NOT NULL DEFAULT '',
		default_value TEXT NOT NULL DEFAULT '',
		PRIMARY KEY (workflow_id, version, name),
		FOREIGN KEY (workflow_id, version) REFERENCES workflow_versions(workflow_id, version) ON DELETE CASCADE
	);
	CREATE TABLE workflow_steps (
		workflow_id TEXT NOT NULL,
		version INTEGER NOT NULL,
		n INTEGER NOT NULL CHECK (n >= 1),
		tool TEXT NOT NULL,
		locator TEXT NOT NULL DEFAULT '',
		value TEXT NOT NULL DEFAULT '',
		param TEXT,
		secret TEXT NOT NULL DEFAULT '',
		options TEXT NOT NULL DEFAULT '',
		expect TEXT NOT NULL DEFAULT '',
		line TEXT NOT NULL DEFAULT '',
		from_step INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (workflow_id, version, n),
		FOREIGN KEY (workflow_id, version) REFERENCES workflow_versions(workflow_id, version) ON DELETE CASCADE,
		FOREIGN KEY (workflow_id, version, param) REFERENCES workflow_params(workflow_id, version, name),
		CHECK (param IS NULL OR value = ''),
		CHECK (secret = '' OR (tool = 'browser_fill_secret' AND param IS NULL)),
		CHECK (tool != 'browser_fill_secret' OR (value = '' AND (secret != '' OR param IS NOT NULL)))
	);`

const (
	ParamText   = "text"
	ParamSecret = "secret"
)

type Workflow struct {
	ID          string
	WorkspaceID string
	Name        string
	Site        string // the host it starts on, "git.example" or "127.0.0.1:8080"
	ProjectID   string // "" for none
	Version     int    // the newest version, the one that runs
	CreatedAt   int64
	UpdatedAt   int64
	Steps       int
	Params      []string
}

// WorkflowVersion is one version of a workflow's steps, never changed once written.
type WorkflowVersion struct {
	WorkflowID  string
	Version     int
	CreatedAt   int64
	KeyID       string // the key that saved it, "" for the owner
	Client      string // its client label, "owner" for the owner
	Note        string // what changed, as its saver said it
	FromSession string // the session whose replay it was saved from, "" for none
	Params      []WorkflowParam
	Steps       []WorkflowStep
	StepCount   int // with a list of versions, which reads no steps
}

type WorkflowParam struct {
	Name    string
	Kind    string // ParamText or ParamSecret
	About   string
	Default string // "" for none; for a secret parameter a secret's name
}

type WorkflowStep struct {
	N        int
	Tool     string
	Locator  string // JSON, "" for none
	Value    string
	Param    string // "" for none
	Secret   string // a secret's name, for a fill of a secret
	Options  string // JSON, "" for none
	Expect   string // JSON, "" for none
	Line     string // the element as the replay's snapshot named it
	FromStep int    // the replay's step it was made from, 0 for none
}

var ErrStale = errors.New("the workflow has a newer version: read it and save again")

func (s *Store) CreateWorkflow(w Workflow, v WorkflowVersion) (Workflow, error) {
	if w.ID == "" {
		w.ID = NewID("w_", 8)
	}
	now := Now()
	w.Version, w.CreatedAt, w.UpdatedAt = 1, now, now
	tx, err := s.db.Begin()
	if err != nil {
		return w, err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO workflows (id, workspace_id, name, site, project_id, version, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 1, ?, ?)`,
		w.ID, w.WorkspaceID, w.Name, w.Site, w.ProjectID, now, now)
	if cols, ok := taken(err); ok && strings.Contains(cols, "workflows.name") {
		return w, fmt.Errorf("workflow %q on %s: %w", w.Name, w.Site, ErrExists)
	}
	if err != nil {
		return w, err
	}
	v.WorkflowID, v.Version, v.CreatedAt = w.ID, 1, now
	if err := insertVersion(tx, v); err != nil {
		return w, err
	}
	if err := tx.Commit(); err != nil {
		return w, err
	}
	w.Steps = len(v.Steps)
	w.Params = paramNames(v.Params)
	return w, nil
}

func (s *Store) AddWorkflowVersion(id string, base int, v WorkflowVersion) (int, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := Now()
	res, err := tx.Exec(`UPDATE workflows SET version = version + 1, updated_at = ? WHERE id = ? AND version = ?`, now, id, base)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		var cur int
		if err := tx.QueryRow(`SELECT version FROM workflows WHERE id = ?`, id).Scan(&cur); errors.Is(err, sql.ErrNoRows) {
			return 0, fmt.Errorf("workflow %s: %w", id, ErrNotFound)
		} else if err != nil {
			return 0, err
		}
		return 0, fmt.Errorf("version %d is not the newest, %d is: %w", base, cur, ErrStale)
	}
	v.WorkflowID, v.Version, v.CreatedAt = id, base+1, now
	if err := insertVersion(tx, v); err != nil {
		return 0, err
	}
	return v.Version, tx.Commit()
}

func insertVersion(tx *sql.Tx, v WorkflowVersion) error {
	if _, err := tx.Exec(`INSERT INTO workflow_versions (workflow_id, version, created_at, key_id, client, note, from_session) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		v.WorkflowID, v.Version, v.CreatedAt, v.KeyID, v.Client, v.Note, v.FromSession); err != nil {
		return err
	}
	for _, p := range v.Params {
		if _, err := tx.Exec(`INSERT INTO workflow_params (workflow_id, version, name, kind, about, default_value) VALUES (?, ?, ?, ?, ?, ?)`,
			v.WorkflowID, v.Version, p.Name, p.Kind, p.About, p.Default); err != nil {
			if _, ok := taken(err); ok {
				return fmt.Errorf("parameter %q twice: %w", p.Name, ErrExists)
			}
			return err
		}
	}
	for i, st := range v.Steps {
		var param any
		if st.Param != "" {
			param = st.Param
		}
		if _, err := tx.Exec(`INSERT INTO workflow_steps (workflow_id, version, n, tool, locator, value, param, secret, options, expect, line, from_step)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			v.WorkflowID, v.Version, i+1, st.Tool, st.Locator, st.Value, param, st.Secret, st.Options, st.Expect, st.Line, st.FromStep); err != nil {
			return fmt.Errorf("step %d: %w", i+1, err)
		}
	}
	return nil
}

func paramNames(ps []WorkflowParam) []string {
	out := make([]string, 0, len(ps))
	for _, p := range ps {
		out = append(out, p.Name)
	}
	return out
}

const workflowColumns = `w.id, w.workspace_id, w.name, w.site, w.project_id, w.version, w.created_at, w.updated_at,
	(SELECT count(*) FROM workflow_steps s WHERE s.workflow_id = w.id AND s.version = w.version),
	(SELECT coalesce(group_concat(name, char(10)), '') FROM (SELECT name FROM workflow_params p WHERE p.workflow_id = w.id AND p.version = w.version ORDER BY name))`

func scanWorkflow(row interface{ Scan(...any) error }) (Workflow, error) {
	var w Workflow
	var params string
	err := row.Scan(&w.ID, &w.WorkspaceID, &w.Name, &w.Site, &w.ProjectID, &w.Version, &w.CreatedAt, &w.UpdatedAt, &w.Steps, &params)
	w.Params = []string{}
	if params != "" {
		w.Params = strings.Split(params, "\n")
	}
	return w, err
}

func (s *Store) Workflow(id string) (Workflow, error) {
	w, err := scanWorkflow(s.db.QueryRow(`SELECT `+workflowColumns+` FROM workflows w WHERE w.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return w, fmt.Errorf("workflow %s: %w", id, ErrNotFound)
	}
	return w, err
}

func (s *Store) Workflows(workspaceID, site string) ([]Workflow, error) {
	q := `SELECT ` + workflowColumns + ` FROM workflows w WHERE w.workspace_id = ?`
	args := []any{workspaceID}
	if site != "" {
		q += ` AND w.site = ?`
		args = append(args, site)
	}
	rows, err := s.db.Query(q+` ORDER BY w.site, w.project_id = '', w.name, w.project_id`, args...)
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

func (s *Store) RenameWorkflow(id, name string) error {
	res, err := s.db.Exec(`UPDATE workflows SET name = ?, updated_at = ? WHERE id = ?`, name, Now(), id)
	if cols, ok := taken(err); ok && strings.Contains(cols, "workflows.name") {
		return fmt.Errorf("workflow %q: %w", name, ErrExists)
	}
	return affected(res, err)
}

func (s *Store) DeleteWorkflow(id string) error {
	return affected(s.db.Exec(`DELETE FROM workflows WHERE id = ?`, id))
}

func (s *Store) WorkflowVersions(id string) ([]WorkflowVersion, error) {
	rows, err := s.db.Query(`SELECT v.workflow_id, v.version, v.created_at, v.key_id, v.client, v.note, v.from_session,
		(SELECT count(*) FROM workflow_steps s WHERE s.workflow_id = v.workflow_id AND s.version = v.version)
		FROM workflow_versions v WHERE v.workflow_id = ? ORDER BY v.version DESC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []WorkflowVersion{}
	for rows.Next() {
		var v WorkflowVersion
		if err := rows.Scan(&v.WorkflowID, &v.Version, &v.CreatedAt, &v.KeyID, &v.Client, &v.Note, &v.FromSession, &v.StepCount); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

func (s *Store) WorkflowVersionOf(id string, version int) (WorkflowVersion, error) {
	var v WorkflowVersion
	if version == 0 {
		if err := s.db.QueryRow(`SELECT version FROM workflows WHERE id = ?`, id).Scan(&version); errors.Is(err, sql.ErrNoRows) {
			return v, fmt.Errorf("workflow %s: %w", id, ErrNotFound)
		} else if err != nil {
			return v, err
		}
	}
	err := s.db.QueryRow(`SELECT workflow_id, version, created_at, key_id, client, note, from_session FROM workflow_versions WHERE workflow_id = ? AND version = ?`, id, version).
		Scan(&v.WorkflowID, &v.Version, &v.CreatedAt, &v.KeyID, &v.Client, &v.Note, &v.FromSession)
	if errors.Is(err, sql.ErrNoRows) {
		return v, fmt.Errorf("version %d of workflow %s: %w", version, id, ErrNotFound)
	}
	if err != nil {
		return v, err
	}
	prows, err := s.db.Query(`SELECT name, kind, about, default_value FROM workflow_params WHERE workflow_id = ? AND version = ? ORDER BY name`, id, version)
	if err != nil {
		return v, err
	}
	defer prows.Close()
	v.Params = []WorkflowParam{}
	for prows.Next() {
		var p WorkflowParam
		if err := prows.Scan(&p.Name, &p.Kind, &p.About, &p.Default); err != nil {
			return v, err
		}
		v.Params = append(v.Params, p)
	}
	if err := prows.Err(); err != nil {
		return v, err
	}
	srows, err := s.db.Query(`SELECT n, tool, locator, value, coalesce(param, ''), secret, options, expect, line, from_step
		FROM workflow_steps WHERE workflow_id = ? AND version = ? ORDER BY n`, id, version)
	if err != nil {
		return v, err
	}
	defer srows.Close()
	v.Steps = []WorkflowStep{}
	for srows.Next() {
		var st WorkflowStep
		if err := srows.Scan(&st.N, &st.Tool, &st.Locator, &st.Value, &st.Param, &st.Secret, &st.Options, &st.Expect, &st.Line, &st.FromStep); err != nil {
			return v, err
		}
		v.Steps = append(v.Steps, st)
	}
	v.StepCount = len(v.Steps)
	return v, srows.Err()
}
