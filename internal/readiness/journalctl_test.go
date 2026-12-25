package readiness

import (
	"strings"
	"testing"
	"time"
)

// A read of the journal has an end: more than the bound, or longer than
// the timeout, is an error and no records, never a reader that takes all
// there is (security review before 1.0, R3).
func TestBoundedRead(t *testing.T) {
	start := time.Now()
	if b, err := runBounded(10*time.Second, 1<<20, "sh", "-c", "echo one; echo two"); err != nil || string(b) != "one\ntwo\n" {
		t.Errorf("a read within bounds: %q, %v", b, err)
	}
	// A writer without end: stopped at the bound.
	b, err := runBounded(30*time.Second, 1<<20, "sh", "-c", "while :; do echo '{\"AGENT_NAME\":\"x\"}'; done")
	if err == nil || b != nil || !strings.Contains(err.Error(), "more than 1 MiB of records: not read") {
		t.Errorf("past the bound: %d bytes, %v", len(b), err)
	}
	// One that writes nothing and does not end: stopped at the timeout.
	b, err = runBounded(300*time.Millisecond, 1<<20, "sh", "-c", "exec sleep 60")
	if err == nil || b != nil || !strings.Contains(err.Error(), "no end after 300ms: stopped") {
		t.Errorf("past the timeout: %q, %v", b, err)
	}
	// What the command says of its failure is the error.
	if _, err := runBounded(10*time.Second, 1<<20, "sh", "-c", "echo 'no journal files' >&2; exit 1"); err == nil || !strings.Contains(err.Error(), "no journal files") {
		t.Errorf("a failed read: %v", err)
	}
	if d := time.Since(start); d > 20*time.Second {
		t.Errorf("the reads took %s", d)
	}
}

func TestMatches(t *testing.T) {
	got := strings.Join(Either(AgentMatches("web", "AGENT_EVENT=invocation.end"), RootMatches("AGENT_NAME=web")), " ")
	want := "_SYSTEMD_UNIT=agent@web.service AGENT_NAME=web AGENT_EVENT=invocation.end + " +
		"_SYSTEMD_UNIT=agent-openshell@web.service _UID=0 AGENT_NAME=web AGENT_EVENT=invocation.end + _UID=0 AGENT_NAME=web"
	if got != want {
		t.Errorf("%s", got)
	}
	// What the matches ask for is what ByAgent and ByRoot take.
	if !ByAgent(Record{"_SYSTEMD_UNIT": "agent@web.service", "AGENT_NAME": "web", "SYSLOG_IDENTIFIER": "agent-web"}, "web") ||
		!ByAgent(Record{"_SYSTEMD_UNIT": "agent-openshell@web.service", "_UID": "0", "AGENT_NAME": "web", "SYSLOG_IDENTIFIER": "agent-web"}, "web") ||
		!ByRoot(Record{"_UID": "0", "AGENT_NAME": "web"}) {
		t.Error("the matches and the readers differ")
	}
}
