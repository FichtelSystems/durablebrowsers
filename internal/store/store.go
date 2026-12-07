// Package store is the daemon's database.
package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/address"
	_ "modernc.org/sqlite"
)

var (
	ErrNotFound      = errors.New("not found")
	ErrExists        = errors.New("already exists")
	ErrLastWorkspace = errors.New("the daemon keeps one workspace at least: make another before deleting this one")
)

const (
	StateStarting   = "starting"
	StateLive       = "live"
	StateHibernated = "hibernated"
	StateClosed     = "closed"
	StateFailed     = "failed"
)

const (
	KindTab     = "tab"     // a context in the shared browser
	KindBrowser = "browser" // a browser of its own on a profile folder
)

const (
	// ModeFull keeps a whole Chrome profile folder.
	ModeFull = "full"
	// ModeLight keeps cookies, localStorage and IndexedDB in a sealed file.
	ModeLight = "light"
)

func ValidMode(mode string) bool { return mode == ModeFull || mode == ModeLight }

type Workspace struct {
	ID        string
	Name      string
	ManagedBy string // the key of the app that created it, empty for the owner's
	Settings  string
	Narrowing string
	CreatedAt int64
}

const (
	KeyWorkspace = "workspace"
	KeyApp       = "app"
)

const (
	RoleControl = "control"
	RoleView    = "view"
)

// Hash is the SHA-256 of its secret.
type Key struct {
	ID             string
	Kind           string // KeyWorkspace or KeyApp; empty is KeyWorkspace when it is made
	WorkspaceID    string // empty for an app key
	Name           string
	Limits         string
	Tools          string
	Role           string
	CDP            bool
	DefaultProfile string
	Hash           []byte
	// ExpiresAt is when the key stops working, 0 for never.
	ExpiresAt int64
	// PrevHash is the hash of the secret a rotation replaced, which works until PrevUntil as well.
	PrevHash   []byte
	PrevUntil  int64
	CreatedAt  int64
	LastUsedAt int64
	RevokedAt  int64
}

// Which secret it takes is package keys's to say.
func (k Key) Valid(at int64) bool { return k.RevokedAt == 0 && (k.ExpiresAt == 0 || at < k.ExpiresAt) }

// PublicKey is the page's signing key (an ECDSA P-256 key as SPKI DER), whose private half never leaves the page.
type Login struct {
	ID         string
	Hash       []byte
	PublicKey  []byte
	Addr       string
	MadeBy     string // "page" or "window"
	CreatedAt  int64
	LastUsedAt int64
	EndsAt     int64
	RevokedAt  int64
}

func (l Login) Valid(at int64) bool { return l.RevokedAt == 0 && at < l.EndsAt }

type Profile struct {
	ID          string
	WorkspaceID string
	Name        string
	Mode        string // ModeFull or ModeLight
	CreatedAt   int64
	LastUsedAt  int64
	TrashedAt   int64 // 0 unless it is in the trash
	Settings    string
}

type Session struct {
	ID          string
	WorkspaceID string
	ProfileID   string // empty for an ephemeral session
	Name        string // empty when unnamed, else unique among the workspace's open sessions
	KeyID       string // who holds it; empty when the owner opened it
	Client      string
	ProjectID   string // the holder's project, empty for none
	Agent       string // the holder's program
	Kind        string
	State       string
	Reason      string
	URL         string
	Title       string
	LastAction  string
	CreatedAt   int64
	LastUsedAt  int64
	ClosedAt    int64
	Viewport    string
	By          Actor
	ByAt        int64
	Keep        bool
	Motion      string
	Light       string
	ForkOf      string
}

type Actor struct {
	KeyID     string // empty for the owner
	Client    string
	Agent     string
	ProjectID string
}

func (a Actor) Zero() bool { return a == Actor{} }

func (a Actor) SameClient(b Actor) bool {
	return a.KeyID == b.KeyID && a.Client == b.Client && a.ProjectID == b.ProjectID
}

func (x Session) Holder() Actor {
	return Actor{KeyID: x.KeyID, Client: x.Client, Agent: x.Agent, ProjectID: x.ProjectID}
}

type Project struct {
	ID          string
	WorkspaceID string
	Path        string
	Name        string
	Remote      string // the repository's remote, empty when none was sent
	CreatedAt   int64
}

type Client struct {
	WorkspaceID string
	KeyID       string
	Label       string
	ProjectID   string
	Agent       string
	SessionID   string // empty when it has no current session
	LastCallAt  int64
}

type Event struct {
	ID          int64 // set by the store; newest is largest
	At          int64
	WorkspaceID string
	SessionID   string
	Kind        string // "call", "lifecycle", "janitor"
	Actor       string // key id and client, or "owner", or "daemon"
	Text        string // a call's first result line, or what happened
	Millis      int64

	KeyID, Client, ProjectID, Agent string
	Tool, Args                      string
	Size                            int64
	Failed                          bool
	Rule                            string
	Item                            string
	State                           string
}

const (
	EventCall      = "call"
	EventLifecycle = "lifecycle"
	EventJanitor   = "janitor"
	EventNeedsYou  = "needsyou"
	EventStopped   = "stopped"
)

type Store struct {
	db    *gatedDB
	ws    rowCache[Workspace]
	pr    rowCache[Profile]
	sx    rowCache[Session]
	batch batcher
	// afterQueue is a test's hook between a queued write and the forgetting of the rows it changes.
	afterQueue func()
}

