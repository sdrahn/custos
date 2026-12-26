package governance

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sdrahn/custos/internal/config"
	"github.com/sdrahn/custos/internal/journal"
)

func governor(now time.Time) *Governor {
	g := New(&config.Config{Name: "health-check"}, &journal.Memory{})
	g.now = func() time.Time { return now }
	return g
}

// Ended activities and their reports outlive the process: an agent that
// exited when idle lists them again when it starts.
func TestHistoryKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), HistoryFile)
	now := time.Date(2026, 11, 6, 14, 0, 0, 0, time.UTC)
	g := governor(now)
	if err := g.Keep(path); err != nil {
		t.Fatal(err)
	}
	old, recent := now.Add(-31*24*time.Hour), now.Add(-time.Hour)
	g.mu.Lock()
	g.ended = append(g.ended,
		&Activity{ID: "e-old", State: StateFinished, Started: old, Ended: &old},
		&Activity{ID: "e-1", State: StateFinished, Started: recent, Ended: &recent, Playbook: "boot-health",
			Report: &Report{Summary: "The last boot took 1 min; plymouth-quit-wait waited 62 s."}})
	g.saveHistory()
	g.mu.Unlock()
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("history file: %v %v", fi, err)
	}

	again := governor(now)
	if err := again.Keep(path); err != nil {
		t.Fatal(err)
	}
	as := again.Activities()
	if len(as) != 1 || as[0].ID != "e-1" || as[0].Playbook != "boot-health" || as[0].Report == nil || as[0].Report.Summary == "" {
		t.Fatalf("after a restart: %+v", as)
	}
	if a, ok := again.Activity("e-1"); !ok || a.Ended == nil {
		t.Errorf("activity e-1: %+v %v", a, ok)
	}
}

// A file that does not parse is set aside; the agent still starts.
func TestHistoryUnreadable(t *testing.T) {
	path := filepath.Join(t.TempDir(), HistoryFile)
	os.WriteFile(path, []byte("{not json"), 0o600)
	g := governor(time.Now())
	if err := g.Keep(path); err != nil || len(g.Activities()) != 0 {
		t.Fatalf("%v %v", err, g.Activities())
	}
	if _, err := os.Stat(path + ".bad"); err != nil {
		t.Errorf("not set aside: %v", err)
	}
}

// A pause outlives the process: the launcher exits when idle, and the
// one the socket starts next is paused like the one before, until a
// resume. What is left of a pause and cannot be read is a pause.
func TestPauseKept(t *testing.T) {
	path := filepath.Join(t.TempDir(), PauseFile)
	now := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	start := func() (*Governor, *journal.Memory) {
		log := &journal.Memory{}
		g := New(&config.Config{Name: "health-check"}, log)
		g.now = func() time.Time { return now }
		g.KeepPause(path)
		return g, log
	}
	g, log := start()
	if g.Paused() || len(log.Records) != 0 {
		t.Fatalf("without a kept pause: paused %v, records %+v", g.Paused(), log.Records)
	}
	g.Pause("root")
	if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the kept pause: %v %v", fi, err)
	}
	again, log := start()
	r := log.Events(journal.AgentPaused)
	if !again.Paused() || len(r) != 1 || r[0].Fields["USER"] != "root" || !strings.Contains(r[0].Message, "2026-12-01T09:00:00Z") {
		t.Fatalf("after a restart: paused %v, records %+v", again.Paused(), r)
	}
	// It holds like a pause made in this process, and a resume ends it.
	held := make(chan error, 1)
	go func() { held <- again.hold(context.Background()) }()
	select {
	case <-held:
		t.Fatal("a kept pause does not hold")
	case <-time.After(50 * time.Millisecond):
	}
	again.Resume("root")
	select {
	case err := <-held:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the resume did not let go")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Errorf("the kept pause after a resume: %v", err)
	}
	if g, _ := start(); g.Paused() {
		t.Error("paused after a resume and a restart")
	}
	// Not readable as a pause: paused all the same, and said.
	for name, content := range map[string]string{"cut off": `{"by":"ro`, "empty": "", "nobody": `{}`} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		g, log := start()
		r := log.Events(journal.AgentPaused)
		if !g.Paused() || len(r) != 1 || r[0].Fields["OUTCOME"] != "error" || r[0].Fields["REASON"] == "" {
			t.Errorf("%s: paused %v, records %+v", name, g.Paused(), r)
		}
		g.Resume("root")
		if g, _ := start(); g.Paused() {
			t.Errorf("%s: still paused after a resume", name)
		}
	}
	// Not readable at all (a directory in its place).
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if g, log := start(); !g.Paused() || len(log.Events(journal.AgentPaused)) != 1 {
		t.Errorf("unreadable: paused %v, records %+v", g.Paused(), log.Records)
	}
}
