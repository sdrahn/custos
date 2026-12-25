// Package knowledge is agent-admin knowledge (CONTRACT.md §9a, §17): a
// person's decision on the learnings the knowledge server stores. A
// learner proposes; only a person approves, rejects or takes an approval
// back, and each decision is recorded as that person (knowledge.decided,
// knowledge.expired), as feedback on a report is (§4a).
package knowledge

import (
	"errors"
	"fmt"
	"strings"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/journal"
	"github.com/sdrahn/custos/internal/knowledge"
)

func store(a *admin.Admin) knowledge.Store { return knowledge.Store{Dir: a.Path(knowledge.Dir)} }

// Learning is a learning as agent-admin knowledge shows it: the entry,
// and the digest of what it says (knowledge.Entry.Digest), which approve
// takes back (--digest) so that the text approved is the text shown.
type Learning struct {
	knowledge.Entry
	Digest string `json:"digest"`
}

// List is the learnings, oldest first, each with its state now (an
// approval past its expiry is expired); with state, those in it only.
// skipped says why each entry that cannot be read is not among them.
func List(a *admin.Admin, state string) (list []Learning, skipped []error, err error) {
	switch state {
	case "", knowledge.Proposed, knowledge.Approved, knowledge.Rejected, knowledge.Expired:
	default:
		return nil, nil, fmt.Errorf("--state %q: want proposed, approved, rejected or expired", state)
	}
	all, skipped, err := store(a).List()
	if err != nil {
		return nil, nil, fmt.Errorf("reading the learnings: %w", err)
	}
	out := []Learning{}
	now := a.Now()
	for _, e := range all {
		e.State = e.Now(now)
		if state == "" || e.State == state {
			out = append(out, Learning{e, e.Digest()})
		}
	}
	return out, skipped, nil
}

// Show is one learning, with its state now.
func Show(a *admin.Admin, id string) (Learning, error) {
	e, err := store(a).Get(id)
	if err != nil {
		return Learning{Entry: e}, err
	}
	e.State = e.Now(a.Now())
	return Learning{e, e.Digest()}, nil
}

// Approve lets agents find the learning for knowledge.Lifetime from now:
// a proposed one, or one approved before (confirmed again, its expiry
// renewed), or expired. With digest (Learning.Digest, as show gave it)
// it approves only that text: the entries' files are the server's
// account's, and what is in one may have changed since it was shown.
func Approve(a *admin.Admin, id, by, reason, digest string) error {
	return decide(a, id, by, reason, digest, knowledge.Approved, []string{knowledge.Proposed, knowledge.Approved, knowledge.Expired})
}

// Reject keeps the learning from agents for good, with why.
func Reject(a *admin.Admin, id, by, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("reject: say why (--reason)")
	}
	return decide(a, id, by, reason, "", knowledge.Rejected, []string{knowledge.Proposed, knowledge.Approved, knowledge.Expired})
}

// Expire takes an approval back: agents no longer find the learning
// until a person approves it again.
func Expire(a *admin.Admin, id, by, reason string) error {
	return decide(a, id, by, reason, "", knowledge.Expired, []string{knowledge.Approved})
}

// decide records a person's decision on the entry as it is read here,
// once: what is written back and what the record's digest names is that
// text, whatever is put in the file meanwhile.
func decide(a *admin.Admin, id, by, reason, digest, to string, from []string) error {
	s := store(a)
	e, err := s.Get(id)
	if err != nil {
		return err
	}
	sum := e.Digest()
	if digest != "" && !strings.EqualFold(strings.TrimSpace(digest), sum) {
		return fmt.Errorf("learning %s is not what --digest names: it changed since it was shown (now %s); look at it again (agent-admin knowledge show %s)", id, sum, id)
	}
	if to == knowledge.Approved {
		// Only what a proposal may hold is approved: the file is the
		// server's account's, and need not have come through propose.
		if err := knowledge.Check(e.Text, e.AppliesTo, e.Sources); err != nil {
			return fmt.Errorf("learning %s cannot be approved: %w", id, err)
		}
	}
	now := a.Now().UTC()
	cur := e.Now(now)
	ok := false
	for _, f := range from {
		ok = ok || f == cur
	}
	if !ok {
		return fmt.Errorf("learning %s is %s: it cannot be %s", id, cur, to)
	}
	e.State, e.DecidedBy, e.Decided, e.Reason = to, by, &now, strings.TrimSpace(reason)
	event, fields := journal.KnowledgeDecided, journal.Fields{"KNOWLEDGE": id, "BY": by, "DECISION": to, "KNOWLEDGE_SHA256": sum}
	switch to {
	case knowledge.Approved:
		exp := now.Add(knowledge.Lifetime)
		e.Expires = &exp
	case knowledge.Expired:
		e.Expires = &now
		event, fields = journal.KnowledgeExpired, journal.Fields{"KNOWLEDGE": id, "BY": by}
	}
	if e.Reason != "" {
		fields["REASON"] = e.Reason
	}
	if err := s.Put(e); err != nil {
		return fmt.Errorf("writing learning %s: %w", id, err)
	}
	a.Record(event, e.ProposedBy, fmt.Sprintf("%s: learning %s %s", by, id, to), fields)
	switch to {
	case knowledge.Approved:
		fmt.Fprintf(a.Out, "learning %s approved: agents find it until %s\n", id, e.Expires.Format("2006-01-02"))
	default:
		fmt.Fprintf(a.Out, "learning %s %s: agents no longer find it\n", id, to)
	}
	return nil
}
