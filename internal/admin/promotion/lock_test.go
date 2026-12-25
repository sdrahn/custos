package promotion

import (
	"strings"
	"testing"

	"github.com/sdrahn/custos/internal/admin/admintest"
	"github.com/sdrahn/custos/internal/journal"
)

// during runs do once while promote reads the journal for the readiness
// measures: after it read the agent's data, before it writes it.
func during(t *testing.T, do func()) func(...string) ([]byte, error) {
	t.Helper()
	done := false
	return func(...string) ([]byte, error) {
		if !done {
			done = true
			do()
		}
		return nil, nil
	}
}

// A pause made while promote computes the readiness measures stays: the
// promotion changes the data as it is when it writes, not the copy it
// read before (security review 1.0, R1).
func TestPromoteKeepsAPauseMadeMeanwhile(t *testing.T) {
	a, mem := withCategories(t)
	a.JournalJSON = during(t, func() {
		if err := a.Pause("patch-pilot", "bob", true); err != nil {
			t.Error(err)
		}
	})
	if err := promote(a, "patch-errata", sat); err != nil {
		t.Fatal(err)
	}
	d, _ := a.ReadGateway("patch-pilot")
	if !d.Paused || d.PausedBy == "" {
		t.Errorf("the promotion took the pause back: %+v", d)
	}
	if c := d.Categories["patch-errata"]; c == nil || c.Mode != "bounded" {
		t.Errorf("not promoted: %+v", c)
	}
	if len(mem.Events(journal.PauseSet)) != 1 {
		t.Errorf("the pause's record: %v", mem.Records)
	}
}

// The evaluator's demotion of another category, made meanwhile, stays.
func TestPromoteKeepsADemotionMadeMeanwhile(t *testing.T) {
	a, _ := withCategories(t)
	if err := promote(a, "patch-errata", sat); err != nil {
		t.Fatal(err)
	}
	a.JournalJSON = during(t, func() {
		if err := Demote(a, "patch-pilot", "patch-errata", DemoteBy, "override rate"); err != nil {
			t.Error(err)
		}
	})
	if err := promote(a, "config-lifecycle", sat); err != nil {
		t.Fatal(err)
	}
	if got := mode(a, "patch-errata"); got != "supervised" {
		t.Errorf("patch-errata is %s: the promotion of another category took its demotion back", got)
	}
	if got := mode(a, "config-lifecycle"); got != "bounded" {
		t.Errorf("config-lifecycle is %s", got)
	}
}

// What promote checked before the readiness measures, it checks again
// when it writes: an agent set to advisory meanwhile is not promoted,
// and stays advisory; fewer permissions likewise.
func TestPromoteChecksAgainWhenItWrites(t *testing.T) {
	a, mem := withCategories(t)
	a.JournalJSON = during(t, func() {
		if err := a.SetMode("patch-pilot", "advisory"); err != nil {
			t.Error(err)
		}
	})
	if err := promote(a, "patch-errata", sat); err == nil || !strings.Contains(err.Error(), "is advisory") {
		t.Errorf("promoted an agent set to advisory meanwhile: %v", err)
	}
	if d, _ := a.ReadGateway("patch-pilot"); d.Mode != "advisory" || d.Categories["patch-errata"] != nil {
		t.Errorf("after the refusal: %+v", d)
	}
	if r := mem.Events(journal.CategoryPromoted); len(r) != 0 {
		t.Errorf("a refused promotion was recorded: %v", r)
	}

	a, _ = withCategories(t)
	a.JournalJSON = during(t, func() {
		if err := a.SetPermissions("patch-pilot", strings.NewReader("- {server: zypp, tool: 'list_*', read_only: true}\n")); err != nil {
			t.Error(err)
		}
	})
	if err := promote(a, "patch-errata", sat); err == nil || !strings.Contains(err.Error(), "no permission in category") {
		t.Errorf("promoted a category whose permission went meanwhile: %v", err)
	}
	if d, _ := a.ReadGateway("patch-pilot"); len(d.Permissions) != 1 || d.Categories["patch-errata"] != nil {
		t.Errorf("after the refusal: %+v", d)
	}
}

// Without the demotion evaluator's timer nothing would demote the
// category: no promotion then (security review 1.0, R8).
func TestPromoteNeedsTheEvaluator(t *testing.T) {
	a, mem, r := admintest.WithAgent(t)
	r.Fail = func(cmd string) bool { return strings.Contains(cmd, "custos-demote.timer") }
	err := promote(a, "patch-errata", sat)
	if err == nil || !strings.Contains(err.Error(), "custos-demote.timer could not be enabled") {
		t.Fatalf("promoted without the evaluator: %v", err)
	}
	if d, _ := a.ReadGateway("patch-pilot"); d.Categories["patch-errata"] != nil {
		t.Errorf("the category after the refusal: %+v", d.Categories["patch-errata"])
	}
	if r := mem.Events(journal.CategoryPromoted); len(r) != 0 {
		t.Errorf("a refused promotion was recorded: %v", r)
	}
}
