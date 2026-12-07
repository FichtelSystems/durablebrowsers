package store

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMigrationEightKeepsOldEvents(t *testing.T) {
	path := filepath.Join(t.TempDir(), "test.db")
	s, err := open(path, migrations[:7])
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text, millis) VALUES (1, 'ws', 's_old', 'call', 'k_a a', 'browser_click', 5)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text, millis) VALUES (2, 'ws', 's_old', 'call', 'k_a a', 'browser_navigate failed: "https://dw:hunter2" is not an address', 7)`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`INSERT INTO events (at, workspace_id, session_id, kind, actor, text) VALUES (3, 'ws', 's_old', 'lifecycle', 'daemon', 'woke')`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	if s, err = Open(path); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	got, err := s.Events("s_old", 10) // newest first
	if err != nil || len(got) != 3 {
		t.Fatalf("the old events: %+v %v", got, err)
	}
	if e := got[2]; e.Text != "" || e.Args != "" || e.Millis != 5 || e.Tool != "browser_click" || e.Failed {
		t.Errorf("the old call: %+v", e)
	}
	if e := got[1]; e.Text != "failed" || e.Tool != "browser_navigate" || !e.Failed || e.Millis != 7 {
		t.Errorf("the old failed call, scrubbed: %+v", e)
	}
	if e := got[0]; e.Text != "woke" || e.Tool != "" || e.Failed {
		t.Errorf("the old lifecycle step: %+v", e)
	}
	var secure int
	if err := s.db.QueryRow(`PRAGMA secure_delete`).Scan(&secure); err != nil || secure == 0 {
		t.Errorf("secure_delete is %d, %v", secure, err)
	}
	s.Close()
	for _, name := range []string{path, path + "-wal"} {
		if data, err := os.ReadFile(name); err == nil && bytes.Contains(data, []byte("hunter2")) {
			t.Errorf("%s still holds the old text", filepath.Base(name))
		}
	}
}

func TestEventPagesUseTheirIndex(t *testing.T) {
	s, _ := fresh(t)
	for q, want := range map[EventQuery]string{
		{WorkspaceID: "ws", SessionID: "s_a"}:            "events_session",
		{WorkspaceID: "ws", ProjectID: "pj"}:             "events_project",
		{WorkspaceID: "ws"}:                              "events_workspace",
		{WorkspaceID: "ws", SessionID: "s_a", Before: 9}: "events_session",
		{WorkspaceID: "ws", ProjectID: "pj", Before: 9}:  "events_project",
	} {
		query, args := eventSQL(&q)
		rows, err := s.db.Query("EXPLAIN QUERY PLAN "+query, args...)
		if err != nil {
			t.Fatal(err)
		}
		plan := ""
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			plan += detail + "\n"
		}
		rows.Close()
		if !strings.Contains(plan, want) || strings.Contains(plan, "SCAN events") {
			t.Errorf("%+v: the plan is\n%s want %s", q, plan, want)
		}
		for _, other := range []string{"events_session", "events_project", "events_workspace"} {
			if other != want && strings.Contains(plan, other) {
				t.Errorf("%+v: the plan uses %s too:\n%s", q, other, plan)
			}
		}
	}
}

func TestEventsLastAndDeleted(t *testing.T) {
	s, ws := fresh(t)
	for _, e := range []Event{
		{SessionID: "s_a", Text: "one"}, {SessionID: "s_b", Text: "two"}, {SessionID: "s_a", Text: "three", Failed: true, Tool: "browser_click", Size: 9},
	} {
		e.WorkspaceID, e.Kind = ws.ID, EventCall
		if err := s.AddEvent(e); err != nil {
			t.Fatal(err)
		}
	}
	last, err := s.LastEvents([]string{"s_a", "s_b", "s_none"})
	if err != nil || len(last) != 2 || last["s_a"].Text != "three" || !last["s_a"].Failed || last["s_a"].Size != 9 || last["s_b"].Text != "two" {
		t.Errorf("last events: %+v %v", last, err)
	}
	if err := s.JanitorAct(ws.ID, "s_a", "closedDelete", "deleted s_a: closed 30 d"); err != nil {
		t.Fatal(err)
	}
	n, err := s.DeleteSessionEvents("s_a")
	if err != nil || n != 2 {
		t.Errorf("deleted %d, %v", n, err)
	}
	got, _ := s.Events("s_a", 10)
	if len(got) != 1 || got[0].Kind != EventJanitor || got[0].Rule != "closedDelete" || got[0].Actor != "janitor" {
		t.Errorf("what stays of the session: %+v", got)
	}
}
