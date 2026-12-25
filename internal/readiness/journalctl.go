package readiness

// Reading the journal with journalctl, within bounds, and by the fields
// journald itself sets.

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"
)

// A read of the journal is bounded: any local user can write records to
// it, and a reader that takes whatever is there, for however long, is
// stopped by whoever writes enough (security review before 1.0, R3).
const (
	// JournalTimeout is how long one journalctl may run.
	JournalTimeout = 2 * time.Minute
	// JournalMax is the most one journalctl's output may be, in bytes.
	JournalMax = 256 << 20
)

// Journalctl runs journalctl with args and returns its output. It is an
// error, and no part of the output is returned, when journalctl runs
// longer than JournalTimeout or writes more than JournalMax.
func Journalctl(args ...string) ([]byte, error) {
	return runBounded(JournalTimeout, JournalMax, "journalctl", args...)
}

func runBounded(timeout time.Duration, max int64, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = 5 * time.Second
	var stderr bytes.Buffer
	cmd.Stderr = &limited{w: &stderr, n: 4096}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	b, rerr := io.ReadAll(io.LimitReader(out, max+1))
	if int64(len(b)) > max {
		// Stop it: nobody reads the rest.
		cancel()
		cmd.Wait()
		return nil, fmt.Errorf("%s: more than %d MiB of records: not read", name, max>>20)
	}
	werr := cmd.Wait()
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return nil, fmt.Errorf("%s: no end after %s: stopped", name, timeout)
	case rerr != nil:
		return nil, rerr
	case werr != nil:
		if s := strings.TrimSpace(stderr.String()); s != "" {
			return nil, fmt.Errorf("%s: %w: %s", name, werr, s)
		}
		return nil, fmt.Errorf("%s: %w", name, werr)
	}
	return b, nil
}

// limited keeps the first n bytes written to it and drops the rest.
type limited struct {
	w io.Writer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if k := min(len(p), l.n); k > 0 {
		l.w.Write(p[:k])
		l.n -= k
	}
	return len(p), nil
}

// AgentMatches are journalctl's matches for agent name's own records
// with more (matches every record must have, AGENT_EVENT=… say): the
// records ByAgent accepts, asked for by journald's trusted fields. A
// query by AGENT_NAME alone returns what any local user wrote under the
// name as well, to be read and then dropped, however much it is.
func AgentMatches(name string, more ...string) []string {
	out := append([]string{"_SYSTEMD_UNIT=agent@" + name + ".service", "AGENT_NAME=" + name}, more...)
	out = append(out, "+", "_SYSTEMD_UNIT=agent-openshell@"+name+".service", "_UID=0", "AGENT_NAME="+name)
	return append(out, more...)
}

// RootMatches are journalctl's matches for root's records with more:
// those ByRoot accepts (and the OpenShell relays', which it does not),
// by journald's trusted _UID.
func RootMatches(more ...string) []string {
	return append([]string{"_UID=0"}, more...)
}

// Either joins groups of matches for journalctl: a record that has every
// match of one of them ("+").
func Either(groups ...[]string) []string {
	var out []string
	for i, g := range groups {
		if i > 0 {
			out = append(out, "+")
		}
		out = append(out, g...)
	}
	return out
}
