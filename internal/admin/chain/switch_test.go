package chain

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sdrahn/custos/internal/admin/templates"
	"github.com/sdrahn/custos/internal/config"
	"github.com/sdrahn/custos/internal/journal"
)

func TestListAndPlannerSwitch(t *testing.T) {
	a, mem := withChains(t)
	if err := Create(a, "web", Options{}); err != nil {
		t.Fatal(err)
	}
	if err := Create(a, "db", Options{NoPlanner: true}); err != nil {
		t.Fatal(err)
	}
	l, err := List(a)
	if err != nil {
		t.Fatal(err)
	}
	if w := l["web"]; w == nil || !w.Planner || strings.Join(w.Order, " ") != "web-triage web-plan web-fix" || w.Agents["planner"] != "web-plan" {
		t.Fatalf("web: %+v", w)
	}
	if d := l["db"]; d == nil || d.Planner || strings.Join(d.Order, " ") != "db-triage db-fix" || d.Agents["planner"] != "" {
		t.Fatalf("db: %+v", l["db"])
	}

	// An administrator's own words in triage's instruction stay.
	f := filepath.Join(a.AgentDir("web-triage"), "agent.yaml")
	b, _ := os.ReadFile(f)
	edited := strings.Replace(string(b), "You can only look;", "Only nginx matters here. You can only look;", 1)
	if err := a.EditConfig("web-triage", []byte(edited)); err != nil {
		t.Fatal(err)
	}

	// Off: triage hands over to the fixer; the planner stays.
	if err := SetPlanner(a, "web", false, Options{}); err != nil {
		t.Fatal(err)
	}
	if to := delegatesTo(t, a, "web-triage"); len(to) != 1 || to[0] != "^web-fix$" {
		t.Errorf("off: triage delegates to %v", to)
	}
	cfg, _ := config.Load(a.AgentDir("web-triage"))
	if strings.Contains(cfg.Instruction, "web-plan") || !strings.Contains(cfg.Instruction, "agent web-fix") || !strings.Contains(cfg.Instruction, "Only nginx matters here.") {
		t.Errorf("off: instruction\n%s", cfg.Instruction)
	}
	if lk, _ := templates.ChainLink(a, "web-triage"); lk.Next != "web-fix" {
		t.Errorf("off: link %+v", lk)
	}
	if _, err := os.Stat(a.AgentDir("web-plan")); err != nil {
		t.Error("off removed the planner")
	}
	if l, _ := List(a); l["web"].Planner || strings.Join(l["web"].Order, " ") != "web-triage web-fix" {
		t.Errorf("off: %+v", l["web"])
	}
	// The template's configuration, with the place recorded, is the same
	// but for the administrator's edit.
	if cs, _ := templates.Compare(a, []string{"web-triage"}, ""); !cs[0].Permissions.Same || !strings.Contains(cs[0].Configuration.Diff, "Only nginx") {
		t.Errorf("off: compare %+v %+v", cs[0].Permissions, cs[0].Configuration)
	}
	if err := SetPlanner(a, "web", false, Options{}); err != nil {
		t.Errorf("off twice: %v", err)
	}

	// On again: the planner that stayed; not created again.
	mem.Records = nil
	if err := SetPlanner(a, "web", true, Options{SupervisedSnapshots: true}); err == nil || !strings.Contains(err.Error(), "is for a planner that is created") {
		t.Errorf("--supervised-snapshots for an existing planner: %v", err)
	}
	if err := SetPlanner(a, "web", true, Options{}); err != nil {
		t.Fatal(err)
	}
	if to := delegatesTo(t, a, "web-triage"); len(to) != 1 || to[0] != "^web-plan$" {
		t.Errorf("on: triage delegates to %v", to)
	}
	if len(mem.Events(journal.CategoryPromoted)) != 0 {
		t.Error("on promoted the existing planner again")
	}

	// On for a chain created without one: the planner is created and its
	// snapshots promoted, or left supervised.
	if err := SetPlanner(a, "db", true, Options{SupervisedSnapshots: true}); err != nil {
		t.Fatal(err)
	}
	if l, _ := templates.ChainLink(a, "db-plan"); l == nil || l.Next != "db-fix" || l.Role != "planner" {
		t.Errorf("db's new planner: %+v", l)
	}
	if d, _ := a.ReadGateway("db-plan"); d.Categories[Snapshots] != nil {
		t.Errorf("supervised snapshots promoted: %+v", d.Categories)
	}
	if l, _ := List(a); !l["db"].Planner || strings.Join(l["db"].Order, " ") != "db-triage db-plan db-fix" {
		t.Errorf("db on: %+v", l["db"])
	}

	for _, c := range []struct {
		name string
		on   bool
		opts Options
		says string
	}{
		{"nope", true, Options{}, `no chain "nope"`},
		{"web", false, Options{SupervisedSnapshots: true}, "is for turning the planner on"},
	} {
		if err := SetPlanner(a, c.name, c.on, c.opts); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s %v: %v, want %q", c.name, c.on, err, c.says)
		}
	}
}

// An agent's directory the caller cannot read (agent-admin chains as a
// person): an error, never a list without its agents.
func TestListUnreadable(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every directory")
	}
	a, _ := withChains(t)
	if err := Create(a, "web", Options{NoPlanner: true}); err != nil {
		t.Fatal(err)
	}
	dir := a.AgentDir("web-fix")
	if err := os.Chmod(dir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o750) })
	if l, err := List(a); err == nil {
		t.Fatalf("an unreadable agent directory: %+v, no error", l)
	}
}
