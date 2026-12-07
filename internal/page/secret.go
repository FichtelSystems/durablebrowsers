package page

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"net/url"
	"slices"
	"strings"
	"sync"
)

// A secret is typed by the daemon and is in no answer, event or picture: its field is masked, text is scrubbed where read, no picture is taken after a fill, and browser_evaluate is refused.

// Masked is what shows in place of a secret.
const Masked = "••••"

// ErrSecretShown refuses a picture while a secret may be on screen.
var ErrSecretShown = errors.New("a secret was filled on this page: no picture of it until the page loads another document")

// ErrSecretFilled refuses a script in a session that was given a secret.
var ErrSecretFilled = errors.New("a secret was filled in this session: browser_evaluate is refused on every tab until the session sleeps or closes, since a script reads what the page holds")

// How many values and one-time codes a session keeps to scrub text of. A code never takes the place of a value.
const (
	maxScrubValues = 32
	maxScrubCodes  = 16
)

// secretBook is what a session's tabs share of the secrets it was given: the values to scrub text of, and whether any was filled. It has its own lock, so that text is scrubbed where it is read, also under a page's lock.
type secretBook struct {
	mu     sync.Mutex
	values []string // oldest first
	codes  []string
	forms  []string // every form of both, longest first
	filled bool
	// scripted: a script of browser_evaluate ran in the session, which may hold any tab: it takes no secret until it sleeps or closes.
	scripted bool
}

func (b *secretBook) add(v string, code bool) {
	if b == nil || v == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if code {
		b.codes = keep(b.codes, v, maxScrubCodes)
	} else {
		b.values = keep(b.values, v, maxScrubValues)
	}
	b.forms = b.forms[:0]
	for _, x := range append(append([]string{}, b.values...), b.codes...) {
		for _, f := range scrubForms(x) {
			if !slices.Contains(b.forms, f) {
				b.forms = append(b.forms, f)
			}
		}
	}
	// Longest first: a form that holds a shorter one goes whole.
	slices.SortStableFunc(b.forms, func(x, y string) int { return len(y) - len(x) })
}

// keep adds v to list once, dropping the oldest past max.
func keep(list []string, v string, max int) []string {
	list = slices.DeleteFunc(list, func(x string) bool { return x == v })
	list = append(list, v)
	if over := len(list) - max; over > 0 {
		list = list[over:]
	}
	return list
}

func (b *secretBook) scrub(s string) string {
	if b == nil || s == "" {
		return s
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, f := range b.forms {
		s = strings.ReplaceAll(s, f, Masked)
	}
	return s
}

// has reports whether the book holds anything to scrub.
func (b *secretBook) has() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.forms) > 0
}

// longest is the length of the longest form in the book, 0 for none.
func (b *secretBook) longest() int {
	if b == nil {
		return 0
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.forms) == 0 {
		return 0
	}
	return len(b.forms[0]) // longest first
}

// scrubRemote takes the secrets out of the strings of a value the page logged, once it is parsed and before text cuts it: a string's value, a description and the values of a preview.
func (b *secretBook) scrubRemote(o *remoteObject) {
	if !b.has() {
		return
	}
	if o.Type == "string" && len(o.Value) > 0 {
		var s string
		if json.Unmarshal(o.Value, &s) == nil {
			if c := b.scrub(s); c != s {
				o.Value, _ = json.Marshal(c)
			}
		}
	}
	o.Description = b.scrub(o.Description)
	if o.Preview != nil {
		for i := range o.Preview.Properties {
			o.Preview.Properties[i].Value = b.scrub(o.Preview.Properties[i].Value)
		}
	}
}

// maskBytes overwrites every form of every value in data with '*', byte for byte: offsets into data stay what they were.
func (b *secretBook) maskBytes(data []byte) {
	if b == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, f := range b.forms {
		for i := 0; ; {
			j := bytes.Index(data[i:], []byte(f))
			if j < 0 {
				break
			}
			for k := i + j; k < i+j+len(f); k++ {
				data[k] = '*'
			}
			i += j + len(f)
		}
	}
}

