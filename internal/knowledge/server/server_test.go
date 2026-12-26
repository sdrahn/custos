package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sdrahn/custos/internal/journal"
	"github.com/sdrahn/custos/internal/knowledge"
)

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

// rec is a journal record as journalctl -o json gives it, at t0 plus
// minutes.
func rec(min int, fields map[string]string) string {
	r := map[string]string{"__REALTIME_TIMESTAMP": strconv.FormatInt(t0.Add(time.Duration(min)*time.Minute).UnixMicro(), 10)}
	for k, v := range fields {
		r[k] = v
	}
	b, _ := json.Marshal(r)
	return string(b)
}

const report = `{"kind":"diagnosis","summary":"the journal filled /var","hypotheses":[{"id":"h1","text":"no size limit","confidence":"high","evidence":["e1"]}],` +
	`"evidence":[{"id":"e1","call_id":"c1","tool":"exec__disk_usage","quote":"Archived and active journals take up 11.0G","verified":true},` +
	`{"id":"e2","call_id":"c2","tool":"exec__disk_usage","quote":"/var 98%","verified":false}]}`

// activity is the records of a finished activity of agent web-triage
// (a systemd agent, its records from its unit) with its report; fb, the
// feedback's JSON, written by uid.
func activity(min int, id, fb, uid string) []string {
	return activityOf(map[string]string{"AGENT_NAME": "web-triage", "_SYSTEMD_UNIT": "agent@web-triage.service", "_UID": "990"}, min, id, fb, uid)
}

// activityOf is activity for the agent with the trusted fields host
// (AGENT_NAME, _SYSTEMD_UNIT, _UID).
func activityOf(host map[string]string, min int, id, fb, uid string) []string {
	own := map[string]string{"SYSLOG_IDENTIFIER": "agent-" + host["AGENT_NAME"], "AGENT_INVOCATION": id}
	for k, v := range host {
		own[k] = v
	}
	with := func(m map[string]string) map[string]string {
		for k, v := range own {
			if _, ok := m[k]; !ok {
				m[k] = v
			}
		}
		return m
	}
	out := []string{
		rec(min, with(map[string]string{"AGENT_EVENT": journal.DiagnosisReport, "AGENT_REPORT": report, "AGENT_PLAYBOOK": "disk-pressure"})),
		rec(min+1, with(map[string]string{"AGENT_EVENT": journal.InvocationEnd, "AGENT_OUTCOME": "ok"})),
	}
	if fb != "" {
		out = append(out, rec(min+5, with(map[string]string{"AGENT_EVENT": journal.DiagnosisFeedback, "SYSLOG_IDENTIFIER": "custos-promotion",
			"AGENT_FEEDBACK": fb, "AGENT_BY": "carol", "_UID": uid, "_SYSTEMD_UNIT": "session-1.scope", "_COMM": "agent-admin"})))
	}
	return out
}

// newServer serves the learner, with the journal of web-triage's
// activities and the extra lines after them.
func newServer(t *testing.T, extra ...string) (*Server, *journal.Memory) {
	t.Helper()
	var lines []string
	lines = append(lines, activity(0, "e-1", `{"hypotheses":{"h1":"confirmed"}}`, "0")...)
	// e-2: the agent wrote "feedback" itself.
	lines = append(lines, activity(10, "e-2", `{"hypotheses":{"h1":"confirmed"}}`, "990")...)
	// e-3: a person rejected the hypothesis.
	lines = append(lines, activity(20, "e-3", `{"hypotheses":{"h1":"rejected"}}`, "0")...)
	// e-4: the plan carried out.
	lines = append(lines, activity(30, "e-4", `{"executed":true}`, "0")...)
	// e-5: still running (a report, no end).
	lines = append(lines, activity(40, "e-5", "", "")[0])
	lines = append(lines, extra...)
	mem := &journal.Memory{}
	now := t0.Add(time.Hour)
	return &Server{Store: knowledge.Store{Dir: t.TempDir()}, Agent: "learner", Log: mem, Now: func() time.Time { return now },
		Journal: func(args ...string) ([]byte, error) { return []byte(strings.Join(lines, "\n")), nil }}, mem
}

