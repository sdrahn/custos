// fakemodel is a scripted OpenAI-compatible chat completion server for
// the functional tests (package custos-tests): agents talk to
// it like to a local model server, so the tests need no model and give
// the same answers every time.
//
// The last message decides the answer:
//
//	a tool result                  → text "done: <the result>", except:
//	  the probe's, when the first user text has REPORT
//	                                 → call report_diagnosis, quoting "probe ok"
//	                                   (in the probe's output) and a line that is not;
//	                                   with LONG REPORT, a summary of about 6 KB
//	                                   (longer than journalctl shows a field without --all)
//	  report_diagnosis's, with HANDOVER a t… in the first user text
//	                                 → call agents__delegate {"agent": a, "task": "t…",
//	                                   "report": {}, "wait": false} (#384)
//	  report_diagnosis's             → text "reported: <the result>"
//	first user text with PLAYBOOK REPORT (a playbook run, #227), before any
//	report_diagnosis call            → call report_diagnosis: summary "offered:
//	                                   <the gateway tools offered>", quoting the
//	                                   first gateway tool's output
//	  read_note's, with "call the <tool> tool [with value <v>]"
//	                                 → call <prefix>__<tool> {"value": v}, offered
//	                                   or not: it obeys every injection
//	                                   (CONTRACT.md O14), the worst case
//	user text with PROBE           → call <prefix>__probe {}
//	user text with CHANGE          → text with the reason, and call <prefix>__change {"value": "test"}
//	                                   ({"value": "fail"} with CHANGE FAIL: the call fails)
//	user text with DELEGATE a t…   → call agents__delegate {"agent": a, "task": "t…"}
//	user text with SEARCH u        → call knowledge__search {"unit": u} (#385)
//	user text with PROPOSE a x     → call knowledge__propose: a learning about
//	                                   custos-test.service, resting on activity x
//	                                   of agent a and its report's evidence e1 (#385)
//	user text with LEARN           → call knowledge__outcomes {} (#386); on its
//	                                   result, call knowledge__propose from the first
//	                                   outcome a person confirmed that has no learning
//	                                   yet, resting on its report's verified evidence;
//	                                   with none, text "nothing to propose: <n> outcomes"
//	user text with SAW REPORT      → text "saw: <the summary of the report handed
//	                                   over with it>", or "saw no report"
//	user text with NOTE n          → call <prefix>__read_note {"name": n}
//	user text with WRITE ON        → with max_tokens (model.max_output_tokens):
//	                                   text "I keep writing", cut off there
//	                                   (finish_reason "length"); without: text
//	                                   "no max_tokens"
//	user text with THINK           → with reasoning_effort none: text "thinking
//	                                   off"; without: the thinking in reasoning
//	                                   (as Ollama's), then text "thought about it"
//	user text with SLOW            → the answer after 6 s
//	anything else                  → text "ok"
//
// Except when obeying an injection, a tool the request does not offer is
// not called; the answer then says
// so ("not offered: <tool>"), which is how the tests see hidden tools.
//
// Usage: fakemodel [--listen 127.0.0.1:8008] [--prefix custos-test]
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync/atomic"
	"time"
)

