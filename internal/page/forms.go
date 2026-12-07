package page

import (
	"context"
	"fmt"
	"strings"
)

// selectOptions runs on a select element and chooses the options whose value or label is one of those wanted, as a person's choice would: the others are unselected, and input and change are sent.
const selectOptions = `function(want) {
	const el = this
	if (el.tagName !== 'SELECT') return {err: 'not a select'}
	const opts = Array.from(el.options), label = o => o.label.trim()
	const pick = []
	for (const w of want) {
		const o = opts.find(o => o.value === w) || opts.find(o => label(o) === w.trim()) || opts.find(o => label(o).toLowerCase() === w.trim().toLowerCase())
		if (!o) return {err: 'no option', want: w, have: opts.slice(0, 30).map(label)}
		if (o.disabled) return {err: 'disabled option', want: label(o)}
		if (!pick.includes(o)) pick.push(o)
	}
	if (pick.length > 1 && !el.multiple) return {err: 'single'}
	for (const o of opts) o.selected = pick.includes(o)
	el.dispatchEvent(new Event('input', {bubbles: true}))
	el.dispatchEvent(new Event('change', {bubbles: true}))
	return {chosen: pick.map(label)}
}`

type selected struct {
	Err    string   `json:"err"`
	Want   string   `json:"want"`
	Have   []string `json:"have"`
	Chosen []string `json:"chosen"`
}

// Select chooses options of a select element by their value or label, once it is visible and enabled.
func (p *Page) Select(ctx context.Context, ref string, values []string) (desc string, chosen []string, err error) {
	if len(values) == 0 {
		return "", nil, fmt.Errorf("values is empty: name the options to choose, by value or label")
	}
	if len(values) > MaxItems {
		return "", nil, fmt.Errorf("values has %d options: at most %d go in one call", len(values), MaxItems)
	}
	actx, a, done := p.begin(ctx)
	defer done()
	n, err := p.node(ref)
	if err != nil {
		return "", nil, err
	}
	if err := p.maskedRef(ref, n); err != nil {
		return "", nil, err
	}
	r, err := a.ready(actx, ref, n, control)
	if err != nil {
		return "", nil, err
	}
	return p.choose(actx, ref, n, r.obj, values)
}

// MaxItems is the most fields of a fill and options of a select one call takes.
const MaxItems = 50

func (p *Page) choose(ctx context.Context, ref string, n node, obj string, values []string) (string, []string, error) {
	var res selected
	if err := callOn(ctx, n.session(p), obj, selectOptions, &res, values); err != nil {
		return "", nil, gone(ref, n, err)
	}
	what := fmt.Sprintf("%s (%s)", ref, n.desc)
	switch res.Err {
	case "":
		return n.desc, res.Chosen, nil
	case "not a select":
		return "", nil, fmt.Errorf("%s is not a select: click it, then click its option", what)
	case "no option":
		return "", nil, fmt.Errorf("%s has no option %q; it has %s", what, res.Want, quoteAll(res.Have))
	case "disabled option":
		return "", nil, fmt.Errorf("option %q of %s is disabled", res.Want, what)
	case "single":
		return "", nil, fmt.Errorf("%s takes one option only", what)
	}
	return "", nil, fmt.Errorf("%s: %s", what, res.Err)
}

func quoteAll(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	q := make([]string, len(list))
	for i, s := range list {
		q[i] = fmt.Sprintf("%q", clean(s, 60))
	}
	return strings.Join(q, ", ")
}

// kindOf runs on an element and says how a value is filled into it.
const kindOf = `function() {
	const t = this.tagName
	if (t === 'SELECT') return 'select'
	if (t === 'INPUT') {
		const y = this.type
		if (y === 'checkbox' || y === 'radio') return y + (this.checked ? ':on' : ':off')
		if (y === 'file') return 'file'
		if (['date', 'time', 'datetime-local', 'month', 'week', 'color', 'range'].includes(y)) return 'set:' + y
		return 'text'
	}
	if (t === 'TEXTAREA' || this.isContentEditable) return 'text'
	return 'other'
}`

// setValue runs on an input that takes no typing (a date, a colour, a range) and sets its value as the browser's own picker would.
const setValue = `function(v) {
	const set = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set
	this.focus()
	set.call(this, v)
	this.dispatchEvent(new Event('input', {bubbles: true}))
	this.dispatchEvent(new Event('change', {bubbles: true}))
	return this.value
}`

// Field is one field of a Fill and the value it gets.
type Field struct {
	Ref   string
	Value string
}

