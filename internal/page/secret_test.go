package page

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/cdp/cdptest"
)

// secretValue has characters that escape differently for an address, a form, HTML and JSON.
const secretValue = `p@ss "word" & <x>/1~*`

// giver hands a secret of a kind to a field of the fake page's origin only, as the tool's giver does with the site rule and FieldTakes.
func giver(text, kind string) SecretGiver {
	return func(_ context.Context, f SecretField) (string, bool, error) {
		if f.Origin != "https://shop.test" {
			return "", false, &SecretRefused{Why: "not this site"}
		}
		if why := FieldTakes(kind, f); why != "" {
			return "", false, &SecretRefused{Why: why}
		}
		return text, kind == SecretCode, nil
	}
}

// A field that got a secret shows a mask in every snapshot and diff, no picture is taken until another document loaded, no script runs in the session, and text is scrubbed of the value in every escaped form.
func TestFillSecret(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:password" })
	snap(t, ctx, p, SnapshotOptions{})
	desc, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretPassword))
	if err != nil || desc != `textbox "Search"` {
		t.Fatalf("fill: %q %v", desc, err)
	}
	if got := tab(t, b).Field; got != secretValue {
		t.Fatalf("the field holds %q", got)
	}
	ch, err := p.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	s := snap(t, ctx, p, SnapshotOptions{})
	for what, text := range map[string]string{"changes": ch.Text, "snapshot": s.Text} {
		if strings.Contains(text, "p@ss") || !strings.Contains(text, `textbox "Search" [ref=e1]: `+Masked) {
			t.Errorf("%s:\n%s", what, text)
		}
	}
	if !p.SecretShown() || !p.SecretFilled() {
		t.Error("a secret on screen is not said")
	}
	if _, err := p.Screenshot(ctx, false); !errors.Is(err, ErrSecretShown) {
		t.Errorf("a screenshot while a secret shows: %v", err)
	}
	if _, err := p.Looks(ctx, []Look{{Label: "a", View: DefaultViewport}}, false); !errors.Is(err, ErrSecretShown) {
		t.Errorf("a look at devices while a secret shows: %v", err)
	}
	if _, err := p.Animate(ctx, AnimateOptions{Ref: "e2"}); !errors.Is(err, ErrSecretShown) {
		t.Errorf("an animation while a secret shows: %v", err)
	}
	frames := make(chan []byte, 8)
	stop := p.Watch(480, func(jpeg []byte) { frames <- jpeg })
	select {
	case <-frames:
		t.Error("the screencast showed a frame while a secret shows")
	case <-time.After(300 * time.Millisecond):
	}
	stop()

	// Every escaped form is scrubbed; text without it is left alone.
	for _, form := range []string{
		secretValue, url.QueryEscape(secretValue), url.PathEscape(secretValue),
		`p%40ss+%22word%22+%26+%3Cx%3E%2F1%7E*`,     // a form, as a browser sends it
		`p%40ss%20%22word%22%20%26%20%3Cx%3E%2F1~*`, // encodeURIComponent
		`p@ss &#34;word&#34; &amp; &lt;x&gt;/1~*`,   // HTML
		`p@ss \"word\" \u0026 \u003cx\u003e/1~*`,    // JSON
	} {
		if got := p.Scrub("title: " + form + " end"); got != "title: "+Masked+" end" {
			t.Errorf("scrub of %q: %q", form, got)
		}
	}
	if got := p.Scrub("nothing here"); got != "nothing here" {
		t.Errorf("scrub of other text: %q", got)
	}

	// Another document: pictures again, no mask; scripts stay refused for the session, and the values are still scrubbed.
	if _, err := p.Navigate(ctx, "https://shop.test/next"); err != nil {
		t.Fatal(err)
	}
	if p.SecretShown() {
		t.Error("pictures are still held after a load")
	}
	if _, err := p.Screenshot(ctx, false); err != nil {
		t.Errorf("a screenshot after a load: %v", err)
	}
	if _, err := p.Evaluate(ctx, "location.search", "", 0); !errors.Is(err, ErrSecretFilled) {
		t.Errorf("a script in the next document: %v", err)
	}
	if strings.Contains(snap(t, ctx, p, SnapshotOptions{}).Text, Masked) {
		t.Error("the new document's field is masked")
	}
	if got := p.Scrub(secretValue); got != Masked {
		t.Errorf("scrub after a load: %q", got)
	}
}

