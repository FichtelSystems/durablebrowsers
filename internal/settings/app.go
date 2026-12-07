package settings

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

type App struct {
	MaxWorkspaces int `json:"maxWorkspaces"`
	MaxSessions   int `json:"maxSessions"`
	MaxLive       int `json:"maxLive"`
}

func DefaultApp() App { return App{MaxWorkspaces: 20, MaxSessions: 30, MaxLive: 4} }

func EffectiveApp(stored string) App {
	a := DefaultApp()
	var raw map[string]json.RawMessage
	if strings.TrimSpace(stored) == "" || json.Unmarshal([]byte(stored), &raw) != nil {
		return a
	}
	_ = apply(reflect.ValueOf(&a).Elem(), raw, "", lenient)
	return a
}

func PatchApp(stored string, patch []byte) (next string, a App, err error) {
	set := map[string]any{}
	if strings.TrimSpace(stored) != "" {
		if err := decode([]byte(stored), &set); err != nil {
			return "", App{}, fmt.Errorf("settings: the stored limits are not an object: %w", err)
		}
	}
	var change any
	if err := decode(patch, &change); err != nil {
		return "", App{}, &Error{Field: "limits", Want: "an object"}
	}
	switch c := change.(type) {
	case nil:
		set = map[string]any{}
	case map[string]any:
		var raw map[string]json.RawMessage
		if err := json.Unmarshal(patch, &raw); err != nil {
			return "", App{}, &Error{Field: "limits", Want: "an object"}
		}
		scratch := DefaultApp()
		if err := apply(reflect.ValueOf(&scratch).Elem(), raw, "", patching); err != nil {
			return "", App{}, err
		}
		merge(set, c)
	default:
		return "", App{}, &Error{Field: "limits", Want: "an object"}
	}
	data, err := json.Marshal(set)
	if err != nil {
		return "", App{}, err
	}
	return string(data), EffectiveApp(string(data)), nil
}
