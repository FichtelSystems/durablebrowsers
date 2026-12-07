package api_test

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

// A request the daemon refuses before it reads the body gets its answer, also when the client asked for
// `Connection: close`.
func TestARefusedRequestGetsItsAnswer(t *testing.T) {
	d := start(t, t.TempDir(), false)
	body := []byte(`{"name": "w", "pad": "` + strings.Repeat("y", 64<<10) + `"}`)
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}}
	got := map[string]int{}
	for i := 0; i < 200; i++ {
		req, err := http.NewRequest(http.MethodPost, d.url+"/api/v1/workspaces", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Close = true
		req.Header.Set("Authorization", "Bearer dbk_wrong_"+strings.Repeat("x", 40))
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			var reset bool
			reset = errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(err.Error(), "reset") || strings.Contains(err.Error(), "forcibly closed")
			if reset {
				got["reset"]++
			} else {
				got[err.Error()]++
			}
			continue
		}
		_, _ = io.Copy(io.Discard, res.Body)
		res.Body.Close()
		got[res.Status]++
	}
	if len(got) != 1 || got["401 Unauthorized"] != 200 {
		t.Fatalf("200 refused requests: %v", got)
	}
}
