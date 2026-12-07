package page

import (
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/fixture"
)

// On the fixture's /wait a text that appears after two seconds is answered after two, not after the timeout; text that the page hides is not found; a text that goes is waited out; and the network is quiet once the page's slow request has ended.
func TestRealWait(t *testing.T) {
	site := fixture.Start(t)
	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, site.URL+"/wait"); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	r, err := p.Wait(ctx, WaitFor{Text: "Order placed"}, 10*time.Second)
	if err != nil || !r.Met {
		t.Fatalf("the text: %+v, %v", r, err)
	}
	if took := time.Since(start); took < time.Second || took > 4*time.Second {
		t.Errorf("answered after %v: the text appears after 2 s, the timeout is 10", took)
	}
	r, err = p.Wait(ctx, WaitFor{Gone: "Loading"}, 5*time.Second)
	if err != nil || !r.Met || r.Waited > time.Second {
		t.Errorf("a text that is gone: %+v, %v", r, err)
	}
	r, err = p.Wait(ctx, WaitFor{Text: "Hidden text"}, 500*time.Millisecond)
	if err != nil || r.Met {
		t.Errorf("a text the page hides: %+v, %v", r, err)
	}
	r, err = p.Wait(ctx, WaitFor{URL: site.URL + "/wa*"}, 5*time.Second)
	if err != nil || !r.Met {
		t.Errorf("the address: %+v, %v", r, err)
	}
	r, err = p.Wait(ctx, WaitFor{URL: "/checkout"}, 300*time.Millisecond)
	if err != nil || r.Met {
		t.Errorf("another address: %+v, %v", r, err)
	}
	r, err = p.Wait(ctx, WaitFor{After: 300 * time.Millisecond}, 5*time.Second)
	if err != nil || !r.Met || r.Waited < 290*time.Millisecond {
		t.Errorf("a time: %+v, %v", r, err)
	}

	// The slow request starts 0.6 s after the load and takes a second; the quiet is asked for on a new load, so that it comes from the start.
	if _, err := p.Navigate(ctx, site.URL+"/wait"); err != nil {
		t.Fatal(err)
	}
	start = time.Now()
	r, err = p.Wait(ctx, WaitFor{Quiet: 2 * time.Second}, 10*time.Second)
	if err != nil || !r.Met {
		t.Fatalf("a quiet network: %+v, %v", r, err)
	}
	// The request ends about 1.6 s after the load, and two quiet seconds follow.
	if took := time.Since(start); took < 3*time.Second {
		t.Errorf("quiet after %v: the request ended 1.6 s after the load", took)
	}
}
