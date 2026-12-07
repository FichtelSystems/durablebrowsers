package api

import (
	"net/http/httptest"
	"testing"
)

// Only one exact shape of request may come from an embedding origin: a GET of /api/v1/sessions/s_<id>/live
// with one view token and nothing else.
func TestViewSocketShape(t *testing.T) {
	for _, c := range []struct {
		method, target string
		auth           bool
		want           bool
	}{
		{"GET", "/api/v1/sessions/s_k3f9a2/live?view=dbv_a_b", false, true},
		{"GET", "/api/v1/sessions/s_k3f9a2/live?width=480&view=dbv_a_b", false, true},
		{"GET", "/api/v1/sessions/s_k3f9a2/live?view=&view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live?view=dbv_a_b&view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live?view=", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live?view=dbv_a_b&ticket=x", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live?view=dbv_a_b", true, false},
		{"POST", "/api/v1/sessions/s_k3f9a2/live?view=dbv_a_b", false, false},
		{"PUT", "/api/v1/sessions/s_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "//api/v1/sessions/s_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions//s_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1//sessions/s_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2//live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3%2Ff9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f%39a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live/?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/live/x?view=dbv_a_b", false, false},
		{"GET", "/API/v1/sessions/s_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/Sessions/s_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/LIVE?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/S_k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_K3F9A2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/./live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/../live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/k3f9a2/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/../s_other/live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/sessions/s_k3f9a2/./live?view=dbv_a_b", false, false},
		{"GET", "/api/v1/state/socket?view=dbv_a_b", false, false},
	} {
		r := httptest.NewRequest(c.method, "http://127.0.0.1:4331"+c.target, nil)
		r.Header.Set("Upgrade", "websocket")
		if c.auth {
			r.Header.Set("Authorization", "Bearer x")
		}
		if got := viewSocket(r); got != c.want {
			t.Errorf("%s %s (auth %v): %v, want %v", c.method, c.target, c.auth, got, c.want)
		}
	}
}

// An embed origin is an origin in a browser's own form, nothing else.
func TestEmbedOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://board.test":       "https://board.test",
		"https://Board.Test:443":   "https://board.test",
		"http://localhost:3000":    "http://localhost:3000",
		"http://127.0.0.1:8080":    "http://127.0.0.1:8080",
		"http://192.168.1.20":      "http://192.168.1.20",
		"https://a-b.c2.test:8443": "https://a-b.c2.test:8443",
		"http://board.test:80":     "http://board.test",
	} {
		if got, ok := embedOrigin(in); !ok || got != want {
			t.Errorf("embedOrigin(%q) = %q %v, want %q", in, got, ok, want)
		}
	}
	for _, bad := range []string{
		"", "*", "https://*", "https://*.board.test", "board.test", "//board.test", "https://", "https://board.test/",
		"https://board.test/x", "https://board.test?x", "https://board.test#x", "https://u@board.test", "https://u:p@board.test",
		"ftp://board.test", "javascript:alert(1)", "data:text/html,x", "null", "'self'", "'none'",
		"https://board.test;script-src *", "https://board.test https://evil.test", "https://board.test,https://evil.test",
		"https://board.test:", "https://board.test:0", "https://board.test:99999", "https://board.test:080", "https://board.test.",
		"https://-board.test", "https://board_x.test", "https://bo%61rd.test",
		"http://[::1]", "http://[::1]:3000", "http://[2001:db8::1]", "http://[::ffff:127.0.0.1]",
		"http://127.1", "http://0x7f.0.0.1", "http://2130706433", "http://127.000.000.001", "http://256.0.0.1", "http://board.123",
	} {
		if got, ok := embedOrigin(bad); ok {
			t.Errorf("embedOrigin(%q) = %q, want it refused", bad, got)
		}
	}
}
