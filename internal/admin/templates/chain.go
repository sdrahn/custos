package templates

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/sdrahn/custos/internal/admin"
	"github.com/sdrahn/custos/internal/host"
)

// A chain of agents (CONTRACT.md §14a): templates with a chain role,
// each handing its work over to the next by delegation. Such a template
// names the next agent with the placeholder Next, which agent-admin
// chain create fills in; it is never created on its own.

// ChainRoles are the roles of a chain's templates, in the order the work
// is handed over.
var ChainRoles = []string{"triage", "planner", "fixer"}

// ChainFile is the file in a chain agent's configuration directory that
// records its place in the chain.
const ChainFile = "chain"

// Next is the placeholder for the next agent's name in a chain template's
// agent.yaml and permissions.yaml.
const Next = "{next}"

// Link is an agent's place in a chain.
type Link struct {
	Chain string `yaml:"chain" json:"chain"`
	Role  string `yaml:"role" json:"role"`
	// Next is the agent the work is handed over to; "" for the last.
	Next string `yaml:"next,omitempty" json:"next,omitempty"`
}

// handsOver reports whether the role hands the work over to a next agent.
func handsOver(role string) bool { return role == "triage" || role == "planner" }

// checkChain checks a template's use of the placeholder Next against its
// chain role: a role that hands over names the next agent in its
// configuration and permits the delegation to it; no other uses it.
func (t *Template) checkChain(cfg []byte, perms []map[string]any) error {
	pb, err := json.Marshal(perms)
	if err != nil {
		return err
	}
	inCfg, inPerms := bytes.Contains(cfg, []byte(Next)), bytes.Contains(pb, []byte(Next))
	if !handsOver(t.Chain) {
		if inCfg || inPerms {
			return fmt.Errorf("%s is for a template that hands over in a chain (chain: triage or planner)", Next)
		}
		return nil
	}
	if !inCfg || !inPerms {
		return fmt.Errorf("chain %s hands over: name the next agent as %s in agent.yaml and in a permission", t.Chain, Next)
	}
	return nil
}

// checkLink checks that the template is created or applied for an agent
// at its place in a chain, and only there.
func (t *Template) checkLink(link *Link) error {
	switch {
	case t.Chain == "" && link == nil:
		return nil
	case link == nil:
		return fmt.Errorf("template %s is the %s of a chain of agents: create it with agent-admin chain create", t.name, t.Chain)
	case t.Chain == "":
		return fmt.Errorf("the agent is the %s of chain %s, and template %s is no chain template", link.Role, link.Chain, t.name)
	case link.Role != t.Chain:
		return fmt.Errorf("template %s is the %s of a chain, not its %s", t.name, t.Chain, link.Role)
	case handsOver(link.Role):
		return host.CheckName(link.Next)
	case link.Next != "":
		return fmt.Errorf("the %s of a chain hands nothing over", link.Role)
	}
	return nil
}

// withNext is a chain template's file with the next agent's name filled in.
func withNext(b []byte, link *Link) []byte {
	if link == nil || link.Next == "" {
		return b
	}
	return bytes.ReplaceAll(b, []byte(Next), []byte(link.Next))
}

// permissionsFor are the template's permissions for an agent at link.
func permissionsFor(a *admin.Admin, t *Template, link *Link) ([]map[string]any, error) {
	b, err := os.ReadFile(filepath.Join(t.Dir, "permissions.yaml"))
	if err != nil {
		return nil, err
	}
	return a.ParsePermissions(withNext(b, link))
}

func recordLink(a *admin.Admin, name string, link Link) error {
	b, err := yaml.Marshal(link)
	if err != nil {
		return err
	}
	return host.WriteFile(filepath.Join(a.AgentDir(name), ChainFile), b, 0o644)
}

