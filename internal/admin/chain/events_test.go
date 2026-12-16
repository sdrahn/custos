package chain

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/admin/templates"
	"github.com/sdrahn/custos/internal/config"
)

// dropIn is the drop-in of the triage's event FailureEvent on unit.
func dropIn(a *admin.Admin, triage, unit string) string {
	return a.Path("/etc/systemd/system/" + unit + ".d/50-custos-event-" + triage + "_" + FailureEvent + ".conf")
}

func failureEvent(t *testing.T, dir string) *config.Event {
	t.Helper()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for i := range cfg.Events {
		if cfg.Events[i].Name == FailureEvent {
			return &cfg.Events[i]
		}
	}
	return nil
}

func TestCreateOnFailure(t *testing.T) {
	a, _ := withChains(t)
	if err := Create(a, "web", Options{OnFailure: []string{"nginx.service", "postgresql.service"}}); err != nil {
		t.Fatal(err)
	}
	e := failureEvent(t, a.AgentDir("web-triage"))
	if e == nil || !slices.Equal(e.OnUnitFailure, []string{"nginx.service", "postgresql.service"}) || e.Prompt != FailurePrompt {
		t.Fatalf("triage's event: %+v", e)
	}
	for _, u := range []string{"nginx.service", "postgresql.service"} {
		b, err := os.ReadFile(dropIn(a, "web-triage", u))
		if err != nil || !strings.Contains(string(b), "OnFailure=agent-event@web-triage_unit-failure_"+u+".service") {
			t.Errorf("%s: drop-in %q %v", u, b, err)
		}
	}
	for _, n := range []string{"web-plan", "web-fix"} {
		if cfg, _ := config.Load(a.AgentDir(n)); len(cfg.Events) != 0 {
			t.Errorf("%s has events: %+v", n, cfg.Events)
		}
	}
	chains, err := List(a)
	if err != nil || !slices.Equal(chains["web"].OnFailure, []string{"nginx.service", "postgresql.service"}) {
		t.Errorf("chains: %+v %v", chains["web"], err)
	}
	// The template's comments stay; applying the template keeps the event.
	if b, _ := os.ReadFile(a.AgentDir("web-triage") + "/agent.yaml"); !strings.Contains(string(b), "# Agent template chain-triage") {
		t.Errorf("comments lost:\n%s", b)
	}
	if err := templates.Apply(a, "web-triage", "", true, true); err != nil {
		t.Fatal(err)
	}
	if e := failureEvent(t, a.AgentDir("web-triage")); e == nil || len(e.OnUnitFailure) != 2 {
		t.Errorf("after apply-template: %+v", e)
	}

	// Without the option, no event.
	if err := Create(a, "db", Options{}); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := config.Load(a.AgentDir("db-triage")); len(cfg.Events) != 0 {
		t.Errorf("db-triage has events: %+v", cfg.Events)
	}
	if chains, _ := List(a); chains["db"].OnFailure == nil || len(chains["db"].OnFailure) != 0 {
		t.Errorf("db: on_failure %#v, want []", chains["db"].OnFailure)
	}
}

func TestCreateOnFailureRefuses(t *testing.T) {
	a, _ := withChains(t)
	for units, says := range map[string]string{
		"nginx":               "want a unit name",
		"getty@tty1.service":  "no template instance",
		"agent@x.service":     "Custos's own units",
		"a.service,a.service": "twice",
	} {
		err := Create(a, "web", Options{OnFailure: strings.Split(units, ",")})
		if err == nil || !strings.Contains(err.Error(), says) || !strings.Contains(err.Error(), "--on-failure") {
			t.Errorf("%s: %v, want %q", units, err, says)
		}
		for _, n := range []string{"web-triage", "web-plan", "web-fix"} {
			if _, err := os.Stat(a.AgentDir(n)); err == nil {
				t.Fatalf("%s: %s created", units, n)
			}
		}
	}
	var many []string
	for i := 0; i < 33; i++ {
		many = append(many, "u"+strings.Repeat("x", i)+".service")
	}
	if err := Create(a, "web", Options{OnFailure: many}); err == nil || !strings.Contains(err.Error(), "1 to 32") {
		t.Errorf("33 units: %v", err)
	}
}

func TestEvents(t *testing.T) {
	a, _ := withChains(t)
	if err := Create(a, "web", Options{}); err != nil {
		t.Fatal(err)
	}
	if err := Events(a, "web", []string{"nginx.service"}); err != nil {
		t.Fatal(err)
	}
	if e := failureEvent(t, a.AgentDir("web-triage")); e == nil || !slices.Equal(e.OnUnitFailure, []string{"nginx.service"}) {
		t.Fatalf("event added: %+v", e)
	}
	// A person's changes to the event (prompt, interval) and the triage's
	// other events stay; only the units change.
	b, _ := os.ReadFile(a.AgentDir("web-triage") + "/agent.yaml")
	s := strings.Replace(string(b), FailurePrompt, "Look at {unit}.", 1)
	s = strings.Replace(s, "events:\n", "events:\n  - {name: disk, on_unit_failure: [fstrim.service], prompt: x, min_interval_seconds: 60}\n", 1)
	if err := a.EditConfig("web-triage", []byte(s)); err != nil {
		t.Fatal(err)
	}
	if err := Events(a, "web", []string{"php-fpm.service", "nginx.service"}); err != nil {
		t.Fatal(err)
	}
	e := failureEvent(t, a.AgentDir("web-triage"))
	if e == nil || !slices.Equal(e.OnUnitFailure, []string{"php-fpm.service", "nginx.service"}) || e.Prompt != "Look at {unit}." {
		t.Fatalf("units changed: %+v", e)
	}
	if _, err := os.Stat(dropIn(a, "web-triage", "php-fpm.service")); err != nil {
		t.Errorf("php-fpm drop-in: %v", err)
	}
	if chains, _ := List(a); !slices.Equal(chains["web"].OnFailure, []string{"fstrim.service", "nginx.service", "php-fpm.service"}) {
		t.Errorf("chains: %v", chains["web"].OnFailure)
	}
	// Refused units change nothing.
	if err := Events(a, "web", []string{"nginx"}); err == nil || !strings.Contains(err.Error(), "want a unit name") {
		t.Errorf("bad unit: %v", err)
	}
	if e := failureEvent(t, a.AgentDir("web-triage")); len(e.OnUnitFailure) != 2 {
		t.Errorf("refused units changed the event: %+v", e)
	}
	// Off removes the event and its drop-ins, and nothing else.
	if err := Events(a, "web", nil); err != nil {
		t.Fatal(err)
	}
	if e := failureEvent(t, a.AgentDir("web-triage")); e != nil {
		t.Errorf("off: event stays: %+v", e)
	}
	for _, u := range []string{"nginx.service", "php-fpm.service"} {
		if _, err := os.Stat(dropIn(a, "web-triage", u)); err == nil {
			t.Errorf("off: %s's drop-in stays", u)
		}
	}
	if cfg, _ := config.Load(a.AgentDir("web-triage")); len(cfg.Events) != 1 || cfg.Events[0].Name != "disk" {
		t.Errorf("off: other events %+v", cfg.Events)
	}
	if err := Events(a, "web", nil); err != nil {
		t.Errorf("off twice: %v", err)
	}
	if err := Events(a, "nope", []string{"nginx.service"}); err == nil || !strings.Contains(err.Error(), "no chain") {
		t.Errorf("no chain: %v", err)
	}
}
