package readiness

// The review of a promoted category's autonomous actions (CONTRACT.md
// §6a): which ran without approval, the week's sample, the verdicts.

import (
	"sort"
	"strings"
	"time"
)

// Review verdicts (category.review, §6a, §10).
const (
	VerdictOK       = "ok"
	VerdictIncident = "incident"
)

// SampleSize: of a week's autonomous actions, all are offered for review
// up to this many, then this many (§6a).
const SampleSize = 20

// Action is an autonomous action: a call of a bounded category that ran
// without an approval.
type Action struct {
	Activity string    `json:"activity"`
	Call     string    `json:"call"`
	Tool     string    `json:"tool"`
	Outcome  string    `json:"outcome"`
	At       time.Time `json:"-"`
	Time     string    `json:"at"`
	Args     string    `json:"args_sha256,omitempty"`
	// Decision is the gateway's decision id of the call, when the gateway
	// recorded it (mcp-result): the gateway's review of it has the same.
	// It is what names the action: the activity and call are the agent's.
	Decision string `json:"decision_id,omitempty"`
	// AgentOnly: only the agent recorded the action (its tool.result);
	// the gateway has no record of such a call.
	AgentOnly bool `json:"agent_only,omitempty"`
}

// The keys of a reviews map (ReviewMap). A verdict on a call the gateway
// recorded is under the gateway's decision id, which the agent does not
// choose. The activity and call are the agent's own (its progress token,
// its records), so a verdict under them is for one action only: one that
// only the agent recorded (agentKey), or, from a record without a
// decision id (one written before the gateway's ids were recorded, or
// of a gateway that gives none), the last action under those ids when
// the verdict was given (Covered).
func decisionKey(id string) string          { return "decision " + id }
func agentKey(activity, call string) string { return "agent " + activity + " " + call }
func (rv Review) key() string {
	switch {
	case rv.Decision != "":
		return decisionKey(rv.Decision)
	case rv.AgentOnly:
		return agentKey(rv.Activity, rv.Call)
	}
	return rv.Activity + " " + rv.Call
}

// ReviewMap is the reviews by action (Reviews), and the gateway's
// approvers' by the decision id of the call they reviewed (R4).
func ReviewMap(category string, perms History, recs []Record, gateway []Review) map[string]Review {
	out := Reviews(category, recs)
	for _, rv := range gateway {
		if rv.Decision != "" && perms.InCategory(category, rv.Tool, rv.At) {
			out[decisionKey(rv.Decision)] = rv
		}
	}
	return out
}

// Covered says for each action whether it has a verdict in the map:
// root's, or the gateway's approvers' on the same call.
//
// A call the gateway recorded is reviewed by its decision id. An agent
// that sends the progress token of a reviewed call again gets no verdict
// for the new call that way: a verdict under an activity and call alone
// covers the last action under them that ran before it was given, and no
// later one (security review before 1.0, I2).
func Covered(actions []Action, reviews map[string]Review) []bool {
	out := make([]bool, len(actions))
	last := map[string]int{} // activity and call → the last action before the verdict
	for i, a := range actions {
		if _, ok := reviews[decisionKey(a.Decision)]; ok && a.Decision != "" {
			out[i] = true
		}
		if a.Activity == "" {
			continue
		}
		if rv, ok := reviews[agentKey(a.Activity, a.Call)]; ok && a.AgentOnly && !a.At.After(rv.At) {
			out[i] = true
		}
		k := a.Activity + " " + a.Call
		if rv, ok := reviews[k]; ok && !a.At.After(rv.At) {
			if j, ok := last[k]; !ok || !a.At.Before(actions[j].At) {
				last[k] = i
			}
		}
	}
	for _, i := range last {
		out[i] = true
	}
	return out
}

