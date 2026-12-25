package openshell

// A Workstation is the second user of this package (#390): the sandboxes of
// a developer workstation, where a controller of the workstation's cluster
// sets one policy for every sandbox, under OpenShell's gateway-wide policy
// lock, rather than one policy per agent. Custos's own agents keep using
// Sandbox as it is.

import (
	"fmt"
	"net/netip"
	"path"
	"strings"

	"gopkg.in/yaml.v3"
)

// A Workstation is a Sandbox whose policy is OpenShell's gateway-wide
// policy, set under its lock, for every sandbox of a developer's
// workstation.
type Workstation struct {
	Sandbox
	// GatewayRule puts the gateway's endpoint into the policy as a plain
	// rule. Under the gateway-wide policy lock, OpenShell does not add the
	// rule that attaching the provider adds to a sandbox's own policy, so
	// without this rule nothing reaches the gateway. The rule is the
	// profile's endpoint (protocol mcp, every known MCP method, the same
	// MCP versions), for the GatewayBinaries. The token goes to the gateway
	// and nowhere else: OpenShell binds the profile's credential to the
	// profile's endpoint, resolves its placeholder in requests to that
	// endpoint only, and refuses a request that carries it to another
	// endpoint whose TLS it terminates (403 credential_endpoint_mismatch);
	// at an endpoint it does not terminate (tls: skip) the placeholder goes
	// out as it is. The VM suite checks the three under the lock
	// (OpenShell 0.1.11).
	GatewayRule bool
	// GatewayBinaries are the programs that may reach the gateway, when
	// they are not those that reach the model (default: Binaries).
	GatewayBinaries []string
	// ImageUser leaves the process block out of the policy: the programs
	// run as the image's user, as in a dev container image that has no
	// OpenShell sandbox user (default: Custos's, the sandbox user).
	ImageUser bool
	// Rules are the network rules that are not derived from the Sandbox:
	// a package index, the services of the agent's environment, the
	// editor's schemas. A rule's key in the policy is its name with "-"
	// replaced by "_"; a key that the Sandbox already uses is refused, and
	// so is a rule that reaches the gateway: only the gateway's rule
	// names it, with the MCP inspection. A rule reaches the gateway when an
	// endpoint names the gateway's host or one of its GatewayAliases (the
	// same name in any case, with or without the dot that ends a fully
	// qualified name, the same address, or a glob that matches one), or
	// has no host and allowed_ips that cover one of their addresses, or
	// has a host and allowed_ips with exactly one of their addresses (the
	// address alone, or as a /32 or /128); with the gateway's port, or no
	// port at all.
	//
	// A host with allowed_ips that are wider than the gateway's address
	// and happen to cover it (a rule for the Services of the cluster, with
	// the Service network) is not refused: OpenShell matches the host
	// first, and Policy resolves no name. Whoever can point a name of
	// their own at the gateway's address reaches the gateway through such
	// a rule, past the MCP inspection and without the token.
	//
	// A host is compared as it is written, so it has one way to be
	// written: a name in ASCII (an internationalised name as its A-label,
	// xn--…) with OpenShell's "*", "**" and "?", or an IP address as
	// net/netip prints it, without brackets or zone. Other glob syntax, an
	// address in another notation (one number, hexadecimal, leading
	// zeros), an allowed_ips entry that is neither an address nor a
	// prefix, and a port outside 1 to 65535 are refused. The Models go
	// through the same check, and a model host has more than wildcards.
	Rules []Rule
	// GatewayAliases are the other names and addresses the sandbox can
	// reach the gateway by, besides the host of GatewayURL: the short
	// names of its Kubernetes Service (mcp-gateway.mcp-gateway,
	// mcp-gateway.mcp-gateway.svc), its ClusterIP. A host name or an IP
	// address each, written as a rule's host is (see Rules), without
	// wildcards. Policy looks at names only, and resolves nothing: a
	// name that is not here and resolves to the gateway (a CNAME, a
	// Service of type ExternalName) is not seen, so a rule naming it
	// reaches the gateway past the MCP inspection, and so does a rule
	// whose host is such a name and whose allowed_ips cover the gateway's
	// address without being exactly it (see Rules). The token does not go
	// there: OpenShell resolves its placeholder for the gateway's endpoint
	// only (GatewayRule).
	GatewayAliases []string
	// StablePlaceholder asks OpenShell to keep the placeholder of the
	// gateway token when the token is replaced (stable_placeholder in the
	// profile's credential). Without it, `openshell provider update` gives
	// the new token a new placeholder: the sandbox's environment has the new
	// one for the processes started after the update, while a process
	// started before keeps the old placeholder in its environment. OpenShell
	// still resolves the old placeholder to the old token, so that process
	// works until the old token expires, then every call it makes to the
	// gateway is refused with invalid_token (OpenShell 0.1.11, observed on 9
	// December 2026 with a token that a controller renews before it
	// expires). An agent passes its own environment to the commands it runs, so the
	// commands of a long agent session fail that way. With the stable
	// placeholder, every process keeps one placeholder, which resolves to
	// the current token. It is for a token set from outside, as by a
	// controller: OpenShell 0.1.11 refuses it on a token that its own
	// gateway refreshes (Refresh, gateway.oauth; "stable_placeholder is
	// incompatible with gateway-managed credential refresh"), whose
	// placeholders already fall back to the current token, so Profile
	// refuses the pair.
	StablePlaceholder bool
	// ProfileID, DisplayName, Description and TokenDescription replace
	// Custos's names and texts in the gateway's provider profile (default:
	// Custos's, which name an agent-<name> subject).
	ProfileID        string
	DisplayName      string
	Description      string
	TokenDescription string
}

