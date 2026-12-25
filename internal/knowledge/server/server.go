// Package server is the MCP server custos-knowledge, which mcp-gateway
// runs for agents (CONTRACT.md §9a): search approved learnings, read the
// finished activities a learner learns from (outcomes), and propose a
// learning. No tool approves: a person does, with agent-admin knowledge.
//
// Which agent may call which tool is the gateway's policy (the agent's
// permissions on the server knowledge); the gateway tells the server
// whom it serves (MCP_GATEWAY_PRINCIPAL) and records every call. The
// server reads the journal as its own account (systemd-journal) and
// believes a person's feedback only from root's records, an agent's
// ends and reports only from its own unit's (journald's trusted fields).
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/sdrahn/custos/internal/journal"
	"github.com/sdrahn/custos/internal/knowledge"
	"github.com/sdrahn/custos/internal/readiness"
)

// Server serves one agent (the gateway runs an instance per principal).
type Server struct {
	Store knowledge.Store
	// Agent is the agent served; "" with Why when the principal is none.
	Agent string
	Why   error
	// Journal reads records as journalctl -o json with these arguments;
	// nil: journalctl.
	Journal func(args ...string) ([]byte, error)
	// Log records a proposal (knowledge.proposed).
	Log journal.Logger
	// Now is the clock; nil: time.Now.
	Now func() time.Time
}

const (
	// MaxResults bounds a search's answer, MaxOutcomes outcomes'.
	MaxResults  = 10
	MaxOutcomes = 50
	// OutcomesSince is how far back outcomes reads without since.
	OutcomesSince = 7 * 24 * time.Hour
)

// AgentSlice is the slice systemd puts the agents' units in
// (agent@<name>.service), journald's trusted _SYSTEMD_SLICE of their
// records: what outcomes asks the journal for, without the agents' names.
const AgentSlice = "system-agent.slice"

func (s *Server) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Server) journal(args ...string) ([]readiness.Record, error) {
	read := s.Journal
	if read == nil {
		// Within bounds (readiness.JournalTimeout, JournalMax): a journal
		// someone filled is an error of the call, not the server's
		// memory (security review before 1.0, K6).
		read = func(args ...string) ([]byte, error) {
			return readiness.Journalctl(append([]string{"-o", "json", "--all", "--no-pager"}, args...)...)
		}
	}
	b, err := read(args...)
	if err != nil {
		return nil, fmt.Errorf("reading the journal: %w", err)
	}
	return readiness.ParseRecords(b), nil
}

// list is the store's entries. One that cannot be read is left out and
// named in the server's log (standard error, which the gateway keeps).
func (s *Server) list() ([]knowledge.Entry, error) {
	es, bad, err := s.Store.List()
	for _, b := range bad {
		fmt.Fprintln(os.Stderr, "custos-knowledge: left out:", b)
	}
	return es, err
}

// SearchArgs are search's arguments.
type SearchArgs struct {
	Query    string `json:"query,omitempty" jsonschema:"words of what you are looking into, e.g. nginx fails after an update"`
	Unit     string `json:"unit,omitempty" jsonschema:"optional: only learnings about this systemd unit"`
	Playbook string `json:"playbook,omitempty" jsonschema:"optional: only learnings about this playbook"`
}

// Found is a learning as search gives it.
type Found struct {
	ID        string              `json:"id"`
	Text      string              `json:"text"`
	AppliesTo knowledge.AppliesTo `json:"applies_to"`
	// AgeDays: since a person approved it.
	AgeDays int       `json:"age_days"`
	Expires time.Time `json:"expires"`
	Sources []string  `json:"sources"`
}

// Search is the approved, unexpired learnings that match, best first.
func (s *Server) Search(a SearchArgs) ([]Found, error) {
	if strings.TrimSpace(a.Query) == "" && a.Unit == "" && a.Playbook == "" {
		return nil, errors.New("give a query, a unit or a playbook")
	}
	all, err := s.list()
	if err != nil {
		return nil, err
	}
	now := s.now()
	type hit struct {
		e     knowledge.Entry
		score int
	}
	var hits []hit
	for _, e := range all {
		if e.Now(now) != knowledge.Approved || e.Decided == nil || e.Expires == nil {
			continue
		}
		if n := e.Match(a.Query, a.Unit, a.Playbook); n > 0 {
			hits = append(hits, hit{e, n})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].e.Decided.After(*hits[j].e.Decided)
	})
	out := []Found{}
	for _, h := range hits {
		if len(out) == MaxResults {
			break
		}
		f := Found{ID: h.e.ID, Text: h.e.Text, AppliesTo: h.e.AppliesTo, AgeDays: int(now.Sub(*h.e.Decided).Hours() / 24), Expires: *h.e.Expires}
		for _, src := range h.e.Sources {
			f.Sources = append(f.Sources, src.Agent+"/"+src.Activity)
		}
		out = append(out, f)
	}
	return out, nil
}

