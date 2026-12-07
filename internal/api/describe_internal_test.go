package api

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestEveryRouteDescribesItself(t *testing.T) {
	outside := []string{"GET /embed/{id}", "/api/", "/mcp", "/mcp/", "/"}
	s := &Server{}
	g := &schemas{defs: map[string]any{}, names: map[reflect.Type]string{}}
	for _, r := range s.routes() {
		if r.doc == nil {
			if !slices.Contains(outside, r.pattern) {
				t.Errorf("%s has no description (doc): every route of the API says who may call it, its body and its answer", r.pattern)
			}
			continue
		}
		method, path, ok := strings.Cut(r.pattern, " ")
		if !ok || !strings.HasPrefix(path, "/api/v1/") || method == "" {
			t.Errorf("%s: a described route is a method and a path under /api/v1", r.pattern)
		}
		if r.doc.summary == "" {
			t.Errorf("%s: no summary", r.pattern)
		}
		if r.doc.in != nil && (method == "GET" || method == "DELETE") {
			t.Errorf("%s: a %s takes no body", r.pattern, method)
		}
		for _, v := range []any{r.doc.in, r.doc.out} {
			if v != nil {
				g.of(reflect.TypeOf(v))
			}
		}
	}
}

func TestSchemaOfAType(t *testing.T) {
	type inner struct {
		A string `json:"a"`
	}
	type outer struct {
		inner
		B  *int              `json:"b,omitempty" doc:"a number"`
		C  []inner           `json:"c"`
		D  map[string]bool   `json:"d"`
		E  []byte            `json:"e"`
		F  any               `json:"f"`
		G  string            `json:"-"`
		Rm json.RawMessage   `json:"rm"`
		M  map[string]*inner `json:"m"`
	}
	g := &schemas{defs: map[string]any{}, names: map[reflect.Type]string{}}
	ref := g.of(reflect.TypeFor[outer]())
	if ref["$ref"] != "#/components/schemas/Outer" {
		t.Fatalf("a named struct is a reference: %v", ref)
	}
	props := g.defs["Outer"].(map[string]any)["properties"].(map[string]any)
	var names []string
	for k := range props {
		names = append(names, k)
	}
	slices.Sort(names)
	if strings.Join(names, " ") != "a b c d e f m rm" {
		t.Errorf("members: %v", names)
	}
	if b := props["b"].(map[string]any); b["description"] != "a number" || b["anyOf"] == nil {
		t.Errorf("a pointer with a doc: %v", b)
	}
	if e := props["e"].(map[string]any); e["type"] != "string" {
		t.Errorf("bytes: %v", e)
	}
	if len(props["rm"].(map[string]any)) != 0 || len(props["f"].(map[string]any)) != 0 {
		t.Errorf("raw JSON and any are any value: %v %v", props["rm"], props["f"])
	}
}