var migrations = []string{
	`CREATE TABLE workspaces (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL UNIQUE,
		managed_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	CREATE TABLE keys (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		hash BLOB NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0,
		revoked_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE TABLE profiles (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		mode TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0,
		UNIQUE (workspace_id, name)
	);
	CREATE TABLE sessions (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		profile_id TEXT NOT NULL DEFAULT '',
		name TEXT NOT NULL DEFAULT '',
		key_id TEXT NOT NULL DEFAULT '',
		client TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		state TEXT NOT NULL,
		reason TEXT NOT NULL DEFAULT '',
		url TEXT NOT NULL DEFAULT '',
		title TEXT NOT NULL DEFAULT '',
		last_action TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL,
		closed_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX sessions_open ON sessions (workspace_id, state, last_used_at);
	CREATE TABLE events (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		at INTEGER NOT NULL,
		workspace_id TEXT NOT NULL,
		session_id TEXT NOT NULL DEFAULT '',
		kind TEXT NOT NULL,
		actor TEXT NOT NULL DEFAULT '',
		text TEXT NOT NULL,
		millis INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX events_session ON events (session_id, id);
	CREATE INDEX events_workspace ON events (workspace_id, id);`,

	// Data of version 1 may hold a second one from a race.
	`UPDATE sessions SET state = 'closed', reason = 'a second open session on its profile', closed_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
		WHERE profile_id != '' AND state != 'closed' AND EXISTS (SELECT 1 FROM sessions o WHERE o.profile_id = sessions.profile_id AND o.state != 'closed'
			AND (o.last_used_at > sessions.last_used_at OR (o.last_used_at = sessions.last_used_at AND o.id > sessions.id)));
	UPDATE sessions SET state = 'closed', reason = 'a second open session of its name', closed_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000
		WHERE name != '' AND state != 'closed' AND EXISTS (SELECT 1 FROM sessions o WHERE o.workspace_id = sessions.workspace_id AND o.name = sessions.name AND o.state != 'closed'
			AND (o.last_used_at > sessions.last_used_at OR (o.last_used_at = sessions.last_used_at AND o.id > sessions.id)));
	CREATE UNIQUE INDEX sessions_profile ON sessions (profile_id) WHERE profile_id != '' AND state != 'closed';
	CREATE UNIQUE INDEX sessions_name ON sessions (workspace_id, name) WHERE name != '' AND state != 'closed';`,

	// A deleted workspace's name and a trashed profile's name are free again, so the names are unique among the others only.
	`CREATE TABLE workspaces_new (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		managed_by TEXT NOT NULL DEFAULT '',
		settings TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL,
		deleted_at INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO workspaces_new (id, name, managed_by, created_at) SELECT id, name, managed_by, created_at FROM workspaces;
	DROP TABLE workspaces;
	ALTER TABLE workspaces_new RENAME TO workspaces;
	CREATE UNIQUE INDEX workspaces_name ON workspaces (name) WHERE deleted_at = 0;
	CREATE TABLE profiles_new (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		mode TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0,
		trashed_at INTEGER NOT NULL DEFAULT 0
	);
	INSERT INTO profiles_new (id, workspace_id, name, mode, created_at, last_used_at) SELECT id, workspace_id, name, mode, created_at, last_used_at FROM profiles;
	DROP TABLE profiles;
	ALTER TABLE profiles_new RENAME TO profiles;
	CREATE UNIQUE INDEX profiles_name ON profiles (workspace_id, name) WHERE trashed_at = 0;`,

	`ALTER TABLE sessions ADD COLUMN viewport TEXT NOT NULL DEFAULT '';`,

	`CREATE TABLE logins (
		id TEXT PRIMARY KEY,
		hash BLOB NOT NULL,
		made_by TEXT NOT NULL,
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0,
		ends_at INTEGER NOT NULL,
		revoked_at INTEGER NOT NULL DEFAULT 0
	);`,

	`CREATE TABLE projects (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		path TEXT NOT NULL,
		name TEXT NOT NULL,
		remote TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL
	);
	CREATE UNIQUE INDEX projects_path ON projects (workspace_id, path);
	CREATE TABLE clients (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		key_id TEXT NOT NULL,
		label TEXT NOT NULL,
		project_id TEXT NOT NULL DEFAULT '',
		agent TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		last_call_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (workspace_id, key_id, label)
	);
	ALTER TABLE sessions ADD COLUMN project_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN agent TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN by_key_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN by_client TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN by_agent TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN by_project_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE sessions ADD COLUMN by_at INTEGER NOT NULL DEFAULT 0;`,

	`ALTER TABLE profiles ADD COLUMN settings TEXT NOT NULL DEFAULT '{}';`,

	`ALTER TABLE events ADD COLUMN key_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN client TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN project_id TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN agent TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN tool TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN args TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN size INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN failed INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE events ADD COLUMN rule TEXT NOT NULL DEFAULT '';
	CREATE INDEX events_project ON events (project_id, id) WHERE project_id != '';
	-- A call event written before this step is "tool" or "tool failed: <first line>", and
	-- the line was never cleaned. A call event now holds the tool, a reason or
	-- an origin and no free text, and no host can be told from the old line
	-- safely: keep the tool and that it failed; the text is "failed" or empty.
	-- (secure_delete is on for the connection, so that the old text is
	-- overwritten, and the migration checkpoints the log when it is done.)
	UPDATE events SET tool = substr(text, 1, instr(text || ' ', ' ') - 1),
		failed = instr(text, ' failed: ') > 0,
		text = CASE WHEN instr(text, ' failed: ') > 0 THEN 'failed' ELSE '' END,
		args = ''
		WHERE kind = 'call';`,

	`CREATE TABLE saved_tabs (
		session_id TEXT PRIMARY KEY REFERENCES sessions(id) ON DELETE CASCADE,
		tab TEXT NOT NULL,
		saved_at INTEGER NOT NULL
	);`,

	`CREATE TABLE keys_new (
		id TEXT PRIMARY KEY,
		kind TEXT NOT NULL DEFAULT 'workspace' CHECK (kind IN ('workspace', 'app')),
		workspace_id TEXT REFERENCES workspaces(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		hash BLOB NOT NULL,
		limits TEXT NOT NULL DEFAULT '{}',
		created_at INTEGER NOT NULL,
		last_used_at INTEGER NOT NULL DEFAULT 0,
		revoked_at INTEGER NOT NULL DEFAULT 0,
		CHECK ((kind = 'workspace' AND workspace_id IS NOT NULL AND limits = '{}') OR (kind = 'app' AND workspace_id IS NULL))
	);
	INSERT INTO keys_new (id, kind, workspace_id, name, hash, created_at, last_used_at, revoked_at)
		SELECT id, 'workspace', workspace_id, name, hash, created_at, last_used_at, revoked_at FROM keys;
	DROP TABLE keys;
	ALTER TABLE keys_new RENAME TO keys;
	CREATE INDEX workspaces_managed ON workspaces (managed_by) WHERE managed_by != '';`,

	`ALTER TABLE sessions ADD COLUMN keep INTEGER NOT NULL DEFAULT 0;
	UPDATE sessions SET keep = 1 WHERE state = 'hibernated' AND reason LIKE 'closed by %';`,

	// The secret is kept as its SHA-256, which is also what signs (package keys).
	`CREATE TABLE webhooks (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		url TEXT NOT NULL,
		hash BLOB NOT NULL,
		types TEXT NOT NULL DEFAULT '',
		created_by TEXT NOT NULL DEFAULT '',
		created_at INTEGER NOT NULL,
		cursor INTEGER NOT NULL DEFAULT 0,
		failures INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT '',
		last_sent_at INTEGER NOT NULL DEFAULT 0,
		paused_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX webhooks_workspace ON webhooks (workspace_id);
	ALTER TABLE events ADD COLUMN item TEXT NOT NULL DEFAULT '';
	ALTER TABLE events ADD COLUMN state TEXT NOT NULL DEFAULT '';`,

	`ALTER TABLE sessions ADD COLUMN motion TEXT NOT NULL DEFAULT '';`,

	`CREATE TABLE view_tokens (
		id TEXT PRIMARY KEY,
		session_id TEXT NOT NULL REFERENCES sessions(id) ON DELETE CASCADE,
		key_id TEXT NOT NULL DEFAULT '',
		login_id TEXT NOT NULL DEFAULT '',
		hash BLOB NOT NULL,
		created_at INTEGER NOT NULL,
		ends_at INTEGER NOT NULL,
		revoked_at INTEGER NOT NULL DEFAULT 0
	);
	CREATE INDEX view_tokens_session ON view_tokens (session_id);
	CREATE TABLE daemon_settings (
		name TEXT PRIMARY KEY,
		value TEXT NOT NULL
	);`,

	// An address a session stored may carry a login (user:password@).
	stripLoginsStep,

	`ALTER TABLE keys ADD COLUMN tools TEXT NOT NULL DEFAULT 'core';
	UPDATE keys SET tools = 'full';`,

	// A rotation keeps the hash of the secret it replaced, which works until prev_until.
	`ALTER TABLE keys ADD COLUMN role TEXT NOT NULL DEFAULT 'control'
		CHECK (role = 'control' OR (role = 'view' AND kind = 'workspace'));
	ALTER TABLE keys ADD COLUMN expires_at INTEGER NOT NULL DEFAULT 0;
	ALTER TABLE keys ADD COLUMN prev_hash BLOB NOT NULL DEFAULT x'';
	ALTER TABLE keys ADD COLUMN prev_until INTEGER NOT NULL DEFAULT 0;`,

	`CREATE TABLE secrets (
		id TEXT PRIMARY KEY,
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		name TEXT NOT NULL,
		sites TEXT NOT NULL DEFAULT '[]',
		kind TEXT NOT NULL DEFAULT 'password' CHECK (kind IN ('password', 'text')),
		seal TEXT NOT NULL,
		sealed BLOB NOT NULL,
		has_value INTEGER NOT NULL DEFAULT 0,
		has_code INTEGER NOT NULL DEFAULT 0,
		created_at INTEGER NOT NULL,
		updated_at INTEGER NOT NULL,
		used_at INTEGER NOT NULL DEFAULT 0,
		uses INTEGER NOT NULL DEFAULT 0
	);
	CREATE UNIQUE INDEX secrets_name ON secrets (workspace_id, name);`,
	`ALTER TABLE workspaces ADD COLUMN narrowing TEXT NOT NULL DEFAULT '{}';`,

	`ALTER TABLE keys ADD COLUMN cdp INTEGER NOT NULL DEFAULT 0
		CHECK (cdp = 0 OR (cdp = 1 AND role = 'control'));`,

	replaysStep,

	`CREATE TABLE clients_new (
		workspace_id TEXT NOT NULL REFERENCES workspaces(id) ON DELETE CASCADE,
		key_id TEXT NOT NULL,
		label TEXT NOT NULL,
		project_id TEXT NOT NULL DEFAULT '',
		agent TEXT NOT NULL DEFAULT '',
		session_id TEXT NOT NULL DEFAULT '',
		last_call_at INTEGER NOT NULL DEFAULT 0,
		PRIMARY KEY (workspace_id, key_id, label, project_id)
	);
	INSERT INTO clients_new (workspace_id, key_id, label, project_id, agent, session_id, last_call_at)
		SELECT workspace_id, key_id, label, project_id, agent, session_id, last_call_at FROM clients;
	DROP TABLE clients;
	ALTER TABLE clients_new RENAME TO clients;`,

	`ALTER TABLE logins ADD COLUMN public_key BLOB NOT NULL DEFAULT x'';
	ALTER TABLE logins ADD COLUMN addr TEXT NOT NULL DEFAULT '';
	UPDATE logins SET revoked_at = CAST(strftime('%s', 'now') AS INTEGER) * 1000 WHERE revoked_at = 0;`,

	`ALTER TABLE keys ADD COLUMN default_profile TEXT NOT NULL DEFAULT '';`,

	`ALTER TABLE sessions ADD COLUMN light TEXT NOT NULL DEFAULT '';`,

	workflowsStep,

	`ALTER TABLE replays ADD COLUMN name TEXT NOT NULL DEFAULT '';`,

	sitesStep,

	packsStep,

	`ALTER TABLE sessions ADD COLUMN fork_of TEXT NOT NULL DEFAULT '';`,
}

