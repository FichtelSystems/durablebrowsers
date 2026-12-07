package page

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const transcriptPage = `<!doctype html><title>A talk</title><main><h1>A talk</h1>
<video controls width="320">
  <track kind="captions" srclang="en" label="English" src="/en.vtt">
  <track kind="subtitles" srclang="de" label="Deutsch" src="/de.vtt" default>
</video></main>`

const englishVTT = "WEBVTT\n\n00:00:01.000 --> 00:00:03.000\nHello <b>there</b>\n\n00:01:23.000 --> 00:01:25.000\nSecond line\nof the cue\n\n01:02:05.500 --> 01:02:07.000\nLast\n"

const germanVTT = "WEBVTT\n\n00:00:02.000 --> 00:00:04.000\nHallo\n"

// The cues of a page's own tracks come back with their times: a disabled track is loaded by the read, the one the page shows is preferred, and a page without media has none.
func TestRealTranscript(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(transcriptPage))
	})
	mux.HandleFunc("/bare", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<!doctype html><title>Bare</title><main><p>text</p></main>"))
	})
	vtt := func(body string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/vtt")
			_, _ = w.Write([]byte(body))
		}
	}
	mux.HandleFunc("/en.vtt", vtt(englishVTT))
	mux.HandleFunc("/de.vtt", vtt(germanVTT))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	ctx, p := realPage(t)
	if _, err := p.Navigate(ctx, srv.URL+"/"); err != nil {
		t.Fatal(err)
	}
	tr, found, err := p.Transcript(ctx, TranscriptOptions{Track: "en"})
	if err != nil || !found {
		t.Fatalf("found %v: %v", found, err)
	}
	for _, want := range []string{"[00:00:01] Hello there", "[00:01:23] Second line of the cue", "[01:02:05] Last"} {
		if !strings.Contains(tr.Text, want) {
			t.Errorf("lacks %q:\n%s", want, tr.Text)
		}
	}
	if !strings.HasPrefix(tr.Full, "# A talk\n\n"+srv.URL+"/\n\n") {
		t.Errorf("the head of the file:\n%s", tr.Full)
	}
	de, found, err := p.Transcript(ctx, TranscriptOptions{Track: "Deutsch"})
	if err != nil || !found || !strings.Contains(de.Text, "[00:00:02] Hallo") {
		t.Errorf("german: %v %v %q", found, err, de.Text)
	}
	if _, err := p.Navigate(ctx, srv.URL+"/bare"); err != nil {
		t.Fatal(err)
	}
	if _, found, err := p.Transcript(ctx, TranscriptOptions{}); err != nil || found {
		t.Errorf("a page without media: found %v, %v", found, err)
	}
}