// A secret goes only into a field of its kind, of a site the giver allows, checked in the field's own frame and again in the turn that types it; a fill that typed nothing holds no picture.
func TestFillSecretRefused(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeButton] = "checkbox:off" })
	snap(t, ctx, p, SnapshotOptions{})
	var refused *SecretRefused
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretPassword)); !errors.As(err, &refused) || !strings.Contains(err.Error(), "password field") {
		t.Errorf("a password into a text field: %v", err)
	}
	if _, err := p.FillSecret(ctx, "e2", giver(secretValue, SecretText)); !errors.As(err, &refused) {
		t.Errorf("a checkbox: %v", err)
	}
	b.Change(func() { b.SecretOrigin = "https://evil.test" })
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText)); !errors.As(err, &refused) || !strings.Contains(err.Error(), "another site") {
		t.Errorf("a frame that changed its site before the typing: %v", err)
	}
	b.Change(func() { b.SecretOrigin, b.SecretFocus = "", "focus" })
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText)); err == nil || !strings.Contains(err.Error(), "did not take the focus") {
		t.Errorf("a field that lost the focus: %v", err)
	}
	if got := tab(t, b).Field; got != "" {
		t.Errorf("a refused fill typed %q", got)
	}
	if p.SecretShown() || p.SecretFilled() || strings.Contains(snap(t, ctx, p, SnapshotOptions{}).Text, Masked) {
		t.Error("a fill that typed nothing holds the pictures, the scripts or the mask")
	}

	// A frame of another site, in the tab's process and in its own.
	for _, kind := range []cdptest.FrameKind{cdptest.LocalFrame, cdptest.RemoteFrame} {
		ctx, b, p := fakePage(t, kind, func(b *cdptest.Browser) { b.FrameOrigin = "https://ads.test" })
		s := snap(t, ctx, p, SnapshotOptions{})
		m := regexp.MustCompile(`textbox "Message" \[ref=(e[0-9]+)\]`).FindStringSubmatch(s.Text)
		if m == nil {
			t.Fatalf("kind %d: no field in the frame:\n%s", kind, s.Text)
		}
		if _, err := p.FillSecret(ctx, m[1], giver(secretValue, SecretText)); !errors.As(err, &refused) {
			t.Errorf("kind %d: a frame of another site: %v", kind, err)
		}
		if got := tab(t, b).FrameField; got != "" {
			t.Errorf("kind %d: the frame got %q", kind, got)
		}
		if p.SecretShown() {
			t.Errorf("kind %d: a refused fill holds the pictures", kind)
		}
		if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText)); err != nil {
			t.Errorf("kind %d: the page's own field: %v", kind, err)
		}
	}
}

// Which field takes which secret.
func TestFieldTakes(t *testing.T) {
	in := func(typ, auto string) SecretField { return SecretField{Tag: "INPUT", Type: typ, Autocomplete: auto} }
	for _, c := range []struct {
		kind string
		f    SecretField
		ok   bool
	}{
		{SecretPassword, in("password", ""), true},
		{SecretPassword, in("text", ""), false},
		{SecretPassword, in("email", ""), false},
		{SecretText, in("text", ""), true},
		{SecretText, in("email", ""), true},
		{SecretText, in("search", ""), false},
		{SecretText, in("url", ""), false},
		{SecretText, in("password", ""), false},
		{SecretText, SecretField{Tag: "TEXTAREA", Type: "textarea"}, false},
		{SecretCode, in("text", ""), true},
		{SecretCode, in("tel", ""), true},
		{SecretCode, in("number", ""), true},
		{SecretCode, in("password", "one-time-code"), true},
		{SecretCode, in("password", ""), false},
		{SecretCode, in("search", ""), false},
		{SecretCode, in("email", ""), false},
		{"other", in("text", ""), false},
	} {
		if got := FieldTakes(c.kind, c.f) == ""; got != c.ok {
			t.Errorf("%s into %+v: %v, want %v", c.kind, c.f, got, c.ok)
		}
	}
}

// A script ran in the session: no secret goes in, in the next document or in another tab, since the script may hold any of them.
func TestFillSecretAfterAScript(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	b.Change(func() { b.Script["1"] = cdptest.Script{Value: 1} })
	p := tabs.Selected()
	snap(t, ctx, p, SnapshotOptions{})
	if _, err := p.Evaluate(ctx, "1", "", 0); err != nil {
		t.Fatal(err)
	}
	var refused *SecretRefused
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText)); !errors.As(err, &refused) || !strings.Contains(err.Error(), "a script ran in this session") {
		t.Errorf("a fill after a script: %v", err)
	}
	if _, err := p.Navigate(ctx, "https://shop.test/again"); err != nil {
		t.Fatal(err)
	}
	snap(t, ctx, p, SnapshotOptions{})
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText)); !errors.As(err, &refused) {
		t.Errorf("a fill in the next document: %v", err)
	}
	if _, _, err := tabs.Open(ctx, "https://shop.test/login"); err != nil {
		t.Fatal(err)
	}
	other := tabs.Selected()
	snap(t, ctx, other, SnapshotOptions{})
	if _, err := other.FillSecret(ctx, other.TabID()+"e1", giver(secretValue, SecretText)); !errors.As(err, &refused) {
		t.Errorf("a fill in another tab: %v", err)
	}
	for _, tb := range b.Tabs() {
		if tb.Field != "" {
			t.Errorf("tab %s got %q", tb.ID, tb.Field)
		}
	}
}

