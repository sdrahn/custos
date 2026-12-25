package openshell

import (
	"bytes"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func workstation() Workstation {
	return Workstation{
		Sandbox: Sandbox{
			Name:          "sandbox-agent",
			GatewayURL:    "https://mcp-gateway.mcp-gateway.svc.cluster.local/mcp",
			Binaries:      []string{"/usr/local/bin/claude"},
			Models:        []Endpoint{{"api.anthropic.com", 443}},
			InspectModels: true,
			TokenEnv:      "MCP_GATEWAY_TOKEN",
			ReadWrite:     []string{"/workspace"},
		},
		GatewayRule:     true,
		GatewayBinaries: []string{"/usr/local/bin/envctl"},
		ImageUser:       true,
		Rules: []Rule{{
			Name:      "environment-services",
			Endpoints: []RuleEndpoint{{Host: "*.agent-environment.svc.cluster.local", Ports: []int{80, 5432}, Protocol: "tcp", TLS: "skip", AllowedIPs: []string{"10.43.0.0/16"}}},
			Binaries:  []string{"/**"},
		}, {
			Name:      "editor-schemas",
			Endpoints: []RuleEndpoint{{Host: "raw.githubusercontent.com", Port: 443, Protocol: "rest", Enforcement: "enforce", Allow: []Allow{{"GET", "/devcontainers/**"}}}},
			Binaries:  []string{"/sandbox/node"},
		}},
		ProfileID: "tool-gateway",
	}
}

type policy struct {
	Process map[string]string
	Rules   map[string]struct {
		Name      string
		Endpoints []map[string]any
		Binaries  []map[string]string
	} `yaml:"network_policies"`
}

// The gateway's rule, the Rules and the Sandbox's model rule, each for its
// own programs; no process block with ImageUser.
func TestWorkstationPolicy(t *testing.T) {
	b, err := workstation().Policy()
	if err != nil {
		t.Fatal(err)
	}
	var p policy
	if err := yaml.Unmarshal(b, &p); err != nil {
		t.Fatal(err)
	}
	if p.Process != nil || len(p.Rules) != 4 {
		t.Fatalf("process or rules:\n%s", b)
	}
	gw := p.Rules[GatewayKey]
	if gw.Endpoints[0]["host"] != "mcp-gateway.mcp-gateway.svc.cluster.local" || gw.Endpoints[0]["port"] != 443 ||
		gw.Endpoints[0]["protocol"] != "mcp" || gw.Binaries[0]["path"] != "/usr/local/bin/envctl" {
		t.Errorf("gateway rule:\n%s", b)
	}
	if m := p.Rules["model"]; m.Endpoints[0]["protocol"] != "rest" || m.Endpoints[0]["access"] != "full" || m.Binaries[0]["path"] != "/usr/local/bin/claude" {
		t.Errorf("model rule:\n%s", b)
	}
	es := p.Rules["environment_services"]
	if es.Name != "environment-services" || es.Endpoints[0]["tls"] != "skip" || es.Endpoints[0]["port"] != nil {
		t.Errorf("environment rule:\n%s", b)
	}
	if !strings.Contains(string(b), "allow:\n                      method: GET") && !strings.Contains(string(b), "method: GET") {
		t.Errorf("editor rule:\n%s", b)
	}
	again, _ := workstation().Policy()
	if !bytes.Equal(b, again) {
		t.Error("two runs differ")
	}
	w := workstation()
	w.ImageUser = false
	b, _ = w.Policy()
	if err := yaml.Unmarshal(b, &p); err != nil || p.Process["run_as_user"] != "sandbox" {
		t.Errorf("Custos's process block:\n%s", b)
	}
}

// A rule cannot take the key of another, and needs endpoints and binaries.
func TestWorkstationRefusals(t *testing.T) {
	w := workstation()
	w.Rules = append(w.Rules, Rule{Name: "model", Endpoints: w.Rules[0].Endpoints, Binaries: []string{"/x"}})
	if _, err := w.Policy(); err == nil {
		t.Error("a rule named model")
	}
	w = workstation()
	w.Rules = []Rule{{Name: "empty"}}
	if _, err := w.Policy(); err == nil {
		t.Error("a rule without endpoints")
	}
	// A rule that names the gateway's endpoint, which only the gateway's
	// rule names; the same host on another port is not the gateway.
	for _, e := range []RuleEndpoint{
		{Host: "mcp-gateway.mcp-gateway.svc.cluster.local", Port: 443, Protocol: "rest"},
		{Host: "MCP-Gateway.mcp-gateway.svc.cluster.local", Ports: []int{80, 443}, Protocol: "tcp"},
		{Host: "*.mcp-gateway.svc.cluster.local", Ports: []int{443}, Protocol: "tcp", TLS: "skip"},
		{Host: "mcp-gateway.mcp-gateway.svc.cluster.local", Protocol: "tcp"},
	} {
		for _, gatewayRule := range []bool{true, false} {
			w = workstation()
			w.GatewayRule = gatewayRule
			w.Rules = append(w.Rules, Rule{Name: "around", Endpoints: []RuleEndpoint{e}, Binaries: []string{"/x"}})
			if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "the gateway's endpoint") {
				t.Errorf("a rule naming the gateway (%+v, GatewayRule %v): %v", e, gatewayRule, err)
			}
		}
	}
	w = workstation()
	w.Rules = append(w.Rules, Rule{Name: "beside", Binaries: []string{"/x"},
		Endpoints: []RuleEndpoint{{Host: "mcp-gateway.mcp-gateway.svc.cluster.local", Port: 8443, Protocol: "tcp"}}})
	if _, err := w.Policy(); err != nil {
		t.Errorf("the gateway's host on another port: %v", err)
	}
}