// A Rule is a network rule of the policy.
type Rule struct {
	Name      string
	Endpoints []RuleEndpoint
	Binaries  []string
}

// A RuleEndpoint is an endpoint of a Rule, with the fields of OpenShell's
// policy schema that the PoC uses. A field left empty is left out.
type RuleEndpoint struct {
	Host        string
	Port        int
	Ports       []int
	Protocol    string
	Enforcement string
	Access      string
	// Allow are the requests a rest endpoint lets through.
	Allow      []Allow
	TLS        string
	AllowedIPs []string
}

// An Allow is one allowed request of a rest endpoint: a method and a path
// pattern ("GET", "/libraries/python/**").
type Allow struct {
	Method string `yaml:"method"`
	Path   string `yaml:"path"`
}

type ruleEndpoint struct {
	Host        string         `yaml:"host"`
	Port        int            `yaml:"port,omitempty"`
	Ports       []int          `yaml:"ports,omitempty,flow"`
	Protocol    string         `yaml:"protocol,omitempty"`
	Enforcement string         `yaml:"enforcement,omitempty"`
	Access      string         `yaml:"access,omitempty"`
	Rules       []allowRule    `yaml:"rules,omitempty"`
	TLS         string         `yaml:"tls,omitempty"`
	AllowedIPs  []string       `yaml:"allowed_ips,omitempty,flow"`
	MCP         map[string]any `yaml:"mcp,omitempty"`
}

type allowRule struct {
	Allow Allow `yaml:"allow"`
}

type ruleDoc struct {
	Name      string         `yaml:"name"`
	Endpoints []ruleEndpoint `yaml:"endpoints"`
	Binaries  []binary       `yaml:"binaries"`
}

// GatewayKey is the key of the gateway's rule in the policy.
const GatewayKey = "gateway"