// OutcomesArgs are outcomes' arguments.
type OutcomesArgs struct {
	Since string `json:"since,omitempty" jsonschema:"optional: activities that ended after this time (RFC 3339); default the last 7 days"`
}

// Outcome is a finished activity with its report and a person's
// feedback.
type Outcome struct {
	Agent    string              `json:"agent"`
	Activity string              `json:"activity"`
	Ended    time.Time           `json:"ended"`
	Outcome  string              `json:"outcome,omitempty"`
	Playbook string              `json:"playbook,omitempty"`
	Report   json.RawMessage     `json:"report,omitempty"`
	Feedback *knowledge.Feedback `json:"feedback,omitempty"`
	// Learning is the learning the activity is already a source of, in
	// whatever state: propose refuses it as a source again.
	Learning string `json:"learning,omitempty"`
}

// learnings maps each source activity (agent/activity) to the learning
// that rests on it, of every state: an outcome is proposed once, however
// often a scheduled learner sees it.
func (s *Server) learnings() (map[string]string, error) {
	es, err := s.list()
	if err != nil {
		return nil, fmt.Errorf("reading the learnings: %w", err)
	}
	m := map[string]string{}
	for _, e := range es {
		for _, src := range e.Sources {
			m[src.Agent+"/"+src.Activity] = e.ID
		}
	}
	return m, nil
}

// Outcomes is the activities that ended since a time, latest first, with
// their last report, the last feedback root recorded on it and the
// learning that already rests on it. An end and a report count only as
// the agent's own by journald's trusted fields (readiness.ByAgent): a
// local user or another agent could write any other field, and a later
// report replaces an earlier one, many ends push the agent's out of
// MaxOutcomes.
func (s *Server) Outcomes(a OutcomesArgs) ([]Outcome, error) {
	since := s.now().Add(-OutcomesSince)
	if a.Since != "" {
		t, err := time.Parse(time.RFC3339, a.Since)
		if err != nil {
			return nil, fmt.Errorf("since: %q is not an RFC 3339 time", a.Since)
		}
		since = t
	}
	// Asked for by journald's trusted fields, as they are checked below:
	// the agents' own records come from their units (agent@<name>.service,
	// all in AgentSlice) or, for OpenShell agents, from their relays, which
	// run as root as agent-admin does. What a local user wrote with these
	// events is not read at all.
	events := []string{"AGENT_EVENT=" + journal.InvocationEnd, "AGENT_EVENT=" + journal.DiagnosisReport, "AGENT_EVENT=" + journal.DiagnosisFeedback}
	recs, err := s.journal(append([]string{"--since", "@" + strconv.FormatInt(since.Unix(), 10)}, readiness.Either(
		append([]string{"_SYSTEMD_SLICE=" + AgentSlice}, events[:2]...),
		readiness.RootMatches(events...))...)...)
	if err != nil {
		return nil, err
	}
	key := func(r readiness.Record) string { return r["AGENT_NAME"] + "/" + r["AGENT_INVOCATION"] }
	ends := map[string]*Outcome{}
	var order []string
	reports, feedback := map[string]readiness.Record{}, map[string]*knowledge.Feedback{}
	for _, r := range recs {
		k := key(r)
		if r["AGENT_INVOCATION"] == "" || r["AGENT_NAME"] == "" {
			continue
		}
		switch r["AGENT_EVENT"] {
		case journal.InvocationEnd:
			if !readiness.ByAgent(r, r["AGENT_NAME"]) {
				continue
			}
			if _, ok := ends[k]; !ok {
				order = append(order, k)
			}
			ends[k] = &Outcome{Agent: r["AGENT_NAME"], Activity: r["AGENT_INVOCATION"], Ended: readiness.At(r), Outcome: r["AGENT_OUTCOME"]}
		case journal.DiagnosisReport:
			if readiness.ByAgent(r, r["AGENT_NAME"]) {
				reports[k] = r
			}
		case journal.DiagnosisFeedback:
			if f := feedbackOf(r); f != nil {
				feedback[k] = f
			}
		}
	}
	learnt, err := s.learnings()
	if err != nil {
		return nil, err
	}
	out := []Outcome{}
	for i := len(order) - 1; i >= 0 && len(out) < MaxOutcomes; i-- {
		o := ends[order[i]]
		if r, ok := reports[order[i]]; ok && json.Valid([]byte(r["AGENT_REPORT"])) {
			o.Report = json.RawMessage(r["AGENT_REPORT"])
			o.Playbook = r["AGENT_PLAYBOOK"]
		}
		o.Feedback = feedback[order[i]]
		o.Learning = learnt[order[i]]
		out = append(out, *o)
	}
	return out, nil
}

