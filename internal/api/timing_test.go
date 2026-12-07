package api_test

import (
	"bytes"
	"net/http"
	"regexp"
	"testing"
)

func TestToolCallAnswersWithItsServerTiming(t *testing.T) {
	d := start(t, t.TempDir(), false)
	defer d.stop()
	var x struct{ ID string }
	if code := d.call("POST", "/api/v1/workspaces/default/sessions", d.owner.Token(), map[string]string{}, &x); code != 201 {
		t.Fatalf("open: %d", code)
	}
	req, _ := http.NewRequest("POST", d.url+"/api/v1/sessions/"+x.ID+"/tools/browser_snapshot", bytes.NewReader([]byte(`{}`)))
	req.Header.Set("Authorization", "Bearer "+d.owner.Token())
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	got := res.Header.Get("Server-Timing")
	if !regexp.MustCompile(`^daemon;dur=\d+\.\d\d, browser;dur=\d+\.\d\d$`).MatchString(got) {
		t.Errorf("Server-Timing is %q", got)
	}
}
