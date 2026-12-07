package settings

import (
	"encoding/json"
	"net/url"
	"strings"
)

type Light struct {
	Images bool `json:"images"`
	Media  bool `json:"media"`
	Fonts  bool `json:"fonts"`
	// The address of a page itself (a navigation, a frame) is never refused by it.
	Block []string `json:"block"`
}

func (l Light) Is() bool { return l.Images || l.Media || l.Fonts || len(l.Block) > 0 }

func (l Light) Kinds() []string {
	var k []string
	if l.Images {
		k = append(k, "images")
	}
	if l.Media {
		k = append(k, "media")
	}
	if l.Fonts {
		k = append(k, "fonts")
	}
	return k
}

func (l Light) Blocks(address, resourceType string) bool {
	return l.Kind(address, resourceType) != ""
}

func (l Light) Kind(address, resourceType string) string {
	switch resourceType {
	case "Image":
		if l.Images {
			return "images"
		}
	case "Media":
		if l.Media {
			return "media"
		}
	case "Font":
		if l.Fonts {
			return "fonts"
		}
	case "Document":
		return ""
	}
	if len(l.Block) == 0 {
		return ""
	}
	u, err := url.Parse(address)
	if err != nil || u.Hostname() == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" || u.Scheme == "wss" {
			port = "443"
		}
	}
	if matches(l.Block, u.Hostname(), port) {
		return "block"
	}
	return ""
}

type LightSet struct {
	Images *bool     `json:"images,omitempty"`
	Media  *bool     `json:"media,omitempty"`
	Fonts  *bool     `json:"fonts,omitempty"`
	Block  *[]string `json:"block,omitempty"`
}

func (s LightSet) Set() bool {
	return s.Images != nil || s.Media != nil || s.Fonts != nil || s.Block != nil
}

func (l Light) over(s LightSet) Light {
	if s.Images != nil {
		l.Images = *s.Images
	}
	if s.Media != nil {
		l.Media = *s.Media
	}
	if s.Fonts != nil {
		l.Fonts = *s.Fonts
	}
	if s.Block != nil {
		l.Block = *s.Block
	}
	return l
}

func LightOf(session, profile LightSet, ws Light) Light {
	return ws.over(profile).over(session)
}

const lightWant = `an object with "images", "media", "fonts" (true or false) and "block" (a list of at most 100 host patterns), each optional`

func ParseLightSet(raw []byte) (LightSet, error) {
	return parseLightSet(raw, "light")
}

func parseLightSet(raw []byte, field string) (LightSet, error) {
	var s LightSet
	var members map[string]json.RawMessage
	if err := decode(raw, &members); err != nil || members == nil {
		return s, &Error{Field: field, Want: lightWant}
	}
	for name, v := range members {
		path := field + "." + name
		var dst **bool
		switch name {
		case "images":
			dst = &s.Images
		case "media":
			dst = &s.Media
		case "fonts":
			dst = &s.Fonts
		case "block":
			list, err := hostList(v, path, patching)
			if err != nil {
				return LightSet{}, err
			}
			s.Block = &list
			continue
		default:
			return LightSet{}, &Error{Field: path, Want: "no such setting: " + lightWant}
		}
		var b bool
		if json.Unmarshal(v, &b) != nil || strings.TrimSpace(string(v)) == "null" {
			return LightSet{}, &Error{Field: path, Want: "true or false"}
		}
		*dst = &b
	}
	return s, nil
}

func ReadLightSet(stored string) LightSet {
	var s LightSet
	if strings.TrimSpace(stored) != "" {
		_ = json.Unmarshal([]byte(stored), &s)
	}
	return s
}

func (s LightSet) Marshal() string {
	if !s.Set() {
		return ""
	}
	data, _ := json.Marshal(s)
	return string(data)
}
