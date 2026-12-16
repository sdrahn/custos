package main

import (
	"fmt"
	"strings"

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
		onFailure := fs.String("on-failure", "", "")
		pos, err := parse(fs, args, 2)
		if err != nil {
			return err
		}
		switch {
		case pos[0] == "create" && len(pos) == 2:
			return chain.Create(a, pos[1], chain.Options{NoPlanner: *noPlanner, SupervisedSnapshots: *supervised, OnFailure: units(*onFailure)})
		case pos[0] == "events" && len(pos) >= 3 && !*noPlanner && !*supervised && *onFailure == "":
			if len(pos) == 3 && pos[2] == "off" {
				return chain.Events(a, pos[1], nil)
			}
			if u := units(strings.Join(pos[2:], ",")); len(u) > 0 {
				return chain.Events(a, pos[1], u)
			}
		case pos[0] == "planner" && len(pos) == 3 && (pos[2] == "on" || pos[2] == "off") && !*noPlanner && *onFailure == "":
			return chain.SetPlanner(a, pos[1], pos[2] == "on", chain.Options{SupervisedSnapshots: *supervised})
		}
		return fmt.Errorf("usage: chain create NAME [--no-planner] [--supervised-snapshots] [--on-failure UNIT[,UNIT…]], chain planner NAME on|off [--supervised-snapshots], or chain events NAME UNIT…|off")
	}},
	{"chains", func(a *admin.Admin, args []string) error {
		if _, err := parse(flags("chains"), args, 0); err != nil {
			return err
		}
		return printJSON(chain.List(a))
	}},
}

// units are the units of a comma-separated list, empty items left out.
func units(list string) []string {
	var out []string
	for _, u := range strings.Split(list, ",") {
		if u = strings.TrimSpace(u); u != "" {
			out = append(out, u)
		}
	}
	return out
}
