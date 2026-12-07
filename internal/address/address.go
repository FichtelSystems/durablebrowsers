// Package address keeps a login out of an address that is stored or shown.
package address

import (
	"net/url"
	"strings"
)

// Bare returns addr without the "user:password@" of its authority.
func Bare(addr string) string {
	if !strings.Contains(addr, "@") {
		return addr
	}
	u, err := url.Parse(addr)
	if err != nil || u.User == nil {
		return addr
	}
	i := strings.Index(addr, "//")
	if i < 0 {
		return addr
	}
	rest := addr[i+2:]
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	at := strings.LastIndex(rest[:end], "@")
	if at < 0 {
		return addr
	}
	return addr[:i+2] + rest[at+1:]
}