// The gateway's other names and addresses (GatewayAliases) are the
// gateway's too: a rule that names one, or a host-less endpoint whose
// allowed_ips cover one, is refused. A rule whose host is another, with
// allowed_ips that happen to cover the gateway's address, is not: its host
// decides where it goes.
func TestWorkstationGatewayAliases(t *testing.T) {
	aliases := []string{"mcp-gateway.mcp-gateway", "mcp-gateway.mcp-gateway.svc", "10.43.12.7", "fd00:43::7"}
	for _, e := range []RuleEndpoint{
		{Host: "mcp-gateway.mcp-gateway", Port: 443, Protocol: "rest"},
		{Host: "MCP-Gateway.MCP-Gateway.svc", Protocol: "tcp"},
		{Host: "mcp-gateway.mcp-gateway.s?c", Ports: []int{443}, Protocol: "tcp"},
		{Host: "10.43.12.7", Port: 443, Protocol: "tcp", TLS: "skip"},
		{Host: "::ffff:10.43.12.7", Port: 443, Protocol: "tcp"},
		{Host: "fd00:43:0::7", Protocol: "tcp"},
		{Host: "10.43.*", Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.43.0.0/16"}, Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.43.12.7"}, Protocol: "tcp"},
		{AllowedIPs: []string{"fd00:43::/64"}, Ports: []int{443}, Protocol: "tcp"},
	} {
		w := workstation()
		w.GatewayAliases = aliases
		w.Rules = append(w.Rules, Rule{Name: "around", Endpoints: []RuleEndpoint{e}, Binaries: []string{"/x"}})
		if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "the gateway's endpoint") {
			t.Errorf("a rule reaching the gateway by an alias (%+v): %v", e, err)
		}
		// Without the aliases, Policy cannot know.
		w.GatewayAliases = nil
		if _, err := w.Policy(); err != nil {
			t.Errorf("without aliases (%+v): %v", e, err)
		}
	}
	// Not the gateway: another port, another address, a host whose
	// allowed_ips cover the gateway's address (the fixture's
	// environment-services rule, with 10.43.0.0/16).
	for _, e := range []RuleEndpoint{
		{Host: "10.43.12.7", Port: 5432, Protocol: "tcp"},
		{Host: "10.43.12.8", Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.44.0.0/16"}, Port: 443, Protocol: "tcp"},
		{AllowedIPs: []string{"10.43.0.0/16"}, Port: 5432, Protocol: "tcp"},
	} {
		w := workstation()
		w.GatewayAliases = aliases
		w.Rules = append(w.Rules, Rule{Name: "beside", Endpoints: []RuleEndpoint{e}, Binaries: []string{"/x"}})
		if _, err := w.Policy(); err != nil {
			t.Errorf("not the gateway (%+v): %v", e, err)
		}
	}
	// An IP address as the gateway URL's host is the gateway's too.
	w := workstation()
	w.GatewayURL = "https://10.43.12.7/mcp"
	w.Rules = append(w.Rules, Rule{Name: "around", Binaries: []string{"/x"},
		Endpoints: []RuleEndpoint{{AllowedIPs: []string{"10.43.12.0/24"}, Port: 443, Protocol: "tcp"}}})
	if _, err := w.Policy(); err == nil {
		t.Error("allowed_ips covering the gateway URL's address")
	}
}