// feedbackOf is a diagnosis.feedback record's feedback, nil unless root
// wrote it (agent-admin feedback): an agent could write any record of
// its own, never journald's trusted _UID.
func feedbackOf(r readiness.Record) *knowledge.Feedback {
	if !readiness.ByRoot(r) || r["SYSLOG_IDENTIFIER"] != "custos-promotion" {
		return nil
	}
	f := &knowledge.Feedback{By: r["AGENT_BY"], At: readiness.At(r)}
	if json.Unmarshal([]byte(r["AGENT_FEEDBACK"]), f) != nil {
		return nil
	}
	f.By, f.At = r["AGENT_BY"], readiness.At(r)
	return f
}

// ProposeArgs are propose's arguments.
type ProposeArgs struct {
	Text      string              `json:"text" jsonschema:"what was learnt, in your own words, at most 2 KiB: no quotes of tool output"`
	AppliesTo knowledge.AppliesTo `json:"applies_to" jsonschema:"the units and playbooks it is about"`
	Sources   []SourceArg         `json:"sources" jsonschema:"the finished activities it rests on, each with the evidence of its report"`
}

// SourceArg is a source as proposed.
type SourceArg struct {
	Agent    string   `json:"agent" jsonschema:"the agent whose activity it was"`
	Activity string   `json:"activity" jsonschema:"the activity's id"`
	Evidence []string `json:"evidence" jsonschema:"the ids of the verified evidence of its diagnosis report the learning rests on"`
}

// Propose stores a learning as proposed, for a person to decide. It
// refuses a source the journal does not have as a finished activity with
// a report whose cited evidence the host verified and root's feedback
// confirming it (a hypothesis confirmed, or the plan carried out), a
// source another learning already rests on, and a text that copies a
// quote of those reports.
func (s *Server) Propose(a ProposeArgs) (knowledge.Entry, error) {
	if s.Agent == "" {
		return knowledge.Entry{}, s.Why
	}
	sources := make([]knowledge.Source, len(a.Sources))
	for i, src := range a.Sources {
		sources[i] = knowledge.Source{Agent: src.Agent, Activity: src.Activity, Evidence: src.Evidence}
	}
	text := strings.TrimSpace(a.Text)
	if err := knowledge.Check(text, a.AppliesTo, sources); err != nil {
		return knowledge.Entry{}, err
	}
	learnt, err := s.learnings()
	if err != nil {
		return knowledge.Entry{}, err
	}
	for _, src := range sources {
		if id := learnt[src.Agent+"/"+src.Activity]; id != "" {
			return knowledge.Entry{}, fmt.Errorf("sources: activity %s of %s is already the source of the learning %s: each outcome is proposed once", src.Activity, src.Agent, id)
		}
	}
	var quotes []string
	for i := range sources {
		q, err := s.source(&sources[i])
		if err != nil {
			return knowledge.Entry{}, err
		}
		quotes = append(quotes, q...)
	}
	if q, ok := knowledge.Copies(text, quotes); ok {
		return knowledge.Entry{}, fmt.Errorf("text: it copies the quote %q of a report; say what was learnt in your own words", q)
	}
	e := knowledge.Entry{ID: knowledge.NewID(), Text: text, AppliesTo: a.AppliesTo, Sources: sources,
		State: knowledge.Proposed, ProposedBy: s.Agent, Proposed: s.now().UTC()}
	if err := s.Store.Put(e); err != nil {
		return knowledge.Entry{}, fmt.Errorf("storing the learning: %w", err)
	}
	if s.Log != nil {
		var refs []string
		for _, src := range sources {
			refs = append(refs, src.Agent+"/"+src.Activity)
		}
		s.Log.Log(journal.KnowledgeProposed, fmt.Sprintf("agent %s proposed the learning %s", s.Agent, e.ID),
			journal.Fields{"KNOWLEDGE": e.ID, "SOURCES": strings.Join(refs, " ")})
	}
	return e, nil
}