// Policy is the gateway-wide policy: the Sandbox's policy, with the
// gateway's rule, the Rules, and without the process block when
// ImageUser is set. Keys are sorted, as in the Sandbox's policy.
func (w Workstation) Policy() ([]byte, error) {
	b, err := w.Sandbox.Policy()
	if err != nil {
		return nil, err
	}
	var top map[string]yaml.Node
	if err := yaml.Unmarshal(b, &top); err != nil {
		return nil, err
	}
	rules := map[string]yaml.Node{}
	if n, ok := top["network_policies"]; ok {
		if err := n.Decode(&rules); err != nil {
			return nil, err
		}
	}
	add := func(key string, v any) error {
		if _, dup := rules[key]; dup {
			return fmt.Errorf("rule %q: the policy already has a rule with this key", key)
		}
		var n yaml.Node
		if err := n.Encode(v); err != nil {
			return err
		}
		rules[key] = n
		return nil
	}
	var gw hp
	if w.GatewayRule || w.GatewayURL != "" {
		if gw, err = hostPort(w.GatewayURL); err != nil {
			return nil, fmt.Errorf("gateway.url: %w", err)
		}
	}
	if w.GatewayRule {
		r := ruleDoc{Name: GatewayKey, Binaries: binaries(w.gatewayBinaries()), Endpoints: []ruleEndpoint{{
			Host: gw.host, Port: gw.port, Protocol: "mcp", Enforcement: "enforce", MCP: w.mcp(),
		}}}
		if err := add(GatewayKey, r); err != nil {
			return nil, err
		}
	}
	var gwHosts []gatewayHost
	if gw.host != "" {
		gwHosts = []gatewayHost{gatewayHostOf(gw.host)}
		for _, a := range w.GatewayAliases {
			n := normHost(a)
			if n == "" || strings.ContainsAny(n, "*?") || checkHost(a) != nil {
				return nil, fmt.Errorf("gateway alias %q: a host name or an IP address", a)
			}
			gwHosts = append(gwHosts, gatewayHostOf(a))
		}
	} else if len(w.GatewayAliases) > 0 {
		return nil, fmt.Errorf("gateway aliases without a gateway URL")
	}
	// reaching refuses an endpoint that is not written as Rules says, or
	// that reaches the gateway.
	reaching := func(e RuleEndpoint) error {
		if err := e.check(); err != nil {
			return err
		}
		for _, h := range gwHosts {
			if e.reaches(h, gw.port) {
				return fmt.Errorf("%s reaches the gateway's endpoint %s:%d, which only the gateway's rule names (GatewayRule)",
					e.what(), h.given, gw.port)
			}
		}
		return nil
	}
	// The model's rule is the Sandbox's, uninspected unless InspectModels:
	// its endpoints are no way around the gateway's rule either.
	for _, m := range w.Models {
		if err := m.checkModel(); err != nil {
			return nil, err
		}
		if err := reaching(RuleEndpoint{Host: m.Host, Port: m.Port}); err != nil {
			return nil, fmt.Errorf("model endpoint: %w", err)
		}
	}
	for _, r := range w.Rules {
		if r.Name == "" || len(r.Endpoints) == 0 || len(r.Binaries) == 0 {
			return nil, fmt.Errorf("rule %q: a rule needs a name, endpoints and binaries", r.Name)
		}
		for _, e := range r.Endpoints {
			if err := reaching(e); err != nil {
				return nil, fmt.Errorf("rule %q: %w", r.Name, err)
			}
		}
		if err := add(strings.ReplaceAll(r.Name, "-", "_"), r.doc()); err != nil {
			return nil, err
		}
	}
	var n yaml.Node
	if err := n.Encode(rules); err != nil {
		return nil, err
	}
	top["network_policies"] = n
	if w.ImageUser {
		delete(top, "process")
	}
	return yaml.Marshal(top)
}