const stripLoginsStep = `SELECT 'strip logins from addresses';`

var goSteps = map[string]func(context.Context, *sql.Tx) error{
	stripLoginsStep: stripLogins,
}

func stripLogins(ctx context.Context, tx *sql.Tx) error {
	type fix struct{ id, value string }
	collect := func(query string, clean func(string) string) ([]fix, error) {
		rows, err := tx.QueryContext(ctx, query)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		var out []fix
		for rows.Next() {
			var id, v string
			if err := rows.Scan(&id, &v); err != nil {
				return nil, err
			}
			if c := clean(v); c != v {
				out = append(out, fix{id, c})
			}
		}
		return out, rows.Err()
	}
	sessions, err := collect(`SELECT id, url FROM sessions WHERE url LIKE '%@%'`, address.Bare)
	if err != nil {
		return err
	}
	for _, f := range sessions {
		if _, err := tx.ExecContext(ctx, `UPDATE sessions SET url = ? WHERE id = ?`, f.value, f.id); err != nil {
			return err
		}
	}
	tabs, err := collect(`SELECT session_id, tab FROM saved_tabs WHERE tab LIKE '%@%'`, bareTab)
	if err != nil {
		return err
	}
	for _, f := range tabs {
		if _, err := tx.ExecContext(ctx, `UPDATE saved_tabs SET tab = ? WHERE session_id = ?`, f.value, f.id); err != nil {
			return err
		}
	}
	return nil
}

func bareTab(tab string) string {
	var m map[string]json.RawMessage
	if json.Unmarshal([]byte(tab), &m) != nil {
		return tab
	}
	changed := false
	var u string
	if json.Unmarshal(m["url"], &u) == nil && address.Bare(u) != u {
		if raw, err := json.Marshal(address.Bare(u)); err == nil {
			m["url"], changed = raw, true
		}
	}
	var others []json.RawMessage
	if json.Unmarshal(m["others"], &others) == nil {
		moved := false
		for i, o := range others {
			if b := bareTab(string(o)); b != string(o) {
				others[i], moved = json.RawMessage(b), true
			}
		}
		if raw, err := json.Marshal(others); err == nil && moved {
			m["others"], changed = raw, true
		}
	}
	if !changed {
		return tab
	}
	out, err := json.Marshal(m)
	if err != nil {
		return tab
	}
	return string(out)
}

func Open(path string) (*Store, error) { return open(path, migrations) }

func open(path string, steps []string) (*Store, error) {
	dsn := "file:" + path + "?_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)&_pragma=synchronous(NORMAL)&_pragma=secure_delete(1)"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &Store{}
	s.db = &gatedDB{raw: db, b: &s.batch}
	if err := s.migrate(steps); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: %s: %w", path, err)
	}
	return s, nil
}

func (s *Store) Close() error {
	err := s.db.Close()
	s.ws.drop()
	s.pr.drop()
	s.sx.drop()
	return err
}

