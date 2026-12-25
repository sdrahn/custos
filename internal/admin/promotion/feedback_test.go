package promotion

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/sdrahn/custos/internal/admin/admintest"
	"github.com/sdrahn/custos/internal/journal"
)

// Feedback on a report is recorded outside the agent with the person,
// and only for a report that exists and its hypotheses.
func TestFeedback(t *testing.T) {
	a, _ := admintest.New(t)
	mem := &journal.Memory{}
	a.Journal = func(string) journal.Logger { return mem }
	report := `{"kind":"diagnosis","hypotheses":[{"id":"h1"},{"id":"h2"}]}`
	a.JournalJSON = func(args ...string) ([]byte, error) {
		// Asked for by the agent's unit, or its OpenShell relay's: not by
		// the name alone, which anyone can write (R3).
		if strings.Join(args, " ") == "_SYSTEMD_UNIT=agent@hc.service AGENT_NAME=hc AGENT_EVENT=diagnosis.report AGENT_INVOCATION=e-1 + "+
			"_SYSTEMD_UNIT=agent-openshell@hc.service _UID=0 AGENT_NAME=hc AGENT_EVENT=diagnosis.report AGENT_INVOCATION=e-1" {
			b, _ := json.Marshal(map[string]string{"AGENT_REPORT": report, "AGENT_NAME": "hc", "SYSLOG_IDENTIFIER": "agent-hc",
				"_UID": "981", "_SYSTEMD_UNIT": "agent@hc.service"})
			return b, nil
		}
		return nil, nil
	}
	f := Feedback{Hypotheses: map[string]string{"h1": "confirmed", "h2": "rejected"}, Plan: "useful", Executed: true, Comment: "right"}
	if err := RecordFeedback(a, "hc", "e-1", "alice", f); err != nil {
		t.Fatal(err)
	}
	rec := mem.Events(journal.DiagnosisFeedback)
	if len(rec) != 1 || rec[0].Fields["BY"] != "alice" || rec[0].Fields["INVOCATION"] != "e-1" {
		t.Fatalf("records %+v", rec)
	}
	var got Feedback
	json.Unmarshal([]byte(rec[0].Fields["FEEDBACK"]), &got)
	if got.Hypotheses["h1"] != "confirmed" || got.Plan != "useful" || !got.Executed || got.Comment != "right" {
		t.Errorf("feedback %+v", got)
	}
	for _, c := range []struct {
		name, act string
		f         Feedback
		want      string
	}{
		{"hc", "e-2", f, "no diagnosis report"},
		{"hc", "e-1", Feedback{Hypotheses: map[string]string{"h9": "confirmed"}}, `no hypothesis "h9"`},
		{"hc", "e-1", Feedback{Hypotheses: map[string]string{"h1": "true"}}, "want confirmed"},
		{"hc", "e-1", Feedback{Plan: "great"}, "want useful"},
		{"hc", "e-1", Feedback{}, "no feedback"},
		{"hc", "e-1 OR x", f, "not an activity id"},
		{"../x", "e-1", f, ""},
	} {
		if err := RecordFeedback(a, c.name, c.act, "alice", c.f); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s %s %+v: %v", c.name, c.act, c.f, err)
		}
	}
	if len(mem.Events(journal.DiagnosisFeedback)) != 1 {
		t.Error("a refused feedback was recorded")
	}
}

// The report feedback is on is the agent's own, by journald's trusted
// fields: a later one any local user wrote in its name (its identifier
// and AGENT_NAME), or root outside the agent's unit, is none (security
// review before 1.0, K1).
func TestFeedbackOnTheAgentsOwnReport(t *testing.T) {
	a, _ := admintest.New(t)
	mem := &journal.Memory{}
	a.Journal = func(string) journal.Logger { return mem }
	line := func(report string, trusted map[string]string) string {
		m := map[string]string{"AGENT_REPORT": report, "AGENT_NAME": "hc", "SYSLOG_IDENTIFIER": "agent-hc"}
		for k, v := range trusted {
			m[k] = v
		}
		b, _ := json.Marshal(m)
		return string(b)
	}
	forged := `{"kind":"diagnosis","hypotheses":[{"id":"h9"}]}`
	a.JournalJSON = func(args ...string) ([]byte, error) {
		switch {
		case slices.Contains(args, "AGENT_INVOCATION=e-1"):
			return []byte(strings.Join([]string{
				line(`{"kind":"diagnosis","hypotheses":[{"id":"h1"}]}`, map[string]string{"_UID": "981", "_SYSTEMD_UNIT": "agent@hc.service"}),
				line(forged, map[string]string{"_UID": "1000", "_SYSTEMD_UNIT": "session-3.scope"}),
				line(forged, map[string]string{"_UID": "0", "_SYSTEMD_UNIT": "sshd.service"}),
				line(forged, nil),
			}, "\n")), nil
		case slices.Contains(args, "AGENT_INVOCATION=e-2"):
			return []byte(line(forged, map[string]string{"_UID": "1000", "_SYSTEMD_UNIT": "session-3.scope"})), nil
		}
		return nil, nil
	}
	if err := RecordFeedback(a, "hc", "e-1", "alice", Feedback{Hypotheses: map[string]string{"h9": "confirmed"}}); err == nil || !strings.Contains(err.Error(), `no hypothesis "h9"`) {
		t.Errorf("feedback on a forged report's hypothesis: %v", err)
	}
	if err := RecordFeedback(a, "hc", "e-2", "alice", Feedback{Hypotheses: map[string]string{"h9": "confirmed"}}); err == nil || !strings.Contains(err.Error(), "no diagnosis report") {
		t.Errorf("feedback on a forged report alone: %v", err)
	}
	if err := RecordFeedback(a, "hc", "e-1", "alice", Feedback{Hypotheses: map[string]string{"h1": "confirmed"}}); err != nil {
		t.Errorf("feedback on the agent's own report: %v", err)
	}
	if len(mem.Events(journal.DiagnosisFeedback)) != 1 {
		t.Error("feedback on a forged report was recorded")
	}
}
