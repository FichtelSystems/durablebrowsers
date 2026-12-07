package host_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func (b *bench) request(id string, wait time.Duration) <-chan host.Decision {
	got := make(chan host.Decision, 1)
	go func() {
		d, _ := b.h.RequestApproval(context.Background(), host.Everywhere(), id,
			host.Approval{Tool: "browser_click", Address: "https://shop.test/checkout", Rule: "shop.test/checkout"}, askedBy, wait)
		got <- d
	}()
	return got
}

func (b *bench) decide(session string, approve bool, reason string) error {
	for _, a := range b.h.Approvals() {
		if a.SessionID == session {
			return b.h.DecideApproval(host.Everywhere(), session, a.ID, approve, reason, "the owner")
		}
	}
	return host.ErrNoApproval
}

func decision(t *testing.T, got <-chan host.Decision) host.Decision {
	t.Helper()
	select {
	case d := <-got:
		return d
	case <-time.After(10 * time.Second):
		t.Fatal("the wait did not end")
		return host.Decision{}
	}
}

func TestApprovalIsListedAndApproved(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "shop")
	got := b.request(x.ID, time.Minute)
	waitFor(t, "the approval to be listed", func() bool { return len(b.h.Approvals()) == 1 })
	ap := b.h.Approvals()[0]
	if ap.SessionID != x.ID || ap.WorkspaceID != b.ws || ap.Client != "a" || ap.Tool != "browser_click" || !strings.HasPrefix(ap.ID, "a_") {
		t.Errorf("the approval is %+v", ap)
	}
	if err := b.decide(x.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if d := decision(t, got); d.How != host.ApprovalApproved {
		t.Errorf("decision: %+v", d)
	}
	if len(b.h.Approvals()) != 0 {
		t.Errorf("an approval that is decided is listed: %+v", b.h.Approvals())
	}
	if err := b.decide(x.ID, true, ""); !errors.Is(err, host.ErrNoApproval) {
		t.Errorf("a second decision: %v", err)
	}
}

func TestApprovalRefusedWithAReason(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "shop")
	got := b.request(x.ID, time.Minute)
	waitFor(t, "the approval to be listed", func() bool { return len(b.h.Approvals()) == 1 })
	if err := b.decide(x.ID, false, "  too\n expensive "+strings.Repeat("x", 500)); err != nil {
		t.Fatal(err)
	}
	d := decision(t, got)
	if d.How != host.ApprovalRefused || !strings.HasPrefix(d.Reason, "too expensive xxx") || len([]rune(d.Reason)) != host.MaxApprovalReason {
		t.Errorf("decision: %+v", d)
	}
}

func TestApprovalTimesOutAndIsGone(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "shop")
	got := b.request(x.ID, 20*time.Second)
	waitFor(t, "the approval to be listed", func() bool { return len(b.h.Approvals()) == 1 })
	b.step(25*time.Second, "the end of the wait", func() bool { return len(got) == 1 })
	if d := decision(t, got); d.How != host.ApprovalTimedOut {
		t.Errorf("decision: %+v", d)
	}
	if len(b.h.Approvals()) != 0 {
		t.Errorf("an approval that timed out is listed: %+v", b.h.Approvals())
	}
}

func TestApprovalEndsWithItsSession(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "shop")
	got := b.request(x.ID, time.Minute)
	waitFor(t, "the approval to be listed", func() bool { return len(b.h.Approvals()) == 1 })
	if err := b.h.Close(host.Everywhere(), x.ID, false, "test"); err != nil {
		t.Fatal(err)
	}
	if d := decision(t, got); d.How != host.ApprovalClosed {
		t.Errorf("decision: %+v", d)
	}
}
