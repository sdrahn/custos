package chain

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/admin/templates"
	"github.com/sdrahn/custos/internal/config"
)

// Chain is a chain as agent-admin chains shows it (CONTRACT.md §14a,
// §17): its agents by role, the order the work goes in, and whether the
// planner is in it.
type Chain struct {
	Agents map[string]string `json:"agents"`
	// Order is the agents as the work is handed over, from triage.
	Order []string `json:"order"`
	// Planner: triage hands over to the planner.
	Planner bool `json:"planner"`
	// OnFailure are the units whose failure starts the chain: those of
	// its triage's events (§15), sorted.
	OnFailure []string `json:"on_failure"`
}

// List is the host's chains, by name, from the agents' recorded places.
//
// It fails where it cannot read an agent's directory (they are root's,
// 0750), rather than leave the agent out: run as a person, it then says
// so, and the caller asks as root (Cockpit does, through its root
// bridge).
func List(a *admin.Admin) (map[string]*Chain, error) {
	entries, err := os.ReadDir(a.Path(config.ConfigRoot))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() || !config.ValidName(e.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(a.AgentDir(e.Name()), "agent.yaml")); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			return nil, err
		}
		names = append(names, e.Name())
	}
	sort.Strings(names)
	out := map[string]*Chain{}
	next := map[string]string{}
	for _, n := range names {
		l, err := templates.ChainLink(a, n)
		if err != nil {
			return nil, err
		}
		if l == nil {
			continue
		}
		c := out[l.Chain]
		if c == nil {
			c = &Chain{Agents: map[string]string{}, Order: []string{}, OnFailure: []string{}}
			out[l.Chain] = c
		}
		c.Agents[l.Role] = n
		if l.Role == "triage" {
			cfg, err := config.Load(a.AgentDir(n))
			if err != nil {
				return nil, err
			}
			for _, e := range cfg.Events {
				for _, u := range e.OnUnitFailure {
					if !slices.Contains(c.OnFailure, u) {
						c.OnFailure = append(c.OnFailure, u)
					}
				}
			}
			sort.Strings(c.OnFailure)
		}
		next[n] = l.Next
	}
	for _, c := range out {
		seen := map[string]bool{}
		for n := c.Agents["triage"]; n != "" && !seen[n]; n = next[n] {
			if _, ok := next[n]; !ok {
				break // the next agent is gone
			}
			seen[n] = true
			c.Order = append(c.Order, n)
		}
		c.Planner = c.Agents["planner"] != "" && next[c.Agents["triage"]] == c.Agents["planner"]
	}
	return out, nil
}

// SetPlanner turns the chain's planner on or off. Off, triage hands over
// to the fixer, and the planner agent stays, idle, as it is. On, triage
// hands over to the planner again, which is created first if it is
// missing, its snapshots promoted unless opts.SupervisedSnapshots.
func SetPlanner(a *admin.Admin, name string, on bool, opts Options) error {
	chains, err := List(a)
	if err != nil {
		return err
	}
	c := chains[name]
	if c == nil {
		return fmt.Errorf("no chain %q (agent-admin chains lists them)", name)
	}
	triage, fix := c.Agents["triage"], c.Agents["fixer"]
	if triage == "" || fix == "" {
		return fmt.Errorf("chain %s has no triage or no fixer agent: create it again (agent-admin chain create)", name)
	}
	if c.Planner == on {
		fmt.Fprintf(a.Out, "chain %s: the planner is %s already\n", name, map[bool]string{true: "on", false: "off"}[on])
		return nil
	}
	if !on {
		if opts.SupervisedSnapshots {
			return fmt.Errorf("--supervised-snapshots is for turning the planner on")
		}
		if err := templates.Relink(a, triage, fix); err != nil {
			return err
		}
		fmt.Fprintf(a.Out, "chain %s: the planner is off: %s hands over to %s\n", name, triage, fix)
		return nil
	}
	plan := c.Agents["planner"]
	if plan == "" {
		plan = Agent(name, "planner")
		if _, err := os.Stat(a.AgentDir(plan)); err == nil {
			return fmt.Errorf("agent %s exists already, outside the chain", plan)
		}
		if err := templates.CreateChainAgent(a, plan, "chain-planner", templates.Link{Chain: name, Role: "planner", Next: fix}); err != nil {
			if _, serr := os.Stat(a.AgentDir(plan)); serr == nil {
				a.Delete(plan, false)
			}
			return err
		}
		if !opts.SupervisedSnapshots {
			if err := promote(a, plan); err != nil {
				a.Delete(plan, false)
				return err
			}
		}
	} else if opts.SupervisedSnapshots {
		return fmt.Errorf("--supervised-snapshots is for a planner that is created: %s exists, its snapshots as they are (agent-admin demote %s %s)", plan, plan, Snapshots)
	}
	if err := templates.Relink(a, triage, plan); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "chain %s: the planner is on: %s hands over to %s, which hands over to %s\n", name, triage, plan, fix)
	return nil
}