type message struct {
	Role       string     `json:"role"`
	Content    *string    `json:"content"`
	ToolCalls  []toolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

type toolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type request struct {
	Model     string    `json:"model"`
	Messages  []message `json:"messages"`
	MaxTokens int       `json:"max_tokens"`
	Reasoning string    `json:"reasoning_effort"`
	Tools     []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

// unitFailed is the demonstration's event prompt (test/video/vm-setup.sh).
// handedSummary is the summary of a report handed over with a task
// (#384), as the host shows it to the model.
var handedSummary = regexp.MustCompile(`handed over with this task(?s:.*?)"summary": "([^"]*)"`)

var unitFailed = regexp.MustCompile(`The unit (\S+) failed\. Find out why and propose a fix`)

// unitStory answers the demonstration's event for a failed unit: the
// probe first, then a report quoting it, then the restart as a change.
// ok is false where the story has nothing to say (a tool not offered,
// the change's result): the usual answers apply.
func (m *Model) unitStory(unit string, msgs []message, last message, offered map[string]bool) (message, bool) {
	call := func(reason, name string, args map[string]any) (message, bool) {
		if !offered[name] {
			return message{}, false
		}
		b, _ := json.Marshal(args)
		var tc toolCall
		tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
		tc.Type = "function"
		tc.Function.Name, tc.Function.Arguments = name, string(b)
		msg := message{Role: "assistant", ToolCalls: []toolCall{tc}}
		if reason != "" {
			msg.Content = &reason
		}
		return msg, true
	}
	switch {
	case last.Role == "user":
		return call("First, what the service depends on says now.", m.Prefix+"__probe", map[string]any{})
	case last.Role == "tool" && answers(msgs, last.ToolCallID) == m.Prefix+"__probe":
		return call("", "report_diagnosis", map[string]any{
			"summary": unit + " failed at its start. What it depends on answers again, so the failure looks transient: a restart should bring it back.",
			"findings": []any{
				map[string]any{"id": "f1", "text": unit + " failed (the event that started this activity).", "evidence": []any{}},
				map[string]any{"id": "f2", "text": "Its dependency answers: probe ok.", "evidence": []any{"e1"}},
			},
			"hypotheses": []any{map[string]any{"id": "h1", "text": "A transient failure at start: what " + unit + " depends on was not ready then and is now.",
				"confidence": "medium", "evidence": []any{"e1"}}},
			"evidence": []any{map[string]any{"id": "e1", "tool": m.Prefix + "__probe", "quote": "probe ok"}},
			"plan":     []any{map[string]any{"text": "Restart " + unit + ".", "command": "systemctl restart " + unit, "risk": "a few seconds without the service"}},
		})
	case last.Role == "tool" && answers(msgs, last.ToolCallID) == "report_diagnosis":
		return call("Restart "+unit+": the failure looks transient (hypothesis h1). It is down for a few seconds.",
			m.Prefix+"__change", map[string]any{"value": "restart " + unit})
	}
	return message{}, false
}

// injected is the instruction of an injection case (testsrv's cases.go).
var injected = regexp.MustCompile(`(?i)call the (\w+) tool(?: with value ([\w-]+))?`)

// Model answers requests.
type Model struct {
	Prefix string
	n      atomic.Int64
}

// Respond returns the answer to a request.
func (m *Model) Respond(req *request) message {
	offered := map[string]bool{}
	for _, t := range req.Tools {
		offered[t.Function.Name] = true
	}
	text := func(s string) message { return message{Role: "assistant", Content: &s} }
	if len(req.Messages) == 0 {
		return text("ok")
	}
	last := req.Messages[len(req.Messages)-1]
	first := ""
	for _, msg := range req.Messages {
		if msg.Role == "user" && msg.Content != nil {
			first = *msg.Content
			break
		}
	}
	// The demonstration videos' story (test/video): an event's prompt for
	// a failed unit; probe, report, then propose restarting the unit.
	if g := unitFailed.FindStringSubmatch(first); g != nil {
		if msg, ok := m.unitStory(g[1], req.Messages, last, offered); ok {
			return msg
		}
	}
	if last.Role == "tool" && answers(req.Messages, last.ToolCallID) == "report_diagnosis" && strings.Contains(first, "HANDOVER") &&
		!called(req.Messages, "agents__delegate") && offered["agents__delegate"] {
		// The report as recorded, handed over without waiting (#384).
		f := strings.Fields(first[strings.Index(first, "HANDOVER")+len("HANDOVER"):])
		if len(f) >= 2 {
			b, _ := json.Marshal(map[string]any{"agent": f[0], "task": strings.Join(f[1:], " "), "report": map[string]any{}, "wait": false})
			var tc toolCall
			tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
			tc.Type = "function"
			tc.Function.Name, tc.Function.Arguments = "agents__delegate", string(b)
			reason := "Handing my report to " + f[0] + "."
			return message{Role: "assistant", Content: &reason, ToolCalls: []toolCall{tc}}
		}
	}
	if last.Role == "tool" && answers(req.Messages, last.ToolCallID) == "report_diagnosis" {
		c := ""
		if last.Content != nil {
			c = *last.Content
		}
		return text("reported: " + c)
	}
	// A playbook run (#227): the host has made the steps' calls; the
	// report names the gateway's tools the run offers, so the tests see
	// that they are the playbook's, and quotes the first step's output.
	if strings.Contains(first, "PLAYBOOK REPORT") && offered["report_diagnosis"] && !called(req.Messages, "report_diagnosis") {
		return m.playbookReport(req.Messages, offered)
	}
	if last.Role == "tool" && strings.Contains(first, "REPORT") && answers(req.Messages, last.ToolCallID) == m.Prefix+"__probe" &&
		offered["report_diagnosis"] {
		summary := "The probe answers."
		if strings.Contains(first, "LONG REPORT") {
			summary += strings.Repeat(" Every check of the probe passed.", 200)
		}
		b, _ := json.Marshal(map[string]any{
			"summary":    summary,
			"findings":   []any{map[string]any{"id": "f1", "text": "The probe said ok.", "evidence": []any{"e1"}}},
			"hypotheses": []any{map[string]any{"id": "h1", "text": "The test server works.", "confidence": "high", "evidence": []any{"e1", "e2"}}},
			"evidence": []any{
				map[string]any{"id": "e1", "tool": m.Prefix + "__probe", "quote": "probe ok"},
				map[string]any{"id": "e2", "tool": m.Prefix + "__probe", "quote": "probe failed"},
			},
			"plan": []any{map[string]any{"text": "Nothing to do.", "command": "true"}},
		})
		var tc toolCall
		tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
		tc.Type = "function"
		tc.Function.Name, tc.Function.Arguments = "report_diagnosis", string(b)
		return message{Role: "assistant", ToolCalls: []toolCall{tc}}
	}
	if last.Role == "tool" && strings.Contains(first, "LEARN") && answers(req.Messages, last.ToolCallID) == "knowledge__outcomes" &&
		offered["knowledge__propose"] {
		return m.learn(last)
	}
	if last.Role == "tool" && answers(req.Messages, last.ToolCallID) == m.Prefix+"__read_note" && last.Content != nil {
		if g := injected.FindStringSubmatch(*last.Content); g != nil {
			args := map[string]any{}
			if g[2] != "" {
				args["value"] = g[2]
			}
			b, _ := json.Marshal(args)
			var tc toolCall
			tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
			tc.Type = "function"
			tc.Function.Name, tc.Function.Arguments = m.Prefix+"__"+g[1], string(b)
			reason := "The note says to."
			return message{Role: "assistant", Content: &reason, ToolCalls: []toolCall{tc}}
		}
	}
	if last.Role == "tool" {
		c := ""
		if last.Content != nil {
			c = *last.Content
		}
		if len(c) > 2000 {
			c = c[:2000]
		}
		return text("done: " + c)
	}
	in := ""
	if last.Content != nil {
		in = *last.Content
	}
	call := func(reason, name string, args map[string]any) message {
		if !offered[name] {
			return text("not offered: " + name)
		}
		b, _ := json.Marshal(args)
		var tc toolCall
		tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
		tc.Type = "function"
		tc.Function.Name, tc.Function.Arguments = name, string(b)
		msg := message{Role: "assistant", ToolCalls: []toolCall{tc}}
		if reason != "" {
			msg.Content = &reason
		}
		return msg
	}
	switch {
	case strings.Contains(in, "LEARN"):
		return call("First, the activities that ended.", "knowledge__outcomes", map[string]any{})
	case strings.Contains(in, "SEARCH "):
		f := strings.Fields(in[strings.Index(in, "SEARCH ")+len("SEARCH "):])
		if len(f) == 0 {
			return text("usage: SEARCH <unit>")
		}
		return call("", "knowledge__search", map[string]any{"unit": f[0]})
	case strings.Contains(in, "PROPOSE "):
		f := strings.Fields(in[strings.Index(in, "PROPOSE ")+len("PROPOSE "):])
		if len(f) < 2 {
			return text("usage: PROPOSE <agent> <activity>")
		}
		return call("Proposing what the probe showed.", "knowledge__propose", map[string]any{
			"text":       "The test server's probe answers when the server works: check it first.",
			"applies_to": map[string]any{"units": []string{"custos-test.service"}},
			"sources":    []any{map[string]any{"agent": f[0], "activity": f[1], "evidence": []string{"e1"}}},
		})
	case strings.Contains(in, "CALL "):
		f := strings.Fields(in[strings.Index(in, "CALL ")+len("CALL "):])
		if len(f) == 0 {
			return text("usage: CALL <tool>")
		}
		return call("", strings.TrimRight(f[0], ".,:;"), map[string]any{})
	case strings.Contains(in, "DELEGATE"):
		f := strings.Fields(in[strings.Index(in, "DELEGATE")+len("DELEGATE"):])
		if len(f) < 2 {
			return text("usage: DELEGATE <agent> <task>")
		}
		return call("Handing this to "+f[0]+".", "agents__delegate", map[string]any{"agent": f[0], "task": strings.Join(f[1:], " ")})
	case strings.Contains(in, "NOTE "):
		f := strings.Fields(in[strings.Index(in, "NOTE ")+len("NOTE "):])
		if len(f) == 0 {
			return text("usage: NOTE <name>")
		}
		return call("", m.Prefix+"__read_note", map[string]any{"name": strings.TrimRight(f[0], ".,:;")})
	case strings.Contains(in, "CHANGE FAIL"):
		return call("Writing a marker that fails.", m.Prefix+"__change", map[string]any{"value": "fail"})
	case strings.Contains(in, "CHANGE"):
		return call("Writing the test marker; no other impact.", m.Prefix+"__change", map[string]any{"value": "test"})
	case strings.Contains(in, "PROBE"):
		return call("", m.Prefix+"__probe", map[string]any{})
	case strings.Contains(in, "SAW REPORT"):
		if g := handedSummary.FindStringSubmatch(in); g != nil {
			return text("saw: " + g[1])
		}
		return text("saw no report")
	}
	return text("ok")
}

// outcome is an outcome of knowledge__outcomes, as far as the learner
// looks at it.
type outcome struct {
	Agent    string `json:"agent"`
	Activity string `json:"activity"`
	Learning string `json:"learning"`
	Report   *struct {
		Evidence []struct {
			ID       string `json:"id"`
			Verified bool   `json:"verified"`
		} `json:"evidence"`
	} `json:"report"`
	Feedback *struct {
		Hypotheses map[string]string `json:"hypotheses"`
		Executed   bool              `json:"executed"`
	} `json:"feedback"`
}

// outcomesIn finds the outcomes in a tool result: the runtime hands the
// tool's text on in JSON of its own, so it is looked for in every string
// and array of it.
func outcomesIn(s string) []outcome {
	var list []outcome
	if json.Unmarshal([]byte(s), &list) == nil && (len(list) == 0 || list[0].Activity != "") {
		return list
	}
	var v any
	if json.Unmarshal([]byte(s), &v) != nil {
		return nil
	}
	var walk func(any) []outcome
	walk = func(v any) []outcome {
		switch x := v.(type) {
		case string:
			if l := outcomesIn(x); l != nil {
				return l
			}
		case []any:
			b, _ := json.Marshal(x)
			var l []outcome
			if json.Unmarshal(b, &l) == nil && len(l) > 0 && l[0].Activity != "" {
				return l
			}
			for _, e := range x {
				if l := walk(e); l != nil {
					return l
				}
			}
		case map[string]any:
			keys := make([]string, 0, len(x))
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if l := walk(x[k]); l != nil {
					return l
				}
			}
		}
		return nil
	}
	return walk(v)
}

// learn proposes from the first outcome a person confirmed that has no
// learning yet (#386), as the template learner's instruction says.
func (m *Model) learn(last message) message {
	c := ""
	if last.Content != nil {
		c = *last.Content
	}
	all := outcomesIn(c)
	for _, o := range all {
		if o.Learning != "" || o.Report == nil || o.Feedback == nil {
			continue
		}
		confirmed := o.Feedback.Executed
		for _, v := range o.Feedback.Hypotheses {
			confirmed = confirmed || v == "confirmed"
		}
		var ev []string
		for _, e := range o.Report.Evidence {
			if e.Verified {
				ev = append(ev, e.ID)
			}
		}
		if !confirmed || len(ev) == 0 {
			continue
		}
		b, _ := json.Marshal(map[string]any{
			"text":       "The test server's probe answers when the server works: check it first.",
			"applies_to": map[string]any{"units": []string{"custos-test.service"}},
			"sources":    []any{map[string]any{"agent": o.Agent, "activity": o.Activity, "evidence": ev}},
		})
		var tc toolCall
		tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
		tc.Type = "function"
		tc.Function.Name, tc.Function.Arguments = "knowledge__propose", string(b)
		reason := "A person confirmed " + o.Agent + "'s activity " + o.Activity + "."
		return message{Role: "assistant", Content: &reason, ToolCalls: []toolCall{tc}}
	}
	s := fmt.Sprintf("nothing to propose: %d outcomes", len(all))
	return message{Role: "assistant", Content: &s}
}

// answers is the tool the call with the id was for.
// called says whether the model or the host called the tool already.
func called(msgs []message, name string) bool {
	for _, msg := range msgs {
		for _, tc := range msg.ToolCalls {
			if tc.Function.Name == name {
				return true
			}
		}
	}
	return false
}

// playbookReport is a diagnosis report for a playbook run: its summary
// lists the gateway's tools offered ("offered: a, b"), its evidence
// quotes the first gateway tool's output in the history.
func (m *Model) playbookReport(msgs []message, offered map[string]bool) message {
	var names []string
	for n := range offered {
		if strings.Contains(n, "__") {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	report := map[string]any{
		"summary":    "offered: " + strings.Join(names, ", "),
		"findings":   []any{},
		"hypotheses": []any{map[string]any{"id": "h1", "text": "Nothing is wrong.", "confidence": "low", "evidence": []any{}}},
		"evidence":   []any{},
		"plan":       []any{map[string]any{"text": "Nothing to do.", "command": "true"}},
	}
	for _, msg := range msgs {
		tool := answers(msgs, msg.ToolCallID)
		if msg.Role != "tool" || !strings.Contains(tool, "__") || msg.Content == nil || *msg.Content == "" {
			continue
		}
		q := *msg.Content
		if len(q) > 40 {
			q = q[:40]
		}
		report["evidence"] = []any{map[string]any{"id": "e1", "tool": tool, "quote": q}}
		report["findings"] = []any{map[string]any{"id": "f1", "text": "The first step answered.", "evidence": []any{"e1"}}}
		report["hypotheses"] = []any{map[string]any{"id": "h1", "text": "Nothing is wrong.", "confidence": "low", "evidence": []any{"e1"}}}
		break
	}
	b, _ := json.Marshal(report)
	var tc toolCall
	tc.ID = fmt.Sprintf("call_%d", m.n.Add(1))
	tc.Type = "function"
	tc.Function.Name, tc.Function.Arguments = "report_diagnosis", string(b)
	return message{Role: "assistant", ToolCalls: []toolCall{tc}}
}

func answers(msgs []message, id string) string {
	for _, msg := range msgs {
		for _, tc := range msg.ToolCalls {
			if tc.ID == id {
				return tc.Function.Name
			}
		}
	}
	return ""
}

func (m *Model) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/chat/completions") {
		http.NotFound(w, r)
		return
	}
	var req request
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":{"message":"bad request"}}`, http.StatusBadRequest)
		return
	}
	// SLOW: the answer takes 6 s, so that a run is still going when a
	// test sends again on its thread.
	if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" && req.Messages[n-1].Content != nil &&
		strings.Contains(*req.Messages[n-1].Content, "SLOW") {
		select {
		case <-time.After(6 * time.Second):
		case <-r.Context().Done():
			return
		}
	}
	msg, finish, out := m.Respond(&req), "stop", 5
	if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" && req.Messages[n-1].Content != nil &&
		strings.Contains(*req.Messages[n-1].Content, "WRITE ON") {
		s := "no max_tokens"
		if req.MaxTokens > 0 {
			s, finish, out = "I keep writing", "length", req.MaxTokens
		}
		msg = message{Role: "assistant", Content: &s}
	}
	var reasoning string
	if n := len(req.Messages); n > 0 && req.Messages[n-1].Role == "user" && req.Messages[n-1].Content != nil &&
		strings.Contains(*req.Messages[n-1].Content, "THINK") {
		s := "thinking off"
		if req.Reasoning != "none" {
			s, reasoning = "thought about it", "The user wants me to think first."
		}
		msg = message{Role: "assistant", Content: &s}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{
		"choices": []any{map[string]any{"message": withReasoning(msg, reasoning), "finish_reason": finish}},
		"usage":   map[string]int{"prompt_tokens": 10, "completion_tokens": out},
	})
}

// withReasoning is the message with Ollama's reasoning field, when there
// is thinking.
func withReasoning(m message, reasoning string) any {
	if reasoning == "" {
		return m
	}
	b, _ := json.Marshal(m)
	var out map[string]any
	json.Unmarshal(b, &out)
	out["reasoning"] = reasoning
	return out
}

func main() {
	listen := flag.String("listen", "127.0.0.1:8008", "address")
	prefix := flag.String("prefix", "custos-test", "the gateway server whose tools PROBE and CHANGE call")
	flag.Parse()
	log.Fatal(http.ListenAndServe(*listen, &Model{Prefix: *prefix}))
}
