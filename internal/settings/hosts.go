package settings

import (
	"encoding/json"
	"github.com/FichtelSystems/durablebrowsers/internal/address"
	"net/netip"
	"strconv"
	"strings"
)

const (
	maxHostPatterns = 100
	maxHostPattern  = 260
)

type HostPattern struct {
	Host     string // lower case, an IPv6 address in its short form
	Wildcard bool   // *.Host
	Port     string
}

// ParseHostPattern reads a pattern, and says what is wrong with it in words that never repeat it.
func ParseHostPattern(s string) (HostPattern, string) {
	var p HostPattern
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || len(s) > maxHostPattern {
		return p, "empty or longer than 260 characters"
	}
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return p, "an IPv6 address needs its closing bracket"
		}
		rest := s[end+1:]
		if rest != "" {
			if !strings.HasPrefix(rest, ":") {
				return p, "only a port may follow an IPv6 address"
			}
			p.Port = rest[1:]
			if p.Port == "" {
				return p, "a port after the colon, or none"
			}
		}
		a, err := netip.ParseAddr(s[1:end])
		if err != nil || !a.Is6() || a.Zone() != "" {
			return p, "not an IPv6 address"
		}
		p.Host = canonicalIP(a)
	} else {
		if strings.Count(s, ":") > 1 {
			return p, "an IPv6 address is written in brackets"
		}
		var host string
		host, p.Port, _ = strings.Cut(s, ":")
		if strings.Contains(s, ":") && p.Port == "" {
			return p, "a port after the colon, or none"
		}
		if strings.HasPrefix(host, "*.") {
			p.Wildcard = true
			host = host[2:]
		}
		if why := hostName(host); why != "" {
			return p, why
		}
		p.Host = strings.TrimSuffix(host, ".")
		if a, err := netip.ParseAddr(p.Host); err == nil {
			if p.Wildcard {
				return p, "a wildcard stands before a name, not an IP address"
			}
			p.Host = canonicalIP(a)
		}
	}
	if p.Port != "" {
		if _, _, ok := p.PortRange(); !ok {
			return p, "a port from 1 to 65535, or a range of ports (4300-4399, low first)"
		}
	}
	return p, ""
}

func (p HostPattern) PortRange() (lo, hi int, ok bool) {
	a, b, isRange := strings.Cut(p.Port, "-")
	if !isRange {
		b = a
	}
	port := func(s string) (int, bool) {
		n, err := strconv.Atoi(s)
		return n, err == nil && n >= 1 && n <= 65535 && strconv.Itoa(n) == s
	}
	lo, ok1 := port(a)
	hi, ok2 := port(b)
	return lo, hi, ok1 && ok2 && lo <= hi
}

func (p HostPattern) coversPort(port string) bool {
	if p.Port == "" {
		return true
	}
	lo, hi, ok := p.PortRange()
	n, err := strconv.Atoi(port)
	return ok && err == nil && n >= lo && n <= hi
}

func canonicalIP(a netip.Addr) string {
	return address.Unembed(a).String()
}

func hostName(h string) string {
	h = strings.TrimSuffix(h, ".")
	if h == "" {
		return "a host"
	}
	if strings.Contains(h, "*") {
		return `a "*" only as "*." in front of a name`
	}
	for _, label := range strings.Split(h, ".") {
		if label == "" || len(label) > 63 {
			return "a name of dotted parts of 1 to 63 characters"
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return "a name of letters, digits and dashes (a name with other letters in punycode)"
			}
		}
	}
	return ""
}

func (p HostPattern) Match(host, port string) bool {
	if !p.coversPort(port) {
		return false
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if a, err := netip.ParseAddr(host); err == nil {
		host = canonicalIP(a)
	}
	if p.Wildcard {
		return strings.HasSuffix(host, "."+p.Host)
	}
	return host == p.Host
}

func (p HostPattern) String() string {
	h := p.Host
	if strings.Contains(h, ":") {
		h = "[" + h + "]"
	}
	if p.Wildcard {
		h = "*." + h
	}
	if p.Port != "" {
		h += ":" + p.Port
	}
	return h
}

func matches(list []string, host, port string) bool {
	for _, s := range list {
		if p, why := ParseHostPattern(s); why == "" && p.Match(host, port) {
			return true
		}
	}
	return false
}

func (a Addresses) Blocked(host, port string) bool { return matches(a.BlockedHosts, host, port) }

func (a Addresses) NotAllowed(host, port string) bool {
	return len(a.AllowedHosts) > 0 && !matches(a.AllowedHosts, host, port)
}

// neverMatches stands for a stored list that cannot be read at all.
const neverMatches = "!unreadable"

// What was stored is never made shorter.
func hostList(raw []byte, field string, m mode) ([]string, error) {
	want := &Error{Field: field, Want: `a list of at most 100 host patterns: "example.com", "*.example.com", "example.com:8080", "10.1.2.3", "[::1]:443"`}
	var list []string
	if json.Unmarshal(raw, &list) != nil || list == nil || (len(list) > maxHostPatterns && m != lenient) {
		if m == lenient && len(raw) > 0 && string(raw) != "null" {
			return []string{neverMatches}, nil
		}
		return nil, want
	}
	kept := []string{}
	for i, s := range list {
		p, why := ParseHostPattern(s)
		if why != "" {
			if m == lenient {
				kept = append(kept, s) // covers no host, and counts as an entry
				continue
			}
			return nil, &Error{Field: field + "[" + strconv.Itoa(i) + "]", Want: why + `: such as "example.com", "*.example.com", "example.com:8080"`}
		}
		norm := p.String()
		dup := false
		for _, k := range kept {
			dup = dup || k == norm
		}
		if !dup {
			kept = append(kept, norm)
		}
	}
	return kept, nil
}
