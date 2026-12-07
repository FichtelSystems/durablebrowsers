package settings

import "testing"

func TestWarmBrowser(t *testing.T) {
	for _, c := range []struct {
		raw  string
		set  bool
		want bool
	}{
		{"", false, true},
		{"true", true, true},
		{"false", true, false},
		{`"off"`, true, true},
		{"", true, true},
	} {
		if got := WarmBrowser(c.raw, c.set); got != c.want {
			t.Errorf("WarmBrowser(%q, %v) = %v, want %v", c.raw, c.set, got, c.want)
		}
	}
	if !DefaultWarmBrowser {
		t.Error("the warm browser is on by default")
	}
}