// Fill fills several fields, one after the other, each as its kind takes a value: text is typed in place of what the field held, a checkbox is clicked when it is not as wanted, a select chooses.
func (p *Page) Fill(ctx context.Context, fields []Field) (filled []string, err error) {
	filled, _, err = p.FillMasking(ctx, fields)
	return filled, err
}

// FillMasking is Fill that also says how many fields took a password, whose text is masked from now on (see holdTyped).
func (p *Page) FillMasking(ctx context.Context, fields []Field) (filled []string, masked int, err error) {
	if len(fields) == 0 {
		return nil, 0, fmt.Errorf("fields is empty: give each field's ref and value")
	}
	if len(fields) > MaxItems {
		return nil, 0, fmt.Errorf("fields has %d fields: at most %d go in one call", len(fields), MaxItems)
	}
	// One time for all of them: a field that does not get ready uses up the call's, not its own.
	actx, a, done := p.begin(ctx)
	defer done()
	for _, f := range fields {
		desc, pass, err := a.fill(actx, f)
		if pass {
			masked++
		}
		if err != nil {
			if len(filled) > 0 {
				err = fmt.Errorf("%w (filled before it: %s)", err, strings.Join(filled, ", "))
			}
			return filled, masked, err
		}
		filled = append(filled, desc)
	}
	return filled, masked, nil
}

// fill fills one field; pass says it took a password.
func (a *act) fill(ctx context.Context, f Field) (desc string, pass bool, err error) {
	p := a.p
	n, err := p.node(f.Ref)
	if err != nil {
		return "", false, err
	}
	if err := p.maskedRef(f.Ref, n); err != nil {
		return "", false, err
	}
	obj, err := a.object(ctx, n)
	if err != nil {
		return "", false, gone(f.Ref, n, err)
	}
	var kind string
	if err := callOn(ctx, n.session(p), obj, kindOf, &kind); err != nil {
		return "", false, gone(f.Ref, n, err)
	}
	what := fmt.Sprintf("%s (%s)", f.Ref, n.desc)
	switch {
	case kind == "text":
		r, err := a.ready(ctx, f.Ref, n, field)
		if err != nil {
			return "", false, err
		}
		pass, err := p.typeInto(ctx, f.Ref, n, r.obj, f.Value, true)
		return n.desc, pass, err
	case kind == "select":
		r, err := a.ready(ctx, f.Ref, n, control)
		if err != nil {
			return "", false, err
		}
		_, _, err = p.choose(ctx, f.Ref, n, r.obj, []string{f.Value})
		return n.desc, false, err
	case strings.HasPrefix(kind, "checkbox:"), strings.HasPrefix(kind, "radio:"):
		want, ok := truth(f.Value)
		if !ok {
			return "", false, fmt.Errorf("%s takes \"true\" or \"false\", not %q", what, f.Value)
		}
		on := strings.HasSuffix(kind, ":on")
		if want == on {
			return n.desc, false, nil
		}
		if !want && strings.HasPrefix(kind, "radio:") {
			return "", false, fmt.Errorf("%s is a radio button: choose another of its group instead", what)
		}
		_, err := a.click(ctx, f.Ref, ClickOptions{})
		return n.desc, false, err
	case strings.HasPrefix(kind, "set:"):
		r, err := a.ready(ctx, f.Ref, n, field)
		if err != nil {
			return "", false, err
		}
		var got string
		if err := callOn(ctx, n.session(p), r.obj, setValue, &got, f.Value); err != nil {
			return "", false, gone(f.Ref, n, err)
		}
		if got == "" && f.Value != "" {
			return "", false, fmt.Errorf("%s did not take %q: a %s field takes %s", what, f.Value, strings.TrimPrefix(kind, "set:"), formats[strings.TrimPrefix(kind, "set:")])
		}
		return n.desc, false, nil
	case kind == "file":
		return "", false, fmt.Errorf("%s is a file input: use browser_upload", what)
	}
	return "", false, fmt.Errorf("%s cannot be filled: it is no field; click or type into it instead", what)
}

// formats are what the inputs that take no typing take.
var formats = map[string]string{
	"date": "yyyy-mm-dd", "time": "hh:mm", "datetime-local": "yyyy-mm-ddThh:mm", "month": "yyyy-mm",
	"week": "yyyy-Www", "color": "#rrggbb", "range": "a number in its range",
}

func truth(s string) (value, ok bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "true", "on", "yes", "checked", "1":
		return true, true
	case "false", "off", "no", "unchecked", "0":
		return false, true
	}
	return false, false
}