// A host that is no valid pattern, and an alias that is neither a name
// nor an address, are refused rather than let through.
func TestWorkstationBadPatterns(t *testing.T) {
	w := workstation()
	w.Rules = append(w.Rules, Rule{Name: "broken", Binaries: []string{"/x"},
		Endpoints: []RuleEndpoint{{Host: "[mcp-gateway.mcp-gateway.svc.cluster.local", Port: 443, Protocol: "tcp"}}})
	if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "not a valid pattern") {
		t.Errorf("a host that is no pattern: %v", err)
	}
	for _, a := range []string{"", "*.mcp-gateway", "mcp-gateway:443", "https://mcp-gateway/"} {
		w := workstation()
		w.GatewayAliases = []string{a}
		if _, err := w.Policy(); err == nil || !strings.Contains(err.Error(), "gateway alias") {
			t.Errorf("alias %q: %v", a, err)
		}
	}
	w = workstation()
	w.GatewayURL = ""
	w.GatewayRule = false
	w.GatewayAliases = []string{"mcp-gateway"}
	if _, err := w.Policy(); err == nil {
		t.Error("aliases without a gateway URL")
	}
}

// The gateway's profile: Custos's, with the gateway's programs and the
// Workstation's id.
func TestWorkstationProfile(t *testing.T) {
	b, err := workstation().Profile()
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		ID          string
		Category    string
		Binaries    []string
		Credentials []struct {
			Name    string
			EnvVars []string `yaml:"env_vars"`
		}
		Endpoints []map[string]any
	}
	if err := yaml.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	w := workstation()
	w.StablePlaceholder = true
	sb, err := w.Profile()
	if err != nil || !strings.Contains(string(sb), "stable_placeholder: true") || strings.Contains(string(b), "stable_placeholder") {
		t.Errorf("stable placeholder: %v\n%s", err, sb)
	}
	w = workstation()
	w.StablePlaceholder = true
	w.Refresh = &TokenRefresh{TokenURL: "https://idp.example/token"}
	if _, err := w.Profile(); err == nil || !strings.Contains(err.Error(), "stable_placeholder") {
		t.Errorf("a stable placeholder on a token OpenShell refreshes: %v", err)
	}
	if f.ID != "tool-gateway" || f.Category != "data" || len(f.Binaries) != 1 || f.Binaries[0] != "/usr/local/bin/envctl" ||
		f.Credentials[0].EnvVars[0] != "MCP_GATEWAY_TOKEN" || f.Endpoints[0]["protocol"] != "mcp" {
		t.Errorf("profile:\n%s", b)
	}
}

// gatewayAt is the fixture with the gateway at url, known by the aliases
// too, and without the fixture's own rules.
func gatewayAt(url string, aliases ...string) Workstation {
	w := workstation()
	w.GatewayURL = url
	w.GatewayAliases = aliases
	w.Rules = nil
	return w
}