func (s *Store) migrate(steps []string) error {
	ctx := context.Background()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	var version int
	if err := conn.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil {
		return err
	}
	if version > len(steps) {
		return fmt.Errorf("the database is of version %d, this binary knows %d: it is older than the data", version, len(steps))
	}
	if version == len(steps) {
		return nil
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return err
	}
	for i := version; i < len(steps); i++ {
		if err := step(ctx, conn, steps[i], i+1, goSteps[steps[i]]); err != nil {
			_, _ = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`)
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	if _, err = conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return err
	}
	_, _ = conn.ExecContext(ctx, `PRAGMA wal_checkpoint(TRUNCATE)`)
	return nil
}

func step(ctx context.Context, conn *sql.Conn, statements string, version int, after func(context.Context, *sql.Tx) error) error {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, statements); err != nil {
		return err
	}
	if after != nil {
		if err := after(ctx, tx); err != nil {
			return err
		}
	}
	broken, err := tx.QueryContext(ctx, `PRAGMA foreign_key_check`)
	if err != nil {
		return err
	}
	orphan := broken.Next()
	if err := broken.Err(); err != nil {
		broken.Close()
		return err
	}
	broken.Close()
	if orphan {
		return errors.New("it leaves rows that refer to nothing")
	}
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, version)); err != nil {
		return err
	}
	return tx.Commit()
}

func Now() int64 { return time.Now().UnixMilli() }

const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"

func NewID(prefix string, n int) string {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		panic(err) // the system has no randomness: nothing here is safe to do
	}
	for i, b := range buf {
		buf[i] = alphabet[int(b)%len(alphabet)]
	}
	return prefix + string(buf)
}

// taken reports whether err is a unique index refusing a row, and which columns it is about ("sessions.id").
func taken(err error) (columns string, ok bool) {
	if err == nil {
		return "", false
	}
	_, columns, ok = strings.Cut(err.Error(), "UNIQUE constraint failed: ")
	columns, _, _ = strings.Cut(columns, " (")
	return columns, ok
}

func exists(err error) bool {
	_, ok := taken(err)
	return ok
}

func one(err error) error {
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// The name is unique among the workspaces that are not deleted.
func (s *Store) CreateWorkspace(name, managedBy string) (Workspace, error) {
	w := Workspace{ID: NewID("ws_", 8), Name: name, ManagedBy: managedBy, Settings: "{}", Narrowing: "{}", CreatedAt: Now()}
	_, err := s.db.Exec(`INSERT INTO workspaces (id, name, managed_by, created_at) VALUES (?, ?, ?, ?)`, w.ID, w.Name, w.ManagedBy, w.CreatedAt)
	if exists(err) {
		return Workspace{}, fmt.Errorf("workspace %q: %w", name, ErrExists)
	}
	return w, err
}

const workspaceColumns = `id, name, managed_by, settings, narrowing, created_at`

func scanWorkspace(row interface{ Scan(...any) error }) (Workspace, error) {
	var w Workspace
	err := row.Scan(&w.ID, &w.Name, &w.ManagedBy, &w.Settings, &w.Narrowing, &w.CreatedAt)
	return w, err
}

func (s *Store) Workspaces() ([]Workspace, error) {
	rows, err := s.db.Query(`SELECT ` + workspaceColumns + ` FROM workspaces WHERE deleted_at = 0 ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) Workspace(idOrName string) (Workspace, error) {
	if strings.HasPrefix(idOrName, "ws_") {
		w, gen, ok := s.ws.get(idOrName)
		if ok {
			return w, nil
		}
		w, err := scanWorkspace(s.db.QueryRow(`SELECT `+workspaceColumns+` FROM workspaces WHERE deleted_at = 0 AND id = ?`, idOrName))
		if err == nil {
			s.ws.put(idOrName, w, gen)
		}
		return w, one(err)
	}
	w, err := scanWorkspace(s.db.QueryRow(`SELECT `+workspaceColumns+` FROM workspaces WHERE deleted_at = 0 AND (id = ? OR name = ?) ORDER BY id = ? DESC LIMIT 1`, idOrName, idOrName, idOrName))
	return w, one(err)
}

// UpdateWorkspace renames a workspace and changes its settings in one step.
func (s *Store) UpdateWorkspace(id, name string, change func(settings string) (string, error)) (Workspace, error) {
	return s.UpdateWorkspaceLayers(id, name, func(settings, narrowing string) (string, string, error) {
		next, err := change(settings)
		return next, narrowing, err
	})
}

// UpdateWorkspaceLayers is UpdateWorkspace for a change that also touches the app's narrowing.
func (s *Store) UpdateWorkspaceLayers(id, name string, change func(settings, narrowing string) (string, string, error)) (Workspace, error) {
	s.ws.drop()
	defer s.ws.drop()
	tx, err := s.db.Begin()
	if err != nil {
		return Workspace{}, err
	}
	defer tx.Rollback()
	w, err := scanWorkspace(tx.QueryRow(`SELECT `+workspaceColumns+` FROM workspaces WHERE id = ? AND deleted_at = 0`, id))
	if err != nil {
		return Workspace{}, one(err)
	}
	if w.Settings, w.Narrowing, err = change(w.Settings, w.Narrowing); err != nil {
		return Workspace{}, err
	}
	if name != "" {
		w.Name = name
	}
	_, err = tx.Exec(`UPDATE workspaces SET name = ?, settings = ?, narrowing = ? WHERE id = ?`, w.Name, w.Settings, w.Narrowing, id)
	if exists(err) {
		return Workspace{}, fmt.Errorf("workspace %q: %w", name, ErrExists)
	}
	if err != nil {
		return Workspace{}, err
	}
	return w, tx.Commit()
}

func (s *Store) DeleteWorkspace(id string) error {
	s.ws.drop()
	defer s.ws.drop()
	s.pr.drop()
	defer s.pr.drop()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var others int
	if err := tx.QueryRow(`SELECT count(*) FROM workspaces WHERE deleted_at = 0 AND id != ?`, id).Scan(&others); err != nil {
		return err
	}
	now := Now()
	res, err := tx.Exec(`UPDATE workspaces SET deleted_at = ? WHERE id = ? AND deleted_at = 0`, now, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if others == 0 {
		return ErrLastWorkspace
	}
	if _, err := tx.Exec(`UPDATE keys SET revoked_at = ? WHERE workspace_id = ? AND revoked_at = 0`, now, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE profiles SET trashed_at = ? WHERE workspace_id = ? AND trashed_at = 0`, now, id); err != nil {
		return err
	}
	// Its webhooks go with it, and their secrets.
	if _, err := tx.Exec(`DELETE FROM webhooks WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM secrets WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM workflows WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM sites WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM site_notes WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM site_packs WHERE workspace_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) CreateKey(k Key) error { return s.createKey(k, "") }

func (s *Store) CreateManagedKey(k Key, app string) error {
	if app == "" {
		return fmt.Errorf("an app key: %w", ErrNotFound)
	}
	return s.createKey(k, app)
}

func (s *Store) createKey(k Key, app string) error {
	if k.Kind == "" {
		k.Kind = KeyWorkspace
	}
	if k.Limits == "" {
		k.Limits = "{}"
	}
	if k.Tools == "" {
		k.Tools = "core"
	}
	if k.Role == "" {
		k.Role = RoleControl
	}
	if k.Kind == KeyApp {
		_, err := s.db.Exec(`INSERT INTO keys (id, kind, workspace_id, name, hash, limits, tools, role, cdp, expires_at, created_at) VALUES (?, ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?)`,
			k.ID, k.Kind, k.Name, k.Hash, k.Limits, k.Tools, k.Role, k.CDP, k.ExpiresAt, k.CreatedAt)
		if exists(err) {
			return fmt.Errorf("key %s: %w", k.ID, ErrExists)
		}
		return err
	}
	res, err := s.db.Exec(`INSERT INTO keys (id, kind, workspace_id, name, hash, limits, tools, role, cdp, expires_at, created_at, default_profile)
		SELECT ?, ?, NULLIF(?, ''), ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM workspaces WHERE id = ? AND deleted_at = 0
			AND (? = '' OR (managed_by = ? AND EXISTS (SELECT 1 FROM keys a WHERE a.id = ? AND a.kind = 'app' AND a.revoked_at = 0))))`,
		k.ID, k.Kind, k.WorkspaceID, k.Name, k.Hash, k.Limits, k.Tools, k.Role, k.CDP, k.ExpiresAt, k.CreatedAt, k.DefaultProfile, k.WorkspaceID, app, app, app)
	if exists(err) {
		return fmt.Errorf("key %s: %w", k.ID, ErrExists)
	}
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("workspace %s: %w", k.WorkspaceID, ErrNotFound)
	}
	return nil
}

const keyColumns = `id, kind, coalesce(workspace_id, ''), name, hash, limits, tools, role, cdp, expires_at, prev_hash, prev_until, created_at, last_used_at, revoked_at, default_profile`

func scanKey(row interface{ Scan(...any) error }) (Key, error) {
	var k Key
	err := row.Scan(&k.ID, &k.Kind, &k.WorkspaceID, &k.Name, &k.Hash, &k.Limits, &k.Tools, &k.Role, &k.CDP, &k.ExpiresAt, &k.PrevHash, &k.PrevUntil, &k.CreatedAt, &k.LastUsedAt, &k.RevokedAt, &k.DefaultProfile)
	if len(k.PrevHash) == 0 {
		k.PrevHash = nil
	}
	return k, err
}

func (s *Store) Key(id string) (Key, error) {
	k, err := scanKey(s.db.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE id = ?`, id))
	return k, one(err)
}

func (s *Store) Keys() ([]Key, error) {
	rows, err := s.db.Query(`SELECT ` + keyColumns + ` FROM keys WHERE revoked_at = 0 ORDER BY created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Key
	for rows.Next() {
		k, err := scanKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) RevokeKey(id string) error {
	s.ws.drop()
	defer s.ws.drop() // an app's revoke ends its management of workspaces
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`UPDATE keys SET revoked_at = ? WHERE id = ? AND revoked_at = 0`, Now(), id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	if _, err := tx.Exec(`UPDATE workspaces SET managed_by = '' WHERE managed_by = ?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM webhooks WHERE created_by = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

var ErrLimit = errors.New("the limit is reached")

func (s *Store) CreateManagedWorkspace(name, app string, max int) (Workspace, error) {
	if app == "" {
		return Workspace{}, fmt.Errorf("an app key: %w", ErrNotFound)
	}
	w := Workspace{ID: NewID("ws_", 8), Name: name, ManagedBy: app, Settings: "{}", CreatedAt: Now()}
	res, err := s.db.Exec(`INSERT INTO workspaces (id, name, managed_by, created_at) SELECT ?, ?, ?, ?
		WHERE EXISTS (SELECT 1 FROM keys WHERE id = ? AND kind = 'app' AND revoked_at = 0)
		AND (? = 0 OR (SELECT count(*) FROM workspaces WHERE managed_by = ? AND deleted_at = 0) < ?)`,
		w.ID, w.Name, w.ManagedBy, w.CreatedAt, app, max, app, max)
	if exists(err) {
		return Workspace{}, fmt.Errorf("workspace %q: %w", name, ErrExists)
	}
	if err != nil {
		return Workspace{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if k, err := s.Key(app); err != nil || k.Kind != KeyApp || k.RevokedAt != 0 {
			return Workspace{}, fmt.Errorf("app key %s: %w", app, ErrNotFound)
		}
		return Workspace{}, ErrLimit
	}
	return w, nil
}

func (s *Store) ManagedWorkspaces(app string) ([]Workspace, error) {
	if app == "" {
		return nil, nil
	}
	rows, err := s.db.Query(`SELECT `+workspaceColumns+` FROM workspaces WHERE managed_by = ? AND deleted_at = 0 ORDER BY created_at, id`, app)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Workspace
	for rows.Next() {
		w, err := scanWorkspace(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) AppOpenSessions(app string) (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT count(*) FROM sessions x JOIN workspaces w ON w.id = x.workspace_id
		WHERE w.managed_by = ? AND w.managed_by != '' AND w.deleted_at = 0 AND x.state != ?`, app, StateClosed).Scan(&n)
	return n, err
}

// UpdateKeyLimits changes an app key's limits in one step, as UpdateWorkspace changes settings.
func (s *Store) UpdateKeyLimits(id string, change func(limits string) (string, error)) (Key, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Key{}, err
	}
	defer tx.Rollback()
	k, err := scanKey(tx.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE id = ? AND kind = 'app' AND revoked_at = 0`, id))
	if err != nil {
		return Key{}, one(err)
	}
	if k.Limits, err = change(k.Limits); err != nil {
		return Key{}, err
	}
	if _, err := tx.Exec(`UPDATE keys SET limits = ? WHERE id = ?`, k.Limits, id); err != nil {
		return Key{}, err
	}
	return k, tx.Commit()
}

// UpdateKeyTools changes a key's tool set in one step.
func (s *Store) UpdateKeyTools(id string, change func(k Key) (string, error)) (Key, error) {
	return s.UpdateKey(id, func(k *Key) error {
		set, err := change(*k)
		k.Tools = set
		return err
	})
}

// UpdateKey changes a key's tool set and its end in one step.
func (s *Store) UpdateKey(id string, change func(k *Key) error) (Key, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Key{}, err
	}
	defer tx.Rollback()
	k, err := scanKey(tx.QueryRow(`SELECT `+keyColumns+` FROM keys WHERE id = ? AND revoked_at = 0`, id))
	if err != nil {
		return Key{}, one(err)
	}
	if err := change(&k); err != nil {
		return Key{}, err
	}
	if _, err := tx.Exec(`UPDATE keys SET tools = ?, expires_at = ?, cdp = ?, default_profile = ? WHERE id = ?`, k.Tools, k.ExpiresAt, k.CDP, k.DefaultProfile, id); err != nil {
		return Key{}, err
	}
	return k, tx.Commit()
}

// ForgetPrevSecret drops the hash of the secret a rotation kept once its grace (until) is over.
func (s *Store) ForgetPrevSecret(id string, until int64) error {
	_, err := s.db.Exec(`UPDATE keys SET prev_hash = x'', prev_until = 0 WHERE id = ? AND prev_until = ?`, id, until)
	return err
}

// SetKeyExpiry sets when a key stops working, 0 for never.
func (s *Store) SetKeyExpiry(id string, at int64) (Key, error) {
	res, err := s.db.Exec(`UPDATE keys SET expires_at = ? WHERE id = ? AND revoked_at = 0`, at, id)
	if err != nil {
		return Key{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Key{}, ErrNotFound
	}
	return s.Key(id)
}

// RotateKey gives a key the hash of a new secret.
func (s *Store) RotateKey(id string, hash []byte, prevUntil int64) (Key, error) {
	res, err := s.db.Exec(`UPDATE keys SET prev_hash = CASE WHEN ? > 0 THEN hash ELSE x'' END, prev_until = ?, hash = ?
		WHERE id = ? AND revoked_at = 0`, prevUntil, prevUntil, hash, id)
	if err != nil {
		return Key{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Key{}, ErrNotFound
	}
	return s.Key(id)
}

func (s *Store) TouchKey(id string, at int64) error {
	_, err := s.db.Exec(`UPDATE keys SET last_used_at = ? WHERE id = ?`, at, id)
	return err
}

func (s *Store) CreateLogin(l Login) error {
	if l.Hash == nil {
		l.Hash = []byte{}
	}
	if l.PublicKey == nil {
		l.PublicKey = []byte{}
	}
	_, err := s.db.Exec(`INSERT INTO logins (id, hash, public_key, addr, made_by, created_at, last_used_at, ends_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, l.ID, l.Hash, l.PublicKey, l.Addr, l.MadeBy, l.CreatedAt, l.LastUsedAt, l.EndsAt)
	if exists(err) {
		return fmt.Errorf("login %s: %w", l.ID, ErrExists)
	}
	return err
}

const loginColumns = `id, hash, public_key, addr, made_by, created_at, last_used_at, ends_at, revoked_at`

func scanLogin(row interface{ Scan(...any) error }) (Login, error) {
	var l Login
	err := row.Scan(&l.ID, &l.Hash, &l.PublicKey, &l.Addr, &l.MadeBy, &l.CreatedAt, &l.LastUsedAt, &l.EndsAt, &l.RevokedAt)
	return l, err
}

func (s *Store) Login(id string) (Login, error) {
	l, err := scanLogin(s.db.QueryRow(`SELECT `+loginColumns+` FROM logins WHERE id = ?`, id))
	return l, one(err)
}

func (s *Store) Logins(at int64) ([]Login, error) {
	rows, err := s.db.Query(`SELECT `+loginColumns+` FROM logins WHERE revoked_at = 0 AND ends_at > ? ORDER BY created_at DESC, id`, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Login
	for rows.Next() {
		l, err := scanLogin(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

func (s *Store) RevokeLogin(id string) error {
	now := Now()
	res, err := s.db.Exec(`UPDATE logins SET revoked_at = ? WHERE id = ? AND revoked_at = 0 AND ends_at > ?`, now, id, now)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) RevokeAllLogins() ([]string, error) { return s.revokeLogins("") }

func (s *Store) RevokeLoginsMadeBy(madeBy string) ([]string, error) {
	if madeBy == "" {
		return nil, fmt.Errorf("revoke logins: made by nothing")
	}
	return s.revokeLogins(madeBy)
}

func (s *Store) revokeLogins(madeBy string) ([]string, error) {
	now := Now()
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	rows, err := tx.Query(`SELECT id FROM logins WHERE revoked_at = 0 AND ends_at > ? AND (? = '' OR made_by = ?)`, now, madeBy, madeBy)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if _, err := tx.Exec(`UPDATE logins SET revoked_at = ? WHERE revoked_at = 0 AND ends_at > ? AND (? = '' OR made_by = ?)`, now, now, madeBy, madeBy); err != nil {
		return nil, err
	}
	return ids, tx.Commit()
}

func (s *Store) PruneLogins(before int64) error {
	_, err := s.db.Exec(`DELETE FROM logins WHERE ends_at < ? OR (revoked_at != 0 AND revoked_at < ?)`, before, before)
	return err
}

func (s *Store) TouchLogin(id string, at int64) error {
	_, err := s.db.Exec(`UPDATE logins SET last_used_at = ? WHERE id = ?`, at, id)
	return err
}

func (s *Store) EnsureProfile(workspaceID, name string) (Profile, error) {
	const byName = `workspace_id = ? AND name = ? AND trashed_at = 0`
	p, err := s.profileWhere(byName, workspaceID, name)
	if !errors.Is(err, ErrNotFound) {
		return p, err
	}
	p = Profile{ID: NewID("p_", 8), WorkspaceID: workspaceID, Name: name, Mode: ModeFull, CreatedAt: Now(), Settings: "{}"}
	_, err = s.db.Exec(`INSERT INTO profiles (id, workspace_id, name, mode, created_at) VALUES (?, ?, ?, ?, ?)`, p.ID, p.WorkspaceID, p.Name, p.Mode, p.CreatedAt)
	if exists(err) {
		return s.profileWhere(byName, workspaceID, name)
	}
	return p, err
}

func (s *Store) ProfileByName(workspaceID, name string) (Profile, error) {
	return s.profileWhere(`workspace_id = ? AND name = ? AND trashed_at = 0`, workspaceID, name)
}

func (s *Store) Profile(id string) (Profile, error) {
	if p, gen, ok := s.pr.get(id); ok {
		return p, nil
	} else if p, err := s.profileWhere(`id = ?`, id); err != nil {
		return p, err
	} else {
		s.pr.put(id, p, gen)
		return p, nil
	}
}

func (s *Store) profileWhere(where string, args ...any) (Profile, error) {
	var p Profile
	err := s.db.QueryRow(`SELECT `+profileColumns+` FROM profiles WHERE `+where, args...).Scan(scanProfile(&p)...)
	return p, one(err)
}

const profileColumns = `id, workspace_id, name, mode, created_at, last_used_at, trashed_at, settings`

func scanProfile(p *Profile) []any {
	return []any{&p.ID, &p.WorkspaceID, &p.Name, &p.Mode, &p.CreatedAt, &p.LastUsedAt, &p.TrashedAt, &p.Settings}
}

// Its name is unique among the workspace's profiles that are not in the trash.
func (s *Store) CreateProfile(workspaceID, name, settings string) (Profile, error) {
	return s.CreateProfileMode(workspaceID, name, settings, ModeFull)
}

func (s *Store) CreateProfileMode(workspaceID, name, settings, mode string) (Profile, error) {
	if settings == "" {
		settings = "{}"
	}
	if mode == "" {
		mode = ModeFull
	}
	if !ValidMode(mode) {
		return Profile{}, fmt.Errorf("profile mode %q: %w", mode, ErrBadMode)
	}
	p := Profile{ID: NewID("p_", 8), WorkspaceID: workspaceID, Name: name, Mode: mode, CreatedAt: Now(), Settings: settings}
	res, err := s.db.Exec(`INSERT INTO profiles (id, workspace_id, name, mode, created_at, settings)
		SELECT ?, ?, ?, ?, ?, ? WHERE EXISTS (SELECT 1 FROM workspaces WHERE id = ? AND deleted_at = 0)`,
		p.ID, p.WorkspaceID, p.Name, p.Mode, p.CreatedAt, p.Settings, workspaceID)
	if exists(err) {
		return Profile{}, fmt.Errorf("profile %q: %w", name, ErrExists)
	}
	if err != nil {
		return Profile{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Profile{}, fmt.Errorf("workspace %s: %w", workspaceID, ErrNotFound)
	}
	return p, nil
}

func (s *Store) Profiles(workspaceID string, trashed bool) ([]Profile, error) {
	op := "="
	if trashed {
		op = "!="
	}
	rows, err := s.db.Query(`SELECT `+profileColumns+` FROM profiles WHERE workspace_id = ? AND trashed_at `+op+` 0 ORDER BY name, id`, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		if err := rows.Scan(scanProfile(&p)...); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// ErrTrashed is returned for a change to a profile that is in the trash.
var ErrTrashed = errors.New("the profile is in the trash")

// UpdateProfile renames a profile and changes its settings in one step, as UpdateWorkspace does.
func (s *Store) UpdateProfile(id, name string, change func(settings string) (string, error)) (Profile, error) {
	s.pr.drop()
	defer s.pr.drop()
	tx, err := s.db.Begin()
	if err != nil {
		return Profile{}, err
	}
	defer tx.Rollback()
	var p Profile
	if err := tx.QueryRow(`SELECT `+profileColumns+` FROM profiles WHERE id = ?`, id).Scan(scanProfile(&p)...); err != nil {
		return Profile{}, one(err)
	}
	if p.TrashedAt != 0 {
		return Profile{}, fmt.Errorf("profile %s: %w", id, ErrTrashed)
	}
	if p.Settings, err = change(p.Settings); err != nil {
		return Profile{}, err
	}
	if name != "" {
		p.Name = name
	}
	_, err = tx.Exec(`UPDATE profiles SET name = ?, settings = ? WHERE id = ?`, p.Name, p.Settings, id)
	if exists(err) {
		return Profile{}, fmt.Errorf("profile %q: %w", name, ErrExists)
	}
	if err != nil {
		return Profile{}, err
	}
	return p, tx.Commit()
}

var ErrBadMode = errors.New("a profile's mode is full or light")

func (s *Store) SetProfileMode(id, mode string) (Profile, error) {
	if !ValidMode(mode) {
		return Profile{}, fmt.Errorf("profile mode %q: %w", mode, ErrBadMode)
	}
	s.pr.drop()
	defer s.pr.drop()
	res, err := s.db.Exec(`UPDATE profiles SET mode = ? WHERE id = ? AND trashed_at = 0`, mode, id)
	if err != nil {
		return Profile{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := s.profileWhere(`id = ?`, id); err != nil {
			return Profile{}, err
		}
		return Profile{}, fmt.Errorf("profile %s: %w", id, ErrTrashed)
	}
	return s.profileWhere(`id = ?`, id)
}

func (s *Store) TrashProfile(id string, at int64) error {
	s.pr.drop()
	defer s.pr.drop()
	res, err := s.db.Exec(`UPDATE profiles SET trashed_at = ? WHERE id = ? AND trashed_at = 0`, at, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		_, err := s.Profile(id)
		return err
	}
	return nil
}

func (s *Store) RestoreProfile(id string) (Profile, error) {
	s.pr.drop()
	defer s.pr.drop()
	p, err := s.Profile(id)
	if err != nil {
		return Profile{}, err
	}
	if p.TrashedAt == 0 {
		return p, nil
	}
	res, err := s.db.Exec(`UPDATE profiles SET trashed_at = 0 WHERE id = ? AND trashed_at != 0
		AND EXISTS (SELECT 1 FROM workspaces WHERE id = profiles.workspace_id AND deleted_at = 0)`, id)
	if exists(err) {
		return Profile{}, fmt.Errorf("profile %q: %w", p.Name, ErrExists)
	}
	if err != nil {
		return Profile{}, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return Profile{}, fmt.Errorf("workspace %s: %w", p.WorkspaceID, ErrNotFound)
	}
	p.TrashedAt = 0
	return p, nil
}

var ErrOpenSession = errors.New("the profile has a session that is not closed")

func (s *Store) PurgeProfile(id string) error {
	s.pr.drop()
	defer s.pr.drop()
	res, err := s.db.Exec(`DELETE FROM profiles WHERE id = ? AND trashed_at != 0
		AND NOT EXISTS (SELECT 1 FROM sessions WHERE profile_id = ? AND state != ?)`, id, id, StateClosed)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if p, err := s.Profile(id); err == nil && p.TrashedAt != 0 {
			return fmt.Errorf("profile %s: %w", id, ErrOpenSession)
		}
		return ErrNotFound
	}
	return nil
}

func (s *Store) TrashedBefore(at int64) ([]Profile, error) {
	rows, err := s.db.Query(`SELECT `+profileColumns+` FROM profiles WHERE trashed_at != 0 AND trashed_at < ? ORDER BY trashed_at, id`, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Profile
	for rows.Next() {
		var p Profile
		if err := rows.Scan(scanProfile(&p)...); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (s *Store) TouchProfile(id string, at int64) error {
	s.pr.del(id)
	defer s.pr.del(id)
	return s.write(func(tx *sql.Tx) error { return touchProfile(tx, id, at) })
}

func touchProfile(tx *sql.Tx, id string, at int64) error {
	_, err := tx.Exec(`UPDATE profiles SET last_used_at = ? WHERE id = ?`, at, id)
	return err
}

const sessionColumns = `id, workspace_id, profile_id, name, key_id, client, project_id, agent, kind, state, reason, url, title, last_action, created_at, last_used_at, closed_at,
	viewport, by_key_id, by_client, by_agent, by_project_id, by_at, keep, motion, light, fork_of`

func scanSession(row interface{ Scan(...any) error }) (Session, error) {
	var x Session
	err := row.Scan(&x.ID, &x.WorkspaceID, &x.ProfileID, &x.Name, &x.KeyID, &x.Client, &x.ProjectID, &x.Agent, &x.Kind, &x.State, &x.Reason, &x.URL, &x.Title, &x.LastAction, &x.CreatedAt, &x.LastUsedAt, &x.ClosedAt,
		&x.Viewport, &x.By.KeyID, &x.By.Client, &x.By.Agent, &x.By.ProjectID, &x.ByAt, &x.Keep, &x.Motion, &x.Light, &x.ForkOf)
	return x, err
}

func (s *Store) CreateSession(x Session) (Session, error) {
	x.CreatedAt = Now()
	x.LastUsedAt = x.CreatedAt
	x.URL = address.Bare(x.URL)
	for range 5 {
		x.ID = NewID("s_", 6)
		_, err := s.db.Exec(`INSERT INTO sessions (`+sessionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			x.ID, x.WorkspaceID, x.ProfileID, x.Name, x.KeyID, x.Client, x.ProjectID, x.Agent, x.Kind, x.State, x.Reason, x.URL, x.Title, x.LastAction, x.CreatedAt, x.LastUsedAt, x.ClosedAt,
			x.Viewport, x.By.KeyID, x.By.Client, x.By.Agent, x.By.ProjectID, x.ByAt, x.Keep, x.Motion, x.Light, x.ForkOf)
		switch columns, dup := taken(err); {
		case !dup:
			return x, err
		case columns == "sessions.id":
			continue // the id is taken: draw again
		case strings.Contains(columns, "profile_id"):
			return Session{}, fmt.Errorf("the profile has an open session: %w", ErrExists)
		default:
			return Session{}, fmt.Errorf("session %q: %w", x.Name, ErrExists)
		}
	}
	return Session{}, errors.New("store: no free session id")
}

func (s *Store) SetHolder(id string, holder Actor) error {
	s.sx.del(id)
	defer s.sx.del(id)
	_, err := s.db.Exec(`UPDATE sessions SET key_id = ?, client = ?, agent = ?, project_id = ? WHERE id = ?`, holder.KeyID, holder.Client, holder.Agent, holder.ProjectID, id)
	return err
}

func (s *Store) SetState(id, state, reason string) error {
	return s.SetStateAt(id, state, reason, Now())
}

func (s *Store) SetStateAt(id, state, reason string, at int64) error {
	s.sx.del(id)
	defer s.sx.del(id)
	if state != StateClosed {
		_, err := s.db.Exec(`UPDATE sessions SET state = ?, reason = ?, closed_at = 0 WHERE id = ?`, state, reason, id)
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE sessions SET state = ?, reason = ?, closed_at = ? WHERE id = ?`, state, reason, at, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM saved_tabs WHERE session_id = ?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) SetKeep(id string, keep bool) error {
	s.sx.del(id)
	defer s.sx.del(id)
	_, err := s.db.Exec(`UPDATE sessions SET keep = ? WHERE id = ?`, keep, id)
	return err
}

func (s *Store) SetViewport(id, viewport string) error {
	s.sx.del(id)
	defer s.sx.del(id)
	_, err := s.db.Exec(`UPDATE sessions SET viewport = ? WHERE id = ?`, viewport, id)
	return err
}

func (s *Store) SetMotion(id, motion string) error {
	s.sx.del(id)
	defer s.sx.del(id)
	_, err := s.db.Exec(`UPDATE sessions SET motion = ? WHERE id = ?`, motion, id)
	return err
}

func (s *Store) SetKind(id, kind string) error {
	s.sx.del(id)
	defer s.sx.del(id)
	_, err := s.db.Exec(`UPDATE sessions SET kind = ? WHERE id = ?`, kind, id)
	return err
}

func (s *Store) SetLight(id, light string) error {
	s.sx.del(id)
	defer s.sx.del(id)
	_, err := s.db.Exec(`UPDATE sessions SET light = ? WHERE id = ?`, light, id)
	return err
}

// The address is stored without a login (user:password@).
func (s *Store) SetPage(id, url, title string) error {
	s.sx.del(id)
	defer s.sx.del(id)
	url = address.Bare(url)
	_, err := s.db.Exec(`UPDATE sessions SET url = ?, title = ? WHERE id = ?`, url, title, id)
	return err
}

func (s *Store) Touch(id string, at int64, action string, by Actor) error {
	s.sx.del(id)
	defer s.sx.del(id)
	return s.write(func(tx *sql.Tx) error { return touch(tx, id, at, action, by) })
}

func touch(tx *sql.Tx, id string, at int64, action string, by Actor) error {
	if by.Zero() {
		_, err := tx.Exec(`UPDATE sessions SET last_used_at = ?, last_action = CASE WHEN ? = '' THEN last_action ELSE ? END WHERE id = ?`, at, action, action, id)
		return err
	}
	_, err := tx.Exec(`UPDATE sessions SET last_used_at = ?, last_action = CASE WHEN ? = '' THEN last_action ELSE ? END,
		by_key_id = ?, by_client = ?, by_agent = ?, by_project_id = ?, by_at = ? WHERE id = ?`,
		at, action, action, by.KeyID, by.Client, by.Agent, by.ProjectID, at, id)
	return err
}

func (s *Store) write(fn func(tx *sql.Tx) error) error {
	return s.batch.now(s.db.raw, fn)
}

// The error starts with the session or the tool, and never holds a value.
func (s *Store) OnLateError(fn func(error)) { s.batch.setOnError(fn) }

func (s *Store) CallDone(x Session, by Actor, at, staleBefore int64, action string) {
	s.batch.later(s.db.raw, "the end of a call on "+x.ID, func(tx *sql.Tx) error {
		if err := touch(tx, x.ID, at, action, by); err != nil {
			return err
		}
		if !by.Zero() {
			if err := called(tx, x.WorkspaceID, by, at, staleBefore, x.ID); err != nil {
				return err
			}
		}
		if x.ProfileID != "" {
			return touchProfile(tx, x.ProfileID, at)
		}
		return nil
	})
	if s.afterQueue != nil {
		s.afterQueue()
	}
	s.sx.del(x.ID)
	if x.ProfileID != "" {
		s.pr.del(x.ProfileID)
	}
}

type SavedTab struct {
	Tab     string
	SavedAt int64
}

func (s *Store) SaveTab(id string, t SavedTab) error {
	t.Tab = bareTab(t.Tab)
	_, err := s.db.Exec(`INSERT INTO saved_tabs (session_id, tab, saved_at) VALUES (?, ?, ?)
		ON CONFLICT (session_id) DO UPDATE SET tab = excluded.tab, saved_at = excluded.saved_at`, id, t.Tab, t.SavedAt)
	return err
}

func (s *Store) SavedTab(id string) (SavedTab, error) {
	var t SavedTab
	err := s.db.QueryRow(`SELECT tab, saved_at FROM saved_tabs WHERE session_id = ?`, id).Scan(&t.Tab, &t.SavedAt)
	return t, one(err)
}

func (s *Store) ForgetTab(id string) error {
	_, err := s.db.Exec(`DELETE FROM saved_tabs WHERE session_id = ?`, id)
	return err
}

func (s *Store) Session(id string) (Session, error) {
	x, token, ok := s.sx.get(id)
	if ok {
		return x, nil
	}
	x, err := scanSession(s.db.QueryRow(`SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
	if err == nil && x.State != StateClosed {
		s.sx.put(id, x, token)
	}
	return x, one(err)
}

func (s *Store) OpenSessions(workspaceID string) ([]Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionColumns+` FROM sessions WHERE state != ? AND (? = '' OR workspace_id = ?) ORDER BY last_used_at DESC, id`, StateClosed, workspaceID, workspaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

func (s *Store) ClosedBefore(workspaceID string, at int64) ([]Session, error) {
	rows, err := s.db.Query(`SELECT `+sessionColumns+` FROM sessions WHERE workspace_id = ? AND state = ? AND closed_at < ? ORDER BY closed_at, id`, workspaceID, StateClosed, at)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		x, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, x)
	}
	return out, rows.Err()
}

// A session that is not closed is ErrNotFound and nothing changes.
func (s *Store) DeleteSession(id string) (events int64, err error) {
	s.sx.del(id)
	defer s.sx.del(id)
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	res, err := tx.Exec(`DELETE FROM sessions WHERE id = ? AND state = ?`, id, StateClosed)
	if err != nil {
		return 0, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return 0, fmt.Errorf("closed session %s: %w", id, ErrNotFound)
	}
	if _, err := tx.Exec(`DELETE FROM saved_tabs WHERE session_id = ?`, id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`DELETE FROM view_tokens WHERE session_id = ?`, id); err != nil {
		return 0, err
	}
	res, err = tx.Exec(`DELETE FROM events WHERE session_id = ? AND kind != ?`, id, EventJanitor)
	if err != nil {
		return 0, err
	}
	events, _ = res.RowsAffected()
	return events, tx.Commit()
}

func (s *Store) openSessionWhere(where string, args ...any) (Session, error) {
	args = append([]any{StateClosed}, args...)
	x, err := scanSession(s.db.QueryRow(`SELECT `+sessionColumns+` FROM sessions WHERE state != ? AND `+where+` ORDER BY last_used_at DESC LIMIT 1`, args...))
	return x, one(err)
}

func (s *Store) SessionByName(workspaceID, name string) (Session, error) {
	return s.openSessionWhere(`workspace_id = ? AND name = ?`, workspaceID, name)
}

func (s *Store) SessionOnProfile(profileID string) (Session, error) {
	return s.openSessionWhere(`profile_id = ?`, profileID)
}

func (s *Store) EnsureProject(workspaceID, path, name, remote string) (Project, error) {
	if p, err := s.projectWhere(`workspace_id = ? AND path = ?`, workspaceID, path); err == nil && (remote == "" || p.Remote != "") {
		return p, nil
	}
	p := Project{ID: NewID("pj_", 8), WorkspaceID: workspaceID, Path: path, Name: name, Remote: remote, CreatedAt: Now()}
	_, err := s.db.Exec(`INSERT INTO projects (id, workspace_id, path, name, remote, created_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, path) DO UPDATE SET remote = excluded.remote, name = excluded.name WHERE remote = '' AND excluded.remote != ''`,
		p.ID, p.WorkspaceID, p.Path, p.Name, p.Remote, p.CreatedAt)
	if err != nil {
		return Project{}, err
	}
	return s.projectWhere(`workspace_id = ? AND path = ?`, workspaceID, path)
}

func (s *Store) Project(id string) (Project, error) {
	return s.projectWhere(`id = ?`, id)
}

func (s *Store) projectWhere(where string, args ...any) (Project, error) {
	var p Project
	err := s.db.QueryRow(`SELECT id, workspace_id, path, name, remote, created_at FROM projects WHERE `+where, args...).
		Scan(&p.ID, &p.WorkspaceID, &p.Path, &p.Name, &p.Remote, &p.CreatedAt)
	return p, one(err)
}

func (s *Store) Client(workspaceID string, by Actor) (Client, error) {
	c := Client{WorkspaceID: workspaceID, KeyID: by.KeyID, Label: by.Client, ProjectID: by.ProjectID}
	err := s.db.QueryRow(`SELECT agent, session_id, last_call_at FROM clients WHERE workspace_id = ? AND key_id = ? AND label = ? AND project_id = ?`,
		workspaceID, by.KeyID, by.Client, by.ProjectID).
		Scan(&c.Agent, &c.SessionID, &c.LastCallAt)
	return c, one(err)
}

func (s *Store) Called(workspaceID string, by Actor, at, staleBefore int64, used string) error {
	return s.write(func(tx *sql.Tx) error { return called(tx, workspaceID, by, at, staleBefore, used) })
}

func called(tx *sql.Tx, workspaceID string, by Actor, at, staleBefore int64, used string) error {
	_, err := tx.Exec(`INSERT INTO clients (workspace_id, key_id, label, project_id, agent, last_call_at) VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, key_id, label, project_id) DO UPDATE SET agent = excluded.agent,
			session_id = CASE WHEN last_call_at < ? AND session_id != ? THEN '' ELSE session_id END,
			last_call_at = max(last_call_at, excluded.last_call_at)`,
		workspaceID, by.KeyID, by.Client, by.ProjectID, by.Agent, at, staleBefore, used)
	return err
}

func (s *Store) SetCurrent(workspaceID string, by Actor, sessionID string, at int64) error {
	_, err := s.db.Exec(`INSERT INTO clients (workspace_id, key_id, label, project_id, agent, session_id, last_call_at) VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (workspace_id, key_id, label, project_id) DO UPDATE SET agent = excluded.agent,
			session_id = excluded.session_id, last_call_at = max(last_call_at, excluded.last_call_at)`,
		workspaceID, by.KeyID, by.Client, by.ProjectID, by.Agent, sessionID, at)
	return err
}

func (s *Store) ClearCurrent(workspaceID string, by Actor, sessionID string) error {
	_, err := s.db.Exec(`UPDATE clients SET session_id = '' WHERE workspace_id = ? AND key_id = ? AND label = ? AND project_id = ? AND session_id = ?`,
		workspaceID, by.KeyID, by.Client, by.ProjectID, sessionID)
	return err
}

const eventColumns = `id, at, workspace_id, session_id, kind, actor, text, millis, key_id, client, project_id, agent, tool, args, size, failed, rule, item, state`

func scanEvent(sc interface{ Scan(...any) error }) (Event, error) {
	var e Event
	err := sc.Scan(&e.ID, &e.At, &e.WorkspaceID, &e.SessionID, &e.Kind, &e.Actor, &e.Text, &e.Millis,
		&e.KeyID, &e.Client, &e.ProjectID, &e.Agent, &e.Tool, &e.Args, &e.Size, &e.Failed, &e.Rule, &e.Item, &e.State)
	return e, err
}

func (s *Store) AddEvent(e Event) error {
	return s.write(addEvent(e))
}

func (s *Store) AddEventLater(e Event) {
	s.batch.later(s.db.raw, "the log line of "+e.Tool, addEvent(e))
}

func addEvent(e Event) func(tx *sql.Tx) error {
	if e.At == 0 {
		e.At = Now()
	}
	return func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text, millis, key_id, client, project_id, agent, tool, args, size, failed, rule, item, state)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			e.At, e.WorkspaceID, e.SessionID, e.Kind, e.Actor, e.Text, e.Millis, e.KeyID, e.Client, e.ProjectID, e.Agent, e.Tool, e.Args, e.Size, e.Failed, e.Rule, e.Item, e.State)
		return err
	}
}

func (s *Store) JanitorAct(workspaceID, sessionID, rule, text string) error {
	return s.JanitorActAt(0, workspaceID, sessionID, rule, text)
}

func (s *Store) JanitorActAt(at int64, workspaceID, sessionID, rule, text string) error {
	return s.AddEvent(Event{At: at, WorkspaceID: workspaceID, SessionID: sessionID, Kind: EventJanitor, Actor: "janitor", Rule: rule, Text: text})
}

type EventQuery struct {
	WorkspaceID string
	SessionID   string
	ProjectID   string
	Before      int64
	Limit       int
}

const (
	DefaultEventPage = 50
	MaxEventPage     = 200
)

func (s *Store) EventPage(q EventQuery) (events []Event, next int64, err error) {
	query, args := eventSQL(&q)
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		events = append(events, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(events) > q.Limit {
		events = events[:q.Limit]
		next = events[len(events)-1].ID
	}
	return events, next, nil
}

func eventSQL(q *EventQuery) (string, []any) {
	if q.Limit <= 0 {
		q.Limit = DefaultEventPage
	}
	q.Limit = min(q.Limit, MaxEventPage)
	where, args := []string{}, []any{}
	switch {
	case q.SessionID != "":
		where, args = append(where, "session_id = ?"), append(args, q.SessionID)
	case q.ProjectID != "":
		where, args = append(where, "project_id != ''", "project_id = ?"), append(args, q.ProjectID)
	case q.WorkspaceID != "":
		where, args = append(where, "workspace_id = ?"), append(args, q.WorkspaceID)
	default:
		where = append(where, "1 = 1")
	}
	if q.Before > 0 {
		where = append(where, "id < ?")
		args = append(args, q.Before)
	}
	args = append(args, q.Limit+1)
	return `SELECT ` + eventColumns + ` FROM events WHERE ` + strings.Join(where, " AND ") + ` ORDER BY id DESC LIMIT ?`, args
}

func (s *Store) Events(sessionID string, limit int) ([]Event, error) {
	out, _, err := s.EventPage(EventQuery{SessionID: sessionID, Limit: limit})
	return out, err
}

func (s *Store) LastEvents(sessionIDs []string) (map[string]Event, error) {
	out := map[string]Event{}
	if len(sessionIDs) == 0 {
		return out, nil
	}
	marks := strings.TrimSuffix(strings.Repeat("?, ", len(sessionIDs)), ", ")
	args := make([]any, len(sessionIDs))
	for i, id := range sessionIDs {
		args[i] = id
	}
	rows, err := s.db.Query(`SELECT `+eventColumns+` FROM events WHERE id IN (SELECT max(id) FROM events WHERE session_id IN (`+marks+`) GROUP BY session_id)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out[e.SessionID] = e
	}
	return out, rows.Err()
}

func (s *Store) DeleteSessionEvents(sessionID string) (int64, error) {
	res, err := s.db.Exec(`DELETE FROM events WHERE session_id = ? AND kind != ?`, sessionID, EventJanitor)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
