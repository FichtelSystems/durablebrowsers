package host

import (
	"slices"
	"testing"
	"time"
)

func TestFakeClock(t *testing.T) {
	start := time.Unix(1000, 0)
	c := NewFakeClock(start)
	var ran []string
	at := func(name string) func() {
		return func() { ran = append(ran, name+"@"+c.Now().Sub(start).String()) }
	}
	c.AfterFunc(3*time.Second, at("c"))
	c.AfterFunc(time.Second, func() {
		at("a")()
		c.AfterFunc(time.Second, at("b"))
	})
	stopped := c.AfterFunc(2*time.Second, at("never"))
	c.AfterFunc(time.Minute, at("later"))
	if !stopped.Stop() || stopped.Stop() {
		t.Error("Stop reports wrongly")
	}
	c.Advance(5 * time.Second)
	if want := []string{"a@1s", "b@2s", "c@3s"}; !slices.Equal(ran, want) {
		t.Errorf("ran %v, want %v", ran, want)
	}
	if got := c.Now().Sub(start); got != 5*time.Second {
		t.Errorf("the clock stands at %v", got)
	}
	if c.Waiting() != 1 {
		t.Errorf("%d waiting, want the one a minute on", c.Waiting())
	}
}