// Profile is the Sandbox's provider profile for the gateway, with the
// GatewayBinaries and the names and texts of the Workstation.
func (w Workstation) Profile() ([]byte, error) {
	if w.StablePlaceholder && w.Refresh != nil {
		return nil, fmt.Errorf("stable_placeholder: the token is refreshed by OpenShell's gateway (gateway.oauth), which refuses it there; it is for a token set from outside")
	}
	s := w.Sandbox
	s.Binaries = w.gatewayBinaries()
	b, err := s.Profile()
	if err != nil {
		return nil, err
	}
	var p yaml.Node
	if err := yaml.Unmarshal(b, &p); err != nil {
		return nil, err
	}
	doc := p.Content[0]
	set := func(m *yaml.Node, key, value string) {
		if value == "" {
			return
		}
		for i := 0; i+1 < len(m.Content); i += 2 {
			if m.Content[i].Value == key {
				m.Content[i+1].SetString(value)
			}
		}
	}
	set(doc, "id", w.ProfileID)
	set(doc, "display_name", w.DisplayName)
	set(doc, "description", w.Description)
	for i := 0; i+1 < len(doc.Content); i += 2 {
		if doc.Content[i].Value == "credentials" {
			for _, c := range doc.Content[i+1].Content {
				set(c, "description", w.TokenDescription)
				if w.StablePlaceholder {
					c.Content = append(c.Content,
						&yaml.Node{Kind: yaml.ScalarNode, Value: "stable_placeholder"},
						&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!bool", Value: "true"})
				}
			}
		}
	}
	return yaml.Marshal(&p)
}

func (w Workstation) gatewayBinaries() []string {
	return orDefault(w.GatewayBinaries, orDefault(w.Binaries, []string{Launcher}))
}

// mcp is the MCP inspection of the gateway's endpoint, as in the profile.
func (w Workstation) mcp() map[string]any {
	return map[string]any{"allow_all_known_mcp_methods": true, "versions": orDefault(w.MCPVersions, MCPVersions)}
}

// A gatewayHost is a name or an address of the gateway, as a rule's host
// is compared with it.
type gatewayHost struct {
	given string     // as the caller wrote it, for an error
	name  string     // lower case, without the dot at the end; an address as netip prints it
	addr  netip.Addr // the address, if it is one: IPv4 for an IPv4-mapped one, without zone
}

func gatewayHostOf(host string) gatewayHost {
	g := gatewayHost{given: host, name: normHost(host)}
	if a, err := netip.ParseAddr(g.name); err == nil {
		g.addr = a.WithZone("").Unmap()
		g.name = g.addr.String()
	}
	return g
}

// normHost is a host as it is compared: in lower case, without the one
// dot that ends a fully qualified name.
func normHost(host string) string {
	return strings.TrimSuffix(strings.ToLower(host), ".")
}

// checkHost refuses a host that Policy cannot compare with the gateway's
// names, because OpenShell or the resolver may read it in another way
// than Policy does: glob syntax other than "*", "**" and "?" (path.Match
// has no {a,b} and negates a class with ^ only), a name that is not ASCII,
// and an IP address that is not written as netip prints it (one number,
// hexadecimal or octal parts, leading zeros, brackets, a zone).
func checkHost(host string) error {
	for _, c := range host {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9':
		case strings.ContainsRune("-._:*?", c):
		case c > 0x7f:
			return fmt.Errorf("host %q: not a valid pattern: a name is in ASCII (an internationalised name as its A-label, xn--…)", host)
		default:
			return fmt.Errorf("host %q: not a valid pattern: %q is neither of a host name nor one of the wildcards * and ?", host, c)
		}
	}
	h := normHost(host)
	if strings.Contains(h, ":") && !isAddr(h) {
		return fmt.Errorf("host %q: not a valid pattern: an IPv6 address is written without brackets, zone, port or wildcard", host)
	}
	if numeric(h) && !isAddr(h) {
		return fmt.Errorf("host %q: not a valid pattern: an IPv4 address is written as four decimal numbers without leading zeros", host)
	}
	return nil
}

// numeric tells whether every label of the host is a number as inet_aton
// reads one (decimal, octal, or hexadecimal after 0x): a resolver takes
// such a host for an IPv4 address, whatever the number of its parts.
func numeric(host string) bool {
	for _, l := range strings.Split(host, ".") {
		digits := "0123456789"
		if len(l) > 1 && (l[1] == 'x' || l[1] == 'X') && l[0] == '0' {
			l, digits = l[2:]+"0", "0123456789abcdefABCDEF"
		}
		if l == "" || strings.Trim(l, digits) != "" {
			return false
		}
	}
	return true
}

// allowedIP is an entry of allowed_ips as a prefix: an address is the
// prefix of its own length, and an IPv4-mapped prefix (::ffff:10.0.0.0/104)
// is the IPv4 one (10.0.0.0/8).
func allowedIP(s string) (netip.Prefix, error) {
	p, err := netip.ParsePrefix(s)
	if err != nil {
		a, err := netip.ParseAddr(s)
		if err != nil || a.Zone() != "" {
			return netip.Prefix{}, fmt.Errorf("allowed_ips %q: neither an IP address nor a prefix", s)
		}
		p = netip.PrefixFrom(a, a.BitLen())
	}
	if p.Addr().Is4In6() && p.Bits() >= 96 {
		p = netip.PrefixFrom(p.Addr().Unmap(), p.Bits()-96)
	}
	return p, nil
}

