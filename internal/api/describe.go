package api

import (
	"encoding"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/FichtelSystems/durablebrowsers/internal/tools"
)

// The guard in front of the route follows from it, and so does what openapi.json says of the route: the two
// cannot differ.
type access int

const (
	public      access = iota // nobody needs to show anything
	tokenOnly                 // the owner's token, not a login
	ownerOnly                 // the owner: the token or a login
	managers                  // the owner or an app key
	controllers               // the owner, an app key or a control key
	anyone                    // the owner or any key, a view key too
)

const (
	callerOwner = "owner" // the owner's token or one of its logins
	callerToken = "token" // the owner's token alone
	callerApp   = "app"   // an app key, in the workspaces it manages
	callerKey   = "key"   // a control key, in its own workspace
	callerView  = "view"  // a view key, in its own workspace
)

// callers are the callers an access lets through.
func (a access) callers() []string {
	switch a {
	case public:
		return nil
	case tokenOnly:
		return []string{callerToken}
	case ownerOnly:
		return []string{callerOwner}
	case managers:
		return []string{callerOwner, callerApp}
	case controllers:
		return []string{callerOwner, callerApp, callerKey}
	default:
		return []string{callerOwner, callerApp, callerKey, callerView}
	}
}

type doc struct {
	summary   string
	access    access
	socket    string
	websocket bool
	in, out   any
	// inMedia is the content type of a body that is a file, not JSON.
	inMedia string
	// status is the answer's status: 200 when 0, 204 when out is nil.
	status int
	// media is the answer's content type, application/json when "".
	media string
	query []param
	// notes say what the summary leaves out, as web/API.md says it.
	notes string
	// remote lets a public route answer on the listener beyond loopback too (#71); a route of the owner's never
	// does, and one that takes a key does always.
	remote bool
}

// localOnly reports whether the route answers on loopback alone: the owner's routes, and the public ones (the
// page's sign-in) unless remote says otherwise. On the listener beyond loopback it is 403 local_only.
func (d doc) localOnly() bool {
	return d.access == tokenOnly || d.access == ownerOnly || (d.access == public && !d.remote)
}

type param struct{ name, about string }

// guarded puts the guard an access asks for in front of a handler.
func (s *Server) guarded(d doc, h http.HandlerFunc) http.HandlerFunc {
	if d.localOnly() {
		return localOnly(s.guardedFor(d, h))
	}
	return s.guardedFor(d, h)
}

func (s *Server) guardedFor(d doc, h http.HandlerFunc) http.HandlerFunc {
	if d.socket != "" {
		return s.socketAuth(d.socket, h)
	}
	switch d.access {
	case public:
		return h
	case tokenOnly:
		return s.tokenOnly(h)
	case ownerOnly:
		return s.auth(true, h)
	case managers:
		return s.manager(h)
	case controllers:
		return s.controller(h)
	default:
		return s.auth(false, h)
	}
}

type errorJSON struct {
	Error struct {
		Code    string `json:"code" doc:"what went wrong, one of a closed list per route: not_found, bad_field, forbidden, view_role, …"`
		Message string `json:"message" doc:"for a person; never parse it"`
		Field   string `json:"field,omitempty" doc:"for bad_field: the member's path in the body (settings.limits.maxLive)"`
	} `json:"error"`
}

type toolResultJSON struct {
	Text    string      `json:"text"`
	IsError bool        `json:"isError" doc:"the tool failed; the status is still 200"`
	Image   *imageJSON  `json:"image,omitempty"`
	Images  []imageJSON `json:"images,omitempty"`
}

type imageJSON struct {
	Mime string `json:"mime"`
	Data string `json:"data" doc:"base64"`
}

var pathParam = regexp.MustCompile(`\{(\w+)\}`)

