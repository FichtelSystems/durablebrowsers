package main

import "testing"

func TestWSLFolder(t *testing.T) {
	for _, c := range []struct{ in, distro, path string }{
		{`\\wsl.localhost\Ubuntu\home\me\proj`, "Ubuntu", "/home/me/proj"},
		{"//wsl.localhost/Ubuntu/tmp/wslproject", "Ubuntu", "/tmp/wslproject"},
		{`\\wsl$\Debian\srv`, "Debian", "/srv"},
		{`//WSL.localhost/Ubuntu`, "Ubuntu", "/"},
	} {
		d, p, ok := wslFolder(c.in)
		if !ok || d != c.distro || p != c.path {
			t.Errorf("wslFolder(%q) = %q, %q, %v; want %q, %q", c.in, d, p, ok, c.distro, c.path)
		}
	}
	for _, in := range []string{`C:\Users\me`, `\\server\share\x`, `//wsl.localhost/`, "/home/me"} {
		if _, _, ok := wslFolder(in); ok {
			t.Errorf("wslFolder(%q) is no WSL folder", in)
		}
	}
}