// scrubTree takes the secrets out of every name, value and property of a tree as the browser gave it, and of the trees of its frames.
func (b *secretBook) scrubTree(t *axTree) {
	if b == nil || t == nil {
		return
	}
	b.mu.Lock()
	empty := len(b.forms) == 0
	b.mu.Unlock()
	if empty {
		return
	}
	fix := func(v *axValue) bool {
		if v == nil || len(v.Value) == 0 {
			return false
		}
		var s string
		if json.Unmarshal(v.Value, &s) != nil {
			return false
		}
		if c := b.scrub(s); c != s {
			v.Value, _ = json.Marshal(c)
			return true
		}
		return false
	}
	for _, n := range t.Nodes {
		fix(n.Name)
		if fix(n.Value) {
			n.scrubbed = true
		}
		for i := range n.Properties {
			fix(&n.Properties[i].Value)
		}
	}
	for _, sub := range t.Frames {
		b.scrubTree(sub)
	}
}

func (b *secretBook) setFilled() {
	if b != nil {
		b.mu.Lock()
		b.filled = true
		b.mu.Unlock()
	}
}

func (b *secretBook) wasFilled() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.filled
}

// setScripted marks that a script ran in the session (browser_evaluate): no secret goes in until it sleeps or closes.
func (b *secretBook) setScripted() {
	if b != nil {
		b.mu.Lock()
		b.scripted = true
		b.mu.Unlock()
	}
}

