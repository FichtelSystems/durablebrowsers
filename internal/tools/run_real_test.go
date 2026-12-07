package tools

import (
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
	"github.com/FichtelSystems/durablebrowsers/internal/store"
)

// The issue's done check: the fixture's sign-in runs in one call in under two seconds, with no model between
// its steps; with the form changed the run stops at the field that changed, and its answer has that page's
// snapshot.
func TestRealRunWorkflow(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	// The password is a sealed secret of the workspace, for the fixture's host: the run fills it by name, as an
	// agent's browser_fill_secret does.
	sealer, err := secrets.NewSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g.r.Secrets = secrets.New(g.r.store, sealer)
	u, _ := url.Parse(site.URL)
	const password = "Kettle-7731-secret"
	sites := []string{u.Host}
	value := password
	if _, _, err := g.r.Secrets.Set(g.c.WorkspaceID, "fixture", secrets.Change{Sites: &sites, Value: &value}); err != nil {
		t.Fatal(err)
	}

	// The tab's first recorded step takes two screenshots (the plan: 67 ms) and the screencast has no frame yet:
	// that is the recorder's first-step cost, not the run's, so it is paid before the run is timed.
	g.ok("browser_navigate", `{"url": "`+site.URL+`/login"}`)
	g.replay(1)
	time.Sleep(time.Second)
	id := g.current()

	signIn := func(form string) WorkflowRun {
		return WorkflowRun{
			Session: id, Name: "sign-in", Version: 1,
			Params: []WorkflowParam{{Name: "user", Kind: store.ParamText}},
			Steps: []WorkflowStep{
				{Tool: "browser_navigate", Value: site.URL + form},
				{Tool: "browser_type", Locator: fakeLoc("textbox", "Username"), Param: "user"},
				{Tool: "browser_fill_secret", Locator: fakeLoc("textbox", "Password"), Secret: "fixture"},
				{Tool: "browser_click", Locator: fakeLoc("button", "Sign in"), Expect: &WorkflowExpect{URL: site.URL + "/account"}},
			},
			Values: map[string]string{"user": "alice"},
		}
	}

	out, err := g.r.RunWorkflow(t.Context(), g.c, signIn("/login"))
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%s\n(took %s)", out.Text, out.Took)
	if !out.OK || out.Ran != 4 {
		t.Fatalf("the sign-in did not run: %+v\n%s", out.Stopped, out.Text)
	}
	if out.Took > 2*time.Second {
		t.Errorf("the sign-in took %s, want under 2 s", out.Took)
	}
	if text := g.ok("browser_snapshot", `{}`); !strings.Contains(text, "Signed in as alice") {
		t.Errorf("not signed in:\n%s", text)
	}
	if strings.Contains(out.Text, password) {
		t.Errorf("the answer holds the password:\n%s", out.Text)
	}

	// The form changed: the fixture's variant of the sign-in names its first field Login name.
	out, err = g.r.RunWorkflow(t.Context(), g.c, signIn("/login/renamed"))
	if err != nil {
		t.Fatal(err)
	}
	if out.OK || out.Stopped == nil || out.Stopped.Step != 2 || out.Stopped.Looked != `textbox "Username"` {
		t.Fatalf("the changed form: %+v\n%s", out.Stopped, out.Text)
	}
	if !strings.Contains(out.Text, "the page:") || !strings.Contains(out.Text, `textbox "Login name"`) || !strings.Contains(out.Text, `button "Sign in"`) {
		t.Errorf("the answer has not the page's snapshot:\n%s", out.Text)
	}
	if strings.Contains(out.Text, password) {
		t.Errorf("the answer holds the password:\n%s", out.Text)
	}
}
