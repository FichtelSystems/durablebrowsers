package api_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const playwrightVersion = "1.65.2"

// playwrightCore finds the playwright-core package for the real test of the door: DURABLEBROWSERS_PLAYWRIGHT
// names its folder, else the repository's .scratch/pw has it, installed there with npm when it is missing
// (never globally, never into web/).
func playwrightCore(t *testing.T) (node, module string) {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed: the door's Playwright test needs it")
	}
	if dir := os.Getenv("DURABLEBROWSERS_PLAYWRIGHT"); dir != "" {
		return node, dir
	}
	root, err := filepath.Abs(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	scratch := filepath.Join(root, ".scratch", "pw")
	module = filepath.Join(scratch, "node_modules", "playwright-core")
	if _, err := os.Stat(filepath.Join(module, "package.json")); err == nil {
		return node, module
	}
	npm, err := exec.LookPath("npm")
	if err != nil {
		t.Skip("npm is not installed and playwright-core is not in .scratch/pw")
	}
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(scratch, "package.json")); err != nil {
		if err := os.WriteFile(filepath.Join(scratch, "package.json"), []byte(`{"name":"pw","private":true}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, npm, "install", "--no-audit", "--no-fund", "--prefix", scratch, "playwright-core@"+playwrightVersion)
	cmd.Env = append(os.Environ(), "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("npm install playwright-core: %v\n%s", err, out)
	}
	return node, module
}

const doorScript = `
const pw = require(process.env.PW_MODULE);
(async () => {
  const opts = { headers: { Authorization: 'Bearer ' + process.env.DOOR_KEY }, timeout: 30000 };
  const a = await pw.chromium.connectOverCDP(process.env.DOOR_A, opts);
  const b = await pw.chromium.connectOverCDP(process.env.DOOR_B, opts);
  const out = {};
  const pagesA = a.contexts().flatMap(c => c.pages());
  const pagesB = b.contexts().flatMap(c => c.pages());
  out.urlsA = pagesA.map(p => p.url());
  out.urlsB = pagesB.map(p => p.url());
  const page = pagesA.find(p => p.url().includes('/login'));
  out.heading = await page.locator('h1').first().textContent();
  out.title = await page.title();
  await page.fill('input[name=user]', 'door');
  out.typed = await page.inputValue('input[name=user]');
  // What only the same page in the same browser keeps: a value of the
  // page's script and a cookie set through the door.
  await page.evaluate(() => { window.__door = 'kept'; });
  await a.contexts()[0].addCookies([{ name: 'door', value: 'kept', url: new URL(page.url()).origin }]);

  const pageB = pagesB.find(p => p.url().includes('/form'));
  const sB = await b.contexts()[0].newCDPSession(pageB);
  const other = (await sB.send('Target.getTargetInfo')).targetInfo.targetId;

  const sA = await a.contexts()[0].newCDPSession(page);
  out.targetsA = (await sA.send('Target.getTargets')).targetInfos.map(t => t.url);
  try { await sA.send('Target.attachToTarget', { targetId: other, flatten: true }); out.attachOther = 'attached'; }
  catch (e) { out.attachOther = e.message; }
  try { await sA.send('Target.closeTarget', { targetId: other }); out.closeOther = 'closed'; }
  catch (e) { out.closeOther = e.message; }
  try { await sA.send('Fetch.disable'); out.fetchDisable = 'done'; }
  catch (e) { out.fetchDisable = e.message; }
  try { await page.goto(process.env.DAEMON + '/api/v1/health', { timeout: 10000 }); out.daemon = 'opened'; }
  catch (e) { out.daemon = e.message; }
  out.after = page.url();
  console.log(JSON.stringify(out));
  await a.close();
  await b.close();
})().catch(e => { console.error(e && e.stack || String(e)); process.exit(1); });
`

// Playwright's connectOverCDP drives a session through its door on a real Chrome: it reads and fills the
// fixture's page; from one session's door the other session's tab is not listed, cannot be attached or
// closed, the guard cannot be turned off and the daemon's address does not open.
func TestRealCDPDoorWithPlaywright(t *testing.T) {
	d, site, _ := startReal(t, "worker-1")
	node, module := playwrightCore(t)
	owner := d.owner.Token()
	key, code, _ := d.doorKey(t, map[string]any{"name": "playwright", "cdp": true})
	if code != 201 {
		t.Fatalf("a key with the door: %d", code)
	}
	open := func(path string) string {
		var x struct{ ID string }
		if code := d.call("POST", "/api/v1/workspaces/default/sessions", owner, map[string]string{}, &x); code != 201 {
			t.Fatalf("open: %d", code)
		}
		var res struct {
			Text    string `json:"text"`
			IsError bool   `json:"isError"`
		}
		if code := d.call("POST", "/api/v1/sessions/"+x.ID+"/tools/browser_navigate", owner, map[string]string{"url": site.URL + path}, &res); code != 200 || res.IsError {
			t.Fatalf("navigate: %d %s", code, res.Text)
		}
		return x.ID
	}
	a, b := open("/login"), open("/form")
	ws := strings.Replace(d.url, "http", "ws", 1)

	dir := t.TempDir()
	script := filepath.Join(dir, "door.js")
	if err := os.WriteFile(script, []byte(doorScript), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, script)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "PW_MODULE="+module, "DOOR_KEY="+key,
		"DOOR_A="+ws+"/api/v1/sessions/"+a+"/cdp", "DOOR_B="+ws+"/api/v1/sessions/"+b+"/cdp",
		"DAEMON="+d.url, "PLAYWRIGHT_SKIP_BROWSER_DOWNLOAD=1")
	out, err := cmd.Output()
	if err != nil {
		var stderr string
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("the Playwright program: %v\n%s\n%s", err, out, stderr)
	}
	t.Logf("Playwright: %s", out)
	var got struct {
		URLsA, URLsB                                  []string
		Heading, Title, Typed                         string
		TargetsA                                      []string
		AttachOther, CloseOther, FetchDisable, Daemon string
		After                                         string
	}
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("%v in %s", err, out)
	}
	if got.Heading != "Sign in" || got.Title != "Sign in" || got.Typed != "door" {
		t.Errorf("the fixture's page through the door: %+v", got)
	}
	for _, u := range append(got.URLsA, got.TargetsA...) {
		if strings.Contains(u, "/form") {
			t.Errorf("the other session's tab is seen from the door: %v %v", got.URLsA, got.TargetsA)
		}
	}
	if len(got.URLsA) != 1 || len(got.URLsB) != 1 {
		t.Errorf("the pages of the doors: %v %v", got.URLsA, got.URLsB)
	}
	if !strings.Contains(got.AttachOther, "No target with given id found") || !strings.Contains(got.CloseOther, "No target with given id found") {
		t.Errorf("the other session's tab from the door: attach %q, close %q", got.AttachOther, got.CloseOther)
	}
	if !strings.Contains(got.FetchDisable, "not allowed through the CDP door") {
		t.Errorf("Fetch.disable: %q", got.FetchDisable)
	}
	if !strings.Contains(got.Daemon, "durablebrowsers itself") || strings.Contains(got.After, "/api/v1/health") {
		t.Errorf("the daemon's address through the door: %q, then at %s", got.Daemon, got.After)
	}
	for _, r := range d.browserRequests() {
		if !strings.Contains(r, "/cdp") {
			t.Errorf("a browser reached the daemon: %s", r)
		}
	}

	// The doors closed with their client; the sessions take calls again.
	waitUntil(t, "the doors to close", func() bool { return !d.h.DoorOpen(a) && !d.h.DoorOpen(b) })
	var res struct {
		Text    string `json:"text"`
		IsError bool   `json:"isError"`
	}
	if code := d.call("POST", "/api/v1/sessions/"+a+"/tools/browser_snapshot", owner, map[string]string{}, &res); code != 200 || res.IsError || !strings.Contains(res.Text, "Sign in") {
		t.Errorf("a call after the door: %d %s", code, res.Text)
	}
	if code := d.call("POST", "/api/v1/sessions/"+a+"/tools/browser_evaluate", owner, map[string]string{"expression": "window.__door + ' ' + document.cookie"}, &res); code != 200 || res.IsError ||
		!strings.Contains(res.Text, "kept door=kept") || strings.Contains(res.Text, "woke") {
		t.Errorf("the session after the door: %d %s", code, res.Text)
	}
	all, _ := d.pages("/api/v1/sessions/"+a+"/events", owner, 100)
	for _, e := range all.Events {
		if e.Kind == "lifecycle" && (strings.Contains(e.Text, "its tab") || strings.HasPrefix(e.Text, "woke")) {
			t.Errorf("a lifecycle line after the door: %s", e.Text)
		}
	}
}
