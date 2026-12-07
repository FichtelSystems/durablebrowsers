package host_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/FichtelSystems/durablebrowsers/internal/host"
)

func TestApprovalDecisionNamesItsCall(t *testing.T) {
	b := setup(t, 4)
	x := b.open("a", "shop")
	got := b.request(x.ID, time.Minute)
	waitFor(t, "the approval to be listed", func() bool { return len(b.h.Approvals()) == 1 })
	id := b.h.Approvals()[0].ID
	for _, wrong := range []string{"a_stale000", ""} {
		if err := b.h.DecideApproval(host.Everywhere(), x.ID, wrong, true, "", "the owner"); !errors.Is(err, host.ErrStaleApproval) {
			t.Errorf("a decision for %q: %v", wrong, err)
		}
	}
	if len(b.h.Approvals()) != 1 {
		t.Fatal("a stale decision ended the approval")
	}
	if err := b.h.DecideApproval(host.Everywhere(), x.ID, id, false, "no thanks", "the owner"); err != nil {
		t.Fatal(err)
	}
	if d := decision(t, got); d.How != host.ApprovalRefused {
		t.Errorf("decision: %+v", d)
	}
	evs, err := b.st.Events(x.ID, 20)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range evs {
		found = found || (e.Item == id && strings.Contains(e.Text, "refused by the owner: no thanks"))
	}
	if !found {
		t.Errorf("the decision is not in the log: %+v", evs)
	}
}