func proposal(text string, sources ...SourceArg) ProposeArgs {
	if len(sources) == 0 {
		sources = []SourceArg{{Agent: "web-triage", Activity: "e-1", Evidence: []string{"e1"}}}
	}
	return ProposeArgs{Text: text, AppliesTo: knowledge.AppliesTo{Units: []string{"systemd-journald.service"}, Playbooks: []string{"disk-pressure"}}, Sources: sources}
}

func TestProposeSearch(t *testing.T) {
	s, mem := newServer(t)
	e, err := s.Propose(proposal("Without SystemMaxUse the journal can fill /var; limit it before cleaning elsewhere."))
	if err != nil {
		t.Fatal(err)
	}
	if e.State != knowledge.Proposed || e.ProposedBy != "learner" || e.Sources[0].Feedback == nil || e.Sources[0].Feedback.By != "carol" {
		t.Fatalf("%+v", e)
	}
	if r := mem.Events(journal.KnowledgeProposed); len(r) != 1 || r[0].Fields["KNOWLEDGE"] != e.ID || r[0].Fields["SOURCES"] != "web-triage/e-1" {
		t.Fatalf("records: %+v", r)
	}
	// A proposal is not found.
	if f, err := s.Search(SearchArgs{Query: "journal"}); err != nil || len(f) != 0 {
		t.Fatalf("a proposal found: %+v %v", f, err)
	}
	// Approved (agent-admin knowledge approve), it is; expired, not.
	at := t0.Add(30 * time.Minute)
	exp := at.Add(knowledge.Lifetime)
	e.State, e.DecidedBy, e.Decided, e.Expires = knowledge.Approved, "carol", &at, &exp
	if err := s.Store.Put(e); err != nil {
		t.Fatal(err)
	}
	f, err := s.Search(SearchArgs{Query: "journal fills var", Playbook: "disk-pressure"})
	if err != nil || len(f) != 1 || f[0].ID != e.ID || f[0].Sources[0] != "web-triage/e-1" {
		t.Fatalf("%+v %v", f, err)
	}
	if f, _ := s.Search(SearchArgs{Unit: "nginx.service"}); len(f) != 0 {
		t.Errorf("another unit: %+v", f)
	}
	if _, err := s.Search(SearchArgs{}); err == nil {
		t.Error("a search for nothing")
	}
	s.Now = func() time.Time { return exp }
	if f, _ := s.Search(SearchArgs{Query: "journal"}); len(f) != 0 {
		t.Errorf("an expired learning found: %+v", f)
	}
	// The plan carried out confirms an outcome, too.
	if _, err := s.Propose(proposal("Limit the journal first.", SourceArg{Agent: "web-triage", Activity: "e-4", Evidence: []string{"e1"}})); err != nil {
		t.Errorf("executed: %v", err)
	}
}

// An outcome backs one learning: a scheduled learner sees it again on
// each run within outcomes' window, and the person is asked once. Its
// learning's state does not matter: a rejected one is not asked again.
func TestProposeOnce(t *testing.T) {
	s, _ := newServer(t)
	e, err := s.Propose(proposal("Without SystemMaxUse the journal can fill /var."))
	if err != nil {
		t.Fatal(err)
	}
	o, err := s.Outcomes(OutcomesArgs{})
	if err != nil {
		t.Fatal(err)
	}
	for _, x := range o {
		if want := map[string]string{"e-1": e.ID}[x.Activity]; x.Learning != want {
			t.Errorf("outcome %s: learning %q, want %q", x.Activity, x.Learning, want)
		}
	}
	for _, st := range []string{knowledge.Proposed, knowledge.Rejected, knowledge.Approved} {
		e.State = st
		if err := s.Store.Put(e); err != nil {
			t.Fatal(err)
		}
		_, err := s.Propose(proposal("Limit the journal before cleaning elsewhere.",
			SourceArg{Agent: "web-triage", Activity: "e-4", Evidence: []string{"e1"}}, SourceArg{Agent: "web-triage", Activity: "e-1", Evidence: []string{"e1"}}))
		if err == nil || !strings.Contains(err.Error(), "already the source of the learning "+e.ID) {
			t.Errorf("%s: %v", st, err)
		}
	}
	if l, _, _ := s.Store.List(); len(l) != 1 {
		t.Errorf("%d learnings stored", len(l))
	}
}

