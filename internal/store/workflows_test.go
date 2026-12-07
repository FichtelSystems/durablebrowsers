package store

import (
	"errors"
	"path/filepath"
	"testing"
)

func workflowStore(t *testing.T) (*Store, Workspace) {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	ws, err := s.CreateWorkspace("dev", "")
	if err != nil {
		t.Fatal(err)
	}
	return s, ws
}

func signIn() WorkflowVersion {
	return WorkflowVersion{
		Client: "owner", FromSession: "s_abc",
		Params: []WorkflowParam{{Name: "user", Kind: ParamText}},
		Steps: []WorkflowStep{
			{Tool: "browser_navigate", Value: "https://shop.test/login", FromStep: 1},
			{Tool: "browser_type", Locator: `{"v":1,"role":"textbox","name":"User","nth":1,"of":1}`, Param: "user", FromStep: 2},
			{Tool: "browser_fill_secret", Locator: `{"v":1,"role":"textbox","name":"Password","nth":1,"of":1}`, Secret: "shop", FromStep: 3},
			{Tool: "browser_click", Locator: `{"v":1,"role":"button","name":"Sign in","nth":1,"of":1}`, Expect: `{"url":"https://shop.test/home"}`, FromStep: 4},
		},
	}
}

func TestWorkflowVersions(t *testing.T) {
	s, ws := workflowStore(t)
	w, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "sign-in", Site: "shop.test"}, signIn())
	if err != nil {
		t.Fatal(err)
	}
	if w.Version != 1 || w.Steps != 4 || len(w.Params) != 1 {
		t.Fatalf("made: %+v", w)
	}
	if _, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "sign-in", Site: "shop.test"}, signIn()); !errors.Is(err, ErrExists) {
		t.Errorf("the same name on the same site: %v", err)
	}
	if _, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "Sign-In", Site: "shop.test"}, signIn()); !errors.Is(err, ErrExists) {
		t.Errorf("the same name in other case: %v", err)
	}
	if _, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "sign-in", Site: "shop.test", ProjectID: "pj_a"}, signIn()); err != nil {
		t.Errorf("the same name in a project: %v", err)
	}
	if _, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "sign-in", Site: "git.test"}, signIn()); err != nil {
		t.Errorf("the same name on another site: %v", err)
	}

	v2 := signIn()
	v2.Note = "the button is called Log in now"
	v2.Steps[3].Locator = `{"v":1,"role":"button","name":"Log in","nth":1,"of":1}`
	if n, err := s.AddWorkflowVersion(w.ID, 1, v2); err != nil || n != 2 {
		t.Fatalf("version 2: %d %v", n, err)
	}
	if _, err := s.AddWorkflowVersion(w.ID, 1, v2); !errors.Is(err, ErrStale) {
		t.Errorf("a version on one that is not the newest: %v", err)
	}
	if _, err := s.AddWorkflowVersion("w_none", 1, v2); !errors.Is(err, ErrNotFound) {
		t.Errorf("a version of no workflow: %v", err)
	}
	first, err := s.WorkflowVersionOf(w.ID, 1)
	if err != nil || first.Steps[3].Locator != signIn().Steps[3].Locator || first.Steps[1].Param != "user" || first.Steps[2].Secret != "shop" || first.FromSession != "s_abc" {
		t.Fatalf("version 1 changed: %+v %v", first, err)
	}
	newest, err := s.WorkflowVersionOf(w.ID, 0)
	if err != nil || newest.Version != 2 || newest.Note != v2.Note || newest.Steps[3].N != 4 || len(newest.Params) != 1 || newest.Steps[3].Expect == "" {
		t.Fatalf("the newest: %+v %v", newest, err)
	}
	vs, err := s.WorkflowVersions(w.ID)
	if err != nil || len(vs) != 2 || vs[0].Version != 2 || vs[0].StepCount != 4 || vs[1].Version != 1 {
		t.Fatalf("versions: %+v %v", vs, err)
	}

	list, err := s.Workflows(ws.ID, "shop.test")
	if err != nil || len(list) != 2 || list[0].ProjectID != "pj_a" || list[1].Version != 2 {
		t.Fatalf("the site's workflows, a project's first: %+v %v", list, err)
	}
	if all, _ := s.Workflows(ws.ID, ""); len(all) != 3 || all[0].Site != "git.test" {
		t.Errorf("every workflow: %+v", all)
	}

	if err := s.RenameWorkflow(w.ID, "log-in"); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Workflow(w.ID); got.Name != "log-in" || got.Version != 2 {
		t.Errorf("renamed: %+v", got)
	}
	if err := s.DeleteWorkflow(w.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WorkflowVersionOf(w.ID, 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("a version of a deleted workflow: %v", err)
	}
	var left int
	if err := s.db.QueryRow(`SELECT (SELECT count(*) FROM workflow_steps WHERE workflow_id = ?) + (SELECT count(*) FROM workflow_params WHERE workflow_id = ?)`, w.ID, w.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("rows of a deleted workflow: %d %v", left, err)
	}
}

// Nothing of a refused version is kept.
func TestWorkflowStepRules(t *testing.T) {
	s, ws := workflowStore(t)
	w, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "a", Site: "shop.test"}, signIn())
	if err != nil {
		t.Fatal(err)
	}
	bad := map[string]func(v *WorkflowVersion){
		"an undeclared parameter":    func(v *WorkflowVersion) { v.Steps[1].Param = "nobody" },
		"a value and a parameter":    func(v *WorkflowVersion) { v.Steps[1].Value = "dw" },
		"a secret's value":           func(v *WorkflowVersion) { v.Steps[2].Value = "hunter2" },
		"a fill naming no secret":    func(v *WorkflowVersion) { v.Steps[2].Secret = "" },
		"a secret on another tool":   func(v *WorkflowVersion) { v.Steps[0].Secret = "shop" },
		"a parameter declared twice": func(v *WorkflowVersion) { v.Params = append(v.Params, v.Params[0]) },
	}
	for what, change := range bad {
		v := signIn()
		change(&v)
		if _, err := s.AddWorkflowVersion(w.ID, 1, v); err == nil {
			t.Errorf("%s was stored", what)
		}
	}
	if got, _ := s.Workflow(w.ID); got.Version != 1 {
		t.Errorf("a refused version moved the newest: %+v", got)
	}
	if vs, _ := s.WorkflowVersions(w.ID); len(vs) != 1 {
		t.Errorf("a refused version is listed: %+v", vs)
	}
}

func TestWorkflowsOfADeletedWorkspace(t *testing.T) {
	s, ws := workflowStore(t)
	if _, err := s.CreateWorkspace("other", ""); err != nil {
		t.Fatal(err)
	}
	w, err := s.CreateWorkflow(Workflow{WorkspaceID: ws.ID, Name: "a", Site: "shop.test"}, signIn())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWorkspace(ws.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Workflow(w.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a workflow of a deleted workspace: %v", err)
	}
	var left int
	if err := s.db.QueryRow(`SELECT count(*) FROM workflow_steps WHERE workflow_id = ?`, w.ID).Scan(&left); err != nil || left != 0 {
		t.Errorf("its steps: %d %v", left, err)
	}
}
