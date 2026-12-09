package webtest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// viewProblem answers what is wrong with the view shown, or "": no view, a view with nothing in it, or a
// failed call the page shows (an alert).
const viewProblem = `((allowed) => {
  const main = document.querySelector('.shell > main');
  if (!main) return 'the page shows no shell: ' + document.body.innerText.slice(0, 200);
  const alert = [...document.querySelectorAll('[role=alert]')].find((e) => e.offsetParent !== null && !allowed.some((a) => e.innerText.includes(a)));
  if (alert) return 'an alert: ' + alert.innerText;
  const view = [...main.children].filter((e) => !e.matches('nav.tabs, .banner'));
  if (!view.length) return 'no view';
  const text = view.map((e) => e.innerText).join('').trim();
  if (!text && !main.querySelector('canvas, img, svg')) return 'an empty view';
  return '';
})`

// Problem answers what is wrong with the view shown, or "".
func (b *Browser) Problem() string {
	b.t.Helper()
	var problem string
	allowed, _ := json.Marshal(append([]string{}, b.Allowed...))
	b.Must(viewProblem+"("+string(allowed)+")", &problem)
	return problem
}

// Check fails the test when the page reported an error or shows a view with a problem; where names it.
func (b *Browser) Check(where string) {
	b.t.Helper()
	if problem := b.Problem(); problem != "" {
		b.t.Errorf("%s: %s", where, problem)
	}
	for _, e := range b.TakeErrors() {
		b.t.Errorf("%s: %s", where, e)
	}
}

// Click clicks the first element of the selector whose text or label contains text ("" for any), and
// fails the test when there is none.
func (b *Browser) Click(selector, text string) {
	b.t.Helper()
	var ok bool
	b.Must(`(() => {
  const want = `+quote(text)+`;
  const el = [...document.querySelectorAll(`+quote(selector)+`)].find((e) => !want || e.innerText.includes(want) || (e.getAttribute('aria-label') ?? '').includes(want));
  if (!el) return false;
  el.click();
  return true;
})()`, &ok)
	if !ok {
		b.t.Fatalf("nothing to click: %s %q", selector, text)
	}
}

func quote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `'`, `\'`, "\n", `\n`)
	return "'" + r.Replace(s) + "'"
}

func (b *Browser) hrefs(selector string) []string {
	b.t.Helper()
	var out []string
	b.Must(`[...document.querySelectorAll(`+quote(selector)+`)].map((a) => a.getAttribute('href'))`, &out)
	return out
}

func (b *Browser) hash() string {
	var h string
	b.Must("location.hash", &h)
	return h
}

// show goes to a hash the way a click on a link does, lets the view load, and checks it.
func (b *Browser) show(hash string) {
	b.t.Helper()
	b.Must("location.hash = "+quote(hash), nil)
	b.Settle(3 * time.Second)
	b.Check(hash)
}

// details are the routes of view.ts that name one thing: the walk opens the first link of each it finds.
var details = regexp.MustCompile(`^#/(s|workflows|replays|sites|projects|activity/s|activity/p)/[^/]+$`)

// Walk walks the signed-in page: every place of the rail, every tab of each, and the first link of every
// route that names one thing. It fails the test on a view that is empty or shows an alert, and on anything
// the page reported as wrong. It answers the hashes it showed.
func (b *Browser) Walk() []string {
	b.t.Helper()
	b.Wait(`document.querySelector('.shell nav.rail')`, 15*time.Second, "the page is signed in")
	b.Settle(3 * time.Second)
	b.Check("the first view")
	var shown []string
	seen := map[string]bool{}
	visit := func(h string) {
		if seen[h] {
			return
		}
		seen[h] = true
		b.show(h)
		shown = append(shown, h)
	}
	for _, place := range b.hrefs("nav.rail a.item") {
		b.show(place)
		for _, tab := range append([]string{b.hash()}, b.hrefs("nav.tabs a.tab")...) {
			visit(tab)
		}
	}
	kinds := map[string]bool{}
	for _, h := range slices.Clone(shown) {
		b.show(h)
		for _, link := range b.hrefs("main a[href^='#/']") {
			m := details.FindStringSubmatch(link)
			if m == nil || kinds[m[1]] {
				continue
			}
			kinds[m[1]] = true
			visit(link)
			b.show(h)
		}
	}
	b.walkAll()
	return shown
}