func (b *secretBook) wasScripted() bool {
	if b == nil {
		return false
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.scripted
}

// scrubText takes the session's secrets out of text the page gave. It takes no lock of the page: it is safe under p.mu.
func (p *Page) scrubText(s string) string { return p.book.Load().scrub(s) }

// Scrub replaces in s every value a tab of the session was given by a fill of a secret with Masked. Text is scrubbed where the page reads it; every answer goes through this as well.
func (p *Page) Scrub(s string) string { return p.scrubText(s) }

// SecretFilled reports whether a secret was filled in the session of this tab.
func (p *Page) SecretFilled() bool { return p.book.Load().wasFilled() }

// MarkScripted marks that a program other than the daemon runs scripts in the session (a CDP door): as after browser_evaluate, no secret goes in until the session sleeps or closes.
func (p *Page) MarkScripted() { p.book.Load().setScripted() }

// The kinds of secret a field takes.
const (
	// SecretPassword is a value for a password field only.
	SecretPassword = "password"
	// SecretText is a value the owner marked as text (a username): for a text or an e-mail field.
	SecretText = "text"
	// SecretCode is a one-time code.
	SecretCode = "code"
)

// SecretField is what the page says of a field a secret is to go into.
type SecretField struct {
	Tag          string `json:"tag"`  // "INPUT"
	Type         string `json:"type"` // the input's type as the browser reads it
	Autocomplete string `json:"auto"`
	Origin       string `json:"origin"` // the origin of the field's frame
	SameDoc      bool   `json:"doc"`    // the field is of its frame's document
}

// FieldTakes says why a field does not take a secret of a kind, "" when it does: a password only into a password field, a text secret into a text or an e-mail field, a code into a text, tel or number field or one that asks for a one-time code.
func FieldTakes(kind string, f SecretField) string {
	if f.Tag != "INPUT" {
		return "a secret goes into an input field, not this element"
	}
	switch kind {
	case SecretPassword:
		if f.Type == "password" {
			return ""
		}
		return "a password goes only into a password field (the owner marks a username as a text secret: durablebrowsers secret set NAME --text)"
	case SecretText:
		if f.Type == "text" || f.Type == "email" {
			return ""
		}
		return "a text secret goes only into a text or an e-mail field"
	case SecretCode:
		otc := slices.Contains(strings.Fields(f.Autocomplete), "one-time-code")
		if f.Type == "text" || f.Type == "tel" || f.Type == "number" || (otc && f.Type == "password") {
			return ""
		}
		return "a one-time code goes only into a text, tel or number field, or one that asks for a one-time code"
	}
	return "this secret's kind is not known"
}

// secretProbe runs on a field in the daemon's isolated world of its frame and says what it is and the origin of its frame.
const secretProbe = `function() { // durablebrowsers secret probe
	return {tag: this.tagName, type: String(this.type || '').toLowerCase(), auto: String(this.getAttribute('autocomplete') || '').toLowerCase(),
		origin: String(self.origin), doc: this.ownerDocument === document}
}`

// secretType runs on the field and types the secret in place of what it held, only while its frame's origin is still the one that was checked and the field is of that frame's document, all in one turn of the page: no script of the page runs between the check and the typing.
const secretType = `function(v, want, wantType) { // durablebrowsers secret type
	if (String(self.origin) !== want || this.ownerDocument !== document) return 'origin'
	if (String(this.type || '').toLowerCase() !== wantType) return 'kind'
	this.focus()
	if (this.getRootNode().activeElement !== this) return 'focus'
	const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set
	try { if (typeof this.select === 'function') this.select() } catch (e) {}
	if (this.value !== '' && (this.selectionStart === null || this.selectionEnd - this.selectionStart !== this.value.length)) set.call(this, '')
	let ok = false
	try { ok = document.execCommand('insertText', false, v) } catch (e) {}
	if (!ok) {
		set.call(this, v)
		this.dispatchEvent(new InputEvent('input', {bubbles: true, inputType: 'insertText'}))
		this.dispatchEvent(new Event('change', {bubbles: true}))
	}
	return 'ok'
}`

// SecretGiver hands FillSecret what to type once the field is known and ready: the text, and whether it is a one-time code. The text is never in an error.
type SecretGiver func(ctx context.Context, f SecretField) (text string, code bool, err error)

// FillSecret types a secret into a field once it is visible, enabled and editable, in place of what it held. give is asked in the page right before the typing, with what the field is and the origin of its frame, so a field in a frame of another site never gets the secret, and a one-time code is made when the field is ready.
func (p *Page) FillSecret(ctx context.Context, ref string, give SecretGiver) (desc string, err error) {
	actx, a, done := p.begin(ctx)
	defer done()
	n, err := p.node(ref)
	if err != nil {
		return "", err
	}
	if p.book.Load().wasScripted() {
		return "", &SecretRefused{Why: "a script ran in this session (browser_evaluate), and may read a field back from any tab: no secret goes in until the session sleeps or closes"}
	}
	r, err := a.ready(actx, ref, n, field)
	if err != nil {
		return "", err
	}
	s := n.session(p)
	var f SecretField
	if err := callOn(actx, s, r.obj, secretProbe, &f); err != nil {
		return "", gone(ref, n, err)
	}
	if !f.SameDoc {
		return "", &SecretRefused{Why: "the field is not of its frame's document"}
	}
	text, code, err := give(ctx, f)
	if err != nil {
		return "", err
	}
	// Pictures stop and the field is masked before the text reaches the page.
	undo := p.holdSecret(n, text, code)
	var res string
	if err := callOn(actx, s, r.obj, secretType, &res, text, f.Origin, f.Type); err != nil {
		p.book.Load().setFilled()
		return "", &FillUnsure{err: gone(ref, n, err)}
	}
	switch res {
	case "ok":
		p.book.Load().setFilled()
		return n.desc, nil
	case "origin":
		undo()
		return "", &SecretRefused{Why: "the field's frame went to another site before the secret was typed"}
	case "kind":
		undo()
		return "", &SecretRefused{Why: "the field changed its type before the secret was typed"}
	case "focus":
		undo()
		return "", fmt.Errorf("%s (%s) did not take the focus: nothing was typed", ref, n.desc)
	}
	p.book.Load().setFilled()
	return "", &FillUnsure{err: fmt.Errorf("%s (%s) gave no answer the daemon knows", ref, n.desc)}
}

// FillUnsure is a fill that ended without a sure answer (a time-out, a tab that went, an unknown result): the secret may be in the field, so the mask and the holds stay, and the fill counts as made.
type FillUnsure struct{ err error }

func (e *FillUnsure) Error() string {
	return e.err.Error() + " (the secret may have been typed: the field stays masked)"
}

func (e *FillUnsure) Unwrap() error { return e.err }

// SecretRefused is a secret kept from a field, in the rule's own words: never the address or the value.
type SecretRefused struct{ Why string }

func (e *SecretRefused) Error() string { return "the secret was not filled: " + e.Why }

func fieldKey(n node) refKey {
	key := refKey{backend: n.backend}
	if n.fr != nil {
		key.frame = n.fr.key
	}
	return key
}

// holdSecret marks the field as holding a secret for its document, stops the tab's pictures until another document loaded, and keeps the value to scrub text of. undo puts the field and the pictures back as they were, for a fill that typed nothing; the value stays in the book, which only masks more.
func (p *Page) holdSecret(n node, text string, code bool) (undo func()) {
	key := fieldKey(n)
	p.book.Load().add(text, code)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.secretFields == nil {
		p.secretFields = map[refKey]bool{}
	}
	wasField, wasHold, wasLoader := p.secretFields[key], p.secretHold, p.secretLoader
	p.secretFields[key] = true
	p.secretHold = true
	p.secretLoader = p.loader
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if !wasField {
			delete(p.secretFields, key)
		}
		p.secretHold, p.secretLoader = wasHold, wasLoader
	}
}

