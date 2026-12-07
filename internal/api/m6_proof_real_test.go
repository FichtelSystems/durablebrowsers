package api_test

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// Agent A (a key, project one) signs in by hand (the password by the secret's name) and saves the steps with
// browser_workflow. 2.
func TestRealM6Proof(t *testing.T) {
	d, site, _ := startReal(t, "unused")
	owner := d.owner.Token()
	u, _ := url.Parse(site.URL)
	const password = "Kettle-7731-secret"
	if code := d.call("PUT", "/api/v1/workspaces/default/secrets/fixture", owner, map[string]any{"sites": []string{u.Host}, "value": password}, nil); code != 201 {
		t.Fatalf("secret: %d", code)
	}
	a := d.client("/mcp", "agent-a", d.keyWith("agent-a", "full"), map[string]string{tools.ProjectHeader: "/src/one", tools.AgentHeader: "claude-code"})
	b := d.client("/mcp", "agent-b", d.keyWith("agent-b", "full"), map[string]string{tools.ProjectHeader: "/src/two", tools.AgentHeader: "claude-code"})

	// What an agent sends and is answered, in characters, for the count.
	chars := map[string]int{}
	var answers []string
	call := func(cs string, way string, wantErr bool, name string, args map[string]any) string {
		t.Helper()
		agent := a
		if cs == "b" {
			agent = b
		}
		out := tool(t, agent, wantErr, name, args)
		in, _ := json.Marshal(args)
		chars[way] += len(name) + len(in) + len(out)
		answers = append(answers, out)
		return out
	}
	signedIn := func(who, text string) {
		t.Helper()
		if !strings.Contains(text, "Signed in as "+who) {
			t.Fatalf("not signed in as %s:\n%.800s", who, text)
		}
	}

	// 1.
	login := call("a", "hand", false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	call("a", "hand", false, "browser_type", map[string]any{"ref": refIn(t, login, `textbox "Username"`), "text": "alice"})
	call("a", "hand", false, "browser_fill_secret", map[string]any{"ref": refIn(t, login, `textbox "Password"`), "secret": "fixture"})
	after := call("a", "hand", false, "browser_click", map[string]any{"ref": refIn(t, login, `button "Sign in"`)})
	signedIn("alice", after) // the click's answer is the account page
	saved := call("a", "save", false, "browser_workflow", map[string]any{"action": "save", "name": "sign-in"})
	for _, want := range []string{`saved "sign-in"`, "4 steps", "params: username (text)", "← secret fixture"} {
		if !strings.Contains(saved, want) {
			t.Errorf("the save lacks %q:\n%s", want, saved)
		}
	}

	arrived := call("b", "b-arrive", false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	if !strings.Contains(arrived, "1 workflow of other projects") {
		t.Errorf("arriving does not name the workflow of the other project:\n%s", arrived)
	}
	ran := call("b", "flow", false, "browser_workflow", map[string]any{"action": "run", "name": "sign-in", "params": map[string]any{"username": "bob"}})
	if !strings.Contains(ran, "ran sign-in: 4 steps") {
		t.Fatalf("B's run:\n%s", ran)
	}
	signedIn("bob", call("b", "b-check", false, "browser_snapshot", map[string]any{}))

	site.RenameLogin(true)
	call("b", "b-reset", false, "browser_close", map[string]any{})
	call("b", "b-reset", false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	stop := call("b", "stop", true, "browser_workflow", map[string]any{"action": "run", "name": "sign-in", "params": map[string]any{"username": "bob"}})
	for _, want := range []string{"stopped at step 2 of 4", `looked for: textbox "Username"`, "the page:", `textbox "Login name"`, `textbox "Password"`} {
		if !strings.Contains(stop, want) {
			t.Errorf("the stop lacks %q:\n%s", want, stop)
		}
	}

	// B finishes by hand from the page the answer showed, and saves.
	form := call("b", "repair", false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	call("b", "repair", false, "browser_type", map[string]any{"ref": refIn(t, form, `textbox "Login name"`), "text": "bob"})
	call("b", "repair", false, "browser_fill_secret", map[string]any{"ref": refIn(t, form, `textbox "Password"`), "secret": "fixture"})
	call("b", "repair", false, "browser_click", map[string]any{"ref": refIn(t, form, `button "Sign in"`)})
	signedIn("bob", call("b", "repair", false, "browser_snapshot", map[string]any{}))
	fixed := call("b", "repair", false, "browser_workflow", map[string]any{"action": "save", "name": "sign-in"})
	if !strings.Contains(fixed, `saved "sign-in"`) || !strings.Contains(fixed, "4 steps") || !strings.Contains(fixed, `textbox "Login name"`) || !strings.Contains(fixed, "← username") || strings.Contains(fixed, "login_name") || strings.Contains(fixed, "params changed") {
		t.Errorf("the corrected save:\n%s", fixed)
	}

	// The corrected version runs in one call, in a new browser.
	call("b", "b-reset", false, "browser_close", map[string]any{})
	call("b", "b-reset", false, "browser_navigate", map[string]any{"url": site.URL + "/login"})
	again := call("b", "flow2", false, "browser_workflow", map[string]any{"action": "run", "name": "sign-in", "params": map[string]any{"username": "carol"}})
	if !strings.Contains(again, "ran sign-in: 4 steps") {
		t.Fatalf("the corrected run:\n%s", again)
	}
	signedIn("carol", call("b", "b-check", false, "browser_snapshot", map[string]any{}))

	// The password is in no answer.
	for _, text := range answers {
		if strings.Contains(text, password) {
			t.Errorf("an answer holds the password:\n%s", text)
		}
	}

	hand := chars["hand"] + chars["save"]
	t.Logf("by hand (navigate, type, fill_secret, click): %d characters, about %d tokens; saving it: %d, about %d", chars["hand"], chars["hand"]/4, chars["save"], chars["save"]/4)
	t.Logf("one workflow call: %d characters, about %d tokens (the by-hand way with its save: about %d)", chars["flow"], chars["flow"]/4, hand/4)
	t.Logf("the run that stopped: %d characters, about %d tokens; the repair by hand, the save included: about %d tokens; the corrected run: %d tokens",
		chars["stop"], chars["stop"]/4, chars["repair"]/4, chars["flow2"]/4)
	t.Logf("the stop's answer:\n%s", stop)
}
