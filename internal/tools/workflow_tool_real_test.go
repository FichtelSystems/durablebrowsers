package tools

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
	"github.com/FichtelSystems/durablebrowsers/internal/secrets"
)

// The issue's done check: an agent signs in on the fixture site by hand (the password by the secret's name)
// and saves its steps with browser_workflow; in a new session its browser_navigate to the site names the
// saved sign-in, and run signs it in.
func TestRealWorkflowToolSignsIn(t *testing.T) {
	if os.Getenv("DURABLEBROWSERS_REAL_CHROME") == "" {
		t.Skip("set DURABLEBROWSERS_REAL_CHROME=1 to start a real browser")
	}
	site := fixture.Start(t)
	g, _ := realRig(t)
	sealer, err := secrets.NewSealer(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	g.r.Secrets = secrets.New(g.r.store, sealer)
	u, _ := url.Parse(site.URL)
	const password = "Kettle-7731-secret"
	sites, value := []string{u.Host}, password
	if _, _, err := g.r.Secrets.Set(g.c.WorkspaceID, "fixture", secrets.Change{Sites: &sites, Value: &value}); err != nil {
		t.Fatal(err)
	}

	// By hand, once.
	login := g.ok("browser_navigate", `{"url": "`+site.URL+`/login"}`)
	g.ok("browser_type", `{"ref": "`+refIn(t, login, "textbox", "Username")+`", "text": "dw"}`)
	g.ok("browser_fill_secret", `{"ref": "`+refIn(t, login, "textbox", "Password")+`", "secret": "fixture"}`)
	g.ok("browser_click", `{"ref": "`+refIn(t, login, "button", "Sign in")+`"}`)
	if text := g.ok("browser_snapshot", `{}`); !strings.Contains(text, "Signed in as dw") {
		t.Fatalf("not signed in by hand:\n%s", text)
	}
	saved := g.ok("browser_workflow", `{"action": "save", "name": "sign-in"}`)
	t.Logf("%s", saved)
	for _, want := range []string{`saved "sign-in" for ` + u.Host + ` · version 1 · 4 steps`, "params: username (text)", "← secret fixture", "· then at " + site.URL + "/account"} {
		if !strings.Contains(saved, want) {
			t.Errorf("the save lacks %q:\n%s", want, saved)
		}
	}

	// A new session, signed out: arriving on the site names the sign-in.
	g.ok("browser_close", `{}`)
	arrived := g.ok("browser_navigate", `{"url": "`+site.URL+`/login"}`)
	if !strings.Contains(arrived, `workflows saved for `+u.Host+`: "sign-in"; browser_workflow {"action": "list"} shows them`) {
		t.Errorf("arriving does not name the sign-in:\n%s", arrived)
	}
	ran := g.ok("browser_workflow", `{"action": "run", "name": "sign-in", "params": {"username": "alice"}}`)
	t.Logf("%s", ran)
	if !strings.Contains(ran, "ran sign-in: 4 steps") {
		t.Fatalf("the run:\n%s", ran)
	}
	if text := g.ok("browser_snapshot", `{}`); !strings.Contains(text, "Signed in as alice") {
		t.Errorf("the run did not sign in:\n%s", text)
	}
	for _, text := range []string{saved, arrived, ran} {
		if strings.Contains(text, password) {
			t.Errorf("an answer holds the password:\n%s", text)
		}
	}
}
