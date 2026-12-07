package page

import (
	"context"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// keyDef is a key as Input.dispatchKeyEvent describes it: its key value, its physical code, the Windows virtual key code that pages still read as keyCode, and the text it types, if any.
type keyDef struct {
	key, code string
	vk        int
	text      string
	mod       int // its bit in "modifiers", for a modifier key
}

// The modifier keys' bits, as Input.dispatchKeyEvent and dispatchMouseEvent take them.
const (
	modAlt     = 1
	modControl = 2
	modMeta    = 4
	modShift   = 8
)

// keys are the named keys, by their name in small letters.
var keys = func() map[string]keyDef {
	m := map[string]keyDef{
		"alt":        {key: "Alt", code: "AltLeft", vk: 18, mod: modAlt},
		"control":    {key: "Control", code: "ControlLeft", vk: 17, mod: modControl},
		"meta":       {key: "Meta", code: "MetaLeft", vk: 91, mod: modMeta},
		"shift":      {key: "Shift", code: "ShiftLeft", vk: 16, mod: modShift},
		"enter":      {key: "Enter", code: "Enter", vk: 13, text: "\r"},
		"tab":        {key: "Tab", code: "Tab", vk: 9},
		"escape":     {key: "Escape", code: "Escape", vk: 27},
		"backspace":  {key: "Backspace", code: "Backspace", vk: 8},
		"delete":     {key: "Delete", code: "Delete", vk: 46},
		"insert":     {key: "Insert", code: "Insert", vk: 45},
		"space":      {key: " ", code: "Space", vk: 32, text: " "},
		"arrowup":    {key: "ArrowUp", code: "ArrowUp", vk: 38},
		"arrowdown":  {key: "ArrowDown", code: "ArrowDown", vk: 40},
		"arrowleft":  {key: "ArrowLeft", code: "ArrowLeft", vk: 37},
		"arrowright": {key: "ArrowRight", code: "ArrowRight", vk: 39},
		"home":       {key: "Home", code: "Home", vk: 36},
		"end":        {key: "End", code: "End", vk: 35},
		"pageup":     {key: "PageUp", code: "PageUp", vk: 33},
		"pagedown":   {key: "PageDown", code: "PageDown", vk: 34},
	}
	for i := 1; i <= 12; i++ {
		name := fmt.Sprintf("F%d", i)
		m[strings.ToLower(name)] = keyDef{key: name, code: name, vk: 111 + i}
	}
	for alias, name := range map[string]string{
		"ctrl": "control", "cmd": "meta", "command": "meta", "option": "alt", "esc": "escape",
		"return": "enter", "del": "delete", "up": "arrowup", "down": "arrowdown", "left": "arrowleft", "right": "arrowright",
	} {
		m[alias] = m[name]
	}
	return m
}()

// punctuation are the keys of a US keyboard that type a sign, by the sign they type without Shift: their code and virtual key code.
var punctuation = map[rune]keyDef{
	'-': {code: "Minus", vk: 189}, '=': {code: "Equal", vk: 187}, '[': {code: "BracketLeft", vk: 219},
	']': {code: "BracketRight", vk: 221}, '\\': {code: "Backslash", vk: 220}, ';': {code: "Semicolon", vk: 186},
	'\'': {code: "Quote", vk: 222}, ',': {code: "Comma", vk: 188}, '.': {code: "Period", vk: 190},
	'/': {code: "Slash", vk: 191}, '`': {code: "Backquote", vk: 192},
}

// chord is a key with the modifiers held while it is pressed.
type chord struct {
	mods []keyDef
	key  keyDef
}

// bits is what the chord's modifiers hold, as "modifiers".
func (c chord) bits() int {
	b := 0
	for _, m := range c.mods {
		b |= m.mod
	}
	return b
}

func (c chord) String() string {
	var parts []string
	for _, m := range c.mods {
		parts = append(parts, m.key)
	}
	k := c.key.key
	if k == " " {
		k = "Space"
	}
	return strings.Join(append(parts, k), "+")
}

// parseChord reads a key or a chord: "Enter", "a", "Control+a", "Shift+Tab", "Control++".
func parseChord(s string) (chord, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return chord{}, fmt.Errorf("key is empty: name a key such as Enter, a or Control+a")
	}
	var parts []string
	if strings.HasSuffix(s, "++") {
		parts = append(strings.Split(strings.TrimSuffix(s, "++"), "+"), "+")
	} else if s == "+" {
		parts = []string{"+"}
	} else {
		parts = strings.Split(s, "+")
	}
	var c chord
	for i, part := range parts {
		part = strings.TrimSpace(part)
		last := i == len(parts)-1
		k, ok := keys[strings.ToLower(part)]
		switch {
		case !last && ok && k.mod != 0:
			c.mods = append(c.mods, k)
			continue
		case !last:
			return chord{}, fmt.Errorf("%q is not a modifier: a chord is modifiers and one key, such as Control+Shift+k", part)
		case ok:
			c.key = k
		case utf8.RuneCountInString(part) == 1:
			c.key = charKey([]rune(part)[0])
		default:
			return chord{}, fmt.Errorf("key %q is not known: name a key such as Enter, Tab, Escape, ArrowDown, F5, or one character", part)
		}
	}
	shift := c.bits()&modShift != 0
	typing := c.bits()&^modShift == 0 // with Control, Alt or Meta a key types nothing
	if r, _ := utf8.DecodeRuneInString(c.key.key); utf8.RuneCountInString(c.key.key) == 1 && unicode.IsLetter(r) && shift {
		c.key.key = strings.ToUpper(c.key.key)
		c.key.text = c.key.key
	}
	if !typing {
		c.key.text = ""
	}
	return c, nil
}

