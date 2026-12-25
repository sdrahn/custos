package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sdrahn/custos/internal/journal"
)

// The log command learns where the last stream ended, and the relay's
// stop does not signal it (systemd ends it with the unit, #221): a
// cancelled context leaves it running.
func TestLogCommand(t *testing.T) {
	out := filepath.Join(t.TempDir(), "out")
	ctx, cancel := context.WithCancel(context.Background())
	since := time.Date(2026, 11, 18, 12, 0, 0, 5, time.FixedZone("x", 3600))
	cmd := logCommand(ctx, `echo "$AGENT_LOGS_SINCE" >`+out+`; sleep 2; echo done >>`+out, since)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	cancel()
	cmd.Wait()
	b, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Fields(string(b)); len(got) != 2 || got[0] != "2026-11-18T11:00:00.000000005Z" || got[1] != "done" {
		t.Errorf("the command wrote %q: want the time in UTC, then done (not stopped by the relay)", b)
	}
}

// in runs f and fails the test if it has not returned in time.
func in(t *testing.T, d time.Duration, what string, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { f(); close(done) }()
	select {
	case <-done:
	case <-time.After(d):
		t.Fatalf("%s: no end after %s", what, d)
	}
}

// notes is the unit's journal in a test: what the relay and the log
// command (from its own goroutine) write there.
type notes struct {
	mu sync.Mutex
	b  strings.Builder
}

func (n *notes) Write(p []byte) (int, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.b.Write(p)
}

func (n *notes) String() string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.b.String()
}

const (
	rec1 = `{"contract":"1","name":"pp","event":"invocation.start","message":"one","invocation":"e-1"}`
	rec2 = `{"contract":"1","name":"pp","event":"invocation.end","message":"two","invocation":"e-1"}`
)

// A line of the sandbox's output longer than a record can be does not
// end the agent's records: the command's run goes on to its end, with
// the records after the line, where it used to block on a full pipe for
// good with the relay waiting for it (security review before 1.0, I3).
func TestALongLineDoesNotStopTheRecords(t *testing.T) {
	m := &journal.Memory{}
	var note notes
	command := `echo '` + rec1 + `'; head -c 2097152 /dev/zero | tr '\0' x; echo; echo '` + rec2 + `'`
	in(t, 30*time.Second, "the log command's run", func() {
		stream(context.Background(), "pp", command, time.Now(), m, &note)
	})
	if len(m.Records) != 2 || m.Records[0].Event != "invocation.start" || m.Records[1].Event != "invocation.end" {
		t.Errorf("records %+v", m.Records)
	}
	if !strings.Contains(note.String(), "a line of 2097153 bytes in its output is no record") {
		t.Errorf("the unit's journal: %q", note.String())
	}
}

// failing is a command's output that fails to be read after its first
// line, while the command would still write.
type failing struct {
	r      io.Reader
	closed bool
}

func (f *failing) Read(p []byte) (int, error) {
	if f.r == nil {
		return 0, errors.New("input/output error")
	}
	n, _ := f.r.Read(p)
	f.r = nil
	return n, nil
}
func (f *failing) Close() error { f.closed = true; return nil }

// When reading the command's output fails, the output is closed, so the
// command ends at its next write and is started again, and the unit's
// journal says so.
func TestAFailedReadEndsTheRun(t *testing.T) {
	m := &journal.Memory{}
	var note notes
	out := &failing{r: strings.NewReader(rec1 + "\n")}
	in(t, 10*time.Second, "reading the output", func() { pump(out, "pp", m, &note) })
	if !out.closed || len(m.Records) != 1 {
		t.Errorf("closed %v, records %+v", out.closed, m.Records)
	}
	if !strings.Contains(note.String(), "reading its output stopped after 1 records: input/output error; starting again") {
		t.Errorf("the unit's journal: %q", note.String())
	}
	// With a command: its output closed by the relay, a command that
	// writes on ends, and the run with it.
	in(t, 30*time.Second, "a run whose output was closed", func() {
		cmd := logCommand(context.Background(), `while echo line; do :; done 2>/dev/null`, time.Now())
		o, err := cmd.StdoutPipe()
		if err != nil || cmd.Start() != nil {
			t.Error("the command did not start")
			return
		}
		pump(&failing{r: strings.NewReader("")}, "pp", m, &note) // the read fails at once
		o.Close()
		cmd.Wait()
	})
}
