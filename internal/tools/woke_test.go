package tools

import (
	"testing"
	"time"
)

func TestWokeNote(t *testing.T) {
	for _, c := range []struct {
		slept  time.Duration
		unkept int
		want   string
	}{
		{0, 0, "woke: the page was loaded again"},
		{2*time.Hour + 10*time.Minute, 0, "woke after 2 h asleep; the page was loaded again"},
		{15 * time.Minute, 1, "woke after 15 min asleep; the page was loaded again; 1 sessionStorage value was not kept (over the 256 KB cap)"},
		{3 * 24 * time.Hour, 4, "woke after 3 d asleep; the page was loaded again; 4 sessionStorage values were not kept (over the 256 KB cap)"},
	} {
		if got := woke(c.slept, c.unkept); got != c.want {
			t.Errorf("woke(%v, %d) = %q, want %q", c.slept, c.unkept, got, c.want)
		}
	}
}
