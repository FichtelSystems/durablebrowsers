package cdptest

import "strings"

// secret answers the daemon's two scripts of a fill of a secret.
func (b *Browser) secret(tab *Tab, where, node int, fn string, args []any) (any, []map[string]any, string) {
	value := func(v any) (any, []map[string]any, string) {
		return map[string]any{"result": map[string]any{"type": "object", "value": v}}, nil, ""
	}
	inFrameDoc := where != inTab || (b.Frame == LocalFrame && (node == NodeFrameField || node == NodeFrameButton))
	org := origin(tab.URL)
	if inFrameDoc && b.FrameOrigin != "" {
		org = b.FrameOrigin
	}
	if strings.Contains(fn, "secret probe") {
		tag, typ, auto := b.input(node)
		return value(map[string]any{"tag": tag, "type": typ, "auto": auto, "origin": org, "doc": true})
	}
	if b.SecretOrigin != "" {
		org = b.SecretOrigin
	}
	if len(args) < 2 || args[1] != org {
		return value("origin")
	}
	if b.SecretType != "" && (len(args) < 3 || args[2] != b.SecretType) {
		return value("kind")
	}
	if b.SecretFocus != "" {
		return value(b.SecretFocus)
	}
	v, _ := args[0].(string)
	if b.SecretFails {
		if inFrameDoc {
			tab.FrameField = v
		} else {
			tab.Field = v
		}
		return nil, nil, "Execution context was destroyed."
	}
	if inFrameDoc {
		tab.FrameField, tab.focus = v, "frame"
	} else {
		tab.Field, tab.focus = v, "field"
	}
	return value("ok")
}

func (b *Browser) input(node int) (tag, typ, auto string) {
	tag, typ = "INPUT", "text"
	switch k := b.Kinds[node]; {
	case strings.HasPrefix(k, "input:"):
		parts := strings.SplitN(strings.TrimPrefix(k, "input:"), ":", 2)
		typ = parts[0]
		if len(parts) == 2 {
			auto = parts[1]
		}
	case k != "" && k != "text":
		tag, typ = "DIV", ""
	}
	return tag, typ, auto
}

func (b *Browser) active(tab *Tab) map[string]any {
	switch tab.focus {
	case "field":
		return map[string]any{"result": map[string]any{"type": "object", "objectId": "O" + itoa(NodeField)}}
	case "frame":
		return map[string]any{"result": map[string]any{"type": "object", "objectId": "O" + itoa(NodeFrame)}}
	}
	return map[string]any{"result": map[string]any{"type": "object", "subtype": "null"}}
}

func itoa(n int) string {
	s := ""
	for {
		s = string(rune('0'+n%10)) + s
		n /= 10
		if n == 0 {
			return s
		}
	}
}