// AutonomousActions are the category's calls since then that ran without
// an approval or a grant, oldest first: as the gateway recorded them
// (mcp-result, R2), each with its decision id, the activity and call
// from the progress token the agent sent; then those only the agent
// recorded (Autonomous), marked AgentOnly. The agent's records add
// actions to review; they take none the gateway let through out of the
// list, and Pending keeps them from pushing one out of the sample.
func AutonomousActions(category string, perms History, recs []Record, results []Result, since time.Time) []Action {
	args := map[string]string{}
	for _, r := range recs {
		if r["AGENT_EVENT"] == "tool.call" {
			args[r["AGENT_INVOCATION"]+" "+r["AGENT_CALL_ID"]] = r["AGENT_ARGS_SHA256"]
		}
	}
	var out []Action
	seen := map[string]bool{}
	for _, res := range results {
		if res.ApprovalID != "" || res.Grant != "" || res.At.Before(since) || !perms.InCategory(category, res.Tool, res.At) {
			continue
		}
		outcome := "ok"
		switch {
		case Failed(res.Outcome):
			outcome = "error"
		case res.Outcome == "cancelled":
			outcome = "cancelled"
		}
		a := Action{Activity: res.Invocation, Call: res.CallID, Tool: res.Tool, Outcome: outcome, At: res.At,
			Time: res.At.UTC().Format(time.RFC3339), Decision: res.DecisionID}
		if a.Activity != "" {
			a.Args = args[a.Activity+" "+a.Call]
			seen[a.Activity+" "+a.Call] = true
		}
		out = append(out, a)
	}
	for _, a := range Autonomous(category, perms, recs, since) {
		if !seen[a.Activity+" "+a.Call] {
			a.AgentOnly = true
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Review is an approver's verdict on an autonomous action: root's
// (agent-admin review, by activity and call) or one of the gateway's
// approvers' (its review items, R4: by item, with the tool).
type Review struct {
	Activity, Call, Verdict, By, Reason string
	At                                  time.Time
	// Item, Tool and Decision: a review the gateway recorded (mcp-review),
	// with the decision id of the reviewed call.
	Item, Tool, Decision string
	// AgentOnly: root's verdict on an action only the agent recorded
	// (AGENT_RECORDED_BY=agent).
	AgentOnly bool
}

// AllReviews are the category's reviews that count in its measures:
// root's (Reviews) and the gateway's approvers' of calls of the category.
//
// A call reviewed by both (root's review names the gateway's decision id
// of the call) is one review: the later verdict. An "ok" on an action
// only the agent recorded is none: the agent could write any number of
// harmless actions to be found in order, and lower its override rate
// with them (security review before 1.0, R2). An incident found there
// counts as any other.
func AllReviews(category string, perms History, recs []Record, gateway []Review) []Review {
	var out []Review
	byDecision := map[string]int{} // decision id → index in out
	add := func(rv Review) {
		if rv.Decision != "" {
			if i, ok := byDecision[rv.Decision]; ok {
				if rv.At.After(out[i].At) {
					out[i] = rv
				}
				return
			}
			byDecision[rv.Decision] = len(out)
		}
		out = append(out, rv)
	}
	for _, rv := range Reviews(category, recs) {
		if rv.AgentOnly && rv.Verdict != VerdictIncident {
			continue
		}
		add(rv)
	}
	for _, rv := range gateway {
		if perms.InCategory(category, rv.Tool, rv.At) {
			add(rv)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// Autonomous are the category's calls since then that ran without an
// approval, oldest first.
func Autonomous(category string, perms History, recs []Record, since time.Time) []Action {
	asked := map[string]bool{}
	args := map[string]string{}
	for _, r := range recs {
		k := r["AGENT_INVOCATION"] + " " + r["AGENT_CALL_ID"]
		switch r["AGENT_EVENT"] {
		case "approval.pending":
			asked[k] = true
		case "tool.call":
			args[k] = r["AGENT_ARGS_SHA256"]
		}
	}
	var out []Action
	for _, r := range recs {
		k := r["AGENT_INVOCATION"] + " " + r["AGENT_CALL_ID"]
		if r["AGENT_EVENT"] != "tool.result" || r["AGENT_APPROVAL_ID"] != "" || asked[k] ||
			At(r).Before(since) || !perms.InCategory(category, r["AGENT_TOOL"], At(r)) {
			continue
		}
		out = append(out, Action{Activity: r["AGENT_INVOCATION"], Call: r["AGENT_CALL_ID"], Tool: r["AGENT_TOOL"],
			Outcome: r["AGENT_OUTCOME"], At: At(r), Time: At(r).UTC().Format(time.RFC3339), Args: args[k]})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// ByRoot reports whether journald says root wrote the record (its
// trusted field _UID), and not the OpenShell relay: agent-admin's records
// (SYSLOG_IDENTIFIER custos-promotion; custos-demote runs agent-admin
// evaluate) are root's. An agent writes its own records to the journal
// and may set any other field, an identifier and AGENT_EVENT included,
// but never a trusted one. An OpenShell agent's records reach the
// journal through its relay, which runs as root (security review H1):
// the relay passes only the host's own events (relay.Bridge), and its
// records count as root's nowhere, by its trusted _COMM or _SYSTEMD_UNIT.
// journald reads those from /proc when a record arrives, so a short-lived
// agent-admin may have neither; the relay, which runs on, always has them.
func ByRoot(r Record) bool {
	return r["_UID"] == "0" && !strings.HasPrefix(r["_COMM"], RelayComm) && !strings.HasPrefix(r["_SYSTEMD_UNIT"], "agent-openshell@")
}

// RelayComm is the OpenShell relay's _COMM (its name, cut to 15
// characters by the kernel).
const RelayComm = "agent-openshell"

// ByAgent reports whether journald says agent name's host wrote the
// record, by its trusted fields: a systemd agent's records come from its
// unit agent@<name>.service (journald's _SYSTEMD_UNIT, from the sender's
// control group, which only root can change), an OpenShell agent's from
// its relay, root's process in agent-openshell@<name>.service, which
// passes only the host's own events of that agent (relay.Bridge). The
// identifier and AGENT_NAME, which any local process may write, must say
// the same, but count for nothing alone. journald reads _SYSTEMD_UNIT
// from /proc when a record arrives; the agent and the relay are services
// that run on, so their records have it.
func ByAgent(r Record, name string) bool {
	if name == "" || r["AGENT_NAME"] != name || r["SYSLOG_IDENTIFIER"] != "agent-"+name {
		return false
	}
	switch r["_SYSTEMD_UNIT"] {
	case "agent@" + name + ".service":
		return true
	case "agent-openshell@" + name + ".service":
		return r["_UID"] == "0"
	}
	return false
}

// Reviews are the category's review records, by action (the gateway's
// decision id of the reviewed call where the record has one, else its
// activity and call); a later verdict on the same action replaces an
// earlier one. Only root's records count (ByRoot): a review an agent
// wrote itself is none.
func Reviews(category string, recs []Record) map[string]Review {
	out := map[string]Review{}
	for _, r := range recs {
		if r["AGENT_EVENT"] != "category.review" || r["AGENT_CATEGORY"] != category || !ByRoot(r) {
			continue
		}
		rv := Review{Activity: r["AGENT_INVOCATION"], Call: r["AGENT_CALL_ID"], Verdict: r["AGENT_VERDICT"],
			By: r["AGENT_BY"], Reason: r["AGENT_REASON"], At: At(r), Decision: r["AGENT_DECISION_ID"],
			AgentOnly: r["AGENT_RECORDED_BY"] == RecordedByAgent}
		k := rv.key()
		if prev, ok := out[k]; ok && rv.At.Before(prev.At) {
			continue
		}
		out[k] = rv
	}
	return out
}

// RecordedByAgent is AGENT_RECORDED_BY in a category.review of an action
// only the agent recorded (§10).
const RecordedByAgent = "agent"

// Pending is the sample still to review among the actions of the last
// week. Of the calls the gateway recorded: all of them while the week
// has at most SampleSize, else the newest unreviewed ones up to
// SampleSize reviews in the week. Actions only the agent recorded come
// on top of those, the newest unreviewed ones up to SampleSize: however
// many an agent writes, they take no place of a call the gateway let
// through, and a verdict on one is none of the week's reviews (security
// review before 1.0, I2). Oldest first.
func Pending(actions []Action, reviews map[string]Review, now time.Time) []Action {
	week := now.Add(-7 * 24 * time.Hour)
	covered := Covered(actions, reviews)
	var open, agents []Action
	recent, done := 0, 0
	for i, a := range actions {
		switch {
		case a.At.Before(week):
		case a.AgentOnly:
			if !covered[i] {
				agents = append(agents, a)
			}
		case covered[i]:
			recent++
			done++
		default:
			recent++
			open = append(open, a)
		}
	}
	if recent > SampleSize {
		open = newest(open, SampleSize-done)
	}
	out := append(open, newest(agents, SampleSize)...)
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// newest are the last n of the actions (oldest first), none for n below 1.
func newest(actions []Action, n int) []Action {
	if n <= 0 {
		return nil
	}
	if n > len(actions) {
		n = len(actions)
	}
	return actions[len(actions)-n:]
}