// scrubForms are the ways a value may come back in text: as it is, escaped for an address (Go's query and path escaping, the browser's form encoding, encodeURIComponent), for HTML, for JSON and as a snapshot quotes a name.
func scrubForms(v string) []string {
	if v == "" {
		return nil
	}
	forms := []string{v}
	jsonHTML, _ := json.Marshal(v)
	var plain strings.Builder
	enc := json.NewEncoder(&plain)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	inQuotes := strings.TrimSuffix(quoted(v), `"`)[1:] // as a snapshot quotes a name
	for _, f := range []string{
		url.QueryEscape(v), url.PathEscape(v), formEncode(v), uriComponent(v), html.EscapeString(v), inQuotes,
		strings.Trim(string(jsonHTML), `"`), strings.Trim(strings.TrimSpace(plain.String()), `"`),
	} {
		if f != "" && !slices.Contains(forms, f) {
			forms = append(forms, f)
		}
	}
	return forms
}

// formEncode is the WHATWG application/x-www-form-urlencoded byte serializer, as a browser sends a form: letters, digits and *-._ stay, a space is +, every other byte %XX.
func formEncode(v string) string {
	return percent(v, "*-._", true)
}

// uriComponent is JavaScript's encodeURIComponent: letters, digits and -_.!~*'() stay, every other byte of UTF-8 is %XX.
func uriComponent(v string) string {
	return percent(v, "-_.!~*'()", false)
}

func percent(v, keep string, plus bool) string {
	const hex = "0123456789ABCDEF"
	var b strings.Builder
	for i := 0; i < len(v); i++ {
		c := v[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', strings.IndexByte(keep, c) >= 0:
			b.WriteByte(c)
		case c == ' ' && plus:
			b.WriteByte('+')
		default:
			b.WriteByte('%')
			b.WriteByte(hex[c>>4])
			b.WriteByte(hex[c&15])
		}
	}
	return b.String()
}

// SecretShown reports whether a secret may be on the tab's screen: from a fill until another document loaded.
func (p *Page) SecretShown() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.secretHold
}

// releaseSecretLocked ends the hold of pictures when the main frame loaded another document than the one a secret was typed into.
func (p *Page) releaseSecretLocked(loader string) {
	if p.secretHold && loader != p.secretLoader {
		p.secretHold = false
	}
}

// maskedLocked reports whether a field of a document shows a mask: it holds a secret or a password the agent typed.
func (p *Page) maskedLocked(key refKey) bool { return p.secretFields[key] || p.typedFields[key] }

