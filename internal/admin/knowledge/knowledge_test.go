package knowledge

import (
	"os"
	"testing"
	"time"

	"github.com/sdrahn/custos/internal/admin/admintest"
	"github.com/sdrahn/custos/internal/host/hosttest"
	"github.com/sdrahn/custos/internal/journal"
	"github.com/sdrahn/custos/internal/knowledge"
)

func TestDecisions(t *testing.T) {
	a, r := admintest.New(t)
	s := store(a)
	if err := os.MkdirAll(s.Dir, 0o750); err != nil {
		t.Fatal(err)
	}
	proposed := knowledge.Entry{ID: knowledge.NewID(), Text: "Limit the journal first.", State: knowledge.Proposed,
		ProposedBy: "learner", Proposed: hosttest.Now.Add(-time.Hour)}
	other := proposed
	other.ID = knowledge.NewID()
	for _, e := range []knowledge.Entry{proposed, other} {
		if err := s.Put(e); err != nil {
			t.Fatal(err)
		}
	}
	if l, err := List(a, knowledge.Proposed); err != nil || len(l) != 2 {
		t.Fatalf("%+v %v", l, err)
	}
	if _, err := List(a, "maybe"); err == nil {
		t.Error("--state maybe")
	}

	if err := Approve(a, proposed.ID, "carol", ""); err != nil {
		t.Fatal(err)
	}
	e, _ := Show(a, proposed.ID)
	if e.State != knowledge.Approved || e.DecidedBy != "carol" || !e.Expires.Equal(hosttest.Now.Add(knowledge.Lifetime)) {
		t.Fatalf("approved: %+v", e)
	}
	d := r.Journal.Events(journal.KnowledgeDecided)
	if len(d) != 1 || d[0].Fields["KNOWLEDGE"] != proposed.ID || d[0].Fields["BY"] != "carol" || d[0].Fields["DECISION"] != "approved" {
		t.Fatalf("records: %+v", d)
	}

	// 90 days on, it has expired; approved again, it is renewed.
	later := hosttest.Now.Add(knowledge.Lifetime + time.Hour)
	a.Now = func() time.Time { return later }
	if l, _ := List(a, knowledge.Expired); len(l) != 1 || l[0].ID != proposed.ID {
		t.Fatalf("expired: %+v", l)
	}
	if err := Expire(a, proposed.ID, "carol", ""); err == nil {
		t.Error("an expired learning expired again")
	}
	if err := Approve(a, proposed.ID, "dave", "still true"); err != nil {
		t.Fatal(err)
	}
	if e, _ := Show(a, proposed.ID); e.State != knowledge.Approved || !e.Expires.Equal(later.Add(knowledge.Lifetime)) || e.Reason != "still true" {
		t.Fatalf("renewed: %+v", e)
	}

	// Taken back by a person.
	if err := Expire(a, proposed.ID, "carol", "nginx changed"); err != nil {
		t.Fatal(err)
	}
	if e, _ := Show(a, proposed.ID); e.State != knowledge.Expired {
		t.Fatalf("expire: %+v", e)
	}
	if x := r.Journal.Events(journal.KnowledgeExpired); len(x) != 1 || x[0].Fields["REASON"] != "nginx changed" {
		t.Fatalf("records: %+v", x)
	}

	// Rejected, with why, for good.
	if err := Reject(a, other.ID, "carol", ""); err == nil {
		t.Error("a rejection without a reason")
	}
	if err := Reject(a, other.ID, "carol", "quotes a log line"); err != nil {
		t.Fatal(err)
	}
	if err := Approve(a, other.ID, "carol", ""); err == nil {
		t.Error("a rejected learning approved")
	}
	if err := Approve(a, "k-0000000000000000", "carol", ""); err == nil {
		t.Error("no such learning")
	}
}
