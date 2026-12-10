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

// List is the learnings, oldest first, each with its state now (an
// approval past its expiry is expired); with state, those in it only.
func List(a *admin.Admin, state string) ([]knowledge.Entry, error) {
	switch state {
	case "", knowledge.Proposed, knowledge.Approved, knowledge.Rejected, knowledge.Expired:
	default:
		return nil, fmt.Errorf("--state %q: want proposed, approved, rejected or expired", state)
	}
	all, err := store(a).List()
	if err != nil {
		return nil, fmt.Errorf("reading the learnings: %w", err)
	}
	out := []knowledge.Entry{}
	now := a.Now()
	for _, e := range all {
		e.State = e.Now(now)
		if state == "" || e.State == state {
			out = append(out, e)
		}
	}
	return out, nil
}

// Show is one learning, with its state now.
func Show(a *admin.Admin, id string) (knowledge.Entry, error) {
	e, err := store(a).Get(id)
	if err != nil {
		return e, err
	}
	e.State = e.Now(a.Now())
	return e, nil
}

// Approve lets agents find the learning for knowledge.Lifetime from now:
// a proposed one, or one approved before (confirmed again, its expiry
// renewed), or expired.
func Approve(a *admin.Admin, id, by, reason string) error {
	return decide(a, id, by, reason, knowledge.Approved, []string{knowledge.Proposed, knowledge.Approved, knowledge.Expired})
}

// Reject keeps the learning from agents for good, with why.
func Reject(a *admin.Admin, id, by, reason string) error {
	if strings.TrimSpace(reason) == "" {
		return errors.New("reject: say why (--reason)")
	}
	return decide(a, id, by, reason, knowledge.Rejected, []string{knowledge.Proposed, knowledge.Approved, knowledge.Expired})
}

// Expire takes an approval back: agents no longer find the learning
// until a person approves it again.
func Expire(a *admin.Admin, id, by, reason string) error {
	return decide(a, id, by, reason, knowledge.Expired, []string{knowledge.Approved})
}

func decide(a *admin.Admin, id, by, reason, to string, from []string) error {
	s := store(a)
	e, err := s.Get(id)
	if err != nil {
		return err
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
	event, fields := journal.KnowledgeDecided, journal.Fields{"KNOWLEDGE": id, "BY": by, "DECISION": to}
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