// openAPI is the description of the routes and the tools, as OpenAPI 3.1.
func (s *Server) openAPI() map[string]any {
	g := &schemas{defs: map[string]any{}, names: map[reflect.Type]string{}}
	paths := map[string]map[string]any{}
	add := func(method, path string, op map[string]any) {
		if paths[path] == nil {
			paths[path] = map[string]any{}
		}
		paths[path][strings.ToLower(method)] = op
	}
	for _, r := range s.routes() {
		if r.doc == nil {
			continue
		}
		method, path, _ := strings.Cut(r.pattern, " ")
		if path == "/api/v1/sessions/{id}/tools/{name}" {
			// One path for each tool, with the tool's own schema.
			for _, t := range s.Tools.Of(tools.SetFull) {
				op := g.operation(method, path, *r.doc)
				op["operationId"] = "tool_" + t.Name
				op["summary"] = t.Title
				op["description"] = t.Description
				op["x-read-only"] = t.ReadOnly
				op["x-tool"] = t.Name
				op["x-tool-set"] = map[bool]string{true: tools.SetFull, false: tools.SetCore}[t.Full]
				op["requestBody"] = map[string]any{"required": false, "content": map[string]any{
					"application/json": map[string]any{"schema": json.RawMessage(t.Schema)},
				}}
				op["parameters"] = slices.DeleteFunc(op["parameters"].([]any), func(p any) bool {
					return p.(map[string]any)["name"] == "name"
				})
				add(method, strings.Replace(path, "{name}", t.Name, 1), op)
			}
			continue
		}
		add(method, path, g.operation(method, path, *r.doc))
	}
	g.defs["Error"] = g.of(reflect.TypeFor[errorJSON]())
	return map[string]any{
		"openapi": "3.1.0",
		"info": map[string]any{
			"title":   "durablebrowsers",
			"version": s.Version,
			"description": "The daemon's REST API, generated from its routes and its tool registry. " +
				"web/API.md is the contract in words, and its \"Changing v1\" says what may change. " +
				"x-callers names who may call a route: owner (the owner's token or a login), token " +
				"(the owner's token alone), app (an app key, in the workspaces it manages), key (a " +
				"control key, in its own workspace), view (a view key, in its own workspace). Anyone " +
				"else is 401 without a caller and 403 with one; a workspace, session or other thing " +
				"of a workspace the caller does not reach is 404, as one that does not exist. " +
				"x-local-only marks a route that answers on the daemon's machine alone: on an address " +
				"beyond loopback (serve --listen, TLS, keys alone) it is 403 local_only.",
		},
		"servers": []any{map[string]any{"url": "/"}},
		"paths":   paths,
		"components": map[string]any{
			"schemas": g.defs,
			"securitySchemes": map[string]any{
				"bearer": map[string]any{"type": "http", "scheme": "bearer",
					"description": "the owner's token, a bearer the owner's page signed for (dbs_…), or a key (dbk_…)"},
			},
		},
		"security": []any{map[string]any{"bearer": []any{}}},
	}
}

// operation is one route as openapi.json says it.
func (g *schemas) operation(method, path string, d doc) map[string]any {
	op := map[string]any{
		"operationId": operationID(method, path),
		"summary":     d.summary,
		"x-callers":   append([]string{}, d.access.callers()...),
	}
	if d.notes != "" {
		op["description"] = d.notes
	}
	if d.access == public {
		op["security"] = []any{}
	}
	if d.localOnly() {
		op["x-local-only"] = true
	}
	params := []any{}
	for _, m := range pathParam.FindAllStringSubmatch(path, -1) {
		params = append(params, map[string]any{"name": m[1], "in": "path", "required": true, "schema": map[string]any{"type": "string"}})
	}
	for _, q := range d.query {
		params = append(params, map[string]any{"name": q.name, "in": "query", "required": false, "description": q.about, "schema": map[string]any{"type": "string"}})
	}
	op["parameters"] = params
	if d.in != nil {
		op["requestBody"] = map[string]any{"required": false, "content": map[string]any{
			"application/json": map[string]any{"schema": g.of(reflect.TypeOf(d.in))},
		}}
	}
	if d.inMedia != "" {
		op["requestBody"] = map[string]any{"required": true, "content": map[string]any{
			d.inMedia: map[string]any{"schema": map[string]any{"type": "string", "format": "binary"}},
		}}
	}
	status := d.status
	switch {
	case status != 0:
	case d.socket != "" || d.websocket:
		status = http.StatusSwitchingProtocols
	case d.out == nil && d.media == "":
		status = http.StatusNoContent
	default:
		status = http.StatusOK
	}
	ok := map[string]any{"description": http.StatusText(status)}
	switch {
	case d.socket != "" || d.websocket:
		ok["description"] = "a WebSocket: " + d.summary
		op["x-websocket"] = true
	case d.media != "":
		ok["content"] = map[string]any{d.media: map[string]any{}}
	case d.out != nil:
		ok["content"] = map[string]any{"application/json": map[string]any{"schema": g.of(reflect.TypeOf(d.out))}}
	}
	refused := func(why string) map[string]any {
		return map[string]any{"description": why, "content": map[string]any{
			"application/json": map[string]any{"schema": map[string]any{"$ref": "#/components/schemas/Error"}},
		}}
	}
	responses := map[string]any{fmt.Sprint(status): ok, "default": refused("an error")}
	if d.access != public {
		responses["401"] = refused("no caller, or one that is revoked or ended")
	}
	if d.access != anyone && d.access != public {
		responses["403"] = refused("a caller this route is not for (x-callers)")
	}
	if strings.Contains(path, "{") {
		responses["404"] = refused("none, or one of a workspace the caller does not reach")
	}
	op["responses"] = responses
	return op
}