func TestProposeRefused(t *testing.T) {
	s, _ := newServer(t)
	for what, a := range map[string]ProposeArgs{
		"feedback the agent wrote":  proposal("x", SourceArg{Agent: "web-triage", Activity: "e-2", Evidence: []string{"e1"}}),
		"a rejected hypothesis":     proposal("x", SourceArg{Agent: "web-triage", Activity: "e-3", Evidence: []string{"e1"}}),
		"an activity still running": proposal("x", SourceArg{Agent: "web-triage", Activity: "e-5", Evidence: []string{"e1"}}),
		"no such activity":          proposal("x", SourceArg{Agent: "web-triage", Activity: "e-9", Evidence: []string{"e1"}}),
		"unverified evidence":       proposal("x", SourceArg{Agent: "web-triage", Activity: "e-1", Evidence: []string{"e2"}}),
		"no such evidence":          proposal("x", SourceArg{Agent: "web-triage", Activity: "e-1", Evidence: []string{"e7"}}),
		"another agent's activity":  proposal("x", SourceArg{Agent: "web-fix", Activity: "e-1", Evidence: []string{"e1"}}),
		"a copied quote":            proposal("The tool said: archived and active journals take up 11.0G. Limit it."),
		"no applies_to":             {Text: "x", Sources: proposal("x").Sources},
	} {
		if _, err := s.Propose(a); err == nil {
			t.Errorf("%s: not refused", what)
		} else {
			t.Logf("%s: %v", what, err)
		}
	}
	if l, _, _ := s.Store.List(); len(l) != 0 {
		t.Errorf("stored: %+v", l)
	}
	s.Agent, s.Why = "", errors.New("not an agent")
	if _, err := s.Propose(proposal("x")); err == nil || err.Error() != "not an agent" {
		t.Errorf("no agent: %v", err)
	}
}