func charKey(r rune) keyDef {
	k := keyDef{key: string(r), text: string(r)}
	up := unicode.ToUpper(r)
	switch {
	case up >= 'A' && up <= 'Z':
		k.code, k.vk = "Key"+string(up), int(up)
	case r >= '0' && r <= '9':
		k.code, k.vk = "Digit"+string(r), int(r)
	default:
		if pk, ok := punctuation[r]; ok {
			k.code, k.vk = pk.code, pk.vk
		}
	}
	return k
}

// press presses a chord on the tab: the modifiers down in order, the key down and up, the modifiers up in reverse.
func (p *Page) press(ctx context.Context, c chord) error {
	held := 0
	send := func(typ string, k keyDef) error {
		ev := map[string]any{"type": typ, "key": k.key, "code": k.code, "windowsVirtualKeyCode": k.vk, "nativeVirtualKeyCode": k.vk, "modifiers": held}
		if typ == "keyDown" {
			ev["text"], ev["unmodifiedText"] = k.text, k.text
		}
		return p.s.Call(ctx, "Input.dispatchKeyEvent", ev, nil)
	}
	for _, m := range c.mods {
		held |= m.mod
		if err := send("rawKeyDown", m); err != nil {
			return err
		}
	}
	down := "rawKeyDown"
	if c.key.text != "" {
		down = "keyDown"
	}
	if err := send(down, c.key); err != nil {
		return err
	}
	if err := send("keyUp", c.key); err != nil {
		return err
	}
	for i := len(c.mods) - 1; i >= 0; i-- {
		held &^= c.mods[i].mod
		if err := send("keyUp", c.mods[i]); err != nil {
			return err
		}
	}
	return nil
}

// modifierBits reads the names of modifiers into their bits.
func modifierBits(names []string) (int, error) {
	b := 0
	for _, n := range names {
		k, ok := keys[strings.ToLower(strings.TrimSpace(n))]
		if !ok || k.mod == 0 {
			return 0, fmt.Errorf("modifier %q is not known: it is Alt, Control, Meta or Shift", n)
		}
		b |= k.mod
	}
	return b, nil
}

// Press presses a key or a chord ("Enter", "Control+a", "Shift+Tab").
func (p *Page) Press(ctx context.Context, ref, key string) (pressed, desc string, navigated bool, err error) {
	c, err := parseChord(key)
	if err != nil {
		return "", "", false, err
	}
	actx, a, done := p.begin(ctx)
	defer done()
	// A field that holds a secret takes only the keys that move on or send: another would edit a value the agent never saw into one it chose.
	through := pressThrough[c.key.key]
	if ref != "" {
		n, err := p.node(ref)
		if err != nil {
			return "", "", false, err
		}
		if !through {
			if err := p.maskedRef(ref, n); err != nil {
				return "", "", false, err
			}
			if err := p.typedRef(ref, n); err != nil {
				return "", "", false, err
			}
		}
		if _, err := a.ready(actx, ref, n, control); err != nil {
			return "", "", false, err
		}
		if err := n.session(p).Call(actx, "DOM.focus", map[string]any{"backendNodeId": n.backend}, nil); err != nil {
			if notFocusable(err) {
				return "", "", false, fmt.Errorf("%s (%s) cannot take the focus", ref, n.desc)
			}
			return "", "", false, gone(ref, n, err)
		}
		desc = n.desc
	}
	if !through && p.focusMasked(actx, a) {
		return "", "", false, fmt.Errorf("the field with the focus holds a secret or a typed password: it takes only Enter, Tab and Escape; fill it again with browser_fill_secret, or type the whole password again")
	}
	starts := p.startCount()
	if err := p.press(actx, c); err != nil {
		return "", "", false, err
	}
	return c.String(), desc, p.settle(ctx, starts), nil
}