// ChainLink is the agent's place in a chain: nil when it is in none.
func ChainLink(a *admin.Admin, name string) (*Link, error) {
	b, err := os.ReadFile(filepath.Join(a.AgentDir(name), ChainFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var l Link
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&l); err != nil {
		return nil, fmt.Errorf("agent %s: %s: %w", name, ChainFile, err)
	}
	if !slices.Contains(ChainRoles, l.Role) || l.Chain == "" || (l.Next != "" && host.CheckName(l.Next) != nil) {
		return nil, fmt.Errorf("agent %s: %s: not a place in a chain", name, ChainFile)
	}
	return &l, nil
}

// CreateChainAgent creates the agent name from the chain template tmpl at
// its place link, on the host's backend (systemd), and records the link.
func CreateChainAgent(a *admin.Admin, name, tmpl string, link Link) error {
	return create(a, name, tmpl, "", Backend{}, &link)
}

// ChainTemplate is the shipped or local template for a chain role: the
// one named chain-ROLE.
func ChainTemplate(a *admin.Admin, role string) (*Template, error) {
	t, err := getTemplate(a, "chain-"+role)
	if err != nil {
		return nil, err
	}
	if t.Chain != role {
		return nil, fmt.Errorf("template %s is not the %s of a chain", t.name, role)
	}
	return t, nil
}

// EnvelopeOf is the template's envelope for category cat (envelopes/CAT.yaml).
func (t *Template) EnvelopeOf(cat string) ([]byte, error) {
	if !slices.Contains(t.Envelopes, cat) {
		return nil, fmt.Errorf("template %s has no envelope for category %s", t.name, cat)
	}
	return os.ReadFile(filepath.Join(t.Dir, "envelopes", strings.TrimSpace(cat)+".yaml"))
}

// Relink makes the chain agent name hand over to next instead (the
// planner switch, §14a): in its configuration and its delegation
// permission, the former next agent's name becomes next's, everything
// else of them stays as it is; then its place records next.
func Relink(a *admin.Admin, name, next string) error {
	link, err := ChainLink(a, name)
	if err != nil {
		return err
	}
	if link == nil || !handsOver(link.Role) {
		return fmt.Errorf("agent %s hands nothing over in a chain", name)
	}
	if err := host.CheckName(next); err != nil {
		return err
	}
	old := link.Next
	if old == next {
		return nil
	}
	cur, err := os.ReadFile(filepath.Join(a.AgentDir(name), "agent.yaml"))
	if err != nil {
		return err
	}
	word := regexp.MustCompile(`(^|[^a-z0-9-])` + regexp.QuoteMeta(old) + `($|[^a-z0-9-])`)
	cfg := cur
	for word.Match(cfg) { // adjacent occurrences share a boundary
		cfg = word.ReplaceAll(cfg, []byte("${1}"+next+"${2}"))
	}
	// The permission to delegate moves from old to next.
	move := func(d *admin.GatewayData) (bool, error) {
		moved := false
		for _, p := range d.Permissions {
			if p["server"] != "agents" || p["tool"] != "delegate" {
				continue
			}
			if args, ok := p["args"].(map[string]any); ok && args["agent"] == "^"+old+"$" {
				args["agent"], moved = "^"+next+"$", true
			}
		}
		if !moved {
			return false, fmt.Errorf("agent %s has no permission to delegate to %s (args: {agent: '^%s$'}) to move to %s", name, old, old, next)
		}
		return false, nil
	}
	// Refused before the configuration changes; the data is then read
	// again under its lock, and changed as it is by then.
	d, err := a.ReadGateway(name)
	if err != nil {
		return err
	}
	if _, err := move(d); err != nil {
		return err
	}
	if !bytes.Equal(cfg, cur) {
		if err := a.EditConfig(name, cfg); err != nil {
			return err
		}
	}
	if err := a.UpdateGateway(name, move); err != nil {
		return err
	}
	link.Next = next
	if err := recordLink(a, name, *link); err != nil {
		return err
	}
	fmt.Fprintf(a.Out, "agent %s hands over to %s, no longer to %s\n", name, next, old)
	return nil
}
