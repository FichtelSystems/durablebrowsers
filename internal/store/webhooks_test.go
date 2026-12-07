package store

import (
	"errors"
	"path/filepath"
	"sync"
	"testing"
)

func openTest(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestWebhooks(t *testing.T) {
	s := openTest(t)
	a, _ := s.CreateWorkspace("a", "")
	b, _ := s.CreateWorkspace("b", "")
	if err := s.AddEvent(Event{WorkspaceID: a.ID, Kind: EventLifecycle, Text: "before"}); err != nil {
		t.Fatal(err)
	}
	last, _ := s.LastEventID()
	h, err := s.CreateWebhook(Webhook{ID: NewID("w_", 8), WorkspaceID: a.ID, URL: "https://hooks.example/a", Hash: []byte{1, 2}, CreatedAt: Now()})
	if err != nil || h.Cursor != last || last == 0 {
		t.Fatalf("create: %+v %v (last %d)", h, err, last)
	}
	for i := 1; i < MaxWebhooks; i++ {
		if _, err := s.CreateWebhook(Webhook{ID: NewID("w_", 8), WorkspaceID: a.ID, URL: "https://hooks.example", Hash: []byte{1}, CreatedAt: Now()}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := s.CreateWebhook(Webhook{ID: NewID("w_", 8), WorkspaceID: a.ID, URL: "https://x", Hash: []byte{1}}); !errors.Is(err, ErrLimit) {
		t.Errorf("one webhook too many: %v", err)
	}
	if _, err := s.CreateWebhook(Webhook{ID: NewID("w_", 8), WorkspaceID: "ws_none", URL: "https://x", Hash: []byte{1}}); !errors.Is(err, ErrNotFound) {
		t.Errorf("a webhook of no workspace: %v", err)
	}
	if n, err := s.WebhookFailed(h.ID, "status 500"); n != 1 || err != nil {
		t.Errorf("failed: %d %v", n, err)
	}
	if n, _ := s.WebhookFailed(h.ID, "timed out"); n != 2 {
		t.Errorf("failed twice: %d", n)
	}
	if err := s.WebhookSent(h.ID, last+5, 42); err != nil {
		t.Fatal(err)
	}
	if err := s.WebhookSent(h.ID, last+1, 0); err != nil { // never back
		t.Fatal(err)
	}
	got, _ := s.Webhook(h.ID)
	if got.Cursor != last+5 || got.Failures != 0 || got.LastError != "" || got.LastSentAt != 42 {
		t.Errorf("after a send: %+v", got)
	}
	if ok, _ := s.PauseWebhook(h.ID, 7); !ok {
		t.Error("not paused")
	}
	if ok, _ := s.PauseWebhook(h.ID, 8); ok {
		t.Error("paused twice")
	}
	paused, _ := s.PausedWebhooks()
	active, _ := s.ActiveWebhooks()
	if len(paused) != 1 || paused[0].PausedAt != 7 || len(active) != MaxWebhooks-1 {
		t.Errorf("paused %d, active %d", len(paused), len(active))
	}
	if err := s.ResumeWebhook(h.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Webhook(h.ID); got.PausedAt != 0 {
		t.Errorf("resumed: %+v", got)
	}
	if err := s.DeleteWorkspace(a.ID); err != nil {
		t.Fatal(err)
	}
	if all, _ := s.Webhooks(""); len(all) != 0 {
		t.Errorf("the webhooks of a deleted workspace: %d", len(all))
	}
	if _, err := s.Webhook(h.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("a webhook of a deleted workspace: %v", err)
	}
	if _, err := s.WebhookFailed(h.ID, "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a deleted webhook failed: %v", err)
	}
	_ = b
}

func TestEventsAfterWhileWritten(t *testing.T) {
	s := openTest(t)
	a, _ := s.CreateWorkspace("a", "")
	b, _ := s.CreateWorkspace("b", "")
	const n = 300
	var wg sync.WaitGroup
	for _, ws := range []string{a.ID, b.ID} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < n; i++ {
				if err := s.AddEvent(Event{WorkspaceID: ws, Kind: EventCall, Tool: "browser_click", Item: "x"}); err != nil {
					t.Error(err)
					return
				}
			}
		}()
	}
	var got []Event
	var cursor int64
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	for finished := false; ; {
		select {
		case <-done:
			finished = true
		default:
		}
		page, err := s.EventsAfter(cursor, []string{a.ID}, 7)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range page {
			if e.ID <= cursor || e.WorkspaceID != a.ID || e.Item != "x" {
				t.Fatalf("out of order or of another workspace: %+v after %d", e, cursor)
			}
			cursor = e.ID
			got = append(got, e)
		}
		if finished && len(page) == 0 {
			break
		}
	}
	if len(got) != n {
		t.Errorf("%d events of a, want %d", len(got), n)
	}
	if none, _ := s.EventsAfter(0, []string{}, 10); len(none) != 0 {
		t.Errorf("no workspace read %d", len(none))
	}
	if all, _ := s.EventsAfter(0, nil, 0); len(all) != MaxEventPage {
		t.Errorf("every workspace: %d", len(all))
	}
}