// passwordProbe runs on a field in the daemon's isolated world and says whether it is a password field: type=password, or autocomplete asking for a current or a new password.
const passwordProbe = `function() { // durablebrowsers password probe
	if (String(this.type || '').toLowerCase() === 'password') return true
	const a = String(this.getAttribute && this.getAttribute('autocomplete') || '').toLowerCase().split(/\s+/)
	return a.includes('current-password') || a.includes('new-password')
}`

// holdTyped keeps what the agent typed into a password field out of every answer from now on: the text joins the scrub book for the runtime's life (however short: a short value is only guessable, a leak is worse), and the field shows as Masked.
func (p *Page) holdTyped(n node, text string) {
	p.book.Load().add(text, false)
	key := fieldKey(n)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.typedFields == nil {
		p.typedFields = map[refKey]bool{}
	}
	p.typedFields[key] = true
}

// maskedRef refuses an edit of a field that holds a secret: a part of the value typed away would be a value the agent chose.
func (p *Page) maskedRef(ref string, n node) error {
	p.mu.Lock()
	masked := p.secretFields[fieldKey(n)]
	p.mu.Unlock()
	if masked {
		return fmt.Errorf("%s (%s) holds a secret: it takes no other typing; fill it again with browser_fill_secret", ref, n.desc)
	}
	return nil
}

// pressThrough are the keys that may be pressed in a field that holds a secret: they move on or send, and change nothing in it.
var pressThrough = map[string]bool{"Enter": true, "Tab": true, "Escape": true}

// typedRef refuses a key that edits a field a typed password went into: a key changes the value to one the book has no text of (a Backspace leaves a part that is in no form of it).
func (p *Page) typedRef(ref string, n node) error {
	p.mu.Lock()
	typed := p.typedFields[fieldKey(n)]
	p.mu.Unlock()
	if typed {
		return fmt.Errorf("%s (%s) holds a typed password: browser_press takes only Enter, Tab and Escape there; type the whole value again with browser_type or browser_fill", ref, n.desc)
	}
	return nil
}

// activeElement finds the element that has the focus from the main frame, through shadow roots and into the documents of frames it may read (of its origin, in its process): their fields are of the same process, keyed as the main frame's.
const activeElement = `(() => { // durablebrowsers active
	let a = document.activeElement
	for (;;) {
		if (a && a.shadowRoot && a.shadowRoot.activeElement) { a = a.shadowRoot.activeElement; continue }
		let d = null
		try { d = a && a.contentDocument } catch (e) {}
		if (d && d.activeElement && d.activeElement !== d.body) { a = d.activeElement; continue }
		return a
	}
})()`

// focusMasked reports whether the element with the focus holds a secret, once a field of the tab holds one.
func (p *Page) focusMasked(ctx context.Context, a *act) bool {
	p.mu.Lock()
	held := false
	for _, v := range p.secretFields {
		held = held || v
	}
	for _, v := range p.typedFields {
		held = held || v
	}
	p.mu.Unlock()
	if !held {
		return false
	}
	world, err := a.world(ctx, p.s, p.frameOf(nil))
	if err != nil {
		return true
	}
	a.used[p.s] = true
	var res struct {
		Result struct {
			ObjectID string `json:"objectId"`
		} `json:"result"`
	}
	if err := p.s.Call(ctx, "Runtime.evaluate", map[string]any{"expression": activeElement, "contextId": world, "objectGroup": objectGroup}, &res); err != nil {
		return true
	}
	if res.Result.ObjectID == "" {
		return false // nothing has the focus
	}
	var d struct {
		Node struct {
			BackendNodeID int64  `json:"backendNodeId"`
			NodeName      string `json:"nodeName"`
		} `json:"node"`
	}
	if err := p.s.Call(ctx, "DOM.describeNode", map[string]any{"objectId": res.Result.ObjectID}, &d); err != nil {
		return true
	}
	if n := d.Node.NodeName; n == "IFRAME" || n == "FRAME" {
		return true // a frame of another process: its focus is not read here
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	key := refKey{backend: d.Node.BackendNodeID}
	return p.secretFields[key] || p.typedFields[key]
}