// check refuses an endpoint that is not written as Workstation.Rules says.
func (e RuleEndpoint) check() error {
	if e.Host != "" {
		if err := checkHost(e.Host); err != nil {
			return err
		}
	}
	for _, s := range e.AllowedIPs {
		if _, err := allowedIP(s); err != nil {
			return err
		}
	}
	if e.Port < 0 || e.Port > 65535 {
		return fmt.Errorf("%s: port %d is not a port", e.what(), e.Port)
	}
	for _, p := range e.Ports {
		// A port 0 is not "no port": OpenShell may read it as any.
		if p < 1 || p > 65535 {
			return fmt.Errorf("%s: port %d in ports is not a port", e.what(), p)
		}
	}
	return nil
}

// reaches tells whether the endpoint covers the gateway's name or address
// g on port: the same host in any case, the same address, or a glob of
// OpenShell's that matches it ("*" here also matches dots, which refuses
// more than OpenShell would let through); an endpoint without a host,
// when its allowed_ips cover the address; an endpoint with a host, when
// its allowed_ips have exactly the address. And the port, or no port at
// all. The endpoint has passed check.
func (e RuleEndpoint) reaches(g gatewayHost, port int) bool {
	if !e.onPort(port) {
		return false
	}
	if e.Host == "" {
		return e.allows(g, false)
	}
	h := normHost(e.Host)
	if a, err := netip.ParseAddr(h); err == nil {
		h = a.WithZone("").Unmap().String()
	}
	// A pattern that path.Match cannot read matches nothing here; check
	// has refused it for a Workstation.
	if ok, _ := path.Match(h, g.name); ok || h == g.name {
		return true
	}
	return e.allows(g, true)
}

// allows tells whether the endpoint's allowed_ips cover the address g,
// or, with exact, have just this address; a name is covered by none.
func (e RuleEndpoint) allows(g gatewayHost, exact bool) bool {
	if !g.addr.IsValid() {
		return false
	}
	for _, s := range e.AllowedIPs {
		p, err := allowedIP(s)
		if err != nil {
			continue
		}
		if exact {
			if p.Bits() == p.Addr().BitLen() && p.Addr() == g.addr {
				return true
			}
			continue
		}
		// An IPv6 prefix shorter than the IPv4-mapped range (::/0) covers
		// an IPv4 address in its mapped form.
		if p.Contains(g.addr) || g.addr.Is4() && p.Contains(netip.AddrFrom16(g.addr.As16())) {
			return true
		}
	}
	return false
}

// what is the endpoint as an error names it.
func (e RuleEndpoint) what() string {
	if e.Host == "" {
		return "allowed_ips " + strings.Join(e.AllowedIPs, ",")
	}
	return e.Host
}

func (e RuleEndpoint) onPort(port int) bool {
	if e.Port == 0 && len(e.Ports) == 0 {
		return true
	}
	if e.Port == port {
		return true
	}
	for _, p := range e.Ports {
		if p == port {
			return true
		}
	}
	return false
}

func isAddr(s string) bool {
	a, err := netip.ParseAddr(s)
	return err == nil && a.Zone() == ""
}

// checkModel refuses a model endpoint without a host name: a host that is
// empty or only wildcards is every host, the gateway's too.
func (m Endpoint) checkModel() error {
	if strings.Trim(m.Host, "*?.") == "" {
		return fmt.Errorf("model endpoint %q: a host name, not only wildcards", m.Host)
	}
	return nil
}

func (r Rule) doc() ruleDoc {
	d := ruleDoc{Name: r.Name, Binaries: binaries(r.Binaries)}
	for _, e := range r.Endpoints {
		re := ruleEndpoint{Host: e.Host, Port: e.Port, Ports: e.Ports, Protocol: e.Protocol, Enforcement: e.Enforcement,
			Access: e.Access, TLS: e.TLS, AllowedIPs: e.AllowedIPs}
		for _, a := range e.Allow {
			re.Rules = append(re.Rules, allowRule{a})
		}
		d.Endpoints = append(d.Endpoints, re)
	}
	return d
}
