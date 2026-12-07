package host_test

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	gotoken "go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
	"github.com/FichtelSystems/durablebrowsers/internal/page"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

func TestScopeRefusesAnotherWorkspace(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "")
	other, err := b.st.CreateWorkspace("other", "")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	nothing := func(context.Context, *page.Page, bool) error { return nil }
	calls := map[string]func(s host.Scope, id string) error{
		"Session": func(s host.Scope, id string) error { _, err := b.h.Session(s, id); return err },
		"Do":      func(s host.Scope, id string) error { return b.h.Do(ctx, s, id, "", nothing) },
		"Call": func(s host.Scope, id string) error {
			return b.h.Call(ctx, s, id, "", store.Actor{}, func(context.Context, *page.Page, host.Seen) error { return nil })
		},
		"Hands": func(s host.Scope, id string) error {
			return b.h.Hands(ctx, s, id, "", func(context.Context, *page.Page) error { return nil })
		},
		"Watch": func(s host.Scope, id string) error {
			stop, _, err := b.h.Watch(s, id, 320, func([]byte) {})
			if stop != nil {
				stop()
			}
			return err
		},
		"ListTabs":     func(s host.Scope, id string) error { _, err := b.h.ListTabs(ctx, s, id); return err },
		"SelectedPage": func(s host.Scope, id string) error { _, err := b.h.SelectedPage(s, id); return err },
		"SetControl":   func(s host.Scope, id string) error { return b.h.SetControl(s, id, host.ControlBoth) },
		"SetMotion":    func(s host.Scope, id string) error { return b.h.SetMotion(s, id, "") },
		"RaiseHandoff": func(s host.Scope, id string) error { _, err := b.h.RaiseHandoff(s, id, "", store.Actor{}); return err },
		"EndHandoff": func(s host.Scope, id string) error {
			err := b.h.EndHandoff(s, id, host.HandoffDone)
			if errors.Is(err, host.ErrNoHandoff) {
				return nil
			}
			return err
		},
		"RequestApproval": func(s host.Scope, id string) error {
			_, err := b.h.RequestApproval(ctx, s, id, host.Approval{}, store.Actor{}, 0)
			return err
		},
		"DecideApproval": func(s host.Scope, id string) error {
			err := b.h.DecideApproval(s, id, "a_none", true, "", "test")
			if errors.Is(err, host.ErrNoApproval) {
				return nil
			}
			return err
		},
		"Close": func(s host.Scope, id string) error { return b.h.Close(s, id, false, "test") },
	}
	names := []string{"Session", "Do", "Call", "Hands", "Watch", "ListTabs", "SelectedPage", "SetControl", "SetMotion", "RaiseHandoff", "EndHandoff", "RequestApproval", "DecideApproval", "Close"}
	for _, name := range names {
		call := calls[name]
		for what, s := range map[string]host.Scope{
			"a key of another workspace":  host.InWorkspace(other.ID),
			"an app that does not manage": host.Within(func(ws string) bool { return ws == other.ID }),
			"the zero scope":              {},
		} {
			if err := call(s, x.ID); !errors.Is(err, host.ErrNoSession) {
				t.Errorf("%s, %s: %v, want ErrNoSession", name, what, err)
			}
		}
		if err := call(host.InWorkspace(b.ws), "s_missing"); !errors.Is(err, host.ErrNoSession) {
			t.Errorf("%s of a session that does not exist: %v, want ErrNoSession", name, err)
		}
		if err := call(host.InWorkspace(b.ws), x.ID); err != nil {
			t.Errorf("%s in the session's own workspace: %v", name, err)
		}
	}
	if !errors.Is(host.ErrNoSession, store.ErrNotFound) {
		t.Error("ErrNoSession is not a store.ErrNotFound: a route would not answer it 404")
	}
}

// Every exported method of Host that takes a session id takes the caller's Scope with it, so that a
// new entry point cannot leave the check out.
func TestEveryEntryPointTakesAScope(t *testing.T) {
	exempt := []string{"Control", "Release", "ReplayDir", "DeleteReplay", "BeginWrite"}
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := gotoken.NewFileSet()
	seen := 0
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range file.Decls {
			fn, ok := d.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || !fn.Name.IsExported() || slices.Contains(exempt, fn.Name.Name) {
				continue
			}
			star, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
			if !ok || star.X.(*ast.Ident).Name != "Host" {
				continue
			}
			takesSession, takesScope := false, false
			for _, p := range fn.Type.Params.List {
				if id, ok := p.Type.(*ast.Ident); ok && id.Name == "Scope" {
					takesScope = true
				}
				for _, n := range p.Names {
					if n.Name == "sessionID" {
						takesSession = true
					}
				}
			}
			if takesSession {
				seen++
				if !takesScope {
					t.Errorf("%s: Host.%s takes a session id without the caller's Scope", fset.Position(fn.Pos()), fn.Name.Name)
				}
			}
		}
	}
	if seen < 10 {
		t.Errorf("found %d entry points with a session id: the test does not read the host", seen)
	}
}