// Other ways to write the gateway's host, address or port in a rule do
// not get it past the refusal (security review of 1.0.0, O1). Next to
// each, the nearest rule that is not the gateway's and stays.
func TestWorkstationRuleSpellings(t *testing.T) {
	const reach = "the gateway's endpoint"
	for _, c := range []struct {
		what    string
		url     string
		aliases []string
		e       RuleEndpoint
		err     string // part of the error; "" for a rule that stays
	}{
		// 1. The dot that ends a fully qualified name.
		{"a dot after the host", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com.", Port: 8443}, reach},
		{"a dot after the host, no port", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "GW.example.com."}, reach},
		{"a dot after the gateway URL's host", "https://gw.example.com.:8443", nil, RuleEndpoint{Host: "gw.example.com", Port: 8443}, reach},
		{"a dot after an alias", "https://gw.example.com:8443", []string{"GW.gw.svc."}, RuleEndpoint{Host: "gw.gw.svc", Port: 8443}, reach},
		{"a dot after an address", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "10.96.1.2.", Port: 8443}, reach},
		{"a dot after another host", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "db.example.com.", Port: 8443}, ""},
		{"a dot after the host, another port", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com.", Port: 5432}, ""},

		// 2. Glob syntax that path.Match does not have, or has otherwise.
		{"braces", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "{gw,x}.example.com", Port: 8443}, "not a valid pattern"},
		{"a negated class", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "[!x]w.example.com", Port: 8443}, "not a valid pattern"},
		{"a class", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "[a-z]w.example.com", Port: 5432}, "not a valid pattern"},
		{"a backslash", "https://gw.example.com:8443", nil, RuleEndpoint{Host: `gw\.example.com`, Port: 8443}, "not a valid pattern"},
		{"a space", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com ", Port: 8443}, "not a valid pattern"},
		{"a tab", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "\tgw.example.com", Port: 8443}, "not a valid pattern"},
		{"a slash", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com/", Port: 8443}, "not a valid pattern"},
		{"a name that is not ASCII", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.exämple.com", Port: 8443}, "xn--"},
		{"a full-width dot", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example。com", Port: 8443}, "xn--"},
		{"two stars", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "**.example.com", Port: 8443}, reach},
		{"two stars alone", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "**"}, reach},
		{"a star over dots", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw*com", Ports: []int{8443}}, reach},
		{"a question mark", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "g?.example.com", Port: 8443}, reach},
		{"a glob over an address", "https://gw.example.com:8443", []string{"::ffff:10.96.1.2"}, RuleEndpoint{Host: "10.96.?.*", Port: 8443}, reach},
		{"two stars, another domain", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "**.example.org", Port: 8443}, ""},
		{"an A-label", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "xn--exmple-cua.com", Port: 8443}, ""},
		{"an underscore", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "_http._tcp.example.com", Port: 8443}, ""},
		{"a label that starts as a hexadecimal number", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "0x1f.example.com", Port: 8443}, ""},

		// 3. Other ways to write an address.
		{"one number", "https://10.0.0.1:8443", nil, RuleEndpoint{Host: "167772161", Port: 8443}, "not a valid pattern"},
		{"one number and a dot", "https://10.0.0.1:8443", nil, RuleEndpoint{Host: "167772161.", Port: 8443}, "not a valid pattern"},
		{"hexadecimal", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "0x0a.0x60.1.2", Port: 8443}, "not a valid pattern"},
		{"one hexadecimal number", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "0X0A600102", Port: 8443}, "not a valid pattern"},
		{"leading zeros", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "10.96.1.002", Port: 8443}, "not a valid pattern"},
		{"three parts", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "10.96.258", Port: 8443}, "not a valid pattern"},
		{"brackets", "https://gw.example.com:8443", []string{"fd00::1"}, RuleEndpoint{Host: "[fd00::1]", Port: 8443}, "not a valid pattern"},
		{"a zone", "https://gw.example.com:8443", []string{"fd00::1"}, RuleEndpoint{Host: "fd00::1%eth0", Port: 8443}, "not a valid pattern"},
		{"a port in the host", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com:8443"}, "not a valid pattern"},
		{"an IPv6 glob", "https://gw.example.com:8443", []string{"fd00::1"}, RuleEndpoint{Host: "fd00::*", Port: 8443}, "not a valid pattern"},
		{"IPv6 in another form", "https://gw.example.com:8443", []string{"fd00::1"}, RuleEndpoint{Host: "FD00:0:0::1", Port: 8443}, reach},
		{"IPv4-mapped", "https://[::ffff:10.0.0.1]:8443", nil, RuleEndpoint{Host: "10.0.0.1", Port: 8443}, reach},
		{"a zone in the gateway URL", "https://[fe80::1%25eth0]:8443", nil, RuleEndpoint{Host: "fe80::1", Port: 8443}, reach},
		{"another address", "https://gw.example.com:8443", []string{"10.96.1.2", "fd00::1"}, RuleEndpoint{Host: "10.96.1.3", Port: 8443}, ""},
		{"another IPv6 address", "https://gw.example.com:8443", []string{"10.96.1.2", "fd00::1"}, RuleEndpoint{Host: "fd00::2", Port: 8443}, ""},

		// 4. allowed_ips without a host, as an IPv4-mapped prefix.
		{"an IPv4-mapped prefix", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"::ffff:10.96.0.0/112"}, Port: 8443}, reach},
		{"an IPv4-mapped address", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"::ffff:10.96.1.2"}}, reach},
		{"all of IPv6", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"::/0"}, Port: 8443}, reach},
		{"an IPv4 prefix, a mapped alias", "https://gw.example.com:8443", []string{"::ffff:10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"10.96.0.0/16"}, Port: 8443}, reach},
		{"no prefix", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"10.96.0.0/16/8"}, Port: 8443}, "neither an IP address nor a prefix"},
		{"no address", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "db.example.com", AllowedIPs: []string{"10.96.1"}, Port: 5432}, "neither an IP address nor a prefix"},
		{"an address with a zone", "https://gw.example.com:8443", []string{"fd00::1"}, RuleEndpoint{AllowedIPs: []string{"fd00::1%eth0"}, Port: 8443}, "neither an IP address nor a prefix"},
		{"another IPv4-mapped prefix", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"::ffff:10.97.0.0/112"}, Port: 8443}, ""},
		{"an IPv6 prefix beside an IPv4 gateway", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{AllowedIPs: []string{"fd00::/8"}, Port: 8443}, ""},

		// 5. A port 0.
		{"port 0 in ports", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com", Ports: []int{0}}, "port 0"},
		{"port 0 in ports, another host", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "db.example.com", Ports: []int{5432, 0}}, "port 0"},
		{"a port that is none", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com", Port: 65536 + 8443}, "is not a port"},
		{"a negative port", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com", Port: -1}, "is not a port"},
		{"other ports", "https://gw.example.com:8443", nil, RuleEndpoint{Host: "gw.example.com", Ports: []int{1, 65535}}, ""},

		// 6. A host of the tenant's, with exactly the gateway's address.
		{"a name with the address", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"10.96.1.2"}, Port: 8443}, reach},
		{"a name with the address as /32", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"10.1.0.0/16", "10.96.1.2/32"}}, reach},
		{"a name with the mapped address", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"::ffff:10.96.1.2/128"}, Port: 8443}, reach},
		{"a name with the address as /128", "https://gw.example.com:8443", []string{"fd00::1"}, RuleEndpoint{Host: "*.example.org", AllowedIPs: []string{"fd00:0::1/128"}, Port: 8443}, reach},
		{"a name with the gateway URL's address", "https://10.96.1.2:8443", nil, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"10.96.1.2"}, Port: 8443}, reach},
		{"a name with the address, another port", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"10.96.1.2"}, Port: 5432}, ""},
		{"a name with another address", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"10.96.1.3/32"}, Port: 8443}, ""},
		{"a name with the Service network", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "*.svc.cluster.local", AllowedIPs: []string{"10.96.0.0/12"}, Port: 8443}, ""},
		{"a name with the smallest wider prefix", "https://gw.example.com:8443", []string{"10.96.1.2"}, RuleEndpoint{Host: "mine.example.org", AllowedIPs: []string{"10.96.1.2/31"}, Port: 8443}, ""},
	} {
		w := gatewayAt(c.url, c.aliases...)
		w.Rules = []Rule{{Name: "around", Endpoints: []RuleEndpoint{c.e}, Binaries: []string{"/x"}}}
		b, err := w.Policy()
		switch {
		case c.err == "" && err != nil:
			t.Errorf("%s (%+v): %v", c.what, c.e, err)
		case c.err == "" && !strings.Contains(string(b), "around"):
			t.Errorf("%s (%+v): no rule in\n%s", c.what, c.e, b)
		case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err) || !strings.Contains(err.Error(), `rule "around"`)):
			t.Errorf("%s (%+v): %v, want an error with %q", c.what, c.e, err, c.err)
		}
	}
}

