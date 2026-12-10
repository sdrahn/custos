package main

import (
	"fmt"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/admin/knowledge"
)

// The learnings (CONTRACT.md §9a): a learner proposes them through the
// gateway's server knowledge; a person decides here.
var knowledgeCommands = []command{
	{"knowledge", func(a *admin.Admin, args []string) error {
		fs := flags("knowledge")
		state := fs.String("state", "", "")
		reason := fs.String("reason", "", "")
		pos, err := parse(fs, args, 0)
		if err != nil {
			return err
		}
		if len(pos) == 0 {
			pos = []string{"list"}
		}
		switch {
		case pos[0] == "list" && len(pos) == 1 && *reason == "":
			return printJSON(knowledge.List(a, *state))
		case *state != "":
		case pos[0] == "show" && len(pos) == 2 && *reason == "":
			return printJSON(knowledge.Show(a, pos[1]))
		case pos[0] == "approve" && len(pos) == 2:
			return knowledge.Approve(a, pos[1], by(), *reason)
		case pos[0] == "reject" && len(pos) == 2:
			return knowledge.Reject(a, pos[1], by(), *reason)
		case pos[0] == "expire" && len(pos) == 2:
			return knowledge.Expire(a, pos[1], by(), *reason)
		}
		return fmt.Errorf("usage: knowledge [list] [--state STATE], knowledge show ID, or knowledge approve|reject|expire ID [--reason TEXT]")
	}},
}
