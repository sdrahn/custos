package main

import (
	"fmt"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/admin/chain"
)

// A chain of agents (CONTRACT.md §14a): triage, planner and fixer, each
// handing its work over to the next.
var chainCommands = []command{
	{"chain", func(a *admin.Admin, args []string) error {
		fs := flags("chain")
		noPlanner := fs.Bool("no-planner", false, "")
		supervised := fs.Bool("supervised-snapshots", false, "")
		pos, err := parse(fs, args, 2)
		if err != nil {
			return err
		}
		switch {
		case pos[0] == "create" && len(pos) == 2:
			return chain.Create(a, pos[1], chain.Options{NoPlanner: *noPlanner, SupervisedSnapshots: *supervised})
		case pos[0] == "planner" && len(pos) == 3 && (pos[2] == "on" || pos[2] == "off") && !*noPlanner:
			return chain.SetPlanner(a, pos[1], pos[2] == "on", chain.Options{SupervisedSnapshots: *supervised})
		}
		return fmt.Errorf("usage: chain create NAME [--no-planner] [--supervised-snapshots], or chain planner NAME on|off [--supervised-snapshots]")
	}},
	{"chains", func(a *admin.Admin, args []string) error {
		if _, err := parse(flags("chains"), args, 0); err != nil {
			return err
		}
		return printJSON(chain.List(a))
	}},
}