// The aliases are written as a rule's host is, and compared the same way.
func TestWorkstationAliasSpellings(t *testing.T) {
	for _, a := range []string{".", "{a,b}.svc", "[gw]", "gw svc", "gw.exämple", "167772161", "0x0a.0x60.1.2", "10.96.1.002",
		"[fd00::1]", "fd00::1%eth0", "gw.svc/", `gw\.svc`} {
		if _, err := gatewayAt("https://gw.example.com:8443", a).Policy(); err == nil || !strings.Contains(err.Error(), "gateway alias") {
			t.Errorf("alias %q: %v", a, err)
		}
	}
	for _, a := range []string{"GW.gw.svc.", "gw_1.gw", "10.96.1.2", "::ffff:10.96.1.2", "FD00::1", "xn--exmple-cua.com"} {
		if _, err := gatewayAt("https://gw.example.com:8443", a).Policy(); err != nil {
			t.Errorf("alias %q: %v", a, err)
		}
	}
}

// A model endpoint is no way around the gateway's rule either (O2): it
// goes through the check of the rules. The gateway's host on another port
// is a model's.
func TestWorkstationModels(t *testing.T) {
	for _, c := range []struct {
		what string
		m    Endpoint
		err  string
	}{
		{"the gateway's endpoint", Endpoint{"gw.example.com", 8443}, "the gateway's endpoint"},
		{"the gateway's endpoint, a dot", Endpoint{"GW.example.com.", 8443}, "the gateway's endpoint"},
		{"the gateway's host, no port", Endpoint{"gw.example.com", 0}, "the gateway's endpoint"},
		{"a glob over the gateway", Endpoint{"*.example.com", 8443}, "the gateway's endpoint"},
		{"an alias", Endpoint{"gw.gw.svc", 8443}, "the gateway's endpoint"},
		{"an alias's address", Endpoint{"::ffff:10.96.1.2", 8443}, "the gateway's endpoint"},
		{"every host", Endpoint{"*", 443}, "not only wildcards"},
		{"every host, no port", Endpoint{"*", 0}, "not only wildcards"},
		{"every host, in dots", Endpoint{"**.*", 443}, "not only wildcards"},
		{"no host", Endpoint{"", 443}, "not only wildcards"},
		{"braces", Endpoint{"{gw,x}.example.com", 8443}, "not a valid pattern"},
		{"one number", Endpoint{"167772161", 8443}, "not a valid pattern"},
		{"the gateway's host, another port", Endpoint{"gw.example.com", 8008}, ""},
		{"an alias, another port", Endpoint{"10.96.1.2", 8008}, ""},
		{"a glob beside the gateway", Endpoint{"*-aiplatform.googleapis.com", 8443}, ""},
		{"another host on the gateway's port", Endpoint{"models.example.com", 8443}, ""},
	} {
		for _, inspect := range []bool{true, false} {
			w := gatewayAt("https://gw.example.com:8443/mcp", "gw.gw.svc", "10.96.1.2")
			w.Models = []Endpoint{{"api.example.org", 443}, c.m}
			w.InspectModels = inspect
			b, err := w.Policy()
			switch {
			case c.err == "" && err != nil:
				t.Errorf("%s (%+v): %v", c.what, c.m, err)
			case c.err == "" && !strings.Contains(string(b), "host: '"+c.m.Host+"'") && !strings.Contains(string(b), "host: "+c.m.Host+"\n"):
				t.Errorf("%s (%+v): not in the model's rule\n%s", c.what, c.m, b)
			case c.err != "" && (err == nil || !strings.Contains(err.Error(), c.err) || !strings.Contains(err.Error(), "model endpoint")):
				t.Errorf("%s (%+v, inspected %v): %v, want an error with %q", c.what, c.m, inspect, err, c.err)
			}
		}
	}
}
