package settings

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
)

const (
	maxApprovals     = 50
	maxApprovalTools = 30
	maxApprovalPath  = 200
)

const ApprovalAny = "*"

var toolNameRe = regexp.MustCompile(`^browser_[a-z_]{1,40}$`)

type ApprovalRule struct {
	Pattern string   `json:"pattern"`
	Tools   []string `json:"tools"`
}

type approvalPattern struct {
	host HostPattern
	path string // "" for any path, else "/..." without a trailing slash
}

func parseApprovalPattern(s string) (approvalPattern, string) {
	var p approvalPattern
	s = strings.TrimSpace(s)
	hostPart, pathPart, hasPath := strings.Cut(s, "/")
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return p, "ASCII only: a host with other letters is written in punycode (xn--…), as the browser sends it, and a path in percent escapes"
		}
	}
	if strings.Contains(s, "://") || strings.ContainsAny(s, "?#@") {
		return p, "a host and a path prefix only: no scheme, query, fragment or login"
	}
	var why string
	if p.host, why = ParseHostPattern(hostPart); why != "" {
		return p, why
	}
	if hasPath {
		pp := "/" + pathPart
		if len(pp) > maxApprovalPath || strings.ContainsFunc(pp, func(r rune) bool { return unicode.IsControl(r) || r == ' ' }) {
			return p, "a path prefix of at most 200 characters, without spaces"
		}
		if pp = path.Clean(pp); pp != "/" {
			p.path = pp
		}
	}
	return p, ""
}

func (p approvalPattern) String() string { return p.host.String() + p.path }

// With wide the address names a place that reaches several pages (the path a cookie is sent on, an origin's storage).
func (p approvalPattern) covers(raw string, wide bool) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" {
		return false
	}
	port := u.Port()
	if port == "" {
		port = "80"
		if u.Scheme == "https" || u.Scheme == "wss" {
			port = "443"
		}
	}
	if !p.host.Match(u.Hostname(), port) {
		return false
	}
	if p.path == "" {
		return true
	}
	segs := strings.Split(u.Path, "/")
	for i, s := range segs {
		segs[i], _, _ = strings.Cut(s, ";")
	}
	got := path.Clean("/" + strings.TrimPrefix(strings.Join(segs, "/"), "/"))
	if got == p.path || strings.HasPrefix(got, p.path+"/") {
		return true
	}
	return wide && (got == "/" || strings.HasPrefix(p.path, got+"/"))
}

func (w Workspace) ApprovalFor(tool string, acting bool, address string) (ApprovalRule, bool) {
	return w.approvalFor(tool, acting, address, false)
}

func (w Workspace) ApprovalForReach(tool string, acting bool, address string) (ApprovalRule, bool) {
	return w.approvalFor(tool, acting, address, true)
}

func (w Workspace) approvalFor(tool string, acting bool, address string, wide bool) (ApprovalRule, bool) {
	for _, r := range w.Approvals {
		p, why := parseApprovalPattern(r.Pattern)
		if why != "" || !p.covers(address, wide) {
			continue
		}
		if slices.Contains(r.Tools, tool) || (acting && slices.Contains(r.Tools, ApprovalAny)) {
			return r, true
		}
	}
	return ApprovalRule{}, false
}

// A patch is refused for a rule that is not right, naming it by its place.
func approvalRules(raw json.RawMessage, field string, m mode) ([]ApprovalRule, error) {
	want := &Error{Field: field, Want: fmt.Sprintf(`a list of at most %d rules such as [{"pattern": "shop.example/checkout", "tools": ["browser_click"]}]`, maxApprovals)}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var list []ApprovalRule
	if d.Decode(&list) != nil || list == nil || (len(list) > maxApprovals && m != lenient) {
		if m == lenient {
			return []ApprovalRule{}, nil
		}
		return nil, want
	}
	kept := []ApprovalRule{}
	for i, r := range list {
		at := field + "[" + strconv.Itoa(i) + "]"
		p, why := parseApprovalPattern(r.Pattern)
		if why != "" {
			if m == lenient {
				continue
			}
			return nil, &Error{Field: at + ".pattern", Want: why + `: such as "shop.example/checkout", "*.shop.example", "localhost:4300-4399/pay"`}
		}
		var tools []string
		for _, t := range r.Tools {
			switch {
			case t != ApprovalAny && !toolNameRe.MatchString(t):
				if m != lenient {
					return nil, &Error{Field: at + ".tools", Want: `tool names such as "browser_click", or "*" for every tool that acts`}
				}
			case !slices.Contains(tools, t):
				tools = append(tools, t)
			}
		}
		if len(tools) == 0 || len(tools) > maxApprovalTools {
			if m == lenient {
				continue
			}
			return nil, &Error{Field: at + ".tools", Want: "1 to 30 tool names"}
		}
		r = ApprovalRule{Pattern: p.String(), Tools: tools}
		if !slices.ContainsFunc(kept, func(k ApprovalRule) bool { return k.Pattern == r.Pattern && slices.Equal(k.Tools, r.Tools) }) {
			kept = append(kept, r)
		}
	}
	return kept, nil
}