func TestOutcomes(t *testing.T) {
	s, _ := newServer(t)
	o, err := s.Outcomes(OutcomesArgs{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range o {
		ids = append(ids, x.Activity)
	}
	if strings.Join(ids, " ") != "e-4 e-3 e-2 e-1" {
		t.Fatalf("outcomes: %v", ids)
	}
	byID := map[string]Outcome{}
	for _, x := range o {
		byID[x.Activity] = x
	}
	if x := byID["e-1"]; x.Feedback == nil || x.Feedback.Hypotheses["h1"] != "confirmed" || x.Playbook != "disk-pressure" || !json.Valid(x.Report) || x.Outcome != "ok" {
		t.Errorf("e-1: %+v", x)
	}
	if byID["e-2"].Feedback != nil {
		t.Error("feedback an agent wrote is no feedback")
	}
	if _, err := s.Outcomes(OutcomesArgs{Since: "yesterday"}); err == nil {
		t.Error("since: not a time")
	}
}

// The tools as the gateway calls them, over MCP.
func TestTools(t *testing.T) {
	s, _ := newServer(t)
	ctx := context.Background()
	call := func(s *Server, tool string, args any) *mcp.CallToolResult {
		t.Helper()
		st, ct := mcp.NewInMemoryTransports()
		if _, err := s.MCP("test").Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer cs.Close()
		r, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: tool, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	text := func(r *mcp.CallToolResult) string { return r.Content[0].(*mcp.TextContent).Text }
	r := call(s, "propose", proposal("Limit the journal's size before anything else."))
	if r.IsError || !strings.Contains(text(r), `"state": "proposed"`) {
		t.Fatalf("propose: %s", text(r))
	}
	if r := call(s, "outcomes", map[string]any{}); r.IsError || !strings.Contains(text(r), `"activity": "e-4"`) {
		t.Errorf("outcomes: %s", text(r))
	}
	if r := call(s, "search", map[string]any{"query": "journal"}); r.IsError || strings.TrimSpace(text(r)) != "[]" {
		t.Errorf("search: %s", text(r))
	}
	none := &Server{Store: s.Store, Why: errors.New("the bridge serves \"none\", not an agent")}
	if r := call(none, "search", map[string]any{"query": "journal"}); !r.IsError || !strings.Contains(text(r), "not an agent") {
		t.Errorf("no agent: %s", text(r))
	}
}

// forged is a record that says it is web-triage's (its identifier and
// name) with journald's trusted fields of another writer, at t0 plus
// minutes.
func forged(min int, writer, event, id string, f map[string]string) string {
	r := map[string]string{"SYSLOG_IDENTIFIER": "agent-web-triage", "AGENT_NAME": "web-triage", "AGENT_EVENT": event, "AGENT_INVOCATION": id}
	switch writer {
	case "user": // logger --journald in a user's session
		r["_UID"], r["_SYSTEMD_UNIT"] = "1000", "session-3.scope"
	case "root": // root, not the agent's unit
		r["_UID"], r["_SYSTEMD_UNIT"] = "0", "sshd.service"
	case "agent": // another agent
		r["_UID"], r["_SYSTEMD_UNIT"] = "982", "agent@kf.service"
	case "none": // no trusted fields at all
	}
	for k, v := range f {
		r[k] = v
	}
	return rec(min, r)
}

const forgedReport = `{"kind":"diagnosis","summary":"forged","hypotheses":[{"id":"h1","text":"forged","confidence":"high","evidence":["e9"]}],` +
	`"evidence":[{"id":"e9","call_id":"c9","tool":"exec__disk_usage","quote":"forged evidence the host never saw","verified":true}]}`

// A record that says it is an agent's (its identifier, AGENT_NAME) is
// not, unless journald's trusted fields say so (security review before
// 1.0, K1): a later forged report would replace the agent's next to the
// person's genuine feedback, and forged ends push the agent's out of
// MaxOutcomes. Neither changes outcomes or what propose accepts.
func TestForgedRecordsIgnored(t *testing.T) {
	var extra []string
	for i, w := range []string{"user", "root", "agent", "none"} {
		extra = append(extra, forged(50+i, w, journal.DiagnosisReport, "e-1", map[string]string{"AGENT_REPORT": forgedReport, "AGENT_PLAYBOOK": "forged"}))
	}
	for i := 0; i < 2*MaxOutcomes; i++ {
		extra = append(extra, forged(55, []string{"user", "root", "agent", "none"}[i%4], journal.InvocationEnd, fmt.Sprintf("x-%d", i), map[string]string{"AGENT_OUTCOME": "ok"}))
	}
	extra = append(extra, forged(56, "user", journal.DiagnosisReport, "x-1", map[string]string{"AGENT_REPORT": forgedReport}))
	s, _ := newServer(t, extra...)
	o, err := s.Outcomes(OutcomesArgs{})
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, x := range o {
		ids = append(ids, x.Activity)
		if x.Activity == "e-1" && (!strings.Contains(string(x.Report), "Archived and active journals") || x.Playbook != "disk-pressure") {
			t.Errorf("e-1's report replaced: %s %s", x.Report, x.Playbook)
		}
	}
	if strings.Join(ids, " ") != "e-4 e-3 e-2 e-1" {
		t.Fatalf("outcomes: %v", ids)
	}
	if _, err := s.Propose(proposal("The journal fills /var.", SourceArg{Agent: "web-triage", Activity: "e-1", Evidence: []string{"e9"}})); err == nil ||
		!strings.Contains(err.Error(), `no evidence "e9"`) {
		t.Errorf("forged evidence: %v", err)
	}
	if _, err := s.Propose(proposal("The journal fills /var.", SourceArg{Agent: "web-triage", Activity: "x-1", Evidence: []string{"e9"}})); err == nil ||
		!strings.Contains(err.Error(), "not a finished activity") {
		t.Errorf("forged end: %v", err)
	}
	if _, err := s.Propose(proposal("Without SystemMaxUse the journal can fill /var.")); err != nil {
		t.Errorf("the agent's own: %v", err)
	}
}

// An OpenShell agent's records reach the journal through its relay, root's
// process in agent-openshell@<name>.service: those are its own; another
// process of that unit (OpenShell's log command, not root) is not.
func TestOpenShellAgentRecords(t *testing.T) {
	relay := map[string]string{"AGENT_NAME": "sb", "_SYSTEMD_UNIT": "agent-openshell@sb.service", "_UID": "0", "_COMM": "agent-openshell"}
	extra := activityOf(relay, 50, "o-1", `{"hypotheses":{"h1":"confirmed"}}`, "0")
	extra = append(extra, rec(52, map[string]string{"SYSLOG_IDENTIFIER": "agent-sb", "AGENT_NAME": "sb", "AGENT_INVOCATION": "o-1",
		"AGENT_EVENT": journal.DiagnosisReport, "AGENT_REPORT": forgedReport, "_UID": "980", "_SYSTEMD_UNIT": "agent-openshell@sb.service"}))
	extra = append(extra, rec(53, map[string]string{"SYSLOG_IDENTIFIER": "agent-sb", "AGENT_NAME": "sb", "AGENT_INVOCATION": "o-2",
		"AGENT_EVENT": journal.InvocationEnd, "_UID": "980", "_SYSTEMD_UNIT": "agent-openshell@sb.service"}))
	s, _ := newServer(t, extra...)
	o, err := s.Outcomes(OutcomesArgs{})
	if err != nil {
		t.Fatal(err)
	}
	if len(o) == 0 || o[0].Agent != "sb" || o[0].Activity != "o-1" || !strings.Contains(string(o[0].Report), "Archived and active journals") ||
		o[0].Feedback == nil {
		t.Fatalf("the relay's records: %+v", o)
	}
	for _, x := range o {
		if x.Activity == "o-2" {
			t.Error("an end not the relay's wrote")
		}
	}
	if _, err := s.Propose(proposal("Without SystemMaxUse the journal can fill /var.", SourceArg{Agent: "sb", Activity: "o-1", Evidence: []string{"e1"}})); err != nil {
		t.Errorf("the OpenShell agent's own: %v", err)
	}
}

// The journal is asked by journald's trusted fields (the agents' units'
// slice or unit, root's _UID), so that what a local user writes under an
// agent's name is not read at all, however much it is (security review
// before 1.0, R3 and K6).
func TestJournalIsAskedByTrustedFields(t *testing.T) {
	s, _ := newServer(t)
	read := s.Journal
	var asked []string
	s.Journal = func(args ...string) ([]byte, error) {
		asked = append(asked, strings.Join(args, " "))
		return read(args...)
	}
	if o, err := s.Outcomes(OutcomesArgs{}); err != nil || len(o) != 4 {
		t.Fatalf("outcomes: %d, %v", len(o), err)
	}
	if _, err := s.Propose(proposal("Without SystemMaxUse the journal can fill /var.")); err != nil {
		t.Fatal(err)
	}
	since := "--since @" + strconv.FormatInt(t0.Add(time.Hour-OutcomesSince).Unix(), 10)
	want := []string{
		since + " _SYSTEMD_SLICE=system-agent.slice AGENT_EVENT=invocation.end AGENT_EVENT=diagnosis.report + " +
			"_UID=0 AGENT_EVENT=invocation.end AGENT_EVENT=diagnosis.report AGENT_EVENT=diagnosis.feedback",
		"_SYSTEMD_UNIT=agent@web-triage.service AGENT_NAME=web-triage AGENT_INVOCATION=e-1 AGENT_EVENT=invocation.end AGENT_EVENT=diagnosis.report + " +
			"_SYSTEMD_UNIT=agent-openshell@web-triage.service _UID=0 AGENT_NAME=web-triage AGENT_INVOCATION=e-1 AGENT_EVENT=invocation.end AGENT_EVENT=diagnosis.report + " +
			"_UID=0 AGENT_NAME=web-triage AGENT_INVOCATION=e-1 AGENT_EVENT=diagnosis.feedback",
	}
	if len(asked) != 2 || asked[0] != want[0] || asked[1] != want[1] {
		t.Errorf("the journal was asked\n%s\nwant\n%s", strings.Join(asked, "\n"), strings.Join(want, "\n"))
	}
}

// A file in the store that is no entry is left out of a search, which
// neither fails nor waits on it (security review before 1.0, I9).
func TestSearchLeavesOutWhatIsNoEntry(t *testing.T) {
	s, _ := newServer(t)
	e, err := s.Propose(proposal("Without SystemMaxUse the journal can fill /var."))
	if err != nil {
		t.Fatal(err)
	}
	at := t0.Add(30 * time.Minute)
	exp := at.Add(knowledge.Lifetime)
	e.State, e.DecidedBy, e.Decided, e.Expires = knowledge.Approved, "carol", &at, &exp
	if err := s.Store.Put(e); err != nil {
		t.Fatal(err)
	}
	os.Symlink("/dev/zero", filepath.Join(s.Store.Dir, "k-00000000000000b1.json"))
	if err := syscall.Mkfifo(filepath.Join(s.Store.Dir, "k-00000000000000b2.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		if f, err := s.Search(SearchArgs{Query: "journal"}); err != nil || len(f) != 1 || f[0].ID != e.ID {
			t.Errorf("search: %+v, %v", f, err)
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("search does not end")
	}
}