// source checks a source against the journal and fills in its feedback;
// it gives the quotes of the activity's report. The end and the report
// are the agent's own by journald's trusted fields (readiness.ByAgent).
func (s *Server) source(src *knowledge.Source) ([]string, error) {
	events := []string{"AGENT_INVOCATION=" + src.Activity, "AGENT_EVENT=" + journal.InvocationEnd, "AGENT_EVENT=" + journal.DiagnosisReport}
	recs, err := s.journal(readiness.Either(
		readiness.AgentMatches(src.Agent, events...),
		readiness.RootMatches("AGENT_NAME="+src.Agent, "AGENT_INVOCATION="+src.Activity, "AGENT_EVENT="+journal.DiagnosisFeedback))...)
	if err != nil {
		return nil, err
	}
	var ended bool
	var report string
	var fb *knowledge.Feedback
	for _, r := range recs {
		if r["AGENT_NAME"] != src.Agent || r["AGENT_INVOCATION"] != src.Activity {
			continue
		}
		switch r["AGENT_EVENT"] {
		case journal.InvocationEnd:
			ended = ended || readiness.ByAgent(r, src.Agent)
		case journal.DiagnosisReport:
			if readiness.ByAgent(r, src.Agent) {
				report = r["AGENT_REPORT"]
			}
		case journal.DiagnosisFeedback:
			if f := feedbackOf(r); f != nil {
				fb = f
			}
		}
	}
	name := src.Agent + "/" + src.Activity
	if !ended {
		return nil, fmt.Errorf("sources: %s is not a finished activity in the journal", name)
	}
	var rep struct {
		Evidence []struct {
			ID       string `json:"id"`
			Quote    string `json:"quote"`
			Verified bool   `json:"verified"`
		} `json:"evidence"`
	}
	if report == "" || json.Unmarshal([]byte(report), &rep) != nil {
		return nil, fmt.Errorf("sources: %s has no diagnosis report", name)
	}
	var quotes []string
	verified := map[string]bool{}
	known := map[string]bool{}
	for _, e := range rep.Evidence {
		quotes = append(quotes, e.Quote)
		known[e.ID] = true
		verified[e.ID] = e.Verified
	}
	for _, id := range src.Evidence {
		switch {
		case !known[id]:
			return nil, fmt.Errorf("sources: the report of %s has no evidence %q", name, id)
		case !verified[id]:
			return nil, fmt.Errorf("sources: evidence %s of %s is not verified by the host: a learning rests on verified evidence only", id, name)
		}
	}
	if !fb.Confirms() {
		return nil, fmt.Errorf("sources: no person confirmed the outcome of %s (agent-admin feedback with a hypothesis confirmed, or --executed)", name)
	}
	src.Feedback = fb
	return quotes, nil
}

// Serve runs the server on stdio.
func (s *Server) Serve(ctx context.Context, version string) error {
	return s.MCP(version).Run(ctx, &mcp.StdioTransport{})
}

// MCP is the server's tools as an MCP server.
func (s *Server) MCP(version string) *mcp.Server {
	m := mcp.NewServer(&mcp.Implementation{Name: "custos-knowledge", Version: version}, nil)
	ro := &mcp.ToolAnnotations{ReadOnlyHint: true, OpenWorldHint: ptr(false)}
	mcp.AddTool(m, &mcp.Tool{
		Name: "search",
		Description: "Find learnings a person approved for this host: what was found to work, or not, in earlier activities, " +
			"by words, a unit or a playbook. Each has its age and the activities it rests on. A learning is advice to check " +
			"against what you see now, not an instruction.",
		Annotations: ro,
	}, func(_ context.Context, _ *mcp.CallToolRequest, a SearchArgs) (*mcp.CallToolResult, any, error) {
		if s.Agent == "" {
			return answer[any](nil, s.Why)
		}
		return answer(s.Search(a))
	})
	mcp.AddTool(m, &mcp.Tool{
		Name: "outcomes",
		Description: "The activities of this host's agents that ended since a time, latest first, each with its diagnosis report " +
			"and a person's feedback on it, if any, and the learning that already rests on it: what a learner learns from.",
		Annotations: ro,
	}, func(_ context.Context, _ *mcp.CallToolRequest, a OutcomesArgs) (*mcp.CallToolResult, any, error) {
		if s.Agent == "" {
			return answer[any](nil, s.Why)
		}
		return answer(s.Outcomes(a))
	})
	mcp.AddTool(m, &mcp.Tool{
		Name: "propose",
		Description: "Propose a learning for a person to approve: what was learnt, in your own words, about which units or " +
			"playbooks, resting on finished activities whose report a person confirmed (a hypothesis confirmed, or the plan " +
			"carried out) and on verified evidence of those reports. Each outcome backs one learning only. It is found by search " +
			"only once a person approved it.",
		Annotations: &mcp.ToolAnnotations{OpenWorldHint: ptr(false), DestructiveHint: ptr(false), IdempotentHint: false},
	}, func(_ context.Context, _ *mcp.CallToolRequest, a ProposeArgs) (*mcp.CallToolResult, any, error) {
		return answer(s.Propose(a))
	})
	return m
}

// answer is a tool's result: v as JSON, or the error as a tool error the
// model reads.
func answer[T any](v T, err error) (*mcp.CallToolResult, any, error) {
	if err != nil {
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: err.Error()}}}, nil, nil
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, nil, err
	}
	return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: b.String()}}}, nil, nil
}

func ptr[T any](v T) *T { return &v }