// A fill that cannot tell whether it typed keeps the mask and the holds and counts as made; one the typing turn refused (the field changed its type) lets go.
func TestFillSecretUnsureAndTypeChange(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame)
	snap(t, ctx, p, SnapshotOptions{})
	b.Change(func() { b.SecretType = "password" }) // the text field became another
	var refused *SecretRefused
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText)); !errors.As(err, &refused) || !strings.Contains(err.Error(), "changed its type") {
		t.Errorf("a field that changed its type: %v", err)
	}
	if p.SecretShown() || p.SecretFilled() {
		t.Error("a refused typing holds the pictures")
	}
	b.Change(func() { b.SecretType, b.SecretFails = "", true })
	_, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretText))
	var unsure *FillUnsure
	if !errors.As(err, &unsure) || strings.Contains(err.Error(), "p@ss") {
		t.Fatalf("an error after the typing: %v", err)
	}
	if !p.SecretShown() || !p.SecretFilled() || !strings.Contains(snap(t, ctx, p, SnapshotOptions{}).Text, Masked) {
		t.Error("an unsure fill let go of the mask or the holds")
	}
}

// Focus on a frame's element, whose document is not read from the tab, counts as the masked field's.
func TestPressWithFocusInAFrame(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.LocalFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeFrameField] = "input:text" })
	s := snap(t, ctx, p, SnapshotOptions{})
	m := regexp.MustCompile(`textbox "Message" \[ref=(e[0-9]+)\]`).FindStringSubmatch(s.Text)
	if m == nil {
		t.Fatalf("no field in the frame:\n%s", s.Text)
	}
	if _, err := p.FillSecret(ctx, m[1], giver(secretValue, SecretText)); err != nil {
		t.Fatal(err)
	}
	if got := tab(t, b).FrameField; got != secretValue {
		t.Fatalf("the frame's field holds %q", got)
	}
	if _, _, _, err := p.Press(ctx, "", "Backspace"); err == nil || !strings.Contains(err.Error(), "holds a secret") {
		t.Errorf("a key with the focus in the frame: %v", err)
	}
	if _, _, _, err := p.Press(ctx, "", "Enter"); err != nil {
		t.Errorf("Enter: %v", err)
	}
}

// A field that holds a secret takes no other typing, and no key but Enter, Tab and Escape while it has the focus.
func TestMaskedFieldTakesNoEdit(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:password" })
	snap(t, ctx, p, SnapshotOptions{})
	if _, err := p.FillSecret(ctx, "e1", giver(secretValue, SecretPassword)); err != nil {
		t.Fatal(err)
	}
	refusedEdit := func(what string, err error) {
		t.Helper()
		if err == nil || !strings.Contains(err.Error(), "holds a secret") {
			t.Errorf("%s: %v", what, err)
		}
	}
	_, _, err := p.Type(ctx, "e1", "x", true, false)
	refusedEdit("type", err)
	_, err = p.Fill(ctx, []Field{{"e1", "x"}})
	refusedEdit("fill", err)
	_, _, err = p.Select(ctx, "e1", []string{"x"})
	refusedEdit("select", err)
	_, _, _, err = p.Press(ctx, "e1", "Backspace")
	refusedEdit("press on the ref", err)
	_, _, _, err = p.Press(ctx, "", "Control+a")
	refusedEdit("press with the field focused", err)
	for _, key := range []string{"Enter", "Tab", "Shift+Tab", "Escape"} {
		if _, _, _, err := p.Press(ctx, "", key); err != nil {
			t.Errorf("%s: %v", key, err)
		}
	}
	if got := tab(t, b).Field; got != secretValue {
		t.Errorf("the field holds %q", got)
	}
	// Another field takes typing as before.
	if _, _, _, err := p.Press(ctx, "e2", "a"); err != nil && strings.Contains(err.Error(), "holds a secret") {
		t.Errorf("a key on another element: %v", err)
	}
}