// walkAll chooses All workspaces in the rail's switcher, when there is a workspace to choose it beside,
// walks every place and tab again, and opens and cancels the question a new session asks there.
func (b *Browser) walkAll() {
	b.t.Helper()
	b.show("#/")
	var has bool
	b.Must(`!!document.querySelector('.switcher .current')`, &has)
	if !has {
		return
	}
	var before string
	b.Must(`document.querySelector('.switcher .current .name')?.innerText ?? ''`, &before)
	b.Click(".switcher .current", "")
	b.Wait(`document.querySelector('.switcher .menu')`, 5*time.Second, "the switcher's menu")
	b.Must(`!!document.querySelector('.switcher .menu .every')`, &has)
	if !has || before == "" {
		b.Click(".switcher .current", "")
		return
	}
	b.Click(".switcher .menu .every", "All workspaces")
	b.Wait(`document.querySelector('.switcher .current')?.innerText.includes('All workspaces')`, 5*time.Second, "All workspaces chosen")
	b.Check("All workspaces")
	for _, place := range b.hrefs("nav.rail a.item") {
		b.show(place)
		for _, tab := range b.hrefs("nav.tabs a.tab") {
			b.show(tab)
		}
	}
	b.show("#/")
	b.Click(".strip .new", "")
	b.Wait(`document.querySelector('dialog.ask[open] .item')`, 5*time.Second, "the question which workspace a new session opens in")
	b.Click("dialog.ask .cancel", "")
	b.Wait(`!document.querySelector('dialog.ask[open]')`, 5*time.Second, "the question closed")

	// Back to the workspace chosen before, for what the caller does next.
	b.Click(".switcher .current", "")
	b.Wait(`document.querySelector('.switcher .menu')`, 5*time.Second, "the switcher's menu")
	b.Must(`(() => {
  const want = `+quote(before)+`;
  const el = [...document.querySelectorAll('.switcher .menu .item:not(.every):not(.new)')].find((e) => e.querySelector('.name')?.innerText === want);
  el?.click();
  return !!el;
})()`, &has)
	if !has {
		b.t.Fatalf("the workspace %q is not in the switcher", before)
	}
	b.Wait(`document.querySelector('.switcher .current .name')?.innerText === `+quote(before), 5*time.Second, "the workspace chosen again")
	b.Settle(time.Second)
}

// Views answers the views the route type of web/src/lib/view.ts names.
func Views(t testing.TB) []string {
	t.Helper()
	_, file, _, _ := runtime.Caller(0)
	src, err := os.ReadFile(filepath.Join(filepath.Dir(file), "..", "..", "..", "web", "src", "lib", "view.ts"))
	if err != nil {
		t.Fatal(err)
	}
	line := regexp.MustCompile(`export type Route =([^\n]*)`).FindSubmatch(src)
	if line == nil {
		t.Fatal("view.ts has no Route type")
	}
	var out []string
	for _, m := range regexp.MustCompile(`view: '(\w+)'(?:; scope: ([^;]+);)?`).FindAllSubmatch(line[1], -1) {
		if len(m[2]) == 0 {
			out = append(out, string(m[1]))
			continue
		}
		for _, s := range regexp.MustCompile(`'(\w+)'`).FindAllSubmatch(m[2], -1) {
			out = append(out, string(m[1])+":"+string(s[1]))
		}
	}
	return out
}

// ViewOf names the view of a hash as Views does, as parseRoute in view.ts reads it.
func ViewOf(hash string) string {
	p := strings.Split(strings.TrimPrefix(strings.TrimPrefix(hash, "#"), "/"), "/")
	switch {
	case p[0] == "":
		return "sessions"
	case p[0] == "s":
		return "session"
	case p[0] == "activity" && len(p) == 1:
		return "activity:workspace"
	case p[0] == "activity" && p[1] == "s":
		return "activity:session"
	case p[0] == "activity":
		return "activity:project"
	}
	return p[0]
}

// Missed answers the views of view.ts that none of the hashes shows.
func Missed(t testing.TB, shown []string) []string {
	got := map[string]bool{}
	for _, h := range shown {
		got[ViewOf(h)] = true
	}
	var out []string
	for _, v := range Views(t) {
		if !got[v] {
			out = append(out, v)
		}
	}
	return out
}
