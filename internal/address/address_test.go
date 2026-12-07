package address

import "testing"

func TestBare(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"http://name:fakepw@example.com/a?b=1#c", "http://example.com/a?b=1#c"},
		{"https://name@example.com", "https://example.com"},
		{"http://name:fakepw@[::1]:8080/x", "http://[::1]:8080/x"},
		{"http://[::1]:8080/x", "http://[::1]:8080/x"},
		{"http://example.com/a@b", "http://example.com/a@b"},
		{"http://example.com/?mail=a@b.c", "http://example.com/?mail=a@b.c"},
		{"http://example.com#a@b", "http://example.com#a@b"},
		{"http://n:fakepw@example.com/a@b?c=d@e", "http://example.com/a@b?c=d@e"},
		{"http://n:p@ss@example.com/", "http://example.com/"},
		{"mailto:a@b.c", "mailto:a@b.c"},
		{"http:name:fakepw@example.com", "http:name:fakepw@example.com"},
		{"about:blank", "about:blank"},
		{"", ""},
		{"http://%zz:fakepw@example.com/", "http://%zz:fakepw@example.com/"},
	} {
		if got := Bare(c.in); got != c.want {
			t.Errorf("Bare(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