// Text is scrubbed where it is read, before a cut: a value that a cut would split is masked whole, whatever maxChars the agent picks.
func TestScrubBeforeCuts(t *testing.T) {
	ctx, b, p := fakePage(t, cdptest.NoFrame, func(b *cdptest.Browser) { b.Kinds[cdptest.NodeField] = "input:password" })
	snap(t, ctx, p, SnapshotOptions{})
	const v = "Zq8Kp2Wm7Xr4"
	if _, err := p.FillSecret(ctx, "e1", giver(v, SecretPassword)); err != nil {
		t.Fatal(err)
	}
	node := func(id, role, name string, backend int, kids ...string) map[string]any {
		return map[string]any{"nodeId": id, "ignored": false, "childIds": kids, "backendDOMNodeId": backend,
			"role": map[string]any{"type": "role", "value": role}, "name": map[string]any{"type": "computedString", "value": name}}
	}
	// The value straddles the 120 characters a name keeps, and sits in a paragraph without a space for the reader to cut at.
	filler := strings.Repeat("a", 115)
	nodes := []map[string]any{
		node("1", "RootWebArea", "Welcome", 1, "2"),
		node("2", "main", "", 2, "3", "4"),
		node("3", "heading", filler+v, 3),
		node("4", "paragraph", "", 4, "5"),
		node("5", "StaticText", "x"+v+"y"+strings.Repeat("b", 40), 5),
	}
	for _, n := range nodes[1:] {
		n["parentId"] = map[string]string{"2": "1", "3": "2", "4": "2", "5": "4"}[n["nodeId"].(string)]
	}
	b.SetTree(nodes)
	s := snap(t, ctx, p, SnapshotOptions{})
	if strings.Contains(s.Text, v[:4]) || !strings.Contains(s.Text, Masked) {
		t.Errorf("a name cut across the value:\n%s", s.Text)
	}
	for _, max := range []int{3, 7, 50} {
		var all strings.Builder
		for n := 1; ; n++ {
			r, err := p.Read(ctx, ReadOptions{MaxChars: max, Page: n})
			if err != nil {
				t.Fatalf("maxChars %d, page %d: %v", max, n, err)
			}
			all.WriteString(r.Text)
			if n >= r.Pages {
				break
			}
		}
		joined := strings.Join(strings.Fields(all.String()), "")
		if strings.Contains(joined, v) || strings.Contains(joined, v[:6]) {
			t.Errorf("browser_read at maxChars %d leaks the value in parts:\n%s", max, all.String())
		}
	}
}

// The values are the session's: a tab that closes drops none, and codes never push a value out.
func TestSecretBookIsTheSessions(t *testing.T) {
	ctx, b, tabs := fakeTabs(t)
	first := tabs.Selected()
	id, _, err := tabs.Open(ctx, "https://shop.test/login")
	if err != nil {
		t.Fatal(err)
	}
	popup := tabs.Selected()
	b.Change(func() { b.Kinds[cdptest.NodeField] = "input:password" })
	snap(t, ctx, popup, SnapshotOptions{})
	if _, err := popup.FillSecret(ctx, popup.TabID()+"e1", giver(secretValue, SecretPassword)); err != nil {
		t.Fatal(err)
	}
	if _, err := first.Evaluate(ctx, "1", "", 0); !errors.Is(err, ErrSecretFilled) {
		t.Errorf("a script in another tab of the session: %v", err)
	}
	if _, err := tabs.Close(ctx, id); err != nil {
		t.Fatal(err)
	}
	if got := first.Scrub("x " + secretValue); got != "x "+Masked {
		t.Errorf("a closed tab dropped the value: %q", got)
	}
	book := first.book.Load()
	for i := 0; i < 3*maxScrubCodes; i++ {
		book.add(strings.Repeat("9", 4)+string(rune('a'+i%26))+string(rune('a'+i/26)), true)
	}
	if got := first.Scrub(secretValue); got != Masked {
		t.Errorf("codes pushed the value out: %q", got)
	}
	for i := 0; i < maxScrubValues+5; i++ {
		book.add("value-"+strings.Repeat("v", i+4), false)
	}
	book.mu.Lock()
	nv, nc := len(book.values), len(book.codes)
	book.mu.Unlock()
	if nv != maxScrubValues || nc != maxScrubCodes {
		t.Errorf("the book keeps %d values and %d codes", nv, nc)
	}
}

// A download read in parts is masked in the whole file first: no offset cuts the value into parts that pass.
func TestMaskBytesKeepsOffsets(t *testing.T) {
	b := &secretBook{}
	b.add("Zq8Kp2Wm", false)
	data := []byte("head Zq8Kp2Wm tail Zq8Kp2Wm")
	b.maskBytes(data)
	if string(data) != "head ******** tail ********" {
		t.Errorf("masked: %q", data)
	}
}
