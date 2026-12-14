package templates

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/sdrahn/custos/internal/admin/admintest"
	"github.com/sdrahn/custos/internal/config"
	"github.com/sdrahn/custos/internal/host"
)

// A chain template's role and its use of {next} are checked as it is
// loaded.
func TestChainTemplateChecks(t *testing.T) {
	a, _ := withTemplates(t)
	for _, c := range []struct {
		from, chain string
		edit        func(dir string)
		says        string
	}{
		{"chain-triage", "learner", nil, `chain "learner"`},
		{"chain-triage", "fixer", nil, "{next} is for a template that hands over"},
		{"triage", "", func(dir string) {
			f := filepath.Join(dir, "agent.yaml")
			b, _ := os.ReadFile(f)
			host.WriteFile(f, append(b, []byte("# hand over to {next}\n")...), 0o644)
		}, "{next} is for a template that hands over"},
		{"chain-planner", "planner", func(dir string) {
			f := filepath.Join(dir, "permissions.yaml")
			b, _ := os.ReadFile(f)
			host.WriteFile(f, []byte(strings.ReplaceAll(string(b), "{next}", "someone")), 0o644)
		}, "name the next agent as {next}"},
	} {
		dir := a.Path(filepath.Join(TemplatesSite, "my-"+c.from))
		copyTemplate(t, c.from, "my-"+c.from, dir)
		tf := filepath.Join(dir, "template.yaml")
		b, _ := os.ReadFile(tf)
		s := string(b)
		if i := strings.Index(s, "\nchain: "); i >= 0 {
			j := strings.Index(s[i+1:], "\n")
			s = s[:i] + s[i+1+j:]
		}
		if c.chain != "" {
			s += "chain: " + c.chain + "\n"
		}
		host.WriteFile(tf, []byte(s), 0o644)
		if c.edit != nil {
			c.edit(dir)
		}
		if _, err := getTemplate(a, "my-"+c.from); err == nil || !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s as %q: %v, want %q", c.from, c.chain, err, c.says)
		}
		os.RemoveAll(dir)
	}
}

// A person starts a chain at its triage, so the triage serves chat. The
// triage looks for the learnings a person approved, read-only, as its
// permissions allow; the planner and the fixer follow the plan handed to
// them and do not (#408).
func TestChainTriageChatAndLearnings(t *testing.T) {
	for _, c := range []struct {
		tmpl      string
		learnings bool
	}{
		{"chain-triage", true},
		{"chain-planner", false},
		{"chain-fixer", false},
	} {
		src := admintest.Repo(filepath.Join("templates", c.tmpl))
		cfg, err := config.Load(src)
		if err != nil {
			t.Fatalf("%s: %v", c.tmpl, err)
		}
		if c.tmpl == "chain-triage" && !cfg.Interaction.AGUI {
			t.Errorf("%s: no chat (interaction.agui)", c.tmpl)
		}
		if got := slices.Contains(cfg.Gateway.Tools, "knowledge__search"); got != c.learnings {
			t.Errorf("%s: knowledge__search in gateway.tools %v, want %v", c.tmpl, got, c.learnings)
		}
		if c.learnings && !strings.Contains(cfg.Instruction, "knowledge__search") {
			t.Errorf("%s: the instruction does not say to look for learnings", c.tmpl)
		}
		perms := readPerms(t, filepath.Join(src, "permissions.yaml"))
		search := slices.ContainsFunc(perms, func(p map[string]any) bool {
			return p["server"] == "knowledge" && p["tool"] == "search" && p["read_only"] == true
		})
		if search != c.learnings {
			t.Errorf("%s: read-only knowledge search permission %v, want %v", c.tmpl, search, c.learnings)
		}
		for _, p := range perms {
			if p["server"] == "knowledge" && p["tool"] != "search" {
				t.Errorf("%s: knowledge %v is allowed; a chain agent only searches", c.tmpl, p["tool"])
			}
		}
	}
}