// operationID is a route's name: its method and the words of its path.
func operationID(method, path string) string {
	var b strings.Builder
	b.WriteString(strings.ToLower(method))
	for _, part := range strings.Split(strings.TrimPrefix(path, "/api/v1/"), "/") {
		part = strings.Trim(part, "{}")
		for _, w := range strings.FieldsFunc(part, func(r rune) bool { return r == '-' || r == '.' || r == '_' }) {
			r, n := utf8.DecodeRuneInString(w)
			b.WriteRune(unicode.ToUpper(r))
			b.WriteString(w[n:])
		}
	}
	return b.String()
}

type schemas struct {
	defs  map[string]any
	names map[reflect.Type]string
}

var rawMessage = reflect.TypeFor[json.RawMessage]()

var (
	textMarshaler = reflect.TypeFor[encoding.TextMarshaler]()
	jsonMarshaler = reflect.TypeFor[json.Marshaler]()
)

func (g *schemas) of(t reflect.Type) map[string]any {
	switch {
	case t == rawMessage:
		return map[string]any{}
	case t.Implements(textMarshaler):
		return map[string]any{"type": "string"}
	case t.Implements(jsonMarshaler) && t.Kind() != reflect.Pointer:
		data, err := json.Marshal(reflect.Zero(t).Interface())
		if err != nil || len(data) == 0 {
			return map[string]any{}
		}
		switch data[0] {
		case '"':
			return map[string]any{"type": "string"}
		case 't', 'f':
			return map[string]any{"type": "boolean"}
		case '[':
			return map[string]any{"type": "array"}
		case '{':
			return map[string]any{"type": "object"}
		case 'n':
			return map[string]any{}
		default:
			return map[string]any{"type": "number"}
		}
	case t.Kind() == reflect.Pointer:
		inner := g.of(t.Elem())
		return map[string]any{"anyOf": []any{inner, map[string]any{"type": "null"}}}
	}
	switch t.Kind() {
	case reflect.String:
		return map[string]any{"type": "string"}
	case reflect.Bool:
		return map[string]any{"type": "boolean"}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return map[string]any{"type": "integer"}
	case reflect.Float32, reflect.Float64:
		return map[string]any{"type": "number"}
	case reflect.Slice, reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return map[string]any{"type": "string", "contentEncoding": "base64"}
		}
		return map[string]any{"type": "array", "items": g.of(t.Elem())}
	case reflect.Map:
		return map[string]any{"type": "object", "additionalProperties": g.of(t.Elem())}
	case reflect.Interface:
		return map[string]any{}
	case reflect.Struct:
		if t.Name() == "" {
			return g.object(t)
		}
		name, ok := g.names[t]
		if !ok {
			name = g.nameOf(t)
			g.names[t] = name
			g.defs[name] = map[string]any{} // a type that holds itself
			g.defs[name] = g.object(t)
		}
		return map[string]any{"$ref": "#/components/schemas/" + name}
	}
	panic(fmt.Sprintf("openapi: no schema for %s", t))
}

func (g *schemas) nameOf(t reflect.Type) string {
	n := strings.TrimSuffix(t.Name(), "JSON")
	r, size := utf8.DecodeRuneInString(n)
	n = string(unicode.ToUpper(r)) + n[size:]
	if _, taken := g.defs[n]; taken {
		pkg := t.PkgPath()[strings.LastIndex(t.PkgPath(), "/")+1:]
		r, size := utf8.DecodeRuneInString(pkg)
		n = string(unicode.ToUpper(r)) + pkg[size:] + n
	}
	return n
}

// object is a struct's schema: its members as encoding/json writes them.
func (g *schemas) object(t reflect.Type) map[string]any {
	props := map[string]any{}
	for f := range t.Fields() {
		tag := f.Tag.Get("json")
		if tag == "-" || (!f.IsExported() && !f.Anonymous) {
			continue
		}
		name, _, _ := strings.Cut(tag, ",")
		if f.Anonymous && name == "" {
			ft := f.Type
			if ft.Kind() == reflect.Pointer {
				ft = ft.Elem()
			}
			if ft.Kind() == reflect.Struct {
				for k, v := range g.object(ft)["properties"].(map[string]any) {
					props[k] = v
				}
				continue
			}
		}
		if name == "" {
			name = f.Name
		}
		s := g.of(f.Type)
		if about := f.Tag.Get("doc"); about != "" {
			if _, ref := s["$ref"]; ref {
				s = map[string]any{"allOf": []any{s}}
			}
			s["description"] = about
		}
		props[name] = s
	}
	return map[string]any{"type": "object", "properties": props}
}

func (s *Server) openapiJSON(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.openAPI())
}
